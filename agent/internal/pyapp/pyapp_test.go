package pyapp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/runner"
)

// recorder captures the programs a Manager runs as root. It answers systemctl
// show with state (by how many times it was asked) and journalctl with
// journal, and can be told to fail a command.
type recorder struct {
	calls   [][]string
	shows   int
	state   func(show int) string
	journal string
	fail    func(args []string) error
}

func (r *recorder) run(_ context.Context, program string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{program}, args...))

	if r.fail != nil {
		if err := r.fail(args); err != nil {
			return nil, err
		}
	}

	switch {
	case program == systemctlProgram && len(args) > 0 && args[0] == "show":
		r.shows++
		if r.state != nil {
			return []byte(r.state(r.shows)), nil
		}

		return []byte("ActiveState=active\nNRestarts=0\n"), nil
	case program == journalctlProgram:
		return []byte(r.journal), nil
	}

	return nil, nil
}

func (r *recorder) ran(want string) bool {
	for _, call := range r.calls {
		if strings.Join(call, " ") == want {
			return true
		}
	}

	return false
}

func (r *recorder) ranPrefix(prefix string) bool {
	for _, call := range r.calls {
		if strings.HasPrefix(strings.Join(call, " "), prefix) {
			return true
		}
	}

	return false
}

// newManager makes a Manager writing under a temporary folder, whose app
// always answers; probes counts how often it was asked.
func newManager(t *testing.T) (m *Manager, rec *recorder, probes *int) {
	t.Helper()

	base := t.TempDir()
	rec = &recorder{}
	probes = new(int)
	m = New(Config{
		ConfDir:   filepath.Join(base, "etc"),
		UnitDir:   filepath.Join(base, "systemd"),
		NginxDir:  filepath.Join(base, "nginx"),
		MailGroup: "postdrop",
		Run:       rec.run,
		Probe: func(context.Context, string, string) error {
			*probes++

			return nil
		},
		PollInterval: time.Millisecond,
	})

	return m, rec, probes
}

// newApp makes budi's home and the folder of example.com under the manager's
// temporary folder.
func newApp(t *testing.T, m *Manager, kind string) App {
	t.Helper()

	home := filepath.Join(filepath.Dir(m.cfg.ConfDir), "home", "budi")
	workDir := filepath.Join(home, "domains", "example.com", "public_html")

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	return App{
		User:    "budi",
		UID:     os.Getuid(),
		GID:     os.Getgid(),
		Home:    home,
		Domain:  "example.com",
		WorkDir: workDir,
		Type:    kind,
		Module:  "main:app",
		Env:     map[string]string{"DATABASE_URL": "postgres://u:p@127.0.0.1/db", "SECRET_KEY": "secret"},
	}
}

