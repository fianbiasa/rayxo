package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"rayxo/agent/internal/websocket"
)

// helloMessage is the first message of the browser.
type helloMessage struct {
	Size

	Ticket string `json:"ticket"`
}

// controlMessage is a later text message of the browser: "resize" with the
// new size, or "pause" and "resume" when it cannot keep up with the output.
// What is typed comes in binary messages.
type controlMessage struct {
	Size

	Type string `json:"type"`
}

// exitMessage tells the browser that the shell ended by itself.
type exitMessage struct {
	Type string `json:"type"`
	Code int    `json:"code"`
}

// hello reads the browser's first message and redeems its ticket. It all has
// to happen within HelloTimeout, however slowly the browser sends.
func (s *Server) hello(ctx context.Context, conn *websocket.Conn, origin string) (name string, size Size, ok bool) {
	timeout, cancel := context.WithTimeout(ctx, s.cfg.HelloTimeout)
	defer cancel()

	stop := context.AfterFunc(timeout, func() { _ = conn.Close() })
	defer stop()

	op, data, err := conn.ReadMessage()
	if err != nil || op != websocket.Text {
		return "", Size{}, false
	}

	var message helloMessage
	if err := json.Unmarshal(data, &message); err != nil {
		return "", Size{}, false
	}

	name, ok = s.tickets.redeem(message.Ticket, origin)

	return name, message.Size, ok
}

// session is one open terminal.
type session struct {
	server *Server
	conn   *websocket.Conn
	shell  Shell

	// active is when something was last typed or printed (Unix nanoseconds).
	active atomic.Int64
	output gate
	input  *queue
}

// ending is why a session ends: code is the close code the browser gets, 0
// when it is the one that left.
type ending struct {
	code   int
	reason string
}

// run carries what is typed and printed between the browser and the shell
// until one of them ends, the terminal was idle or open for too long, or ctx
// is cancelled. The shell is gone when it returns.
func (s *session) run(ctx context.Context) ending {
	cfg := s.server.cfg

	// A browser that vanished answers no pings: reading then times out.
	s.conn.ReadTimeout = 2*cfg.PingInterval + writeTimeout
	s.active.Store(time.Now().UnixNano())

	var (
		done    = make(chan struct{})
		printed = make(chan struct{})
		left    = make(chan ending, 1)
		exited  = make(chan int, 1)
		carry   sync.WaitGroup
	)

	// The first reason counts; the others follow from it.
	leave := func(reason string) {
		select {
		case left <- ending{reason: reason}:
		default:
		}
	}

	carry.Go(func() {
		defer close(printed)

		if err := s.print(done); err != nil {
			leave("the browser is gone")
		}
	})
	carry.Go(func() { leave(s.listen(done)) })
	carry.Go(func() { s.typeIn(done) })

	go func() { exited <- s.shell.Wait() }()

	ping := time.NewTicker(cfg.PingInterval)
	defer ping.Stop()

	idle := time.NewTimer(cfg.IdleTimeout)
	defer idle.Stop()

	tooLong := time.NewTimer(cfg.MaxDuration)
	defer tooLong.Stop()

	var (
		end     ending
		code    int
		shellUp = true
	)

	for end.reason == "" {
		select {
		case code = <-exited:
			shellUp = false
			end = ending{code: websocket.CloseNormal, reason: "the shell ended"}
		case end = <-left:
		case <-ctx.Done():
			end = ending{code: websocket.CloseGoingAway, reason: "the agent is stopping"}
		case <-tooLong.C:
			end = ending{code: CloseTooLong, reason: "open for too long"}
		case <-idle.C:
			quiet := time.Since(time.Unix(0, s.active.Load()))
			if quiet >= cfg.IdleTimeout {
				end = ending{code: CloseIdle, reason: "idle"}
			} else {
				idle.Reset(cfg.IdleTimeout - quiet)
			}
		case <-ping.C:
			// Not here: a browser that takes nothing would hold up the rest.
			// The first ping that cannot go out ends the session, also while
			// nobody reads from the connection (see listen).
			go func() {
				if err := s.conn.WritePing(); err != nil {
					leave("the browser is gone")
				}
			}()
		}
	}

	if !shellUp {
		// Its last output first. A program left in the background may keep
		// the terminal open; that does not hold up the end.
		select {
		case <-printed:
		case <-time.After(drainTime):
		}

		if message, err := json.Marshal(exitMessage{Type: "exit", Code: code}); err == nil {
			_ = s.conn.WriteMessage(websocket.Text, message)
		}
	}

	close(done)

	_ = s.shell.Hangup()

	if end.code != 0 {
		_ = s.conn.WriteClose(end.code, "")
	}

	_ = s.conn.Close()

	carry.Wait()

	if shellUp {
		select {
		case <-exited:
		case <-time.After(cfg.KillAfter):
			s.shell.Kill()
			<-exited
		}
	}

	return end
}

