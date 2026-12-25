package clamav

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rayxo/agent/internal/runner"
)

type recorder struct {
	calls   [][]string
	scanOut []byte
	scanErr error
	// showOut is what systemctl show prints; journalOut what journalctl does.
	showOut    []byte
	journalOut []byte
}

func (r *recorder) run(_ context.Context, program string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{program}, args...))
	switch {
	case strings.HasSuffix(program, "clamdscan"):
		return r.scanOut, r.scanErr
	case strings.HasSuffix(program, "systemctl") && len(args) > 0 && args[0] == "show":
		return r.showOut, nil
	case strings.HasSuffix(program, "journalctl"):
		return r.journalOut, nil
	}

	return nil, nil
}

func writeUnitFile(t *testing.T, m *Manager, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.cfg.UnitDir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readUnitFile(t *testing.T, m *Manager, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(m.cfg.UnitDir, name))
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}

func TestScheduledScanRunsOnceMoreAfterAFailedRun(t *testing.T) {
	m, _ := newManager(t)

	if err := m.Apply(context.Background(), Settings{Enabled: true, Scheduled: true}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	unit := readUnitFile(t, m, scanService)

	// The timer's start and one retry fit the start limit; status 1 (viruses
	// found) is a finished run, not a failure to retry.
	for _, want := range []string{"Restart=on-failure", "RestartSec=15min", "StartLimitBurst=2", "SuccessExitStatus=0 1"} {
		if !strings.Contains(unit, want) {
			t.Errorf("the scan unit lacks %q", want)
		}
	}
}

func TestScheduledScanSkipsSocketsAndIsNotStarvedOfTheDisk(t *testing.T) {
	m, _ := newManager(t)

	if err := m.Apply(context.Background(), Settings{Enabled: true, Scheduled: true}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	unit := readUnitFile(t, m, scanService)

	// clamdscan runs through rayxo clamav-scan, whose verdict ignores
	// sockets and FIFOs, at the lowest best-effort disk priority: an idle
	// one could stall the walk until clamd drops the session.
	want := "ExecStart=/usr/local/rayxo/bin/rayxo clamav-scan --fdpass --multiscan --move=" + prodStagingDir + " --log=" + prodScanLog + " /home\n"
	for _, line := range []string{want, "IOSchedulingClass=best-effort\n", "IOSchedulingPriority=7\n"} {
		if !strings.Contains(unit, line) {
			t.Errorf("the scan unit lacks %q", line)
		}
	}

	if strings.Contains(unit, "IOSchedulingClass=idle") {
		t.Error("the scan unit still runs at the idle disk priority")
	}
}

func TestRefreshUnitsRewritesInstalledUnitsAnUpdateChanged(t *testing.T) {
	m, rec := newManager(t)
	// An older release's scan, which moved files straight into the quarantine.
	writeUnitFile(t, m, scanService, "[Service]\nExecStart=/usr/bin/clamdscan --fdpass --multiscan --move=/var/lib/rayxo/clamav/quarantine /home\n")
	writeUnitFile(t, m, scanTimer, scanTimerUnit)

	if err := m.RefreshUnits(context.Background()); err != nil {
		t.Fatalf("RefreshUnits: %v", err)
	}

	if got := readUnitFile(t, m, scanService); got != scanServiceUnit {
		t.Errorf("the scan unit was not refreshed:\n%s", got)
	}
	if !rec.ran("daemon-reload") {
		t.Error("systemd did not reload the units")
	}
	if _, err := os.Stat(filepath.Join(m.cfg.UnitDir, onAccessService)); !os.IsNotExist(err) {
		t.Error("an on-access unit was installed although on-access scanning was never on")
	}
	if rec.ran("try-restart") {
		t.Error("clamonacc was restarted although its unit did not change")
	}
}

func TestRefreshUnitsRestartsOnAccessScanningWhenItsUnitChanged(t *testing.T) {
	m, rec := newManager(t)
	writeUnitFile(t, m, onAccessService, "[Service]\nExecStart=/usr/sbin/clamonacc --foreground --move=/var/lib/rayxo/clamav/quarantine\n")

	if err := m.RefreshUnits(context.Background()); err != nil {
		t.Fatalf("RefreshUnits: %v", err)
	}

	if got := readUnitFile(t, m, onAccessService); got != onAccessServiceUnit {
		t.Errorf("the on-access unit was not refreshed:\n%s", got)
	}
	if !rec.ran("try-restart " + onAccessService) {
		t.Error("clamonacc did not get its new unit")
	}
}

func TestRefreshUnitsLeavesCurrentUnitsAlone(t *testing.T) {
	m, rec := newManager(t)
	writeUnitFile(t, m, scanService, scanServiceUnit)
	writeUnitFile(t, m, scanTimer, scanTimerUnit)

	if err := m.RefreshUnits(context.Background()); err != nil {
		t.Fatalf("RefreshUnits: %v", err)
	}

	if len(rec.calls) != 0 {
		t.Errorf("current units ran %v", rec.calls)
	}
}

func TestStatusReportsTheLastScheduledScan(t *testing.T) {
	const journal = "LibClamAV Warning: cli_realpath: Invalid arguments.\n" +
		"ERROR: Communication error\n" +
		"LibClamAV Error: File tree walk aborted.\n" +
		"----------- SCAN SUMMARY -----------\n" +
		"Infected files: 0\n"

	cases := []struct {
		name    string
		show    string
		journal string
		want    ScanRun
	}{
		{
			name:    "failed on its retry too",
			show:    "ActiveState=failed\nSubState=failed\nExecMainStatus=2\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			journal: journal,
			want:    ScanRun{State: ScanFailed, StartedAt: 1764448468, FinishedAt: 1764450752, Infected: 0, Error: "Communication error"},
		},
		{
			name:    "waiting for its retry",
			show:    "ActiveState=activating\nSubState=auto-restart\nExecMainStatus=2\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			journal: journal,
			want:    ScanRun{State: ScanRetrying, StartedAt: 1764448468, FinishedAt: 1764450752, Infected: 0, Error: "Communication error"},
		},
		{
			name: "running",
			show: "ActiveState=activating\nSubState=start\nExecMainStatus=0\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=\n",
			want: ScanRun{State: ScanRunning, StartedAt: 1764448468, Infected: -1},
		},
		{
			name:    "finished with viruses found",
			show:    "ActiveState=inactive\nSubState=dead\nExecMainStatus=1\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			journal: "/home/budi/x.php: Eicar-Signature FOUND\nInfected files: 2\n",
			want:    ScanRun{State: ScanSucceeded, StartedAt: 1764448468, FinishedAt: 1764450752, Infected: 2},
		},
		{
			name: "never run since the server started",
			show: "ActiveState=inactive\nSubState=dead\nExecMainStatus=0\nExecMainStartTimestamp=\nExecMainExitTimestamp=\n",
			want: ScanRun{State: ScanNever, Infected: -1},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, rec := newManager(t)
			rec.showOut = []byte(c.show)
			rec.journalOut = []byte(c.journal)

			status, err := m.Status(context.Background())
			if err != nil {
				t.Fatalf("Status: %v", err)
			}

			if status.Scan != c.want {
				t.Errorf("scan = %+v, want %+v", status.Scan, c.want)
			}
			if c.want.FinishedAt != 0 && !rec.ran("--since=@1764448468") {
				t.Error("the journal was not read from the run's start")
			}
		})
	}
}

func (r *recorder) ran(substr string) bool {
	for _, c := range r.calls {
		if strings.Contains(strings.Join(c, " "), substr) {
			return true
		}
	}

	return false
}

func newManager(t *testing.T) (*Manager, *recorder) {
	t.Helper()
	base := t.TempDir()
	rec := &recorder{}

	clamd := filepath.Join(base, "clamd.conf")
	if err := os.WriteFile(clamd, []byte("LocalSocket /run/clamav/clamd.ctl\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbDir := filepath.Join(base, "db")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A database on disk, so Apply does not run freshclam.
	if err := os.WriteFile(filepath.Join(dbDir, "daily.cld"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	unitDir := filepath.Join(base, "systemd")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}

	m := New(Config{
		RspamdLocalD:  filepath.Join(base, "rspamd"),
		UnitDir:       unitDir,
		ClamdConf:     clamd,
		DatabaseDir:   dbDir,
		QuarantineDir: filepath.Join(base, "quar"),
		HomeDir:       filepath.Join(base, "home"),
		Run:           rec.run,
	})

	return m, rec
}

func TestApplyEnablesEverything(t *testing.T) {
	m, rec := newManager(t)

	if err := m.Apply(context.Background(), Settings{Enabled: true, Email: true, OnAccess: true, Scheduled: true}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	conf, err := os.ReadFile(m.antivirusPath())
	if err != nil || !strings.Contains(string(conf), "/run/clamav/clamd.ctl") {
		t.Errorf("antivirus.conf missing or wrong: %v\n%s", err, conf)
	}

	clamd, _ := os.ReadFile(m.cfg.ClamdConf)
	if !strings.Contains(string(clamd), onAccessBegin) || !strings.Contains(string(clamd), "OnAccessIncludePath /home") {
		t.Errorf("clamd.conf missing on-access block:\n%s", clamd)
	}

	for _, unit := range []string{scanService, scanTimer, onAccessService} {
		if _, err := os.Stat(filepath.Join(m.cfg.UnitDir, unit)); err != nil {
			t.Errorf("unit %s not written: %v", unit, err)
		}
	}

	for _, want := range []string{
		"enable --now clamav-freshclam.service",
		"enable --now clamav-daemon.service",
		"reload-or-restart rspamd",
		"enable --now rayxo-clamav-scan.timer",
		"enable --now rayxo-clamonacc.service",
	} {
		if !rec.ran(want) {
			t.Errorf("expected systemctl %q", want)
		}
	}

	if rec.ran(freshclamProgram) {
		t.Error("the freshclam one-shot should be skipped when a database is present")
	}
}

func TestApplyDisabledRemovesEverything(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	if err := m.Apply(ctx, Settings{Enabled: true, Email: true, OnAccess: true, Scheduled: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	rec.calls = nil

	if err := m.Apply(ctx, Settings{Enabled: false}); err != nil {
		t.Fatalf("disable: %v", err)
	}

	if _, err := os.Stat(m.antivirusPath()); !os.IsNotExist(err) {
		t.Error("antivirus.conf should be removed when disabled")
	}

	clamd, _ := os.ReadFile(m.cfg.ClamdConf)
	if strings.Contains(string(clamd), onAccessBegin) {
		t.Errorf("on-access block should be removed:\n%s", clamd)
	}

	for _, want := range []string{
		"disable --now clamav-daemon.service",
		"disable --now rayxo-clamav-scan.timer",
		"disable --now rayxo-clamonacc.service",
	} {
		if !rec.ran(want) {
			t.Errorf("expected systemctl %q", want)
		}
	}
}

func TestOnAccessBlockRoundTrips(t *testing.T) {
	m, _ := newManager(t)
	original, _ := os.ReadFile(m.cfg.ClamdConf)

	if _, err := m.writeOnAccessBlock(true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.writeOnAccessBlock(false); err != nil {
		t.Fatal(err)
	}

	after, _ := os.ReadFile(m.cfg.ClamdConf)
	if string(after) != string(original) {
		t.Errorf("clamd.conf not restored:\nwant %q\ngot  %q", original, after)
	}
}

func TestScanReportsInfected(t *testing.T) {
	m, rec := newManager(t)
	rec.scanOut = []byte("/home/budi/x.php: Eicar-Test-Signature FOUND\n/home/budi/ok.txt: OK\n")
	rec.scanErr = &runner.Error{Program: clamdscanProgram, ExitCode: 1}

	res, err := m.Scan(context.Background(), "/home/budi")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if res.Clean {
		t.Error("expected not clean")
	}
	if len(res.Infected) != 1 || res.Infected[0].File != "/home/budi/x.php" || res.Infected[0].Virus != "Eicar-Test-Signature" {
		t.Errorf("wrong detections: %+v", res.Infected)
	}
}

func TestScanCleanAndError(t *testing.T) {
	m, rec := newManager(t)
	ctx := context.Background()

	// exit 0, no output: clean.
	res, err := m.Scan(ctx, "/home/budi")
	if err != nil || !res.Clean || len(res.Infected) != 0 {
		t.Errorf("expected clean: %+v %v", res, err)
	}

	// exit 2: a real error.
	rec.scanErr = &runner.Error{Program: clamdscanProgram, ExitCode: 2}
	if _, err := m.Scan(ctx, "/home/budi"); err == nil {
		t.Error("expected an error on clamdscan exit 2")
	}
}

func TestScanCompletesWhenItOnlySkippedSockets(t *testing.T) {
	m, rec := newManager(t)
	rec.scanOut = []byte(socketWarning + fifoWarning + summary(2))
	rec.scanErr = &runner.Error{Program: clamdscanProgram, ExitCode: 2}

	res, err := m.Scan(context.Background(), "/home/budi")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	if !res.Clean || len(res.Infected) != 0 {
		t.Errorf("expected a clean scan: %+v", res)
	}

	// clamdscan prints the error count only in its summary.
	if call := rec.calls[len(rec.calls)-1]; strings.Contains(strings.Join(call, " "), "--no-summary") {
		t.Errorf("clamdscan ran without its summary: %v", call)
	}
}

func TestScanFailsWhenClamdHangsUpAfterASocket(t *testing.T) {
	m, rec := newManager(t)
	// clamd closed the connection without a reply: clamdscan left the rest
	// unscanned and counted only the socket it had skipped.
	rec.scanOut = []byte(socketWarning + walkAborted + walkAborted + summary(1))
	rec.scanErr = &runner.Error{Program: clamdscanProgram, ExitCode: 2}

	if res, err := m.Scan(context.Background(), "/home/budi"); err == nil {
		t.Errorf("a scan that stopped early completed: %+v", res)
	}
}
