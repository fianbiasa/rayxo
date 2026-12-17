package nodeapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rayxo/agent/internal/runner"
)

// recorder captures the systemctl calls a Manager makes and can be told to
// fail a specific command with an exit code (for is-active).
type recorder struct {
	calls [][]string
	fail  func(args []string) error
}

func (r *recorder) run(_ context.Context, program string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{program}, args...))
	if r.fail != nil {
		if err := r.fail(args); err != nil {
			return nil, err
		}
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

func newManager(t *testing.T) (*Manager, *recorder) {
	t.Helper()
	base := t.TempDir()
	rec := &recorder{}
	m := New(Config{
		ConfDir:    filepath.Join(base, "etc"),
		UnitDir:    filepath.Join(base, "systemd"),
		NodeBinary: "/usr/bin/node",
		Run:        rec.run,
	})

	return m, rec
}

func selfApp() App {
	return App{
		User:    "budi",
		UID:     os.Getuid(),
		GID:     os.Getgid(),
		Domain:  "example.com",
		WorkDir: "/home/budi/domains/example.com/public_html",
		Entry:   ".output/server/index.mjs",
		Env:     map[string]string{"DATABASE_URL": "mysql://u:p@127.0.0.1/db", "APP_KEY": "secret"},
	}
}

func TestProvisionWritesEnvUnitAndStarts(t *testing.T) {
	m, rec := newManager(t)

	if err := m.Provision(context.Background(), selfApp()); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	env, err := os.ReadFile(filepath.Join(m.cfg.ConfDir, "example.com.env"))
	if err != nil {
		t.Fatalf("read env: %v", err)
	}

	socket := "/run/rayxo-nodeapp/budi/example.com.sock"
	for _, want := range []string{
		"DATABASE_URL=mysql://u:p@127.0.0.1/db",
		"APP_KEY=secret",
		"NODE_ENV=production",
		"NITRO_UNIX_SOCKET=" + socket,
		"RAYXO_NODE_SOCKET=" + socket,
		"PORT=" + socket,
	} {
		if !strings.Contains(string(env), want) {
			t.Errorf("env missing %q\n%s", want, env)
		}
	}

	// The app must never be told a TCP port or host: that would turn
	// server.listen(process.env.PORT) back into a shared-loopback listener.
	if strings.Contains(string(env), "HOST=") {
		t.Errorf("env should set no HOST (the app listens on a unix socket)\n%s", env)
	}

	// Our socket/NODE_ENV vars must come after the account's own vars so they win.
	if strings.Index(string(env), "NITRO_UNIX_SOCKET=") < strings.Index(string(env), "DATABASE_URL=") {
		t.Error("the socket variables should be written after the account's own variables")
	}

	unit, err := os.ReadFile(filepath.Join(m.cfg.UnitDir, "rayxo-nodeapp-example.com.service"))
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}

	for _, want := range []string{
		"User=budi",
		"Group=budi",
		"Slice=rayxo-budi.slice",
		"WorkingDirectory=/home/budi/domains/example.com/public_html",
		"ExecStart=/usr/bin/node .output/server/index.mjs",
		"EnvironmentFile=" + m.cfg.ConfDir + "/example.com.env",
		// The socket directory is 0710 budi:rayxo-nginx with the setgid bit, so
		// only budi and Nginx can reach the socket, never another tenant.
		"UMask=0007",
		"ExecStartPre=+/usr/bin/install -d -m 0755 -o root -g root /run/rayxo-nodeapp",
		"ExecStartPre=+/usr/bin/install -d -m 2710 -o budi -g rayxo-nginx /run/rayxo-nodeapp/budi",
		"ExecStartPre=+/usr/bin/rm -f /run/rayxo-nodeapp/budi/example.com.sock",
		// A suspended account's app does not start again, also after a reboot
		// or a re-provision: the web server writes this file on suspend.
		"ConditionPathExists=!/etc/nginx/rayxo/budi/suspended.inc",
	} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit missing %q\n%s", want, unit)
		}
	}

	if !rec.ran("/usr/bin/systemctl daemon-reload") {
		t.Error("expected daemon-reload after writing the unit")
	}
	if !rec.ran("/usr/bin/systemctl enable --now rayxo-nodeapp-example.com.service") {
		t.Error("expected enable --now of the app service")
	}
	if !rec.ran("/usr/bin/systemctl restart rayxo-nodeapp-example.com.service") {
		t.Error("expected restart after writing a new env/unit")
	}
}

func TestProvisionIsIdempotent(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Provision(ctx, selfApp()); err != nil {
		t.Fatalf("first Provision: %v", err)
	}

	rec.calls = nil
	if err := m.Provision(ctx, selfApp()); err != nil {
		t.Fatalf("second Provision: %v", err)
	}

	if rec.ran("/usr/bin/systemctl daemon-reload") {
		t.Error("unchanged unit should not daemon-reload again")
	}
	if rec.ran("/usr/bin/systemctl restart rayxo-nodeapp-example.com.service") {
		t.Error("unchanged env/unit should not restart again")
	}
	if !rec.ran("/usr/bin/systemctl enable --now rayxo-nodeapp-example.com.service") {
		t.Error("enable --now should still run to keep the app up")
	}
}

