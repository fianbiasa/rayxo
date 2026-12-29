package clamav

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"rayxo/agent/internal/runner"
)

type recorder struct {
	calls   [][]string
	scanOut []byte
	scanErr error
	// showOut is what systemctl show prints.
	showOut []byte
}

func (r *recorder) run(_ context.Context, program string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{program}, args...))
	switch {
	case strings.HasSuffix(program, "clamdscan"):
		return r.scanOut, r.scanErr
	case strings.HasSuffix(program, "systemctl") && len(args) > 0 && args[0] == "show":
		return r.showOut, nil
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

func TestScheduledScanSkipsSocketsAndIsNotStarvedOfTheDisk(t *testing.T) {
	m, _ := newManager(t)

	if err := m.Apply(context.Background(), Settings{Enabled: true, Scheduled: true}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	unit := readUnitFile(t, m, scanService)

	// clamdscan runs through rayxo clamav-scan, whose verdict ignores
	// sockets and FIFOs, at the lowest best-effort disk priority: an idle
	// one could stall the walk until clamd drops the session. Status 1 (viruses
	// found) is a finished run.
	want := "ExecStart=/usr/local/rayxo/bin/rayxo clamav-scan --record=/var/lib/rayxo/clamav/scan.json --retry-after=15m --fdpass --multiscan --move=" + prodStagingDir + " --log=" + prodScanLog + " /home\n"
	for _, line := range []string{want, "SuccessExitStatus=0 1\n", "IOSchedulingClass=best-effort\n", "IOSchedulingPriority=7\n"} {
		if !strings.Contains(unit, line) {
			t.Errorf("the scan unit lacks %q", line)
		}
	}

	if strings.Contains(unit, "IOSchedulingClass=idle") {
		t.Error("the scan unit still runs at the idle disk priority")
	}

	// The scan tries again by itself, and only what failed.
	if strings.Contains(unit, "Restart=") {
		t.Error("systemd still runs the whole scan again")
	}
}

func TestStartScanRunsTheScheduledScanInTheBackground(t *testing.T) {
	m, rec := newManager(t)

	if err := m.StartScan(context.Background()); err != nil {
		t.Fatalf("StartScan: %v", err)
	}

	if got := readUnitFile(t, m, scanService); got != scanServiceUnit {
		t.Errorf("the scan unit is not there:\n%s", got)
	}

	if !rec.ran("daemon-reload") || !rec.ran("start --no-block "+scanService) {
		t.Errorf("the scan was not started: %v", rec.calls)
	}

	// The nightly scan stays off when the administrator has it off.
	if rec.ran(scanTimer) {
		t.Errorf("the timer was touched: %v", rec.calls)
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
	failed := []scanFailure{{"budi", "Communication error"}, {"citra", "clamdscan ended with exit status 2"}}

	cases := []struct {
		name   string
		show   string
		record *scanRecord
		want   ScanRun
	}{
		{
			name:   "two accounts failed on their second try too",
			show:   "ActiveState=failed\nSubState=failed\nExecMainStatus=2\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			record: &scanRecord{StartedAt: 1764448469, FinishedAt: 1764450752, Accounts: 40, Done: 38, Infected: 1, Failed: failed},
			want: ScanRun{
				State: ScanFailed, StartedAt: 1764448468, FinishedAt: 1764450752, Infected: 1,
				Accounts: 40, Done: 38, Failed: []string{"budi", "citra"}, Error: "Communication error",
			},
		},
		{
			name:   "waiting for the second try",
			show:   "ActiveState=activating\nSubState=start\nExecMainStatus=0\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=\n",
			record: &scanRecord{StartedAt: 1764448468, Retrying: true, Accounts: 40, Done: 38, Failed: failed},
			want: ScanRun{
				State: ScanRetrying, StartedAt: 1764448468, Accounts: 40, Done: 38,
				Failed: []string{"budi", "citra"}, Error: "Communication error",
			},
		},
		{
			name:   "running",
			show:   "ActiveState=activating\nSubState=start\nExecMainStatus=0\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=\n",
			record: &scanRecord{StartedAt: 1764448468, Accounts: 40, Done: 12},
			want:   ScanRun{State: ScanRunning, StartedAt: 1764448468, Accounts: 40, Done: 12, Failed: []string{}},
		},
		{
			name:   "finished with viruses found",
			show:   "ActiveState=inactive\nSubState=dead\nExecMainStatus=1\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			record: &scanRecord{StartedAt: 1764448468, FinishedAt: 1764450752, Accounts: 40, Done: 40, Infected: 2},
			want:   ScanRun{State: ScanSucceeded, StartedAt: 1764448468, FinishedAt: 1764450752, Infected: 2, Accounts: 40, Done: 40, Failed: []string{}},
		},
		{
			name: "killed while it waited for the second try",
			show: "ActiveState=failed\nSubState=failed\nExecMainStatus=9\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			// What was not scanned stays known.
			record: &scanRecord{StartedAt: 1764448468, Retrying: true, Accounts: 2, Done: 1, Failed: failed[:1]},
			want: ScanRun{
				State: ScanFailed, StartedAt: 1764448468, FinishedAt: 1764450752,
				Accounts: 2, Done: 1, Failed: []string{"budi"}, Error: "Communication error",
			},
		},
		{
			name:   "the record is of an earlier run",
			show:   "ActiveState=failed\nSubState=failed\nExecMainStatus=2\nExecMainStartTimestamp=@1764448468\nExecMainExitTimestamp=@1764450752\n",
			record: &scanRecord{StartedAt: 1764362068, FinishedAt: 1764364352, Accounts: 40, Done: 40},
			want:   ScanRun{State: ScanFailed, StartedAt: 1764448468, FinishedAt: 1764450752, Infected: -1, Failed: []string{}},
		},
		{
			name: "never run since the server started",
			show: "ActiveState=inactive\nSubState=dead\nExecMainStatus=0\nExecMainStartTimestamp=\nExecMainExitTimestamp=\n",
			want: ScanRun{State: ScanNever, Infected: -1, Failed: []string{}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, rec := newManager(t)
			rec.showOut = []byte(c.show)

			if c.record != nil {
				homeScan{record: m.cfg.ScanRecord, stderr: t.Output()}.save(*c.record)
			}

			status, err := m.Status(context.Background())
			if err != nil {
				t.Fatalf("Status: %v", err)
			}

			if !reflect.DeepEqual(status.Scan, c.want) {
				t.Errorf("scan = %+v, want %+v", status.Scan, c.want)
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
		ScanRecord:    filepath.Join(base, "scan.json"),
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

	// Also after it had found a virus, when clamdscan exits 1.
	rec.scanOut = []byte("/home/budi/x.php: Eicar-Test-Signature FOUND\n" + walkAborted + "Infected files: 1\n")
	rec.scanErr = &runner.Error{Program: clamdscanProgram, ExitCode: 1}

	if res, err := m.Scan(context.Background(), "/home/budi"); err == nil || len(res.Infected) != 1 {
		t.Errorf("a scan that stopped early after a virus: %+v, %v", res, err)
	}
}
