// Package terminal gives hosting accounts with SSH access a shell in the
// panel. The panel asks for a ticket over the agent's own socket; the
// browser then opens a WebSocket, which nginx passes to a second socket, and
// shows the ticket in its first message. That socket does nothing but this:
// it takes no RPC calls, and without a ticket it only waits a few seconds.
//
// The shell is the one the account gets over SSH: in the account's own jail
// (internal/jail), as the account, in the account's slice. It is never a
// root shell: only accounts with a jail have one to open.
package terminal

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"rayxo/agent/internal/jail"
	"rayxo/agent/internal/websocket"
)

// Path is where nginx passes the browser's WebSocket on.
const Path = "/terminal/ws"

// How the server closes a terminal, besides the codes of RFC 6455; the
// panel's page has a text for each.
const (
	CloseTicket     = 4401 // the ticket is unknown, used or too old
	CloseNotAllowed = 4403 // SSH was turned off, or the account suspended
	CloseIdle       = 4408 // nothing was typed or printed for a while
	CloseTooLong    = 4410 // the terminal was open for as long as one may be
	CloseTooMany    = 4429 // the account has its number of terminals open
)

const (
	// maxMessage is the largest message of the browser; it splits what is
	// pasted.
	maxMessage = 64 << 10

	// maxWaiting is how many connections may be open without a ticket.
	maxWaiting = 256

	// maxInput is how much of what is typed or pasted may wait for a program
	// that is not reading it.
	maxInput = 256 << 10

	writeTimeout = 10 * time.Second
	startTimeout = 15 * time.Second

	// drainTime is how long the last output of a shell that ended may take.
	drainTime = 500 * time.Millisecond
)

var (
	// ErrNotAllowed means the account may not open a terminal: it has no SSH
	// access, or is suspended.
	ErrNotAllowed = errors.New("the account has no SSH access")

	// ErrTooMany means the account, or the server, has as many terminals open
	// as it may.
	ErrTooMany = errors.New("too many terminals are open")

	// ErrOrigin means the panel gave an address that is not an origin.
	ErrOrigin = errors.New("not an origin like https://panel.example.com:2222")
)

// Account is whose shell it is.
type Account struct {
	Name string
	UID  int
	GID  int
	Home string
}

// Size is how many characters fit in the terminal.
type Size struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// orDefault keeps a size a program can work with.
func (s Size) orDefault() Size {
	if s.Cols == 0 || s.Rows == 0 {
		return Size{Cols: 80, Rows: 24}
	}

	return Size{Cols: min(s.Cols, 1000), Rows: min(s.Rows, 1000)}
}

// Shell is a running login shell with a terminal of its own.
type Shell interface {
	// Read returns what the shell prints; Write types.
	io.ReadWriter
	Resize(size Size) error
	// Hangup takes the terminal away: the shell and what runs in it get
	// SIGHUP, as when an SSH connection drops.
	Hangup() error
	// Wait waits for the shell to end and returns its exit code. It is
	// called once.
	Wait() int
	Kill()
}

// Jails keeps the jail of an account in place while a shell starts in it.
// *jail.Manager implements it.
type Jails interface {
	Enter(name string) (root string, leave func(), err error)
}

// Config is what a Server works with. Zero durations and limits get their
// defaults.
type Config struct {
	Jails Jails
	// Account returns the account called name when it may open a terminal
	// now, and ErrNotAllowed otherwise.
	Account func(ctx context.Context, name string) (Account, error)
	// Start starts the login shell of account in the jail root.
	Start  func(ctx context.Context, account Account, root string, size Size) (Shell, error)
	Logger *slog.Logger

	// TicketTTL is how long a ticket can be used (default 30s), and
	// HelloTimeout how long a browser may take to show it (default 10s).
	TicketTTL    time.Duration
	HelloTimeout time.Duration
	// PingInterval is how often a quiet browser is asked whether it is still
	// there (default 30s).
	PingInterval time.Duration
	// IdleTimeout closes a terminal nothing is typed or printed in (default
	// 15m), and MaxDuration one that is open for long (default 12h).
	IdleTimeout time.Duration
	MaxDuration time.Duration
	// KillAfter is how long a shell may go on once its terminal is gone
	// (default 5s).
	KillAfter time.Duration
	// MaxPerAccount and MaxTotal limit the open terminals (default 3, 100).
	MaxPerAccount int
	MaxTotal      int
}

// Server hands out tickets and serves the terminals they open.
type Server struct {
	cfg     Config
	tickets tickets

	mu sync.Mutex
	// waiting counts the connections without a ticket yet; open the
	// terminals of each account, total all of them.
	waiting int
	open    map[string]int
	total   int
	closed  bool
	running sync.WaitGroup
}

// New returns a Server for cfg.
func New(cfg Config) *Server {
	setDefault(&cfg.TicketTTL, 30*time.Second)
	setDefault(&cfg.HelloTimeout, 10*time.Second)
	setDefault(&cfg.PingInterval, 30*time.Second)
	setDefault(&cfg.IdleTimeout, 15*time.Minute)
	setDefault(&cfg.MaxDuration, 12*time.Hour)
	setDefault(&cfg.KillAfter, 5*time.Second)
	setDefault(&cfg.MaxPerAccount, 3)
	setDefault(&cfg.MaxTotal, 100)

	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}

	return &Server{
		cfg:     cfg,
		tickets: tickets{ttl: cfg.TicketTTL, now: time.Now},
		open:    map[string]int{},
	}
}

func setDefault[T comparable](value *T, fallback T) {
	var zero T
	if *value == zero {
		*value = fallback
	}
}