// TestRemoveAccountRemovesItsSocketDirectory removes the account's socket
// directory with what a killed app left in it, and nothing of another
// account's or of where a symlink in it points.
func TestRemoveAccountRemovesItsSocketDirectory(t *testing.T) {
	m, _ := newManager(t)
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
// value back unchanged. Raw, a value ending in a backslash would swallow the
// variable after it.
func TestTheEnvFileQuotesOnlyValuesSystemdWouldChange(t *testing.T) {
	m, _ := newManager(t)
	app := selfApp()
	app.Env = map[string]string{"PLAIN": "it's $HOME", "BACKSLASH": `pa\ss\`, "EMPTY": ""}
	env := string(m.renderEnv(app))

	for _, want := range []string{"PLAIN=it's $HOME\n", `BACKSLASH="pa\\ss\\"` + "\n", "EMPTY=\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env missing %q\n%s", want, env)
		}
	}
}

func TestProvisionRestartsWhenEnvChanges(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Provision(ctx, selfApp()); err != nil {
		t.Fatalf("first Provision: %v", err)
	}

	rec.calls = nil
	changed := selfApp()
	changed.Env = map[string]string{"DATABASE_URL": "mysql://u:p@127.0.0.1/db", "APP_KEY": "rotated"}
	if err := m.Provision(ctx, changed); err != nil {
		t.Fatalf("second Provision: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl restart rayxo-nodeapp-example.com.service") {
		t.Error("a changed env should restart the app")
	}
}

func TestDeprovisionStopsAndRemoves(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Provision(ctx, selfApp()); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	if err := m.Deprovision(ctx, "example.com"); err != nil {
		t.Fatalf("Deprovision: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl disable --now rayxo-nodeapp-example.com.service") {
		t.Error("expected disable --now on deprovision")
	}
	if _, err := os.Stat(filepath.Join(m.cfg.ConfDir, "example.com.env")); !os.IsNotExist(err) {
		t.Error("env should be removed on deprovision")
	}
	if _, err := os.Stat(filepath.Join(m.cfg.UnitDir, "rayxo-nodeapp-example.com.service")); !os.IsNotExist(err) {
		t.Error("unit should be removed on deprovision")
	}

	// A second deprovision (nothing left) still succeeds.
	if err := m.Deprovision(ctx, "example.com"); err != nil {
		t.Fatalf("second Deprovision: %v", err)
	}
}

func TestRunningReflectsIsActive(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	running, err := m.Running(ctx, "example.com")
	if err != nil {
		t.Fatalf("Running (active): %v", err)
	}
	if !running {
		t.Error("expected running when is-active succeeds")
	}

	rec.fail = func(args []string) error {
		if len(args) > 0 && args[0] == "is-active" {
			return &runner.Error{Program: "/usr/bin/systemctl", ExitCode: 3}
		}

		return nil
	}

	running, err = m.Running(ctx, "example.com")
	if err != nil {
		t.Fatalf("Running (inactive): %v", err)
	}
	if running {
		t.Error("expected not running when is-active exits non-zero")
	}
}

// The app runs the account's own code, so its unit is sandboxed; and it keeps
// what a Node app needs: no MemoryDenyWriteExecute (V8's JIT) and no private
// /tmp (renaming an upload from /tmp into the home would fail with EXDEV).
func TestUnitIsHardened(t *testing.T) {
	m, _ := newManager(t)

	unit, err := m.renderUnit(selfApp())
	if err != nil {
		t.Fatalf("renderUnit: %v", err)
	}

	for _, want := range []string{
		"\nNoNewPrivileges=yes\n",
		"\nPrivateDevices=yes\n",
		"\nProtectSystem=full\n",
		"\nProtectKernelTunables=yes\n",
		"\nProtectKernelModules=yes\n",
		"\nProtectKernelLogs=yes\n",
		"\nProtectControlGroups=yes\n",
		"\nProtectClock=yes\n",
		"\nProtectHostname=yes\n",
		"\nRestrictSUIDSGID=yes\n",
		"\nRestrictRealtime=yes\n",
		"\nLockPersonality=yes\n",
	} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit missing %q\n%s", strings.TrimSpace(want), unit)
		}
	}

	for _, unwanted := range []string{"\nMemoryDenyWriteExecute=", "\nPrivateTmp=", "\nProtectHome=", "\nProtectSystem=strict"} {
		if strings.Contains(string(unit), unwanted) {
			t.Errorf("unit should not set %q: it breaks Node apps\n%s", strings.TrimSpace(unwanted), unit)
		}
	}
}

// The unit is read from where the app runs: the folder it is given (a
// subdomain's own document root), not always domains/<domain>/public_html.
func TestUnitRunsTheAppFromItsFolder(t *testing.T) {
	m, _ := newManager(t)

	app := selfApp()
	app.Domain = "blog.example.com"
	app.WorkDir = "/home/budi/domains/example.com/blog"

	unit, err := m.renderUnit(app)
	if err != nil {
		t.Fatalf("renderUnit: %v", err)
	}

	if !strings.Contains(string(unit), "\nWorkingDirectory=/home/budi/domains/example.com/blog\n") {
		t.Errorf("unit should run the app from its folder\n%s", unit)
	}
}

// provisionAs provisions an app of domain for user into m.
func provisionAs(t *testing.T, m *Manager, user, domain string) {
	t.Helper()

	app := selfApp()
	app.User = user
	app.Domain = domain

	if err := m.Provision(context.Background(), app); err != nil {
		t.Fatalf("Provision %s of %s: %v", domain, user, err)
	}
}

// Suspending an account stops its apps (all of them in one call) and no other
// account's; unsuspending starts the same apps again.
func TestStopAndStartAccountTouchOnlyTheAccountsApps(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	provisionAs(t, m, "budi", "example.com")
	provisionAs(t, m, "budi", "shop.example.com")
	provisionAs(t, m, "siti", "siti.com")
	// A unit rayxod did not write (another service) is never touched.
	if err := os.WriteFile(filepath.Join(m.cfg.UnitDir, "other.service"), []byte("[Service]\nUser=budi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec.calls = nil
	if err := m.StopAccount(ctx, "budi"); err != nil {
		t.Fatalf("StopAccount: %v", err)
	}

	stop := "/usr/bin/systemctl stop rayxo-nodeapp-example.com.service rayxo-nodeapp-shop.example.com.service"
	if len(rec.calls) != 1 || !rec.ran(stop) {
		t.Fatalf("calls = %q, want only %q", rec.calls, stop)
	}

	rec.calls = nil
	if err := m.StartAccount(ctx, "budi"); err != nil {
		t.Fatalf("StartAccount: %v", err)
	}

	start := "/usr/bin/systemctl start rayxo-nodeapp-example.com.service rayxo-nodeapp-shop.example.com.service"
	if len(rec.calls) != 1 || !rec.ran(start) {
		t.Fatalf("calls = %q, want only %q", rec.calls, start)
	}
}

// An account without apps (or a server without any) is fine: nothing runs.
func TestStopAndStartAccountWithoutAppsRunNothing(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	for _, step := range []func(context.Context, string) error{m.StopAccount, m.StartAccount} {
		if err := step(ctx, "budi"); err != nil {
			t.Fatalf("without a unit dir: %v", err)
		}
	}

	provisionAs(t, m, "siti", "siti.com")

	rec.calls = nil
	for _, step := range []func(context.Context, string) error{m.StopAccount, m.StartAccount} {
		if err := step(ctx, "budi"); err != nil {
			t.Fatalf("without apps of the account: %v", err)
		}
	}

	if len(rec.calls) != 0 {
		t.Fatalf("expected no systemctl call, got %q", rec.calls)
	}
}

// A failing systemctl is reported, so a suspend that could not stop the apps
// does not look done.
func TestStopAccountReportsAFailure(t *testing.T) {
	m, rec := newManager(t)

	provisionAs(t, m, "budi", "example.com")

	rec.fail = func(args []string) error {
		if args[0] == "stop" {
			return &runner.Error{Program: "/usr/bin/systemctl", ExitCode: 1}
		}

		return nil
	}

	if err := m.StopAccount(context.Background(), "budi"); err == nil {
		t.Fatal("expected the failed stop to be reported")
	}
}

// The username picks unit files by their User= line, so it must be a valid
// one; a name like "budi\nUser=siti" never reaches the scan.
func TestStopAccountRefusesAnInvalidUsername(t *testing.T) {
	m, rec := newManager(t)

	for _, user := range []string{"", "Budi", "budi\nUser=siti", "../etc"} {
		if err := m.StopAccount(context.Background(), user); err == nil {
			t.Errorf("StopAccount(%q) should fail", user)
		}
	}

	if len(rec.calls) != 0 {
		t.Fatalf("expected no systemctl call, got %q", rec.calls)
	}
}

// Under NoNewPrivileges the setgid postdrop runs without its group and cannot
// queue mail, so sendmail would hang: the app gets Postfix's group itself, but
// only when there is one (a unit naming a missing group does not start).
func TestUnitGivesTheAppTheMailGroupWhenThereIsOne(t *testing.T) {
	m, _ := newManager(t)

	unit, err := m.renderUnit(selfApp())
	if err != nil {
		t.Fatalf("renderUnit: %v", err)
	}

	if strings.Contains(string(unit), "SupplementaryGroups=") {
		t.Errorf("without a mail group the unit should add none\n%s", unit)
	}

	m.cfg.MailGroup = "postdrop"

	unit, err = m.renderUnit(selfApp())
	if err != nil {
		t.Fatalf("renderUnit: %v", err)
	}

	if !strings.Contains(string(unit), "\nNoNewPrivileges=yes\n") || !strings.Contains(string(unit), "\nSupplementaryGroups=postdrop\n") {
		t.Errorf("unit should give the app the mail group\n%s", unit)
	}
}

// The real configuration names Postfix's group only when the server has it.
func TestExistingGroup(t *testing.T) {
	if got := existingGroup("rayxo-no-such-group-x"); got != "" {
		t.Errorf("existingGroup of a missing group = %q", got)
	}
}
