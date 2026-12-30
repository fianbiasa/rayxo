package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/appstate"
	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/pyapp"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/webserver"
)

// fakePyAppServer records the apps the pyapp.* methods hand to the manager
// and fails with err when set.
type fakePyAppServer struct {
	venvs       []pyapp.App
	provisioned []pyapp.App
	restarts    []bool
	checked     []pyapp.App
	restarted   []string
	err         error
}

func (f *fakePyAppServer) Venv(_ context.Context, app pyapp.App) error {
	f.venvs = append(f.venvs, app)

	return f.err
}

func (f *fakePyAppServer) Provision(_ context.Context, app pyapp.App, restart bool) error {
	f.provisioned = append(f.provisioned, app)
	f.restarts = append(f.restarts, restart)

	return f.err
}

func (f *fakePyAppServer) Check(app pyapp.App) (drift.Report, error) {
	f.checked = append(f.checked, app)

	return drift.Report{}, f.err
}

func (f *fakePyAppServer) Deprovision(context.Context, string) error { return f.err }
func (f *fakePyAppServer) State(context.Context, string) (appstate.State, error) {
	return appstate.State{Running: true, State: appstate.Running}, f.err
}

func (f *fakePyAppServer) Restart(_ context.Context, user, domain string) error {
	f.restarted = append(f.restarted, user+" "+domain)

	return f.err
}

// callPyApp runs a pyapp.* method the way the server does: lock key first,
// then the handler.
func callPyApp(t *testing.T, server pyappServer, method string, params any) error {
	t.Helper()

	system := newFakeSystem()
	system.addAccount("budi", 1001)

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	registered, ok := pyappMethods(system, server)[method]
	if !ok {
		t.Fatalf("unknown method %s", method)
	}

	// Only what changes nothing does not wait for the account.
	if (registered.LockKey == nil) != strings.HasSuffix(method, ".status") {
		t.Fatalf("%s: unexpected lock", method)
	}

	if registered.LockKey != nil {
		if _, err := registered.LockKey(raw); err != nil {
			return err
		}
	}

	_, err = registered.Handler(context.Background(), raw)

	return err
}

func provisionParams() map[string]any {
	return map[string]any{
		"username": "budi",
		"domain":   "blog.example.com",
		"root":     "domains/example.com/blog",
		"type":     "asgi",
		"module":   "main:app",
		"env":      map[string]string{"SECRET_KEY": "secret"},
	}
}

// The app runs from the domain's document root: a subdomain served from
// another folder runs its app there. The virtualenv and the drift check look
// at the same folder.
func TestPyAppRunsFromTheDomainsDocumentRoot(t *testing.T) {
	for _, method := range []string{"pyapp.venv", "pyapp.provision", "pyapp.check"} {
		server := &fakePyAppServer{}
		params := provisionParams()

		if method == "pyapp.venv" {
			delete(params, "module")
			delete(params, "env")
		}

		if err := callPyApp(t, server, method, params); err != nil {
			t.Fatalf("%s: %v", method, err)
		}

		apps := append(append(server.venvs, server.provisioned...), server.checked...)
		if len(apps) != 1 {
			t.Fatalf("%s: apps = %+v", method, apps)
		}

		app := apps[0]
		if app.WorkDir != "/home/budi/domains/example.com/blog" || app.Home != "/home/budi" || app.User != "budi" || app.UID != 1001 || app.Type != pyapp.TypeASGI {
			t.Fatalf("%s: app = %+v", method, app)
		}

		if method != "pyapp.venv" && (app.Module != "main:app" || app.Env["SECRET_KEY"] != "secret") {
			t.Fatalf("%s: app = %+v", method, app)
		}
	}
}

// Without a root the app runs from the domain's own folder.
func TestPyAppWithoutARootRunsFromTheDomainsOwnFolder(t *testing.T) {
	server := &fakePyAppServer{}
	params := provisionParams()
	params["domain"] = "example.com"
	delete(params, "root")

	if err := callPyApp(t, server, "pyapp.provision", params); err != nil {
		t.Fatal(err)
	}

	if app := server.provisioned[0]; app.WorkDir != "/home/budi/domains/example.com/public_html" {
		t.Fatalf("app = %+v", app)
	}
}

// Params that would put something else into the unit or the env file never
// reach the manager.
func TestPyAppRefusesBadParams(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"type":            func(p map[string]any) { p["type"] = "php" },
		"module":          func(p map[string]any) { p["module"] = "main:app --bind 0.0.0.0:80" },
		"no module":       func(p map[string]any) { delete(p, "module") },
		"env name":        func(p map[string]any) { p["env"] = map[string]string{"A-B": "x"} },
		"env line":        func(p map[string]any) { p["env"] = map[string]string{"A": "x\nPATH=/tmp"} },
		"controlled env":  func(p map[string]any) { p["env"] = map[string]string{"VIRTUAL_ENV": "/tmp"} },
		"root outside":    func(p map[string]any) { p["root"] = "../siti/domains/x" },
		"hidden root":     func(p map[string]any) { p["root"] = "domains/.git" },
		"unknown field":   func(p map[string]any) { p["entry"] = "index.mjs" },
		"username":        func(p map[string]any) { p["username"] = "../etc" },
		"domain":          func(p map[string]any) { p["domain"] = "example..com" },
		"long unit name":  func(p map[string]any) { p["domain"] = longDomain() },
		"missing account": func(p map[string]any) { p["username"] = "siti" },
	} {
		server := &fakePyAppServer{}
		params := provisionParams()
		change(params)

		err := callPyApp(t, server, "pyapp.provision", params)
		if err == nil {
			t.Fatalf("%s: provision succeeded", name)
		}

		if len(server.provisioned) != 0 {
			t.Fatalf("%s: reached the manager", name)
		}
	}

	// The virtualenv takes no app object and no env.
	server := &fakePyAppServer{}
	assertCode(t, callPyApp(t, server, "pyapp.venv", provisionParams()), rpc.CodeInvalidParams)
}