// makeVenv lays out a virtualenv in the app's folder with the given import
// packages installed.
func makeVenv(t *testing.T, dir string, modules ...string) {
	t.Helper()

	venv := filepath.Join(dir, VenvDir)
	site := filepath.Join(venv, "lib", "python3.12", "site-packages")

	for _, path := range append([]string{filepath.Join(venv, "bin"), site}, prefixed(site, modules)...) {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, file := range []string{filepath.Join(venv, "bin", "python3"), filepath.Join(venv, "pyvenv.cfg")} {
		if err := os.WriteFile(file, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func prefixed(dir string, names []string) []string {
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(dir, name)
	}

	return paths
}

func read(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return string(content)
}

func TestProvisionWritesEnvUnitAndStarts(t *testing.T) {
	m, rec, probes := newManager(t)
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	envPath := filepath.Join(m.cfg.ConfDir, "example.com.env")
	env := read(t, envPath)
	socket := "/run/rayxo-pyapp/budi/example.com.sock"
	venv := app.WorkDir + "/.venv"

	for _, want := range []string{
		"PYTHONUNBUFFERED=1\n",
		"WEB_CONCURRENCY=2\n",
		"DATABASE_URL=postgres://u:p@127.0.0.1/db\n",
		"SECRET_KEY=secret\n",
		"VIRTUAL_ENV=" + venv + "\n",
		"PATH=" + venv + "/bin:/usr/local/bin:/usr/bin:/bin\n",
		"RAYXO_PYTHON_SOCKET=" + socket + "\n",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("env missing %q\n%s", want, env)
		}
	}

	// RAYXO's defaults come first so the account's own win; the variables
	// RAYXO controls come last so they win over the account's.
	if strings.Index(env, "WEB_CONCURRENCY=") > strings.Index(env, "DATABASE_URL=") ||
		strings.Index(env, "SECRET_KEY=") > strings.Index(env, "VIRTUAL_ENV=") {
		t.Errorf("env is in the wrong order\n%s", env)
	}

	if info, err := os.Stat(envPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("env file mode = %v (%v), want 0600: it holds the account's secrets", info.Mode().Perm(), err)
	}

	unit := read(t, filepath.Join(m.cfg.UnitDir, "rayxo-pyapp-example.com.service"))
	for _, want := range []string{
		"User=budi\n",
		"Group=budi\n",
		"Slice=rayxo-budi.slice\n",
		"WorkingDirectory=" + app.WorkDir + "\n",
		"EnvironmentFile=" + envPath + "\n",
		"UMask=0007\n",
		"ExecStartPre=+/usr/bin/install -d -m 0755 -o root -g root /run/rayxo-pyapp\n",
		"ExecStartPre=+/usr/bin/install -d -m 2710 -o budi -g rayxo-nginx /run/rayxo-pyapp/budi\n",
		"ExecStartPre=+/usr/bin/rm -f " + socket + "\n",
		"ExecStart=" + venv + "/bin/python3 -m gunicorn --bind unix:" + socket + " --forwarded-allow-ips=* main:app\n",
		"ConditionPathExists=" + envPath + "\n",
		// A suspended account's app does not start again, also after a
		// reboot or a re-provision: the web server writes this file on
		// suspend.
		"ConditionPathExists=!" + m.cfg.NginxDir + "/budi/suspended.inc\n",
		"Restart=on-failure\n",
		"NoNewPrivileges=yes\n",
		"SupplementaryGroups=postdrop\n",
		"PrivateDevices=yes\n",
		"ProtectSystem=full\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q\n%s", want, unit)
		}
	}

	if strings.Contains(unit, "--worker-class") {
		t.Errorf("a WSGI app runs in gunicorn's own workers\n%s", unit)
	}

	for _, want := range []string{
		"/usr/bin/systemctl daemon-reload",
		"/usr/bin/systemctl enable rayxo-pyapp-example.com.service",
		"/usr/bin/systemctl restart rayxo-pyapp-example.com.service",
	} {
		if !rec.ran(want) {
			t.Errorf("expected %q, ran %v", want, rec.calls)
		}
	}

	if *probes == 0 {
		t.Error("Provision should wait until the app answers")
	}
}

func TestProvisionRunsAnASGIAppInUvicornsWorker(t *testing.T) {
	m, _, _ := newManager(t)
	app := newApp(t, m, TypeASGI)
	makeVenv(t, app.WorkDir, "gunicorn", "uvicorn_worker")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	unit := read(t, filepath.Join(m.cfg.UnitDir, "rayxo-pyapp-example.com.service"))
	if !strings.Contains(unit, " --worker-class uvicorn_worker.UvicornWorker main:app\n") {
		t.Errorf("an ASGI app runs in uvicorn's gunicorn worker\n%s", unit)
	}
}

func TestProvisionWithoutMailGroupAddsNone(t *testing.T) {
	m, _, _ := newManager(t)
	m.cfg.MailGroup = ""
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	// A unit naming a group that does not exist would not start.
	if unit := read(t, filepath.Join(m.cfg.UnitDir, "rayxo-pyapp-example.com.service")); strings.Contains(unit, "SupplementaryGroups") {
		t.Errorf("unit should name no supplementary group\n%s", unit)
	}
}

