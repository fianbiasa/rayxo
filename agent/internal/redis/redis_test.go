package redis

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
		ConfDir: filepath.Join(base, "etc"),
		UnitDir: filepath.Join(base, "systemd"),
		Run:     rec.run,
	})

	return m, rec
}

func selfInstance() Instance {
	return Instance{
		User:        "budi",
		UID:         os.Getuid(),
		GID:         os.Getgid(),
		Password:    "abcdEFGH12345678wxyz",
		MaxMemoryMB: 128,
	}
}

func TestProvisionWritesConfUnitAndStarts(t *testing.T) {
	m, rec := newManager(t)

	if err := m.Provision(context.Background(), selfInstance()); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	conf, err := os.ReadFile(filepath.Join(m.cfg.ConfDir, "budi.conf"))
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}

	for _, want := range []string{
		"port 0",
		"unixsocket /run/rayxo-redis/budi/redis.sock",
		"unixsocketperm 700",
		`requirepass "abcdEFGH12345678wxyz"`,
		"maxmemory 128mb",
		"maxmemory-policy allkeys-lru",
	} {
		if !strings.Contains(string(conf), want) {
			t.Errorf("conf missing %q\n%s", want, conf)
		}
	}

	unit, err := os.ReadFile(filepath.Join(m.cfg.UnitDir, "rayxo-redis@.service"))
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if !strings.Contains(string(unit), "User=%i") || !strings.Contains(string(unit), "Slice=rayxo-%i.slice") {
		t.Errorf("unit missing per-account fields:\n%s", unit)
	}
	// The unit must read the conf from the same directory the manager writes
	// it to, or redis-server cannot find (or read) its config.
	if !strings.Contains(string(unit), m.cfg.ConfDir+"/%i.conf") {
		t.Errorf("unit should point at the conf dir %q:\n%s", m.cfg.ConfDir, unit)
	}
	// A suspended account's Redis does not start again, also after a reboot or
	// a re-provision: the web server writes this file on suspend.
	if !strings.Contains(string(unit), "\nConditionPathExists=!/etc/nginx/rayxo/%i/suspended.inc\n") {
		t.Errorf("unit should not start while the account is suspended:\n%s", unit)
	}

	if !rec.ran("/usr/bin/systemctl daemon-reload") {
		t.Error("expected daemon-reload after writing the unit")
	}
	if !rec.ran("/usr/bin/systemctl enable --now rayxo-redis@budi") {
		t.Error("expected enable --now of the account instance")
	}
	if !rec.ran("/usr/bin/systemctl restart rayxo-redis@budi") {
		t.Error("expected restart after writing a new conf")
	}
}

func TestProvisionIsIdempotent(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Provision(ctx, selfInstance()); err != nil {
		t.Fatalf("first Provision: %v", err)
	}

	rec.calls = nil
	if err := m.Provision(ctx, selfInstance()); err != nil {
		t.Fatalf("second Provision: %v", err)
	}

	if rec.ran("/usr/bin/systemctl daemon-reload") {
		t.Error("unchanged unit should not daemon-reload again")
	}
	if rec.ran("/usr/bin/systemctl restart rayxo-redis@budi") {
		t.Error("unchanged conf should not restart again")
	}
	if !rec.ran("/usr/bin/systemctl enable --now rayxo-redis@budi") {
		t.Error("enable --now should still run to keep the instance up")
	}
}

