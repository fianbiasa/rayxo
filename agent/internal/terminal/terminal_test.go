package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"rayxo/agent/internal/jail"
	"rayxo/agent/internal/websocket"
)

const (
	panelHost   = "panel.test:2222"
	panelOrigin = "https://" + panelHost
	patience    = 10 * time.Second
)

// fakeShell prints what is typed, until "exit" or its terminal goes away.
type fakeShell struct {
	account Account
	root    string
	// stubborn makes it go on after its terminal is gone, until it is killed.
	stubborn bool
	// busy, when set, makes it take nothing that is typed until it is closed.
	busy chan struct{}

	out    *io.PipeReader
	in     *io.PipeWriter
	exited chan int
	gone   chan struct{} // closed by Hangup
	once   sync.Once

	mu     sync.Mutex
	sizes  []Size
	hungUp bool
	killed bool
}

func newFakeShell(account Account, root string, size Size) *fakeShell {
	out, in := io.Pipe()

	return &fakeShell{account: account, root: root, out: out, in: in, exited: make(chan int, 1), gone: make(chan struct{}), sizes: []Size{size}}
}

func (f *fakeShell) Read(p []byte) (int, error) { return f.out.Read(p) }

func (f *fakeShell) Write(p []byte) (int, error) {
	if f.busy != nil {
		select {
		case <-f.busy:
		case <-f.gone:
			return 0, os.ErrClosed
		}
	}

	if string(p) == "exit 3\r" {
		go func() {
			_, _ = f.in.Write([]byte("logout"))
			_ = f.in.Close()
			f.end(3)
		}()

		return len(p), nil
	}

	return f.in.Write(p)
}

func (f *fakeShell) Resize(size Size) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.sizes = append(f.sizes, size)

	return nil
}

func (f *fakeShell) Hangup() error {
	f.mu.Lock()
	f.hungUp = true
	f.mu.Unlock()

	close(f.gone)
	_ = f.out.CloseWithError(os.ErrClosed)

	if !f.stubborn {
		f.end(129)
	}

	return nil
}

func (f *fakeShell) Kill() {
	f.mu.Lock()
	f.killed = true
	f.mu.Unlock()

	f.end(137)
}

func (f *fakeShell) Wait() int { return <-f.exited }

func (f *fakeShell) end(code int) { f.once.Do(func() { f.exited <- code }) }

func (f *fakeShell) state() (sizes []Size, hungUp, killed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.sizes), f.hungUp, f.killed
}

// fakeJails has a jail for each name in it; entered counts who is inside.
type fakeJails struct {
	mu      sync.Mutex
	names   []string
	entered int
}

func (f *fakeJails) Enter(name string) (string, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !slices.Contains(f.names, name) {
		return "", nil, jail.ErrNoJail
	}

	f.entered++

	return "/jail/" + name, func() {
		f.mu.Lock()
		defer f.mu.Unlock()

		f.entered--
	}, nil
}

// panel is a running terminal server and what it started.
type panel struct {
	t      *testing.T
	server *Server
	jails  *fakeJails
	socket string
	stop   context.CancelFunc
	served chan error

	mu      sync.Mutex
	shells  []*fakeShell
	refused map[string]bool
}

func startPanel(t *testing.T, change func(cfg *Config, p *panel)) *panel {
	t.Helper()

	p := &panel{t: t, jails: &fakeJails{names: []string{"budi", "sari"}}, refused: map[string]bool{}, served: make(chan error, 1)}

	cfg := Config{
		Jails: p.jails,
		Account: func(_ context.Context, name string) (Account, error) {
			p.mu.Lock()
			defer p.mu.Unlock()

			if p.refused[name] {
				return Account{}, ErrNotAllowed
			}

			return Account{Name: name, UID: 1001, GID: 1001, Home: "/home/" + name}, nil
		},
		Start: func(_ context.Context, account Account, root string, size Size) (Shell, error) {
			p.jails.mu.Lock()
			inside := p.jails.entered
			p.jails.mu.Unlock()

			if inside == 0 {
				t.Error("a shell started while its jail could be removed")
			}

			shell := newFakeShell(account, root, size)

			p.mu.Lock()
			defer p.mu.Unlock()

			p.shells = append(p.shells, shell)

			return shell, nil
		},
	}

	if change != nil {
		change(&cfg, p)
	}

	p.server = New(cfg)

	// Socket paths are short, and those of t.TempDir on macOS are not.
	dir, err := os.MkdirTemp("", "term")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	p.socket = filepath.Join(dir, "t.sock")

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: p.socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(context.Background())
	p.stop = stop

	go func() { p.served <- p.server.Serve(ctx, listener, func(*net.UnixConn) bool { return true }) }()

	t.Cleanup(func() {
		stop()

		select {
		case err := <-p.served:
			if err != nil {
				t.Errorf("Serve = %v", err)
			}
		case <-time.After(patience):
			t.Error("the server did not stop")
		}
	})

	return p
}

