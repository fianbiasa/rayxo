//go:build integration && linux

package isolation

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"rayxo/agent/internal/panelport"
	"rayxo/agent/internal/terminal"
	"rayxo/agent/internal/websocket"
)

// terminalSocket is where nginx passes the browsers of web terminals to.
const terminalSocket = "/run/rayxo/terminal.sock"

// TestTheWebTerminalIsTheAccountsOwnShell opens web terminals the way a
// browser does, through the panel's nginx with a ticket of the agent, and
// proves that the shell is the account and nothing more: in its SSH jail, in
// its slice, on a terminal of its own, without a file, variable or right of
// the agent; that only the panel's page can open one, once per ticket and only
// while the account has SSH; and that it ends when the browser leaves, when
// SSH is turned off and when the account is suspended.
func TestTheWebTerminalIsTheAccountsOwnShell(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	owner := createAccount(t, "tt"+randomHex(t, 3), newestPHP(t))

	if ticket, err := askTerminal(owner); err == nil {
		t.Errorf("an account without SSH got ticket %q", ticket)
	}

	setSSH(t, owner, true)
	t.Cleanup(func() {
		if _, err := callAgent("account.set_ssh", map[string]any{"username": owner.Username, "enabled": false}); err != nil {
			t.Errorf("turn SSH off for %s: %v", owner.Username, err)
		}
	})

	onlyThePanelOpensTerminals(t, owner)

	browser := openTerminal(t, owner)
	pid := browser.shellPID(t)

	theShellIsOnlyTheAccount(t, owner, browser, pid)
	theTerminalIsItsOwn(t, owner, browser)

	// The browser leaves: the shell loses its terminal, as over SSH.
	_ = browser.conn.WriteClose(websocket.CloseGoingAway, "")
	waitForEnd(t, pid, "the browser left")

	for _, end := range []struct {
		how       string
		take, put func()
	}{
		{
			"SSH was turned off",
			func() { setSSH(t, owner, false) },
			func() {},
		},
		{
			"the account was suspended",
			func() { mustCallAgent(t, "account.suspend", map[string]any{"username": owner.Username}) },
			func() { mustCallAgent(t, "account.unsuspend", map[string]any{"username": owner.Username}) },
		},
	} {
		setSSH(t, owner, true)

		browser := openTerminal(t, owner)
		pid := browser.shellPID(t)
		browser.run(t, "(trap '' HUP TERM; sleep 600) & sleep 0.2")

		late, err := askTerminal(owner)
		if err != nil {
			t.Fatalf("a ticket for %s: %v", owner.Username, err)
		}

		end.take()
		waitForEnd(t, pid, end.how)

		if code := browser.closeCode(t); code != websocket.CloseNormal {
			t.Errorf("after %s the browser got code %d, want %d", end.how, code, websocket.CloseNormal)
		}

		if code := dialTerminal(t, late).closeCode(t); code != terminal.CloseNotAllowed {
			t.Errorf("after %s a ticket from before got code %d, want %d", end.how, code, terminal.CloseNotAllowed)
		}

		if _, err := askTerminal(owner); err == nil {
			t.Errorf("after %s the account still gets a ticket", end.how)
		}

		end.put()
	}
}

func setSSH(t *testing.T, owner account, enabled bool) {
	t.Helper()

	mustCallAgent(t, "account.set_ssh", map[string]any{"username": owner.Username, "enabled": enabled})
}

// panelAddress is the panel's own address, as a browser on the server's
// hostname has it.
func panelAddress() string {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "localhost"
	}

	return net.JoinHostPort(hostname, strconv.Itoa(panelport.New(panelport.DefaultConfig()).Current()))
}

func askTerminal(owner account) (string, error) {
	result, err := callAgent("terminal.ticket", map[string]any{"username": owner.Username, "origin": "https://" + panelAddress()})
	if err != nil {
		return "", err
	}

	var answer struct {
		Ticket string `json:"ticket"`
	}

	if err := json.Unmarshal(result, &answer); err != nil || answer.Ticket == "" {
		return "", fmt.Errorf("no ticket in %s (%w)", result, err)
	}

	return answer.Ticket, nil
}