// print sends what the shell prints to the browser. It returns nil when the
// shell prints no more, and an error when the browser takes no more.
func (s *session) print(done <-chan struct{}) error {
	buffer := make([]byte, 32<<10)

	for {
		s.output.wait(done)

		n, err := s.shell.Read(buffer)
		if n > 0 {
			s.active.Store(time.Now().UnixNano())

			if err := s.conn.WriteMessage(websocket.Binary, buffer[:n]); err != nil {
				return err
			}
		}

		if err != nil {
			return nil
		}
	}
}

// listen takes what the browser sends and returns why that ended. What is
// typed only goes into the queue here: a program may read none of it for as
// long as it runs, or until its own output is taken, and the browser has to be
// heard all the while.
func (s *session) listen(done <-chan struct{}) string {
	for {
		op, data, err := s.conn.ReadMessage()

		if closed, ok := errors.AsType[*websocket.CloseError](err); ok {
			return closed.Error()
		}

		if err != nil {
			return "the browser is gone"
		}

		if op == websocket.Binary {
			s.active.Store(time.Now().UnixNano())

			for !s.input.add(data) {
				// The browser is not heard until there is room, so nor is its
				// "resume", which the program may be waiting for.
				s.output.open()

				if !s.input.waitForRoom(done) {
					return "the session is over"
				}
			}

			continue
		}

		var message controlMessage
		if err := json.Unmarshal(data, &message); err != nil {
			continue
		}

		switch message.Type {
		case "resize":
			_ = s.shell.Resize(message.Size.orDefault())
		case "pause":
			s.output.shut()
		case "resume":
			s.output.open()
		}
	}
}

// typeIn passes what is in the queue to the shell until done is closed.
func (s *session) typeIn(done <-chan struct{}) {
	for {
		data, ok := s.input.take(done)
		if !ok {
			return
		}

		// A shell that takes nothing more has ended, or is about to.
		_, _ = s.shell.Write(data)
	}
}

// queue holds what was typed until the shell takes it. One goroutine adds to
// it and one takes from it.
type queue struct {
	mu      sync.Mutex
	waiting []byte
	added   chan struct{}
	taken   chan struct{}
}

func newQueue() *queue {
	return &queue{added: make(chan struct{}, 1), taken: make(chan struct{}, 1)}
}

// add puts data in the queue, unless more than maxInput would wait then.
func (q *queue) add(data []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.waiting)+len(data) > maxInput {
		return false
	}

	q.waiting = append(q.waiting, data...)
	signal(q.added)

	return true
}

// waitForRoom returns true once something was taken since the last time, and
// false when done is closed.
func (q *queue) waitForRoom(done <-chan struct{}) bool {
	select {
	case <-q.taken:
		return true
	case <-done:
		return false
	}
}

// take returns all that waits once there is something, and false when done is
// closed.
func (q *queue) take(done <-chan struct{}) ([]byte, bool) {
	for {
		q.mu.Lock()
		data := q.waiting
		q.waiting = nil
		q.mu.Unlock()

		if len(data) > 0 {
			signal(q.taken)

			return data, true
		}

		select {
		case <-q.added:
		case <-done:
			return nil, false
		}
	}
}

// signal leaves a mark in c, which has room for one, unless one is there.
func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// gate holds the output back while the browser catches up. The zero value is
// open.
type gate struct {
	mu     sync.Mutex
	opened chan struct{} // nil while open
}

func (g *gate) shut() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.opened == nil {
		g.opened = make(chan struct{})
	}
}

func (g *gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.opened != nil {
		close(g.opened)
		g.opened = nil
	}
}

// wait returns once the gate is open or done is closed.
func (g *gate) wait(done <-chan struct{}) {
	g.mu.Lock()
	opened := g.opened
	g.mu.Unlock()

	if opened == nil {
		return
	}

	select {
	case <-opened:
	case <-done:
	}
}
