package worker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/appstate"
)

// shown is what systemctl show prints about one unit.
func shown(unit, active, sub string, restarts int, since, started, ended time.Time) string {
	unix := func(moment time.Time) string {
		if moment.IsZero() {
			return ""
		}

		return fmt.Sprintf("@%d", moment.Unix())
	}

	return fmt.Sprintf("NRestarts=%d\nExecMainStartTimestamp=%s\nExecMainExitTimestamp=%s\nId=%s\nActiveState=%s\nSubState=%s\nActiveEnterTimestamp=%s\n",
		restarts, unix(started), unix(ended), unit, active, sub, unix(since))
}

func starts(moments ...time.Time) string {
	var out strings.Builder
	for _, moment := range moments {
		fmt.Fprintf(&out, `{"__REALTIME_TIMESTAMP":"%d","_PID":"1","UNIT":"rayxo-worker-budi-12-1.service","MESSAGE":"Started rayxo-worker-budi-12-1.service - Background process 12 of budi (rayxo)."}`+"\n", moment.UnixMicro())
	}

	return out.String()
}

func TestStatusOfOneCopy(t *testing.T) {
	now := time.Now()
	ago := func(seconds int) time.Time { return now.Add(-time.Duration(seconds) * time.Second) }

	tests := map[string]struct {
		show    string
		journal string
		want    string
	}{
		"up for a while": {shown("rayxo-worker-budi-12-1.service", "active", "running", 4, ago(60), ago(60), time.Time{}), "", appstate.Running},
		"just started":   {shown("rayxo-worker-budi-12-1.service", "active", "running", 0, ago(2), ago(2), time.Time{}), "", appstate.Starting},
		// queue:work --max-time=3600 ended and runs again.
		"started again after an hour": {shown("rayxo-worker-budi-12-1.service", "active", "running", 1, ago(2), ago(2), time.Time{}), starts(ago(3605), ago(2)), appstate.Starting},
		"started again too soon":      {shown("rayxo-worker-budi-12-1.service", "active", "running", 9, ago(2), ago(2), time.Time{}), starts(ago(6), ago(2)), appstate.Restarting},
		"waits after an hour":         {shown("rayxo-worker-budi-12-1.service", "activating", "auto-restart", 1, ago(3602), ago(3602), ago(1)), "", appstate.Starting},
		// It ended without an error, but does no work: systemd's exit code
		// alone would not tell.
		"waits after a second": {shown("rayxo-worker-budi-12-1.service", "activating", "auto-restart", 1, ago(3), ago(3), ago(2)), "", appstate.Restarting},
		"finishes its job":     {shown("rayxo-worker-budi-12-1.service", "deactivating", "stop-sigterm", 0, ago(60), ago(60), time.Time{}), "", Stopping},
		"suspended":            {shown("rayxo-worker-budi-12-1.service", "inactive", "dead", 0, time.Time{}, time.Time{}, time.Time{}), "", appstate.Stopped},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			m, rec, home := newManager(t)
			w := queue(home)
			w.Copies = 1
			apply(t, m, w)

			rec.output["systemctl show"] = test.show
			rec.output["journalctl --quiet"] = test.journal
			rec.output["journalctl --unit"] = "Started rayxo-worker-budi-12-1.service - x.\nCould not open input file: artisan\n"

			states, err := m.Status(context.Background(), "budi", []int{12})
			if err != nil || len(states) != 1 {
				t.Fatalf("states = %+v, %v", states, err)
			}

			message := ""
			if test.want == appstate.Restarting {
				message = "Could not open input file: artisan"
			}

			if states[0].State != test.want || states[0].Message != message || states[0].Copies != 1 {
				t.Errorf("state = %+v, want %s %q", states[0], test.want, message)
			}
		})
	}
}

func TestStatusIsThatOfTheWorstCopy(t *testing.T) {
	m, rec, home := newManager(t)
	apply(t, m, queue(home))

	old := time.Now().Add(-time.Hour)
	rec.output["systemctl show"] = shown("rayxo-worker-budi-12-1.service", "active", "running", 0, old, old, time.Time{}) + "\n" +
		shown("rayxo-worker-budi-12-2.service", "activating", "auto-restart", 3, old, old, old.Add(time.Second))
	rec.output["journalctl --unit"] = "Killed\n"
	rec.calls = nil

	states, err := m.Status(context.Background(), "budi", []int{12, 13})
	want := []State{
		{ID: 12, State: appstate.Restarting, Running: 1, Copies: 2, Message: "Killed"},
		{ID: 13, State: appstate.Stopped},
	}

	if err != nil || !slices.Equal(states, want) {
		t.Fatalf("states = %+v, %v; want %+v", states, err, want)
	}

	if !strings.HasSuffix(rec.calls[0], " rayxo-worker-budi-12-1.service rayxo-worker-budi-12-2.service") || len(rec.calls) != 2 {
		t.Errorf("calls = %v", rec.calls)
	}
}