func (p *panel) refuse(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.refused[name] = true
}

func (p *panel) shell(i int) *fakeShell {
	p.t.Helper()

	var found *fakeShell

	eventually(p.t, "the shell starts", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()

		if len(p.shells) > i {
			found = p.shells[i]
		}

		return found != nil
	})

	return found
}

func (p *panel) ticket(name string) string {
	p.t.Helper()

	token, err := p.server.Ticket(p.t.Context(), name, panelOrigin)
	if err != nil {
		p.t.Fatal(err)
	}

	return token
}

func (p *panel) dial(origin string) (*websocket.Conn, *http.Response, error) {
	p.t.Helper()

	raw, err := net.Dial("unix", p.socket)
	if err != nil {
		p.t.Fatal(err)
	}

	p.t.Cleanup(func() { _ = raw.Close() })

	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}

	conn, response, err := websocket.Dial(p.t.Context(), raw, panelHost, Path, header, 1<<20)
	if err == nil {
		conn.ReadTimeout = patience
	}

	return conn, response, err
}

// browser opens a WebSocket from origin and shows token in its first message.
func (p *panel) browser(origin, token string) *websocket.Conn {
	p.t.Helper()

	conn, _, err := p.dial(origin)
	if err != nil {
		p.t.Fatal(err)
	}

	send(p.t, conn, map[string]any{"ticket": token, "cols": 100, "rows": 30})

	return conn
}

func send(t *testing.T, conn *websocket.Conn, message any) {
	t.Helper()

	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}

	if err := conn.WriteMessage(websocket.Text, data); err != nil {
		t.Fatal(err)
	}
}

func typeIn(t *testing.T, conn *websocket.Conn, text string) {
	t.Helper()

	if err := conn.WriteMessage(websocket.Binary, []byte(text)); err != nil {
		t.Fatal(err)
	}
}

func expectOutput(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()

	var got bytes.Buffer

	for got.Len() < len(want) {
		op, data, err := conn.ReadMessage()
		if err != nil || op != websocket.Binary {
			t.Fatalf("after %q: opcode %d %q, error %v", got.String(), op, data, err)
		}

		got.Write(data)
	}

	if got.String() != want {
		t.Fatalf("output = %q, want %q", got.String(), want)
	}
}