func TestProvisionRestartsWhenPasswordChanges(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Provision(ctx, selfInstance()); err != nil {
		t.Fatalf("first Provision: %v", err)
	}

	rec.calls = nil
	changed := selfInstance()
	changed.Password = "ZZZZyyyy99998888abcd"
	if err := m.Provision(ctx, changed); err != nil {
		t.Fatalf("second Provision: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl restart rayxo-redis@budi") {
		t.Error("a changed password should restart the instance")
	}
}

func TestDeprovisionStopsAndRemovesConf(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Provision(ctx, selfInstance()); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	if err := m.Deprovision(ctx, "budi"); err != nil {
		t.Fatalf("Deprovision: %v", err)
	}

	if !rec.ran("/usr/bin/systemctl disable --now rayxo-redis@budi") {
		t.Error("expected disable --now on deprovision")
	}
	if _, err := os.Stat(filepath.Join(m.cfg.ConfDir, "budi.conf")); !os.IsNotExist(err) {
		t.Error("conf should be removed on deprovision")
	}

	// A second deprovision (nothing left) still succeeds.
	if err := m.Deprovision(ctx, "budi"); err != nil {
		t.Fatalf("second Deprovision: %v", err)
	}
}

func TestRunningReflectsIsActive(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	running, err := m.Running(ctx, "budi")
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

	running, err = m.Running(ctx, "budi")
	if err != nil {
		t.Fatalf("Running (inactive): %v", err)
	}
	if running {
		t.Error("expected not running when is-active exits non-zero")
	}
}

// provisionAs provisions an instance of user like selfInstance's.
func provisionAs(t *testing.T, m *Manager, user string) {
	t.Helper()

	in := selfInstance()
	in.User = user

	if err := m.Provision(context.Background(), in); err != nil {
		t.Fatalf("Provision of %s: %v", user, err)
	}
}

// Suspending an account stops its instance and no other account's;
// unsuspending starts it again.
func TestStopAndStartTouchOnlyTheAccountsInstance(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	provisionAs(t, m, "budi")
	provisionAs(t, m, "siti")

	rec.calls = nil
	if err := m.Stop(ctx, "budi"); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	stop := "/usr/bin/systemctl stop rayxo-redis@budi"
	if len(rec.calls) != 1 || !rec.ran(stop) {
		t.Fatalf("calls = %q, want only %q", rec.calls, stop)
	}

	rec.calls = nil
	if err := m.Start(ctx, "budi"); err != nil {
		t.Fatalf("Start: %v", err)
	}

	start := "/usr/bin/systemctl start rayxo-redis@budi"
	if len(rec.calls) != 1 || !rec.ran(start) {
		t.Fatalf("calls = %q, want only %q", rec.calls, start)
	}
}

// An account without Redis (or a server without any) is fine: nothing runs.
func TestStopAndStartWithoutAnInstanceRunNothing(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	for _, step := range []func(context.Context, string) error{m.Stop, m.Start} {
		if err := step(ctx, "budi"); err != nil {
			t.Fatalf("without a conf dir: %v", err)
		}
	}

	provisionAs(t, m, "siti")

	rec.calls = nil
	for _, step := range []func(context.Context, string) error{m.Stop, m.Start} {
		if err := step(ctx, "budi"); err != nil {
			t.Fatalf("without an instance of the account: %v", err)
		}
	}

	if len(rec.calls) != 0 {
		t.Fatalf("expected no systemctl call, got %q", rec.calls)
	}
}

// A failing systemctl is reported, so a suspend that could not stop Redis does
// not look done.
func TestStopAndStartReportAFailure(t *testing.T) {
	m, rec := newManager(t)

	provisionAs(t, m, "budi")

	rec.fail = func(args []string) error {
		if args[0] == "stop" || args[0] == "start" {
			return &runner.Error{Program: "/usr/bin/systemctl", ExitCode: 1}
		}

		return nil
	}

	for name, step := range map[string]func(context.Context, string) error{"Stop": m.Stop, "Start": m.Start} {
		if err := step(context.Background(), "budi"); err == nil {
			t.Errorf("expected the failed %s to be reported", name)
		}
	}
}

// The username names a file and a unit, so it must be a valid one; a name like
// "../etc" never reaches either.
func TestStopAndStartRefuseAnInvalidUsername(t *testing.T) {
	m, rec := newManager(t)

	for _, user := range []string{"", "Budi", "../etc", "budi siti", "budi\nsiti"} {
		for name, step := range map[string]func(context.Context, string) error{"Stop": m.Stop, "Start": m.Start} {
			if err := step(context.Background(), user); err == nil {
				t.Errorf("%s(%q) should fail", name, user)
			}
		}
	}

	if len(rec.calls) != 0 {
		t.Fatalf("expected no systemctl call, got %q", rec.calls)
	}
}

// An update reaches the unit of a server that ran Redis with an older release
// (one without the suspended condition) without restarting any instance; a
// server where no account ever had Redis gets no unit.
func TestRefreshUnitRewritesAnOlderUnit(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()
	path := filepath.Join(m.cfg.UnitDir, "rayxo-redis@.service")

	if err := m.RefreshUnit(ctx); err != nil {
		t.Fatalf("RefreshUnit without a unit: %v", err)
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a server without Redis got a unit: %v", err)
	}

	if len(rec.calls) != 0 {
		t.Fatalf("expected no systemctl call, got %q", rec.calls)
	}

	provisionAs(t, m, "budi")

	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	older := strings.Replace(string(current), "ConditionPathExists=!/etc/nginx/rayxo/%i/suspended.inc\n", "", 1)
	if older == string(current) {
		t.Fatalf("the unit has no suspended condition:\n%s", current)
	}

	if err := os.WriteFile(path, []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}

	rec.calls = nil
	if err := m.RefreshUnit(ctx); err != nil {
		t.Fatalf("RefreshUnit: %v", err)
	}

	if refreshed, err := os.ReadFile(path); err != nil || string(refreshed) != string(current) {
		t.Fatalf("unit after refresh = %q, %v; want the current unit", refreshed, err)
	}

	reload := "/usr/bin/systemctl daemon-reload"
	if len(rec.calls) != 1 || !rec.ran(reload) {
		t.Fatalf("calls = %q, want only %q", rec.calls, reload)
	}

	rec.calls = nil
	if err := m.RefreshUnit(ctx); err != nil {
		t.Fatalf("second RefreshUnit: %v", err)
	}

	if len(rec.calls) != 0 {
		t.Fatalf("an unchanged unit should not reload systemd, got %q", rec.calls)
	}
}

// As rayxod starts, it stops the Redis an older release left running for a
// suspended account, and nothing else.
func TestStopSuspendedStopsOnlySuspendedAccounts(t *testing.T) {
	base := t.TempDir()
	rec := &recorder{}
	m := New(Config{
		ConfDir:  filepath.Join(base, "etc"),
		UnitDir:  filepath.Join(base, "systemd"),
		NginxDir: filepath.Join(base, "nginx"),
		Run:      rec.run,
	})
	ctx := context.Background()

	// A server where no account ever had Redis has nothing to stop.
	if err := m.StopSuspended(ctx); err != nil {
		t.Fatalf("StopSuspended without a conf dir: %v", err)
	}

	for _, user := range []string{"ani", "budi", "siti"} {
		provisionAs(t, m, user)
	}

	// ani and budi are suspended, siti is not; dewi is suspended but has no
	// Redis. A file that is no account's conf (or one named like it that is
	// not a regular file) is never taken for an instance.
	for _, user := range []string{"ani", "budi", "dewi", "old"} {
		if err := os.MkdirAll(filepath.Join(m.cfg.NginxDir, user), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(m.suspendedPath(user), []byte("return 503;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(m.cfg.ConfDir, "Ani.conf"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(m.cfg.ConfDir, "old.conf"), 0o755); err != nil {
		t.Fatal(err)
	}

	rec.calls = nil
	if err := m.StopSuspended(ctx); err != nil {
		t.Fatalf("StopSuspended: %v", err)
	}

	stop := "/usr/bin/systemctl stop rayxo-redis@ani rayxo-redis@budi"
	if len(rec.calls) != 1 || !rec.ran(stop) {
		t.Fatalf("calls = %q, want only %q", rec.calls, stop)
	}

	// A failing systemctl is reported.
	rec.fail = func(args []string) error {
		return &runner.Error{Program: "/usr/bin/systemctl", ExitCode: 1}
	}

	if err := m.StopSuspended(ctx); err == nil {
		t.Fatal("expected the failed stop to be reported")
	}

	// Once no account with Redis is suspended, nothing runs.
	rec.fail = nil
	for _, user := range []string{"ani", "budi"} {
		if err := os.Remove(m.suspendedPath(user)); err != nil {
			t.Fatal(err)
		}
	}

	rec.calls = nil
	if err := m.StopSuspended(ctx); err != nil {
		t.Fatalf("StopSuspended without suspended accounts: %v", err)
	}

	if len(rec.calls) != 0 {
		t.Fatalf("expected no systemctl call, got %q", rec.calls)
	}
}