// onlyThePanelOpensTerminals tries what is not the panel's page.
func onlyThePanelOpensTerminals(t *testing.T, owner account) {
	t.Helper()

	for _, origin := range []string{"", "https://" + owner.domain, "http://" + panelAddress()} {
		conn, err := connectTerminal(t, origin)

		if origin == "http://"+panelAddress() {
			// The same host, so only the ticket tells.
			if err != nil {
				t.Fatalf("connect from %s: %v", origin, err)
			}

			ticket, err := askTerminal(owner)
			if err != nil {
				t.Fatalf("terminal.ticket: %v", err)
			}

			if code := (&webTerminal{conn: conn}).hello(t, ticket).closeCode(t); code != terminal.CloseTicket {
				t.Errorf("a page of %s got code %d, want %d", origin, code, terminal.CloseTicket)
			}

			continue
		}

		if err == nil {
			t.Errorf("a page of %q may open a terminal", origin)
		}
	}

	ticket, err := askTerminal(owner)
	if err != nil {
		t.Fatalf("terminal.ticket: %v", err)
	}

	dialTerminal(t, ticket).ready(t)

	if code := dialTerminal(t, ticket).closeCode(t); code != terminal.CloseTicket {
		t.Errorf("a used ticket got code %d, want %d", code, terminal.CloseTicket)
	}

	// Nobody but nginx reaches the socket itself.
	info, err := os.Stat(terminalSocket)
	if err != nil {
		t.Fatal(err)
	}

	if mode := info.Mode().Perm(); mode != 0o660 {
		t.Errorf("%s has mode %o, want 660", terminalSocket, mode)
	}

	for _, user := range []string{owner.Username, "www-data", "rayxo"} {
		if out := runAs(t, account{Username: user}, "/usr/bin/python3", "-c", "import socket; socket.socket(socket.AF_UNIX).connect('"+terminalSocket+"'); print('connected')"); !strings.Contains(out, "PermissionError") {
			t.Errorf("%s at %s: %s", user, terminalSocket, out)
		}
	}
}

// theShellIsOnlyTheAccount looks at the shell from inside and from outside.
func theShellIsOnlyTheAccount(t *testing.T, owner account, browser *webTerminal, pid int) {
	t.Helper()

	uid, gid := strconv.Itoa(owner.UID), strconv.Itoa(owner.GID)

	for command, want := range map[string]string{
		"id -u":                              uid,
		"id -G":                              gid,
		"pwd":                                owner.Home,
		"echo $HOME $USER $LOGNAME $SHELL":   owner.Home + " " + owner.Username + " " + owner.Username + " /bin/bash",
		"shopt -q login_shell && echo login": "login",
		"ls /home":                           owner.Username,
		"stat -c %u /proc/[0-9]* 2>/dev/null | sort -u":        uid,
		"test -e /etc/shadow || echo none":                     "none",
		"test -e /run/rayxo || echo none":                      "none",
		"touch /usr/x 2>/dev/null || echo read-only":           "read-only",
		"env | grep -cE '^(NOTIFY|JOURNAL|INVOCATION|SYSTEM)'": "0",
		// 255 is bash's own copy of the terminal.
		"ls -1 /proc/$$/fd": "0\n1\n2\n255",
	} {
		if got := browser.run(t, command); got != want {
			t.Errorf("%s = %q, want %q", command, got, want)
		}
	}

	status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		t.Fatal(err)
	}

	for _, line := range []string{
		"Uid:\t" + strings.Join([]string{uid, uid, uid, uid}, "\t"),
		"Gid:\t" + strings.Join([]string{gid, gid, gid, gid}, "\t"),
		"CapInh:\t0000000000000000",
		"CapPrm:\t0000000000000000",
		"CapEff:\t0000000000000000",
		"CapAmb:\t0000000000000000",
	} {
		if !strings.Contains(string(status), line+"\n") {
			t.Errorf("the shell's status has no %q:\n%s", line, status)
		}
	}

	if root, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "root")); err != nil || root != "/var/lib/rayxo/jail/"+owner.Username {
		t.Errorf("the shell's root is %q (%v)", root, err)
	}

	// What it starts is in the account's slice too.
	child := browser.run(t, "sleep 60 & echo $!")
	childPID := child[strings.LastIndexAny(child, " \n")+1:]
	scope := fmt.Sprintf("/rayxo.slice/rayxo-%s.slice/rayxo-terminal-%s-%d.scope", owner.Username, owner.Username, pid)

	for _, process := range []string{strconv.Itoa(pid), childPID} {
		cgroup, err := os.ReadFile(filepath.Join("/proc", process, "cgroup"))
		if err != nil || !strings.Contains(string(cgroup), scope) {
			t.Errorf("process %s is in %q (%v), want %s", process, cgroup, err, scope)
		}
	}
}

// theTerminalIsItsOwn checks the pseudo-terminal: whose it is, and its size.
func theTerminalIsItsOwn(t *testing.T, owner account, browser *webTerminal) {
	t.Helper()

	if tty := browser.run(t, "tty"); !strings.HasPrefix(tty, "/dev/pts/") {
		t.Errorf("tty = %q", tty)
	} else if got, want := browser.run(t, "stat -c '%u %a' "+tty), strconv.Itoa(owner.UID)+" 620"; got != want {
		t.Errorf("%s belongs to and has mode %q, want %q", tty, got, want)
	}

	if size := browser.run(t, "stty size"); size != "30 100" {
		t.Errorf("size = %q, want 30 100", size)
	}

	browser.send(t, map[string]any{"type": "resize", "cols": 120, "rows": 40})

	if size := browser.run(t, "stty size"); size != "40 120" {
		t.Errorf("size after a resize = %q, want 40 120", size)
	}

	// Ctrl+C reaches the program in front, and only that.
	browser.typeIn(t, "sleep 600\r")
	time.Sleep(500 * time.Millisecond)
	browser.typeIn(t, "\x03")

	if got := browser.run(t, "echo still here"); got != "still here" {
		t.Errorf("after Ctrl+C: %q", got)
	}
}

