package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/envfile"
)

// recorder keeps the programs a Manager runs and answers them from output.
type recorder struct {
	calls  []string
	output map[string]string
	fail   func(ctx context.Context, call string) error
}

func (r *recorder) run(ctx context.Context, program string, args ...string) ([]byte, error) {
	call := filepath.Base(program) + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)

	if r.fail != nil {
		if err := r.fail(ctx, call); err != nil {
			return nil, err
		}
	}

	for start, output := range r.output {
		if strings.HasPrefix(call, start) {
			return []byte(output), nil
		}
	}

	return nil, nil
}

func newManager(t *testing.T) (*Manager, *recorder, string) {
	t.Helper()

	base := t.TempDir()
	home := filepath.Join(base, "home", "budi")

	for _, dir := range []string{filepath.Join(home, "domains", "toko.example", "app"), filepath.Join(base, "units")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	rec := &recorder{output: map[string]string{}}

	return New(Config{
		ConfDir:    filepath.Join(base, "etc"),
		UnitDir:    filepath.Join(base, "units"),
		SocketRoot: filepath.Join(base, "run"),
		NginxDir:   "/etc/nginx/rayxo",
		MailGroup:  "postdrop",
		Run:        rec.run,
	}), rec, home
}

func queue(home string) Worker {
	return Worker{
		User: "budi", UID: os.Getuid(), GID: os.Getgid(), Home: home, ID: 12, Kind: KindCommand,
		Folder: "domains/toko.example/app", Command: `php artisan queue:work --name="a $b 100%"`, PHP: "8.4", Copies: 2,
	}
}

func reverb(home string) Worker {
	w := queue(home)
	w.Kind, w.Command, w.Copies = KindReverb, "", 1

	return w
}

func apply(t *testing.T, m *Manager, w Worker) {
	t.Helper()

	if err := m.Apply(context.Background(), w); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}

func wantCalls(t *testing.T, rec *recorder, want ...string) {
	t.Helper()

	if !slices.Equal(rec.calls, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(rec.calls, "\n"), strings.Join(want, "\n"))
	}

	rec.calls = nil
}

func TestApplyStartsEveryCopy(t *testing.T) {
	m, rec, home := newManager(t)
	w := queue(home)
	apply(t, m, w)

	wantCalls(t, rec,
		"systemctl daemon-reload",
		"systemctl enable rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service",
		"systemctl restart --no-block rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service",
	)

	unit := read(t, filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi-12-2.service"))

	for _, line := range []string{
		"User=budi", "Group=budi", "Slice=rayxo-budi.slice", "Restart=always", "StartLimitIntervalSec=0", "CollectMode=inactive-or-failed", "SuccessExitStatus=143",
		"WorkingDirectory=" + home + "/domains/toko.example/app",
		"EnvironmentFile=" + m.cfg.ConfDir + "/budi-12.env",
		"ConditionPathExists=!/etc/nginx/rayxo/budi/suspended.inc",
		"ExecStart=/bin/bash -c ${RAYXO_COMMAND}",
		// What it writes must stay readable for Nginx.
		"UMask=0022", "NoNewPrivileges=yes", "SupplementaryGroups=postdrop",
	} {
		if !strings.Contains(unit, "\n"+line+"\n") {
			t.Errorf("the unit has no line %q:\n%s", line, unit)
		}
	}

	if strings.Contains(unit, "--name=") {
		t.Error("the command is in the unit, which everyone on the server may read")
	}

	env := filepath.Join(m.cfg.ConfDir, "budi-12.env")
	content := read(t, env)

	if !strings.Contains(content, "\nRAYXO_COMMAND="+envfile.Value(w.Command)+"\n") ||
		!strings.Contains(content, "\nPATH="+m.cfg.ConfDir+"/php/8.4:/usr/local/bin:/usr/bin:/bin\n") {
		t.Errorf("environment file:\n%s", content)
	}

	if info, err := os.Stat(env); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of the environment file: %v, %v", info.Mode(), err)
	}

	if target, err := os.Readlink(filepath.Join(m.cfg.ConfDir, "php", "8.4", "php")); err != nil || target != "/usr/bin/php8.4" {
		t.Errorf("php leads to %q, %v", target, err)
	}
}