func expectClose(t *testing.T, conn *websocket.Conn, code int) {
	t.Helper()

	op, data, err := conn.ReadMessage()

	if closed, ok := errors.AsType[*websocket.CloseError](err); !ok || closed.Code != code {
		t.Fatalf("got opcode %d %q, error %v; want a close with %d", op, data, err, code)
	}
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()

	for deadline := time.Now().Add(patience); !check(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

func TestATicketOpensTheAccountsShellInItsJail(t *testing.T) {
	p := startPanel(t, nil)
	conn := p.browser(panelOrigin, p.ticket("budi"))

	typeIn(t, conn, "ls\r")
	expectOutput(t, conn, "ls\r")

	shell := p.shell(0)
	if shell.account.Name != "budi" || shell.account.UID != 1001 || shell.root != "/jail/budi" {
		t.Errorf("started for %+v in %s", shell.account, shell.root)
	}

	send(t, conn, map[string]any{"type": "resize", "cols": 120, "rows": 40})
	send(t, conn, map[string]any{"type": "resize", "cols": 0, "rows": 5000})
	send(t, conn, map[string]any{"type": "from a newer page"})
	eventually(t, "the terminal is resized twice", func() bool {
		sizes, _, _ := shell.state()

		return slices.Equal(sizes, []Size{{100, 30}, {120, 40}, {80, 24}})
	})

	// Once the browser leaves, the shell loses its terminal.
	if err := conn.WriteClose(websocket.CloseGoingAway, ""); err != nil {
		t.Fatal(err)
	}

	eventually(t, "the shell is hung up", func() bool { _, hungUp, _ := shell.state(); return hungUp })

	if _, _, killed := shell.state(); killed {
		t.Error("a shell that ended by itself was killed")
	}
}

func TestATicketWorksOnce(t *testing.T) {
	p := startPanel(t, nil)
	token := p.ticket("budi")

	p.browser(panelOrigin, token)
	p.shell(0)

	expectClose(t, p.browser(panelOrigin, token), CloseTicket)
	expectClose(t, p.browser(panelOrigin, "made up"), CloseTicket)
	expectClose(t, p.browser(panelOrigin, ""), CloseTicket)
}

func TestATicketExpires(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	list := tickets{ttl: 30 * time.Second, now: func() time.Time { return now }}

	first, err := list.issue("budi", panelOrigin)
	if err != nil {
		t.Fatal(err)
	}

	second, err := list.issue("budi", panelOrigin)
	if err != nil || first == second || len(first) < 40 {
		t.Fatalf("tokens %q and %q, error %v", first, second, err)
	}

	now = now.Add(29 * time.Second)

	if account, ok := list.redeem(first, panelOrigin); !ok || account != "budi" {
		t.Errorf("in time: %q, %t", account, ok)
	}

	now = now.Add(time.Second)

	if account, ok := list.redeem(second, panelOrigin); ok || account != "" {
		t.Errorf("too late: %q, %t", account, ok)
	}

	// Those nobody used do not pile up.
	if _, err := list.issue("budi", panelOrigin); err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Hour)

	if _, err := list.issue("sari", panelOrigin); err != nil || len(list.open) != 1 {
		t.Errorf("%d tickets are kept, error %v", len(list.open), err)
	}
}

func TestOnlyThePanelsPageOpensATerminal(t *testing.T) {
	p := startPanel(t, nil)

	for _, origin := range []string{"", "null", "https://evil.test", "https://panel.test", "https://panel.test:2222.evil.test", "ftp://" + panelHost, panelOrigin + "/", "https://x@" + panelHost} {
		_, response, err := p.dial(origin)
		if !errors.Is(err, websocket.ErrBadHandshake) || response.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: %v", origin, err)
		}
	}

	// The same host is not enough: the ticket is for https.
	token := p.ticket("budi")

	expectClose(t, p.browser("http://"+panelHost, token), CloseTicket)
	// And it is used up by that.
	expectClose(t, p.browser(panelOrigin, token), CloseTicket)

	for _, origin := range []string{"", "panel.test", "https://", panelOrigin + "/terminal", "javascript:alert(1)"} {
		if _, err := p.server.Ticket(t.Context(), "budi", origin); !errors.Is(err, ErrOrigin) {
			t.Errorf("a ticket for origin %q = %v", origin, err)
		}
	}
}

func TestAccountsWithoutSSHGetNoTerminal(t *testing.T) {
	p := startPanel(t, nil)

	if _, err := p.server.Ticket(t.Context(), "nojail", panelOrigin); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("without a jail: %v", err)
	}

	// SSH is turned off, or the account suspended, after it got a ticket.
	budi, sari := p.ticket("budi"), p.ticket("sari")

	p.refuse("budi")

	p.jails.mu.Lock()
	p.jails.names = []string{"budi"}
	p.jails.mu.Unlock()

	expectClose(t, p.browser(panelOrigin, budi), CloseNotAllowed)
	expectClose(t, p.browser(panelOrigin, sari), CloseNotAllowed)

	if _, err := p.server.Ticket(t.Context(), "budi", panelOrigin); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a refused account: %v", err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.shells) != 0 {
		t.Errorf("%d shells started", len(p.shells))
	}

	p.jails.mu.Lock()
	defer p.jails.mu.Unlock()

	if p.jails.entered != 0 {
		t.Errorf("%d still hold a jail", p.jails.entered)
	}
}