func TestProvisionAgainOnlyMakesSureTheAppRuns(t *testing.T) {
	m, rec, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	rec.calls = nil

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision again: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl enable --now rayxo-pyapp-example.com.service") {
		t.Errorf("an unchanged app should only be enabled and started, ran %v", rec.calls)
	}

	if rec.ranPrefix("/usr/bin/systemctl restart") || rec.ran("/usr/bin/systemctl daemon-reload") {
		t.Errorf("an unchanged app should not be restarted, ran %v", rec.calls)
	}
}

func TestProvisionWithRestartRestartsAnUnchangedApp(t *testing.T) {
	m, rec, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	rec.calls = nil

	// The virtualenv got new packages: the app restarts to load them.
	if err := m.Provision(context.Background(), app, true); err != nil {
		t.Fatalf("Provision with restart: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl restart rayxo-pyapp-example.com.service") {
		t.Errorf("an app provisioned with restart should restart, ran %v", rec.calls)
	}

	if rec.ran("/usr/bin/systemctl daemon-reload") {
		t.Errorf("an unchanged unit needs no daemon-reload, ran %v", rec.calls)
	}
}

func TestProvisionNeedsAVirtualenv(t *testing.T) {
	m, rec, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)

	err := m.Provision(context.Background(), app, false)

	var appErr *Error
	if !errors.As(err, &appErr) || !strings.Contains(appErr.Message, "domains/example.com/public_html/.venv has no virtualenv yet") {
		t.Fatalf("Provision without a virtualenv = %v, want an error the account can read", err)
	}

	if len(rec.calls) != 0 {
		t.Errorf("nothing should run without a virtualenv, ran %v", rec.calls)
	}

	if _, err := os.Stat(filepath.Join(m.cfg.UnitDir, "rayxo-pyapp-example.com.service")); !os.IsNotExist(err) {
		t.Error("no unit should be written without a virtualenv")
	}
}

func TestProvisionNeedsUvicornsWorkerForAnASGIApp(t *testing.T) {
	m, _, _ := newManager(t)
	app := newApp(t, m, TypeASGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	err := m.Provision(context.Background(), app, false)

	var appErr *Error
	if !errors.As(err, &appErr) || !strings.Contains(appErr.Message, "uvicorn_worker is not installed in the virtualenv") {
		t.Fatalf("Provision = %v, want the missing worker named", err)
	}
}

func TestProvisionDoesNotFollowALinkedVirtualenv(t *testing.T) {
	m, _, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)

	// A virtualenv elsewhere (in another home, say), linked into the folder:
	// rayxod runs as root and must not look behind the link.
	elsewhere := filepath.Join(filepath.Dir(m.cfg.ConfDir), "elsewhere")
	makeVenv(t, elsewhere, "gunicorn")

	if err := os.Symlink(filepath.Join(elsewhere, VenvDir), filepath.Join(app.WorkDir, VenvDir)); err != nil {
		t.Fatal(err)
	}

	var appErr *Error
	if err := m.Provision(context.Background(), app, false); !errors.As(err, &appErr) {
		t.Fatalf("Provision with a linked virtualenv = %v, want it refused", err)
	}
}

// failedStart is the journal of an app whose import fails.
const failedStart = `[2026-12-17 10:00:00 +0000] [100] [INFO] Starting gunicorn 27.0.1
[2026-12-17 10:00:00 +0000] [100] [INFO] Listening at: unix:/run/rayxo-pyapp/budi/example.com.sock (100)
[2026-12-17 10:00:00 +0000] [100] [INFO] Using worker: sync
[2026-12-17 10:00:00 +0000] [101] [INFO] Booting worker with pid: 101
[2026-12-17 10:00:00 +0000] [101] [ERROR] Exception in worker process
Traceback (most recent call last):
  File "/home/budi/domains/example.com/public_html/.venv/lib/python3.12/site-packages/gunicorn/arbiter.py", line 608, in spawn_worker
    worker.init_process()
  File "/home/budi/domains/example.com/public_html/main.py", line 1, in <module>
    from flask import Flask
ModuleNotFoundError: No module named 'flask'
[2026-12-17 10:00:00 +0000] [101] [INFO] Worker exiting (pid: 101)
[2026-12-17 10:00:00 +0000] [100] [ERROR] Worker (pid:101) exited with code 3
[2026-12-17 10:00:00 +0000] [100] [ERROR] Shutting down: Master
[2026-12-17 10:00:00 +0000] [100] [ERROR] Reason: Worker failed to boot.
rayxo-pyapp-example.com.service: Main process exited, code=exited, status=3/NOTIMPLEMENTED
rayxo-pyapp-example.com.service: Failed with result 'exit-code'.
`