func TestApplyAgainRestartsOnlyWhatChanged(t *testing.T) {
	m, rec, home := newManager(t)
	w := queue(home)
	apply(t, m, w)

	rec.calls = nil

	apply(t, m, w)
	wantCalls(t, rec,
		"systemctl enable rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service",
		"systemctl start --no-block rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service",
	)

	// A third copy leaves the two that work alone.
	w.Copies = 3
	apply(t, m, w)
	wantCalls(t, rec,
		"systemctl daemon-reload",
		"systemctl enable rayxo-worker-budi-12-3.service rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service",
		"systemctl restart --no-block rayxo-worker-budi-12-3.service",
		"systemctl start --no-block rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service",
	)

	// Another command restarts every copy, and those too many stop.
	w.Copies, w.Command = 1, "php artisan horizon"
	apply(t, m, w)
	wantCalls(t, rec,
		"systemctl disable rayxo-worker-budi-12-2.service rayxo-worker-budi-12-3.service",
		"systemctl stop rayxo-worker-budi-12-2.service rayxo-worker-budi-12-3.service",
		"systemctl daemon-reload",
		"systemctl enable rayxo-worker-budi-12-1.service",
		"systemctl restart --no-block rayxo-worker-budi-12-1.service",
	)

	if _, err := os.Lstat(filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi-12-2.service")); !os.IsNotExist(err) {
		t.Errorf("the unit of a stopped copy is still there: %v", err)
	}

	// Another PHP version changes only the PATH, and restarts it too.
	w.PHP = "8.5"
	apply(t, m, w)
	wantCalls(t, rec,
		"systemctl enable rayxo-worker-budi-12-1.service",
		"systemctl restart --no-block rayxo-worker-budi-12-1.service",
	)
}