func TestMessageSaysWhyItStopped(t *testing.T) {
	started := "Started rayxo-worker-budi-12-1.service - Background process 12 of budi (rayxo).\n"
	ended := "rayxo-worker-budi-12-1.service: Main process exited, code=exited, status=1/FAILURE\n" +
		"rayxo-worker-budi-12-1.service: Failed with result 'exit-code'.\n" +
		"rayxo-worker-budi-12-1.service: Scheduled restart job, restart counter is at 3.\n"

	tests := map[string]struct{ journal, want string }{
		"no artisan":         {started + "Could not open input file: artisan\n" + ended, "Could not open input file: artisan"},
		"unknown program":    {started + "bash: line 1: horizon: command not found\n" + ended, "bash: line 1: horizon: command not found"},
		"Laravel's database": {started + "   Illuminate\\Database\\QueryException \n  SQLSTATE[HY000] [2002] Connection refused (Connection: mysql, SQL: select * from `cache`)\n  at vendor/laravel/framework/src/Illuminate/Database/Connection.php:838\n    834▕             );\n      +15 vendor frames \n" + ended, "SQLSTATE[HY000] [2002] Connection refused (Connection: mysql, SQL: select * from `cache`)"},
		"Laravel's command":  {started + "   ERROR  There are no commands defined in the \"reverb\" namespace.  \n" + ended, "There are no commands defined in the \"reverb\" namespace."},
		"PHP itself":         {started + "PHP Fatal error:  Uncaught Error: Class \"Foo\" not found in /home/budi/x.php:3\nStack trace:\n#0 {main}\n  thrown in /home/budi/x.php on line 3\n" + ended, "Uncaught Error: Class \"Foo\" not found in /home/budi/x.php:3"},
		"Node.js":            {started + "node:internal/modules/cjs/loader:1228\n  throw err;\n  ^\nError: Cannot find module 'ws'\nRequire stack:\n- /home/budi/x.js\n    at Module._load (node:internal)\nNode.js v22.1.0\n" + ended, "Error: Cannot find module 'ws'"},
		"nothing":            {started + ended, ""},
		// The start before said why; the one that runs now nothing yet.
		"an earlier start": {started + "   RuntimeException \n  No key.\n" + ended + started, "No key."},
	}

	for name, test := range tests {
		if got := Message(test.journal); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

func TestOutputShowsLinesAndWhatHappened(t *testing.T) {
	m, rec, home := newManager(t)
	apply(t, m, queue(home))

	line := func(second int, fields string) string {
		return fmt.Sprintf(`{"__REALTIME_TIMESTAMP":"17667864%02d000000",%s}`+"\n", second, fields)
	}
	system := `"_PID":"1","_SYSTEMD_UNIT":"init.scope","UNIT":"rayxo-worker-budi-12-1.service",`

	rec.output["journalctl --quiet"] = line(1, system+`"MESSAGE":"Started rayxo-worker-budi-12-1.service - Background process 12 of budi (rayxo)."`) +
		line(2, `"_PID":"900","_SYSTEMD_UNIT":"rayxo-worker-budi-12-2.service","MESSAGE":"  2026-12-27 05:00:01 App\\Jobs\\Kirim \u001b[32mDONE\u001b[39m"`) +
		line(3, `"_PID":"901","_SYSTEMD_UNIT":"rayxo-worker-budi-12-1.service","MESSAGE":[104,97,255,105]`) +
		// A process cannot pass for systemd: this is a line it printed.
		line(4, `"_PID":"901","_SYSTEMD_UNIT":"rayxo-worker-budi-12-1.service","UNIT":"rayxo-worker-budi-12-2.service","MESSAGE":"Started by me"`) +
		line(5, system+`"MESSAGE":"rayxo-worker-budi-12-1.service: Main process exited, code=exited, status=255/EXCEPTION"`) +
		line(6, system+`"MESSAGE":"rayxo-worker-budi-12-1.service: Failed with result 'exit-code'."`) +
		line(7, system+`"MESSAGE":"rayxo-worker-budi-12-1.service: Main process exited, code=killed, status=9/KILL"`) +
		line(8, system+`"MESSAGE":"rayxo-worker-budi-12-1.service: Deactivated successfully."`)

	lines, err := m.Output(context.Background(), "budi", 12)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, line := range lines {
		got = append(got, fmt.Sprintf("%s %d %s%s|%s", line.Time.Format("05"), line.Copy, line.Event, line.Code, line.Text))
	}

	want := []string{
		"01 1 started|", "02 2 |  2026-12-27 05:00:01 App\\Jobs\\Kirim DONE", "03 1 |ha�i", "04 1 |Started by me",
		"05 1 stopped255|", "07 1 stoppedKILL|", "08 1 stopped0|",
	}

	base := time.Unix(1766786400, 0).UTC().Second()
	if base != 0 {
		t.Fatalf("the times of this test start at second %d", base)
	}

	if !slices.Equal(got, want) {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if lines, err := m.Output(context.Background(), "budi", 99); err != nil || lines == nil || len(lines) != 0 {
		t.Errorf("a process that is not there: %v, %v", lines, err)
	}
}

func TestCleanKeepsALineShort(t *testing.T) {
	if got := clean(strings.Repeat("é", maxLine+5)); got != strings.Repeat("é", maxLine)+"…" {
		t.Errorf("%d characters", len([]rune(got)))
	}

	if got := clean("\x1b]0;title\x07a\tb\x00\x1b[1;31mc  "); got != "a bc" {
		t.Errorf("%q", got)
	}
}
