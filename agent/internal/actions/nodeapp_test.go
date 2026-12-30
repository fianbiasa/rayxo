package actions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"rayxo/agent/internal/appstate"
	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/nodeapp"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/webserver"
)

// fakeNodeApps records the apps the nodeapp.* methods hand to the manager.
type fakeNodeApps struct {
	provisioned []nodeapp.App
	checked     []nodeapp.App
}

func (f *fakeNodeApps) Provision(_ context.Context, app nodeapp.App) error {
	f.provisioned = append(f.provisioned, app)

	return nil
}

func (f *fakeNodeApps) Check(app nodeapp.App) (drift.Report, error) {
	f.checked = append(f.checked, app)

	return drift.Report{}, nil
}

func (f *fakeNodeApps) Deprovision(context.Context, string) error { return nil }
func (f *fakeNodeApps) State(context.Context, string) (appstate.State, error) {
	return appstate.State{Running: true, State: appstate.Running}, nil
}

func (f *fakeNodeApps) Restart(context.Context, string) error { return nil }

// callNodeApp runs a nodeapp.* method the way the server does: lock key
// first, then the handler.
func callNodeApp(t *testing.T, server nodeappServer, method string, params any) error {
	t.Helper()

	system := newFakeSystem()
	system.addAccount("budi", 1001)

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	registered, ok := nodeappMethods(system, server)[method]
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

// The app runs from the domain's document root: a subdomain served from
// another folder runs its app there, and the entry is relative to it. The
// drift check looks at the same folder.
func TestNodeAppRunsFromTheDomainsDocumentRoot(t *testing.T) {
	for _, method := range []string{"nodeapp.provision", "nodeapp.check"} {
		server := &fakeNodeApps{}

		err := callNodeApp(t, server, method, map[string]any{
			"username": "budi",
			"domain":   "blog.example.com",
			"root":     "domains/example.com/blog",
			"entry":    "server.mjs",
		})
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}

		apps := append(server.provisioned, server.checked...)
		if len(apps) != 1 || apps[0].WorkDir != "/home/budi/domains/example.com/blog" || apps[0].Entry != "server.mjs" {
			t.Fatalf("%s: apps = %+v", method, apps)
		}
	}
}

// Without a root the app runs from the domain's own folder.
func TestNodeAppWithoutARootRunsFromTheDomainsOwnFolder(t *testing.T) {
	server := &fakeNodeApps{}

	err := callNodeApp(t, server, "nodeapp.provision", map[string]any{
		"username": "budi",
		"domain":   "example.com",
		"entry":    ".output/server/index.mjs",
		"env":      map[string]string{"APP_KEY": "secret"},
	})
	if err != nil {
		t.Fatal(err)
	}

	app := server.provisioned[0]
	if app.WorkDir != "/home/budi/domains/example.com/public_html" || app.User != "budi" || app.UID != 1001 || app.Env["APP_KEY"] != "secret" {
		t.Fatalf("app = %+v", app)
	}
}

// A task an older panel queued still carries the loopback port it allocated;
// it is accepted and ignored, since apps listen on a unix socket.
func TestNodeAppAcceptsAndIgnoresTheOldPort(t *testing.T) {
	server := &fakeNodeApps{}

	err := callNodeApp(t, server, "nodeapp.provision", map[string]any{
		"username": "budi",
		"domain":   "example.com",
		"entry":    "index.mjs",
		"port":     40000,
	})
	if err != nil {
		t.Fatalf("a payload with the old port should still run: %v", err)
	}

	if len(server.provisioned) != 1 {
		t.Fatalf("provisioned = %+v", server.provisioned)
	}
}

// The root is the same kind of folder a website may be served from: inside
// domains/, no hidden folder, no way out of the home.
func TestNodeAppRefusesARootOutsideTheWebsiteFolders(t *testing.T) {
	for _, root := range []string{"/etc", "../siti/domains/x", "domains", "domains/../../siti", "domains/.git", "tmp/app", "backups/x", "domains/a b"} {
		server := &fakeNodeApps{}

		err := callNodeApp(t, server, "nodeapp.provision", map[string]any{
			"username": "budi",
			"domain":   "example.com",
			"root":     root,
			"entry":    "index.mjs",
		})

		assertCode(t, err, rpc.CodeInvalidParams)

		if len(server.provisioned) != 0 {
			t.Fatalf("root %q should not reach the manager", root)
		}
	}
}

// The unit's suspended condition watches the file the web server writes when
// the account is suspended, so both must agree on where it lives.
func TestNodeAppsWatchTheWebServersSuspendedFile(t *testing.T) {
	if got, want := nodeapp.DefaultConfig().NginxDir, webserver.DefaultConfig().NginxDir; got != want {
		t.Fatalf("nodeapp NginxDir = %q, webserver NginxDir = %q", got, want)
	}
}