func TestAnAccountHasAFewTerminalsAtMost(t *testing.T) {
	p := startPanel(t, func(cfg *Config, _ *panel) { cfg.MaxPerAccount = 2 })

	spare := p.ticket("budi")
	first := p.browser(panelOrigin, p.ticket("budi"))
	p.shell(0)
	p.browser(panelOrigin, p.ticket("budi"))
	p.shell(1)

	if _, err := p.server.Ticket(t.Context(), "budi", panelOrigin); !errors.Is(err, ErrTooMany) {
		t.Errorf("a ticket for the third = %v", err)
	}

	expectClose(t, p.browser(panelOrigin, spare), CloseTooMany)

	// Others are not held up, and closing one makes room.
	p.browser(panelOrigin, p.ticket("sari"))
	p.shell(2)

	if err := first.WriteClose(websocket.CloseNormal, ""); err != nil {
		t.Fatal(err)
	}

	eventually(t, "there is room again", func() bool {
		_, err := p.server.Ticket(t.Context(), "budi", panelOrigin)

		return err == nil
	})
}

func TestTheServerHasATotalOfTerminals(t *testing.T) {
	p := startPanel(t, func(cfg *Config, _ *panel) { cfg.MaxTotal = 1 })

	p.browser(panelOrigin, p.ticket("budi"))
	p.shell(0)

	if _, err := p.server.Ticket(t.Context(), "sari", panelOrigin); !errors.Is(err, ErrTooMany) {
		t.Errorf("one more = %v", err)
	}
}

func TestTheBrowserHearsHowTheShellEnded(t *testing.T) {
	p := startPanel(t, nil)
	conn := p.browser(panelOrigin, p.ticket("budi"))

	typeIn(t, conn, "exit 3\r")
	expectOutput(t, conn, "logout")

	op, data, err := conn.ReadMessage()
	if err != nil || op != websocket.Text || string(data) != `{"type":"exit","code":3}` {
		t.Errorf("got opcode %d %q, error %v", op, data, err)
	}

	expectClose(t, conn, websocket.CloseNormal)
}

func TestAnIdleTerminalCloses(t *testing.T) {
	const idle = 400 * time.Millisecond

	p := startPanel(t, func(cfg *Config, _ *panel) { cfg.IdleTimeout = idle })
	conn := p.browser(panelOrigin, p.ticket("budi"))
	started := time.Now()

	// Typing keeps it open.
	for range 4 {
		time.Sleep(idle / 2)
		typeIn(t, conn, "x")
		expectOutput(t, conn, "x")
	}

	expectClose(t, conn, CloseIdle)

	if open := time.Since(started); open < 2*idle {
		t.Errorf("closed after %s in spite of typing", open)
	}
}

func TestATerminalIsNotOpenForever(t *testing.T) {
	p := startPanel(t, func(cfg *Config, _ *panel) { cfg.MaxDuration = 50 * time.Millisecond })

	expectClose(t, p.browser(panelOrigin, p.ticket("budi")), CloseTooLong)
}

func TestABrowserThatVanishedIsNoticed(t *testing.T) {
	p := startPanel(t, func(cfg *Config, _ *panel) { cfg.PingInterval = 20 * time.Millisecond })
	conn := p.browser(panelOrigin, p.ticket("budi"))
	shell := p.shell(0)

	// Without a close frame, as when the network goes.
	_ = conn.Close()

	eventually(t, "the shell is hung up", func() bool { _, hungUp, _ := shell.state(); return hungUp })
}

func TestABrowserThatShowsNoTicketIsDropped(t *testing.T) {
	p := startPanel(t, func(cfg *Config, _ *panel) { cfg.HelloTimeout = 50 * time.Millisecond })

	conn, _, err := p.dial(panelOrigin)
	if err != nil {
		t.Fatal(err)
	}

	// Pings do not buy it more time.
	go func() {
		for conn.WritePing() == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}()

	for {
		if _, _, err = conn.ReadMessage(); err != nil {
			break
		}
	}

	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		t.Error("the connection stayed open")
	}

	eventually(t, "its place is free again", func() bool {
		p.server.mu.Lock()
		defer p.server.mu.Unlock()

		return p.server.waiting == 0
	})
}