// longDomain is a valid domain too long for its app's systemd unit name.
func longDomain() string {
	label := "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghij"

	return label + "." + label + "." + label + "." + label[:50] + ".com"
}

// A failure about the account's own app reaches the panel as it is; any other
// failure stays in the agent's log.
func TestPyAppPassesOnTheAppsOwnErrors(t *testing.T) {
	server := &fakePyAppServer{err: &pyapp.Error{Message: "pip install failed: No matching distribution found for flaskk"}}

	params := provisionParams()
	delete(params, "module")
	delete(params, "env")

	agentErr := assertCode(t, callPyApp(t, server, "pyapp.venv", params), rpc.CodeActionFailed)
	if agentErr.Message != "pip install failed: No matching distribution found for flaskk" {
		t.Fatalf("message = %q", agentErr.Message)
	}

	server = &fakePyAppServer{err: errors.New("write /etc/rayxo-pyapp/x.env: read-only file system")}

	agentErr = assertCode(t, callPyApp(t, server, "pyapp.provision", provisionParams()), rpc.CodeActionFailed)
	if agentErr.Message != "could not start the Python app of blog.example.com; the agent log has the details" {
		t.Fatalf("message = %q", agentErr.Message)
	}
}

// Restart waits for the app, which needs the account: whether it is
// suspended and where its socket is.
func TestPyAppRestartPassesTheAccount(t *testing.T) {
	server := &fakePyAppServer{}

	if err := callPyApp(t, server, "pyapp.restart", map[string]string{"username": "budi", "domain": "example.com"}); err != nil {
		t.Fatal(err)
	}

	if len(server.restarted) != 1 || server.restarted[0] != "budi example.com" {
		t.Fatalf("restarted = %v", server.restarted)
	}

	for _, method := range []string{"pyapp.deprovision", "pyapp.status"} {
		if err := callPyApp(t, server, method, map[string]string{"username": "budi", "domain": "example.com"}); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
}

// After pyapp.venv the panel provisions with restart, so a running app loads
// its new packages; otherwise provision restarts only on a change.
func TestPyAppProvisionPassesRestartOn(t *testing.T) {
	server := &fakePyAppServer{}

	params := provisionParams()
	if err := callPyApp(t, server, "pyapp.provision", params); err != nil {
		t.Fatal(err)
	}

	params["restart"] = true
	if err := callPyApp(t, server, "pyapp.provision", params); err != nil {
		t.Fatal(err)
	}

	if len(server.restarts) != 2 || server.restarts[0] || !server.restarts[1] {
		t.Fatalf("restarts = %v, want [false true]", server.restarts)
	}
}

// Installing a long requirements.txt may take longer than the server's usual
// call timeout.
func TestPyAppVenvMayRunLong(t *testing.T) {
	methods := pyappMethods(newFakeSystem(), &fakePyAppServer{})

	if got := methods["pyapp.venv"].Timeout; got != 30*time.Minute {
		t.Fatalf("pyapp.venv timeout = %v, want 30m", got)
	}

	// Calls that change or check one account's app run one at a time for the
	// account. The status changes nothing, so it does not wait for them.
	for name, method := range methods {
		if name == "pyapp.status" {
			if method.LockKey != nil {
				t.Fatal("pyapp.status waits for the account")
			}

			continue
		}

		raw := `{"username":"budi","domain":"example.com"}`
		if name == "pyapp.venv" {
			raw = `{"username":"budi","domain":"example.com","type":"wsgi"}`
		} else if name == "pyapp.provision" || name == "pyapp.check" {
			raw = `{"username":"budi","domain":"example.com","type":"wsgi","module":"main:app"}`
		}

		if key, err := method.LockKey(json.RawMessage(raw)); err != nil || key != "account:budi" {
			t.Fatalf("%s lock key = %q, %v; want account:budi", name, key, err)
		}
	}
}

// The unit's suspended condition watches the file the web server writes when
// the account is suspended, so both must agree on where it lives.
func TestPyAppsWatchTheWebServersSuspendedFile(t *testing.T) {
	if got, want := pyapp.DefaultConfig().NginxDir, webserver.DefaultConfig().NginxDir; got != want {
		t.Fatalf("pyapp NginxDir = %q, webserver NginxDir = %q", got, want)
	}
}