func TestProvisionReportsAnAppThatStops(t *testing.T) {
	m, rec, _ := newManager(t)
	m.cfg.Probe = func(context.Context, string, string) error { return errors.New("connection refused") }
	rec.journal = failedStart
	rec.state = func(show int) string {
		if show == 1 {
			return "ActiveState=active\nNRestarts=0\n"
		}

		return "ActiveState=failed\nNRestarts=0\n"
	}

	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	err := m.Provision(context.Background(), app, false)

	var appErr *Error
	if !errors.As(err, &appErr) || appErr.Message != "the Python app stopped right after it started: ModuleNotFoundError: No module named 'flask'" {
		t.Fatalf("Provision = %v, want the app's own error", err)
	}

	if !rec.ranPrefix("/usr/bin/journalctl --unit=rayxo-pyapp-example.com.service --since=@") {
		t.Errorf("expected the app's journal to be read, ran %v", rec.calls)
	}
}

func TestProvisionReportsAnAppSystemdRestarted(t *testing.T) {
	m, rec, _ := newManager(t)
	m.cfg.Probe = func(context.Context, string, string) error { return errors.New("connection refused") }
	rec.state = func(show int) string {
		if show == 1 {
			return "ActiveState=active\nNRestarts=4\n"
		}

		// Restart=on-failure brought it back up already.
		return "ActiveState=active\nNRestarts=5\n"
	}

	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	var appErr *Error
	if err := m.Provision(context.Background(), app, false); !errors.As(err, &appErr) || !strings.HasPrefix(appErr.Message, "the Python app stopped right after it started") {
		t.Fatalf("Provision = %v, want a failed start", err)
	}
}

func TestProvisionLeavesASlowAppToStart(t *testing.T) {
	m, _, _ := newManager(t)
	m.cfg.Probe = func(context.Context, string, string) error { return errors.New("connection refused") }
	m.cfg.StartTimeout = 20 * time.Millisecond

	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	// The service stays up: a large app may take its time to load.
	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision of a slow app = %v, want nil", err)
	}
}