func TestAPausedTerminalHoldsItsOutputBack(t *testing.T) {
	p := startPanel(t, nil)
	conn := p.browser(panelOrigin, p.ticket("budi"))
	shell := p.shell(0)

	typeIn(t, conn, "a")
	expectOutput(t, conn, "a")
	send(t, conn, map[string]any{"type": "pause"})
	// This resize was read, so the pause was too.
	send(t, conn, map[string]any{"type": "resize", "cols": 90, "rows": 20})
	eventually(t, "the pause arrives", func() bool { sizes, _, _ := shell.state(); return len(sizes) == 2 })

	printed := make(chan struct{})

	go func() {
		defer close(printed)

		// The first read was under way when the pause came; the second is not.
		_, _ = shell.in.Write([]byte("b"))
		_, _ = shell.in.Write([]byte("c"))
	}()

	select {
	case <-printed:
		t.Error("output was read while paused")
	case <-time.After(100 * time.Millisecond):
	}

	send(t, conn, map[string]any{"type": "resume"})
	expectOutput(t, conn, "bc")
	<-printed
}

// startBusyPanel is a panel whose shells take nothing that is typed until the
// returned function is called.
func startBusyPanel(t *testing.T, change func(cfg *Config)) (*panel, func()) {
	t.Helper()

	busy := make(chan struct{})

	return startPanel(t, func(cfg *Config, p *panel) {
		if change != nil {
			change(cfg)
		}

		start := cfg.Start
		cfg.Start = func(ctx context.Context, account Account, root string, size Size) (Shell, error) {
			started, err := start(ctx, account, root, size)
			p.shells[len(p.shells)-1].busy = busy

			return started, err
		}
	}), func() { close(busy) }
}

func TestTheBrowserIsHeardWhileAProgramTakesNoInput(t *testing.T) {
	p, take := startBusyPanel(t, nil)
	conn := p.browser(panelOrigin, p.ticket("budi"))
	shell := p.shell(0)

	// A program that prints before it reads: it only reads on once its
	// output was taken, so the "resume" behind the input has to be heard.
	send(t, conn, map[string]any{"type": "pause"})
	typeIn(t, conn, "first ")
	typeIn(t, conn, "second")
	send(t, conn, map[string]any{"type": "resume"})
	send(t, conn, map[string]any{"type": "resize", "cols": 90, "rows": 20})
	eventually(t, "the resize arrives", func() bool { sizes, _, _ := shell.state(); return len(sizes) == 2 })

	go func() { _, _ = shell.in.Write([]byte("printed ")) }()

	expectOutput(t, conn, "printed ")
	take()
	expectOutput(t, conn, "first second")
}

func TestMoreInputThanMayWaitArrivesWhole(t *testing.T) {
	p, take := startBusyPanel(t, nil)
	conn := p.browser(panelOrigin, p.ticket("budi"))
	shell := p.shell(0)
	paste := strings.Repeat("0123456789abcdef", 3*maxInput/16)

	send(t, conn, map[string]any{"type": "pause"})

	go func() {
		for rest := paste; rest != ""; rest = rest[32<<10:] {
			_ = conn.WriteMessage(websocket.Binary, []byte(rest[:32<<10]))
		}
	}()

	// The browser is not heard now, so its pause must not last.
	go func() { _, _ = shell.in.Write([]byte("printed")) }()

	expectOutput(t, conn, "printed")
	take()
	expectOutput(t, conn, paste)
}

func TestABrowserThatLeavesIsNoticedWhileAProgramTakesNoInput(t *testing.T) {
	for name, input := range map[string]int{"some input waits": 1, "as much as may wait": 3 * maxInput / (32 << 10)} {
		t.Run(name, func(t *testing.T) {
			p, _ := startBusyPanel(t, func(cfg *Config) { cfg.PingInterval = 20 * time.Millisecond })
			conn := p.browser(panelOrigin, p.ticket("budi"))
			shell := p.shell(0)

			go func() {
				time.Sleep(50 * time.Millisecond)

				_ = conn.Close()
			}()

			for range input {
				_ = conn.WriteMessage(websocket.Binary, make([]byte, 32<<10))
			}

			eventually(t, "the shell is hung up", func() bool { _, hungUp, _ := shell.state(); return hungUp })
		})
	}
}

