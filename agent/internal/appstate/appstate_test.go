package appstate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReadSaysHowAnAppIsDoing(t *testing.T) {
	now := time.Unix(1_766_800_000, 0)

	for name, tc := range map[string]struct {
		show string
		want State
	}{
		"up for a while": {
			"ActiveState=active\nSubState=running\nNRestarts=0\nActiveEnterTimestamp=@1766700000\n",
			State{Running: true, State: Running},
		},
		"restarted long ago": {
			"ActiveState=active\nSubState=running\nNRestarts=7\nActiveEnterTimestamp=@1766799990\n",
			State{Running: true, State: Running},
		},
		"just started": {
			"ActiveState=active\nSubState=running\nNRestarts=0\nActiveEnterTimestamp=@1766799999\n",
			State{Running: true, State: Starting},
		},
		"started again a moment ago": {
			"ActiveState=active\nSubState=running\nNRestarts=3\nActiveEnterTimestamp=@1766799999\n",
			State{Running: true, State: Restarting, Message: "Error: Cannot find module 'express'"},
		},
		"waiting to be started again for the first time": {
			"ActiveState=activating\nSubState=auto-restart\nNRestarts=0\nActiveEnterTimestamp=@1766799999\n",
			State{State: Restarting, Message: "Error: Cannot find module 'express'"},
		},
		"being started": {
			"ActiveState=activating\nSubState=start-pre\nNRestarts=0\nActiveEnterTimestamp=\n",
			State{State: Starting},
		},
		"ended without an error": {
			"ActiveState=inactive\nSubState=dead\nNRestarts=0\nActiveEnterTimestamp=@1766700000\n",
			State{State: Stopped, Message: "Error: Cannot find module 'express'"},
		},
		"given up on": {
			"ActiveState=failed\nSubState=failed\nNRestarts=5\nActiveEnterTimestamp=@1766799999\n",
			State{State: Stopped, Message: "Error: Cannot find module 'express'"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string

			run := func(_ context.Context, program string, args ...string) ([]byte, error) {
				calls = append(calls, program+" "+strings.Join(args, " "))

				if program == journalctlProgram {
					return []byte("Error: Cannot find module 'express'\n"), nil
				}

				return []byte(tc.show), nil
			}

			got, err := Read(context.Background(), run, "rayxo-nodeapp-example.com.service", now)
			if err != nil || got != tc.want {
				t.Fatalf("Read = %+v, %v; want %+v", got, err, tc.want)
			}

			// The journal is only read for what it is needed for.
			if read := len(calls) > 1; read != (tc.want.Message != "") {
				t.Errorf("ran %v", calls)
			}
		})
	}
}

func TestReadFailsWhenSystemdDoesNotAnswer(t *testing.T) {
	run := func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("no bus") }

	if _, err := Read(context.Background(), run, "x.service", time.Now()); err == nil {
		t.Fatal("Read = nil, want an error")
	}
}

func TestReadSaysSoWithoutTheJournal(t *testing.T) {
	run := func(_ context.Context, program string, _ ...string) ([]byte, error) {
		if program == journalctlProgram {
			return nil, errors.New("no journal")
		}

		return []byte("ActiveState=failed\n"), nil
	}

	if got, err := Read(context.Background(), run, "x.service", time.Now()); err != nil || got != (State{State: Stopped}) {
		t.Fatalf("Read = %+v, %v", got, err)
	}
}

const missingModule = `Started rayxo-nodeapp-example.com.service - Node.js app example.com of budi (rayxo).
node:internal/modules/cjs/loader:1386
  throw err;
  ^

Error: Cannot find module '/home/budi/domains/example.com/public_html/server.js'
    at Function._resolveFilename (node:internal/modules/cjs/loader:1383:15)
    at node:internal/main/run_main_module:36:49 {
  code: 'MODULE_NOT_FOUND',
  requireStack: []
}

Node.js v22.12.0
rayxo-nodeapp-example.com.service: Main process exited, code=exited, status=1/FAILURE
rayxo-nodeapp-example.com.service: Failed with result 'exit-code'.
rayxo-nodeapp-example.com.service: Scheduled restart job, restart counter is at 12.
`

func TestMessageOfANodeApp(t *testing.T) {
	for name, tc := range map[string]struct{ journal, want string }{
		"a missing module": {missingModule, "Error: Cannot find module '/home/budi/domains/example.com/public_html/server.js'"},
		"an error with a code and properties": {
			"node:events:485\n      throw er; // Unhandled 'error' event\n      ^\n\nError [ERR_SERVER_NOT_RUNNING]: Server is not running. {\n  code: 'X'\n}\n\nNode.js v22.12.0\n",
			"Error [ERR_SERVER_NOT_RUNNING]: Server is not running.",
		},
		"an error of a file": {
			"/home/budi/domains/example.com/public_html/app.js:3\nconst a = ;\n          ^\n\nSyntaxError: Unexpected token ';'\n    at wrapSafe (node:internal/modules/cjs/loader:1662:18)\n\nNode.js v22.12.0\n",
			"SyntaxError: Unexpected token ';'",
		},
		"its own words":       {"Connecting…\nDATABASE_URL is not set\n", "DATABASE_URL is not set"},
		"killed":              {"Ready\nrayxo-nodeapp-example.com.service: A process of this unit has been killed by the OOM killer.\nrayxo-nodeapp-example.com.service: Failed with result 'oom-kill'.\n", "A process of this unit has been killed by the OOM killer."},
		"a database error":    {"error: relation \"users\" does not exist\n    at Parser.parse (x.js:1:1) {\n  code: '42P01'\n}\n", "error: relation \"users\" does not exist"},
		"an earlier start":    {missingModule + "Started rayxo-nodeapp-example.com.service - Node.js app example.com of budi (rayxo).\nDATABASE_URL is not set\n", "DATABASE_URL is not set"},
		"a start so far mute": {missingModule + "Started rayxo-nodeapp-example.com.service - Node.js app example.com of budi (rayxo).\n", "Error: Cannot find module '/home/budi/domains/example.com/public_html/server.js'"},
		"nothing":             {"-- No entries --\n", ""},
		"control codes":       {"\x1b[31mfailed\x1b[0m\n", "[31mfailed[0m"},
		"a very long line":    {strings.Repeat("é", 400), strings.Repeat("é", 300) + "…"},
	} {
		if got := Message(tc.journal); got != tc.want {
			t.Errorf("%s: Message = %q, want %q", name, got, tc.want)
		}
	}
}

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

func TestMessageOfAPythonApp(t *testing.T) {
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
		if got := Message(tc.journal); got != tc.want {
			t.Errorf("%s: Message = %q, want %q", tc.name, got, tc.want)
		}
	}
}