// webTerminal is a browser's side of a web terminal.
type webTerminal struct {
	conn *websocket.Conn
}

// connectTerminal opens a WebSocket through the panel's nginx from a page of
// origin.
func connectTerminal(t *testing.T, origin string) (*websocket.Conn, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	host := panelAddress()

	_, port, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}

	// The panel's certificate may be self-signed.
	dialer := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // the server itself

	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatalf("connect to the panel: %v", err)
	}

	t.Cleanup(func() { _ = raw.Close() })

	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}

	conn, response, err := websocket.Dial(ctx, raw, host, terminal.Path, header, 1<<20)
	if err != nil {
		if response == nil || response.StatusCode != http.StatusForbidden {
			t.Fatalf("open %s from %q: %v", terminal.Path, origin, err)
		}

		return nil, err
	}

	conn.ReadTimeout = 45 * time.Second

	return conn, nil
}

// dialTerminal connects as the panel's page and shows ticket.
func dialTerminal(t *testing.T, ticket string) *webTerminal {
	t.Helper()

	conn, err := connectTerminal(t, "https://"+panelAddress())
	if err != nil {
		t.Fatalf("connect as the panel's page: %v", err)
	}

	return (&webTerminal{conn: conn}).hello(t, ticket)
}

// openTerminal opens a terminal of owner that is ready to run commands.
func openTerminal(t *testing.T, owner account) *webTerminal {
	t.Helper()

	ticket, err := askTerminal(owner)
	if err != nil {
		t.Fatalf("terminal.ticket for %s: %v", owner.Username, err)
	}

	return dialTerminal(t, ticket).ready(t)
}

func (w *webTerminal) hello(t *testing.T, ticket string) *webTerminal {
	t.Helper()

	w.send(t, map[string]any{"ticket": ticket, "cols": 100, "rows": 30})

	return w
}

// ready turns the echo and the prompt off, so what comes back is what the
// commands print.
func (w *webTerminal) ready(t *testing.T) *webTerminal {
	t.Helper()

	w.typeIn(t, "stty -echo; PS1=; PROMPT_COMMAND=; bind 'set enable-bracketed-paste off'\r")
	w.run(t, "true")

	return w
}

func (w *webTerminal) send(t *testing.T, message map[string]any) {
	t.Helper()

	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}

	if err := w.conn.WriteMessage(websocket.Text, data); err != nil {
		t.Fatalf("send %s: %v", data, err)
	}
}

func (w *webTerminal) typeIn(t *testing.T, text string) {
	t.Helper()

	if err := w.conn.WriteMessage(websocket.Binary, []byte(text)); err != nil {
		t.Fatalf("type %q: %v", text, err)
	}
}

// escapes are the sequences a shell sends to the terminal itself.
var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

// run types command and returns what it printed.
func (w *webTerminal) run(t *testing.T, command string) string {
	t.Helper()

	// Typed in two parts, so an echo of the command is not taken for the mark.
	w.typeIn(t, "echo @beg''in@; "+command+"\recho @e''nd@\r")

	var output strings.Builder

	for !strings.Contains(output.String(), "@end@") {
		op, data, err := w.conn.ReadMessage()
		if err != nil {
			t.Fatalf("while %q ran, after %q: %v", command, output.String(), err)
		}

		if op == websocket.Binary {
			output.Write(data)
		}
	}

	text := escapes.ReplaceAllString(output.String(), "")
	text = strings.ReplaceAll(text, "\r", "")
	_, text, _ = strings.Cut(text, "@begin@")
	text, _, _ = strings.Cut(text, "@end@")

	return strings.TrimSpace(text)
}

func (w *webTerminal) shellPID(t *testing.T) int {
	t.Helper()

	pid, err := strconv.Atoi(w.run(t, "echo $$"))
	if err != nil {
		t.Fatalf("the shell's process: %v", err)
	}

	return pid
}

// closeCode reads until the terminal closes and returns the code.
func (w *webTerminal) closeCode(t *testing.T) int {
	t.Helper()

	for {
		_, _, err := w.conn.ReadMessage()

		if closed, ok := errors.AsType[*websocket.CloseError](err); ok {
			return closed.Code
		}

		if err != nil {
			t.Fatalf("the terminal did not close properly: %v", err)
		}
	}
}

// waitForEnd waits until the shell pid is gone.
func waitForEnd(t *testing.T, pid int, why string) {
	t.Helper()

	for deadline := time.Now().Add(15 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("shell %d still runs 15 s after %s", pid, why)
		}
	}
}