// Ticket returns a token that opens one terminal of the account name from
// the panel's page at origin.
func (s *Server) Ticket(ctx context.Context, name, origin string) (string, error) {
	if _, ok := originHost(origin); !ok {
		return "", ErrOrigin
	}

	_, leave, err := s.enter(ctx, name)
	if err != nil {
		return "", err
	}

	leave()

	s.mu.Lock()
	full := s.full(name)
	s.mu.Unlock()

	if full {
		return "", ErrTooMany
	}

	return s.tickets.issue(name, origin)
}

// jailed is an account and its jail.
type jailed struct {
	account Account
	root    string
}

// enter looks up the account name and keeps its jail in place until leave.
// The account is looked at inside: turning SSH off, and suspending, take the
// login shell away before they remove the jail, so either that is seen here,
// or removing the jail waits and then ends what was started.
func (s *Server) enter(ctx context.Context, name string) (jailed, func(), error) {
	root, leave, err := s.cfg.Jails.Enter(name)
	if errors.Is(err, jail.ErrNoJail) {
		return jailed{}, nil, ErrNotAllowed
	}

	if err != nil {
		return jailed{}, nil, err
	}

	account, err := s.cfg.Account(ctx, name)
	if err != nil {
		leave()

		return jailed{}, nil, err
	}

	return jailed{account: account, root: root}, leave, nil
}

// full reports whether name can open no further terminal; s.mu is held.
func (s *Server) full(name string) bool {
	return s.open[name] >= s.cfg.MaxPerAccount || s.total >= s.cfg.MaxTotal
}

// Serve answers the browsers nginx passes on to listener until ctx is
// cancelled, and then closes every terminal. Only processes of a user that
// authorize accepts are answered.
func (s *Server) Serve(ctx context.Context, listener *net.UnixListener, authorize func(conn *net.UnixConn) bool) error {
	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          slog.NewLogLogger(s.cfg.Logger.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()

	err := server.Serve(authorizedListener{UnixListener: listener, authorize: authorize})

	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()

	if ctx.Err() == nil {
		return err
	}

	s.running.Wait()

	return nil
}

// authorizedListener drops the connections of processes it should not have.
type authorizedListener struct {
	*net.UnixListener

	authorize func(conn *net.UnixConn) bool
}

func (l authorizedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}

		if l.authorize(conn) {
			return conn, nil
		}

		_ = conn.Close()
	}
}

// ServeHTTP serves one terminal, from the handshake until it is closed.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != Path {
		http.NotFound(w, r)

		return
	}

	// A browser always says which page opens the WebSocket. Only the panel's
	// own may; the ticket is checked against it as well.
	origin := r.Header.Get("Origin")
	if host, ok := originHost(origin); !ok || !strings.EqualFold(host, r.Host) {
		http.Error(w, "the terminal only opens from the panel", http.StatusForbidden)

		return
	}

	if !s.wait() {
		http.Error(w, "too many terminals are being opened, try again", http.StatusServiceUnavailable)

		return
	}

	defer s.running.Done()

	conn, err := websocket.Upgrade(w, r, maxMessage)
	if err != nil {
		s.waited()

		return
	}

	defer func() { _ = conn.Close() }()

	conn.WriteTimeout = writeTimeout

	name, size, ok := s.hello(r.Context(), conn, origin)

	s.waited()

	if !ok {
		_ = conn.WriteClose(CloseTicket, "")

		return
	}

	s.serve(r.Context(), conn, name, size)
}

// originHost returns the host, with its port, of an origin such as
// https://panel.example.com:2222.
func originHost(origin string) (string, bool) {
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", false
	}

	return parsed.Host, origin == parsed.Scheme+"://"+parsed.Host
}

// wait counts a connection that has no ticket yet. It refuses it when there
// are too many or the agent is stopping; otherwise s.running.Done has to be
// called at its end, and waited once it showed a ticket.
func (s *Server) wait() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.waiting >= maxWaiting {
		return false
	}

	s.waiting++
	s.running.Add(1)

	return true
}

func (s *Server) waited() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.waiting--
}

// serve opens a terminal of the account name for conn and runs it.
func (s *Server) serve(ctx context.Context, conn *websocket.Conn, name string, size Size) {
	logger := s.cfg.Logger.With("account", name)

	s.mu.Lock()
	full := s.full(name)

	if !full {
		s.open[name]++
		s.total++
	}
	s.mu.Unlock()

	if full {
		_ = conn.WriteClose(CloseTooMany, "")

		return
	}

	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.total--

		if s.open[name]--; s.open[name] == 0 {
			delete(s.open, name)
		}
	}()

	shell, err := s.start(ctx, name, size)
	if errors.Is(err, ErrNotAllowed) {
		_ = conn.WriteClose(CloseNotAllowed, "")

		return
	}

	if err != nil {
		logger.Error("could not open a web terminal", "error", err)
		_ = conn.WriteClose(websocket.CloseInternal, "")

		return
	}

	logger.Info("web terminal opened")

	started := time.Now()
	session := session{server: s, conn: conn, shell: shell, input: newQueue()}
	ended := session.run(ctx)

	logger.Info("web terminal closed", "reason", ended.reason, "duration", time.Since(started).Round(time.Second))
}

func (s *Server) start(ctx context.Context, name string, size Size) (Shell, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	in, leave, err := s.enter(ctx, name)
	if err != nil {
		return nil, err
	}

	defer leave()

	return s.cfg.Start(ctx, in.account, in.root, size.orDefault())
}