func TestProvisionOfASuspendedAccountDoesNotWait(t *testing.T) {
	m, _, probes := newManager(t)
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	suspended := filepath.Join(m.cfg.NginxDir, "budi", "suspended.inc")
	if err := os.MkdirAll(filepath.Dir(suspended), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(suspended, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	if *probes != 0 {
		t.Error("a suspended account's app does not start, so there is nothing to wait for")
	}
}

func TestRestartRestartsAndWaits(t *testing.T) {
	m, rec, probes := newManager(t)

	if err := m.Restart(context.Background(), "budi", "example.com"); err != nil {
		t.Fatalf("Restart: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl restart rayxo-pyapp-example.com.service") || *probes == 0 {
		t.Errorf("Restart should restart the service and wait for it, ran %v", rec.calls)
	}
}

// TestRemoveAccountRemovesItsSocketDirectory removes the account's socket
// directory with what a killed app left in it, and nothing of another
// account's or of where a symlink in it points.
func TestRemoveAccountRemovesItsSocketDirectory(t *testing.T) {
	m, _, _ := newManager(t)
	m.cfg.SocketRoot = t.TempDir()

	mine := filepath.Join(m.cfg.SocketRoot, "budi")
	other := filepath.Join(m.cfg.SocketRoot, "siti")
	elsewhere := t.TempDir()

	for _, dir := range []string{mine, other} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(mine, "example.com.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(elsewhere, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(elsewhere, filepath.Join(mine, "link")); err != nil {
		t.Fatal(err)
	}

	if err := m.RemoveAccount(context.Background(), "budi"); err != nil {
		t.Fatalf("RemoveAccount: %v", err)
	}

	if _, err := os.Lstat(mine); !os.IsNotExist(err) {
		t.Errorf("%s is still there (%v)", mine, err)
	}

	for _, kept := range []string{other, filepath.Join(elsewhere, "keep")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should stay: %v", kept, err)
		}
	}

	if err := m.RemoveAccount(context.Background(), "budi"); err != nil {
		t.Errorf("RemoveAccount without a directory: %v", err)
	}

	if err := m.RemoveAccount(context.Background(), "../etc"); err == nil {
		t.Error("RemoveAccount took a path for a username")
	}
}

// TestTheEnvFileQuotesOnlyValuesSystemdWouldChange checks that the account's
// values go through envfile.Value, whose tests prove that systemd reads every
// value back unchanged.
func TestTheEnvFileQuotesOnlyValuesSystemdWouldChange(t *testing.T) {
	m, _, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)
	app.Env = map[string]string{"PLAIN": "it's $HOME", "BACKSLASH": `pa\ss\`, "EMPTY": ""}
	env := string(m.renderEnv(app))

	for _, want := range []string{"PLAIN=it's $HOME\n", `BACKSLASH="pa\\ss\\"` + "\n", "EMPTY=\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env missing %q\n%s", want, env)
		}
	}
}

func TestDeprovisionRemovesUnitAndEnv(t *testing.T) {
	m, rec, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	if err := m.Deprovision(context.Background(), "example.com"); err != nil {
		t.Fatalf("Deprovision: %v", err)
	}

	for _, path := range []string{
		filepath.Join(m.cfg.UnitDir, "rayxo-pyapp-example.com.service"),
		filepath.Join(m.cfg.ConfDir, "example.com.env"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s should be gone", path)
		}
	}

	if !rec.ran("/usr/bin/systemctl disable --now rayxo-pyapp-example.com.service") {
		t.Errorf("expected the service to be stopped and disabled, ran %v", rec.calls)
	}

	// The account's own code and virtualenv stay.
	if !isRealDir(app.Home, filepath.Join(app.WorkDir, VenvDir)) {
		t.Error("Deprovision must leave the virtualenv")
	}

	if err := m.Deprovision(context.Background(), "example.com"); err != nil {
		t.Errorf("Deprovision of a removed app = %v, want nil", err)
	}
}

func TestStopAndStartAccountTouchOnlyItsApps(t *testing.T) {
	m, rec, _ := newManager(t)

	if err := os.MkdirAll(m.cfg.UnitDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, user := range map[string]string{
		"rayxo-pyapp-example.com.service":    "budi",
		"rayxo-pyapp-second.example.service": "budi",
		"rayxo-pyapp-siti.example.service":   "siti",
		// Not a Python app.
		"rayxo-nodeapp-node.example.service": "budi",
	} {
		if err := os.WriteFile(filepath.Join(m.cfg.UnitDir, name), []byte("[Service]\nUser="+user+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := m.StopAccount(context.Background(), "budi"); err != nil {
		t.Fatalf("StopAccount: %v", err)
	}

	if err := m.StartAccount(context.Background(), "budi"); err != nil {
		t.Fatalf("StartAccount: %v", err)
	}

	for _, want := range []string{
		"/usr/bin/systemctl stop rayxo-pyapp-example.com.service rayxo-pyapp-second.example.service",
		"/usr/bin/systemctl start rayxo-pyapp-example.com.service rayxo-pyapp-second.example.service",
	} {
		if !rec.ran(want) {
			t.Errorf("expected %q, ran %v", want, rec.calls)
		}
	}

	rec.calls = nil

	if err := m.StopAccount(context.Background(), "andi"); err != nil || len(rec.calls) != 0 {
		t.Errorf("StopAccount of an account without apps = %v, ran %v", err, rec.calls)
	}

	if err := m.StopAccount(context.Background(), "../etc"); err == nil {
		t.Error("StopAccount should refuse a name that is not a username")
	}
}

func TestRunningReadsTheServiceState(t *testing.T) {
	m, rec, _ := newManager(t)

	if running, err := m.Running(context.Background(), "example.com"); err != nil || !running {
		t.Errorf("Running = %v, %v; want true", running, err)
	}

	rec.fail = func([]string) error { return &runner.Error{Program: systemctlProgram, ExitCode: 3} }
	if running, err := m.Running(context.Background(), "example.com"); err != nil || running {
		t.Errorf("Running of a stopped app = %v, %v; want false", running, err)
	}

	rec.fail = func([]string) error { return errors.New("no systemctl") }
	if _, err := m.Running(context.Background(), "example.com"); err == nil {
		t.Error("Running should report a systemctl that cannot run")
	}
}

func TestValidators(t *testing.T) {
	for _, kind := range []string{TypeWSGI, TypeASGI} {
		if err := ValidType(kind); err != nil {
			t.Errorf("ValidType(%q) = %v", kind, err)
		}
	}

	if ValidType("php") == nil {
		t.Error("ValidType(php) should fail")
	}

	for _, module := range []string{"main:app", "mysite.wsgi:application", "app:create_app()", "pkg.mod:obj.attr", "_x:_y"} {
		if err := ValidModule(module); err != nil {
			t.Errorf("ValidModule(%q) = %v", module, err)
		}
	}

	for _, module := range []string{
		"", "main", ":app", "main:", "main:app x", "main:app;id", "main:app()x", "../x:app", "main:$HOME",
		"main:%n", "1x:app", "main:app\n", strings.Repeat("a", 252) + ":app",
	} {
		if ValidModule(module) == nil {
			t.Errorf("ValidModule(%q) should fail", module)
		}
	}

	if err := ValidEnv(map[string]string{"SECRET_KEY": "a b=c", "_X": ""}); err != nil {
		t.Errorf("ValidEnv = %v", err)
	}

	for _, env := range []map[string]string{
		{"1A": "x"}, {"A-B": "x"}, {"A": "x\ny"}, {"A": "x\ry"}, {"A": "x\x00"},
		{"PATH": "/bin"}, {"VIRTUAL_ENV": "/x"}, {"RAYXO_PYTHON_SOCKET": "/x"},
	} {
		if ValidEnv(env) == nil {
			t.Errorf("ValidEnv(%q) should fail", env)
		}
	}

	if err := ValidDomain("example.com"); err != nil {
		t.Errorf("ValidDomain = %v", err)
	}

	if ValidDomain(strings.Repeat("a.", 120)+"com") == nil {
		t.Error("a domain too long for a unit name should fail")
	}
}

func TestSocketPathFitsAUnixSocketAddress(t *testing.T) {
	if got := SocketPath(SocketRoot, "budi", "example.com"); got != "/run/rayxo-pyapp/budi/example.com.sock" {
		t.Errorf("SocketPath = %q", got)
	}

	long := strings.Repeat("sub.", 20) + "example.com"
	got := SocketPath(SocketRoot, "budi", long)

	if len(got) > maxSocketPath || !strings.HasPrefix(got, "/run/rayxo-pyapp/budi/h-") || !strings.HasSuffix(got, ".sock") {
		t.Errorf("SocketPath of a long domain = %q (%d bytes)", got, len(got))
	}

	if got != SocketPath(SocketRoot, "budi", long) || got == SocketPath(SocketRoot, "budi", "x"+long) {
		t.Error("the hashed name should be stable and differ per domain")
	}
}

func TestStartMessage(t *testing.T) {
	for _, tc := range []struct {
		name, journal, want string
	}{
		{"import error", failedStart, "ModuleNotFoundError: No module named 'flask'"},
		{
			"missing app object",
			"[2026-12-17 10:00:00 +0000] [101] [ERROR] Failed to find attribute 'app' in 'main'.\n" +
				"[2026-12-17 10:00:00 +0000] [101] [INFO] Worker exiting (pid: 101)\n" +
				"[2026-12-17 10:00:00 +0000] [100] [ERROR] Shutting down: Master\n" +
				"[2026-12-17 10:00:00 +0000] [100] [ERROR] Reason: App failed to load.\n",
			"Failed to find attribute 'app' in 'main'.",
		},
		{
			"exception without Error in its name",
			"Traceback (most recent call last):\n  File \"x.py\", line 1\n" +
				"django.core.exceptions.ImproperlyConfigured: The SECRET_KEY setting must not be empty.\n" +
				"[2026-12-17 10:00:00 +0000] [100] [ERROR] Reason: Worker failed to boot.\n",
			"django.core.exceptions.ImproperlyConfigured: The SECRET_KEY setting must not be empty.",
		},
		{"only noise", "[2026-12-17 10:00:00 +0000] [100] [INFO] Starting gunicorn 27.0.1\nrayxo-pyapp-example.com.service: Failed with result 'exit-code'.\n", ""},
		{"control characters", "ValueError: bad\x1b[31m value\x07\n", "ValueError: bad[31m value"},
		{"long line", strings.Repeat("x", 400) + "\n", strings.Repeat("x", maxMessage) + "…"},
	} {
		if got := startMessage(tc.journal); got != tc.want {
			t.Errorf("%s: startMessage = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestProbeAsksTheAppOnItsSocket(t *testing.T) {
	// A short folder: a unix socket address holds about a hundred bytes.
	dir, err := os.MkdirTemp("", "pyapp")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	socket := filepath.Join(dir, "app.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	hosts := make(chan string, 1)
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hosts <- r.Host
			// Not followed: any answer means the app serves.
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		}),
		ReadHeaderTimeout: time.Second,
	}

	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	if err := probe(context.Background(), socket, "example.com"); err != nil {
		t.Fatalf("probe: %v", err)
	}

	if host := <-hosts; host != "example.com" {
		t.Errorf("probe asked for host %q, want example.com", host)
	}

	if probe(context.Background(), filepath.Join(dir, "missing.sock"), "example.com") == nil {
		t.Error("probe of a socket nobody listens on should fail")
	}
}

func TestCheckFindsDriftAndHidesTheAccountsValues(t *testing.T) {
	m, _, _ := newManager(t)
	app := newApp(t, m, TypeWSGI)
	makeVenv(t, app.WorkDir, "gunicorn")

	if err := m.Provision(context.Background(), app, false); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	report, err := m.Check(app)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	for _, target := range report.Targets {
		if target.Drifted {
			t.Errorf("%s drifted right after Provision: %s", target.Kind, target.Diff)
		}
	}

	// Someone changed a secret and the virtualenv by hand.
	envPath := filepath.Join(m.cfg.ConfDir, "example.com.env")
	env := strings.Replace(read(t, envPath), "SECRET_KEY=secret", "SECRET_KEY=leaked", 1)
	env = strings.Replace(env, "VIRTUAL_ENV="+app.WorkDir, "VIRTUAL_ENV=/elsewhere", 1)

	if err := os.WriteFile(envPath, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}

	report, err = m.Check(app)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	kinds := map[string]bool{}

	for _, target := range report.Targets {
		kinds[target.Kind] = target.Drifted

		if target.Kind != "python-env" {
			continue
		}

		if strings.Contains(target.Diff, "secret") || strings.Contains(target.Diff, "leaked") {
			t.Errorf("the drift diff shows an account's secret:\n%s", target.Diff)
		}

		if !strings.Contains(target.Diff, "VIRTUAL_ENV=/elsewhere") {
			t.Errorf("the drift diff should show RAYXO's own variables:\n%s", target.Diff)
		}
	}

	if !kinds["python-env"] || kinds["python-unit"] {
		t.Errorf("drift = %v, want only python-env", kinds)
	}
}