func TestStoppingTheAgentClosesTheTerminals(t *testing.T) {
	p := startPanel(t, nil)
	conn := p.browser(panelOrigin, p.ticket("budi"))
	shell := p.shell(0)

	p.stop()
	expectClose(t, conn, websocket.CloseGoingAway)
	eventually(t, "the shell is hung up", func() bool { _, hungUp, _ := shell.state(); return hungUp })
}

func TestAShellThatIgnoresTheHangupIsKilled(t *testing.T) {
	p := startPanel(t, func(cfg *Config, p *panel) {
		cfg.KillAfter = 50 * time.Millisecond
		start := cfg.Start
		cfg.Start = func(ctx context.Context, account Account, root string, size Size) (Shell, error) {
			started, err := start(ctx, account, root, size)
			p.shells[0].stubborn = true

			return started, err
		}
	})
	conn := p.browser(panelOrigin, p.ticket("budi"))
	shell := p.shell(0)

	_ = conn.Close()

	eventually(t, "the shell is killed", func() bool { _, _, killed := shell.state(); return killed })
}

func TestAShellThatDoesNotStartIsReported(t *testing.T) {
	p := startPanel(t, func(cfg *Config, _ *panel) {
		cfg.Start = func(context.Context, Account, string, Size) (Shell, error) {
			return nil, errors.New("no terminals left")
		}
	})

	expectClose(t, p.browser(panelOrigin, p.ticket("budi")), websocket.CloseInternal)
	eventually(t, "the place is free again", func() bool {
		p.server.mu.Lock()
		defer p.server.mu.Unlock()

		return p.server.total == 0 && len(p.server.open) == 0
	})
}

func TestOtherProcessesAndAddressesAreRefused(t *testing.T) {
	p := startPanel(t, nil)

	raw, err := net.Dial("unix", p.socket)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = raw.Close() }()

	header := http.Header{"Origin": {panelOrigin}}
	if _, response, err := websocket.Dial(t.Context(), raw, panelHost, "/", header, 1024); err == nil || response.StatusCode != http.StatusNotFound {
		t.Errorf("another address = %v", err)
	}

	// A process of another user, as told by authorize.
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: p.socket + "2", Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)

	go func() { served <- p.server.Serve(ctx, listener, func(*net.UnixConn) bool { return false }) }()

	stranger, err := net.Dial("unix", p.socket+"2")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = stranger.Close() }()

	if _, _, err := websocket.Dial(t.Context(), stranger, panelHost, Path, header, 1024); err == nil {
		t.Error("a stranger was answered")
	}

	stop()

	if err := <-served; err != nil {
		t.Errorf("Serve = %v", err)
	}
}

func TestOnlyHostingAccountsInAJailBecomeAShell(t *testing.T) {
	good := shellSpec{User: "budi", Home: "/home/budi", Root: "/var/lib/rayxo/jail/budi", UID: 1001, GID: 1001}
	if err := good.validate(); err != nil {
		t.Errorf("a hosting account: %v", err)
	}

	for name, change := range map[string]func(s *shellSpec){
		"nobody":          func(s *shellSpec) { *s = shellSpec{} },
		"no name":         func(s *shellSpec) { s.User = "" },
		"root":            func(s *shellSpec) { s.UID = 0 },
		"the root group":  func(s *shellSpec) { s.GID = 0 },
		"a system user":   func(s *shellSpec) { s.UID = 33 },
		"minus one":       func(s *shellSpec) { s.UID = -1 },
		"no jail":         func(s *shellSpec) { s.Root = "" },
		"the server":      func(s *shellSpec) { s.Root = "/" },
		"the server's /.": func(s *shellSpec) { s.Root = "/var/.." },
		"a relative jail": func(s *shellSpec) { s.Root = "jail/budi" },
		"a relative home": func(s *shellSpec) { s.Home = "budi" },
	} {
		spec := good
		change(&spec)

		if err := spec.validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	if env := good.environment(); !slices.Contains(env, "HOME=/home/budi") || !slices.Contains(env, "USER=budi") {
		t.Errorf("environment = %q", env)
	}
}