func TestApplyRunsReverbOnASocketOfTheAccount(t *testing.T) {
	m, _, home := newManager(t)
	w := reverb(home)
	apply(t, m, w)

	socket := m.cfg.SocketRoot + "/budi/12.sock"
	unit := read(t, filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi-12-1.service"))

	for _, line := range []string{
		"UMask=0002",
		"ExecStartPre=+/usr/bin/install -d -m 3772 -o root -g rayxo-nginx " + m.cfg.SocketRoot + "/budi",
		"ExecStartPre=+/usr/bin/setfacl -m u:budi:rwx,g::x,m::rwx " + m.cfg.SocketRoot + "/budi",
		"ExecStartPre=+/usr/bin/rm -f " + socket + " " + socket + ":1",
		"ExecStartPre=+/usr/bin/ln -sT 12.sock:1 " + socket,
		"ExecStart=/usr/bin/php8.4 artisan reverb:start --host=unix://" + socket + " --port=1",
	} {
		if !strings.Contains(unit, "\n"+line+"\n") {
			t.Errorf("the unit has no line %q:\n%s", line, unit)
		}
	}

	w.Path = "/reverb"
	apply(t, m, w)

	if unit := read(t, filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi-12-1.service")); !strings.Contains(unit, " --port=1 --path=/reverb\n") {
		t.Errorf("Reverb does not know its path:\n%s", unit)
	}

	if env := read(t, filepath.Join(m.cfg.ConfDir, "budi-12.env")); !strings.Contains(env, "\nREVERB_SERVER_PATH=/reverb\n") &&
		!strings.Contains(env, "\nREVERB_SERVER_PATH=\"/reverb\"\n") {
		t.Errorf("Reverb does not check signatures below its path:\n%s", env)
	}

	if SocketPath(SocketRoot, "budi", 12) != "/run/rayxo-worker/budi/12.sock" {
		t.Error("the socket moved: Nginx looks for it in /run/rayxo-worker/budi/12.sock")
	}
}

func TestApplyNeedsTheFolder(t *testing.T) {
	m, rec, home := newManager(t)
	w := queue(home)
	w.Folder = "domains/toko.example/ap"

	err := m.Apply(context.Background(), w)

	var own *Error
	if !errors.As(err, &own) || own.Message != "the folder domains/toko.example/ap does not exist" {
		t.Fatalf("error = %v", err)
	}

	wantCalls(t, rec)

	// A link is followed by the process itself, as the account: what is
	// behind it is not the agent's to tell.
	if err := os.Symlink("/nonexistent", filepath.Join(home, "domains", "toko.example", "current")); err != nil {
		t.Fatal(err)
	}

	w.Folder = "domains/toko.example/current"
	apply(t, m, w)
}

func TestRemoveTakesOnlyThatProcess(t *testing.T) {
	m, rec, home := newManager(t)
	other := queue(home)
	other.ID = 120
	apply(t, m, reverb(home))
	apply(t, m, other)

	socket := SocketPath(m.cfg.SocketRoot, "budi", 12)
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{socket, socket + ":1"} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	rec.calls = nil

	if err := m.Remove(context.Background(), "budi", 12); err != nil {
		t.Fatal(err)
	}

	wantCalls(t, rec,
		"systemctl disable rayxo-worker-budi-12-1.service",
		"systemctl stop rayxo-worker-budi-12-1.service",
		"systemctl daemon-reload",
	)

	for _, path := range []string{socket, socket + ":1", m.envPath("budi", 12), filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi-12-1.service")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}

	read(t, m.envPath("budi", 120))
	read(t, filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi-120-2.service"))

	// Again, it is gone already.
	if err := m.Remove(context.Background(), "budi", 12); err != nil {
		t.Fatal(err)
	}

	wantCalls(t, rec)
}

func TestAccountStopsStartsAndIsRemoved(t *testing.T) {
	m, rec, home := newManager(t)
	apply(t, m, queue(home))

	// Units of an account whose name only starts the same.
	if err := os.WriteFile(filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi2-7-1.service"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	rec.calls = nil
	units := "rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service"
	ctx := context.Background()

	if err := m.StopAccount(ctx, "budi"); err != nil {
		t.Fatal(err)
	}

	if err := m.StartAccount(ctx, "budi"); err != nil {
		t.Fatal(err)
	}

	if err := m.Restart(ctx, "budi", 12); err != nil {
		t.Fatal(err)
	}

	if err := m.RemoveAccount(ctx, "budi"); err != nil {
		t.Fatal(err)
	}

	wantCalls(t, rec,
		"systemctl stop "+units,
		"systemctl start --no-block "+units,
		"systemctl restart --no-block "+units,
		"systemctl stop "+units,
		"systemctl kill --signal=SIGKILL "+units,
		"systemctl disable "+units,
		"systemctl stop "+units,
		"systemctl daemon-reload",
	)

	if left, _ := filepath.Glob(m.cfg.ConfDir + "/*.env"); len(left) != 0 {
		t.Errorf("environment files left: %v", left)
	}

	read(t, filepath.Join(m.cfg.UnitDir, "rayxo-worker-budi2-7-1.service"))

	// Nothing is left to do for it.
	for _, do := range []func(context.Context, string) error{m.StopAccount, m.StartAccount, m.RemoveAccount} {
		if err := do(ctx, "budi"); err != nil {
			t.Fatal(err)
		}
	}

	wantCalls(t, rec)

	if err := m.Restart(ctx, "budi", 12); err == nil {
		t.Error("restarted a process that is not on the server")
	}
}

// A job that takes long must not keep an account from being suspended: what
// still runs is killed right after.
func TestStopAccountDoesNotWaitForALongJob(t *testing.T) {
	m, rec, home := newManager(t)
	apply(t, m, queue(home))

	late := errors.New("killed")
	rec.fail = func(ctx context.Context, _ string) error {
		if _, limited := ctx.Deadline(); !limited {
			t.Error("the stop has no time limit")
		}

		return late
	}

	// The time is not up: it is a real failure.
	if err := m.StopAccount(context.Background(), "budi"); !errors.Is(err, late) {
		t.Errorf("error = %v", err)
	}
}

func TestValidate(t *testing.T) {
	const home = "/home/budi"

	valid := []func(*Worker){
		func(*Worker) {},
		func(w *Worker) { *w = reverb(home) },
		func(w *Worker) { *w = reverb(home); w.Path = "/ws/reverb-1" },
		func(w *Worker) { w.Copies = MaxCopies },
	}

	for i, change := range valid {
		w := queue(home)
		change(&w)

		if err := w.Validate(); err != nil {
			t.Errorf("valid %d: %v", i, err)
		}
	}

	invalid := map[string]func(*Worker){
		"no number":          func(w *Worker) { w.ID = 0 },
		"no copies":          func(w *Worker) { w.Copies = 0 },
		"too many copies":    func(w *Worker) { w.Copies = MaxCopies + 1 },
		"PHP version":        func(w *Worker) { w.PHP = "8.4/../x" },
		"kind":               func(w *Worker) { w.Kind = "daemon" },
		"empty command":      func(w *Worker) { w.Command = " " },
		"two lines":          func(w *Worker) { w.Command = "a\nUser=root" },
		"path of a command":  func(w *Worker) { w.Path = "/app" },
		"Reverb twice":       func(w *Worker) { *w = reverb(home); w.Copies = 2 },
		"command of Reverb":  func(w *Worker) { *w = reverb(home); w.Command = "id" },
		"path with a space":  func(w *Worker) { *w = reverb(home); w.Path = "/a b" },
		"path without slash": func(w *Worker) { *w = reverb(home); w.Path = "app" },
		"path of a unit":     func(w *Worker) { *w = reverb(home); w.Path = "/a\nUser=root" },
		"path with a %":      func(w *Worker) { *w = reverb(home); w.Path = "/%h" },
		"path up":            func(w *Worker) { *w = reverb(home); w.Path = "/a/../b" },
	}

	for name, change := range invalid {
		w := queue(home)
		change(&w)

		if err := w.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestCheckReportsChangesWithoutTheCommand(t *testing.T) {
	m, _, home := newManager(t)
	w := queue(home)
	apply(t, m, w)

	report, err := m.Check(w)
	if err != nil || report.Drifted() {
		t.Fatalf("report = %+v, %v", report, err)
	}

	w.Command, w.Copies = "DB_PASSWORD=hunter2 php artisan queue:work", 1

	report, err = m.Check(w)
	if err != nil {
		t.Fatal(err)
	}

	drifted := 0

	for _, target := range report.Targets {
		if target.Drifted {
			drifted++
		}

		if strings.Contains(target.Diff, "hunter2") || strings.Contains(target.Diff, "queue:work") {
			t.Errorf("the diff shows the command: %s", target.Diff)
		}
	}

	if drifted != 1+1 {
		t.Errorf("%d targets drifted, want the environment file and the second copy: %+v", drifted, report)
	}
}
