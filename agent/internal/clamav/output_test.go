package clamav

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// What clamdscan prints on stderr for a socket and a FIFO it skips, and for
// each folder it leaves when its walk stops early.
const (
	socketWarning = "WARNING: /home/budi/.pm2/rpc.sock: Not supported file type\n"
	fifoWarning   = "WARNING: /home/budi/app/queue.fifo: Not supported file type\n"
	walkAborted   = "LibClamAV Error: File tree walk aborted.\n"
)

// summary is the end of clamdscan's stdout for a run that counted errors.
func summary(errors int) string {
	return "\n----------- SCAN SUMMARY -----------\nInfected files: 0\nTotal errors: " + strconv.Itoa(errors) +
		"\nTime: 2475.083 sec (41 m 15 s)\nStart Date: 2026:12:12 03:39:01\nEnd Date:   2026:12:12 04:20:16\n"
}

func TestOnlyUnscannable(t *testing.T) {
	tests := []struct {
		name           string
		stdout, stderr string
		skipped        int
		only           bool
	}{
		{"a socket and a FIFO were the only errors", summary(2), socketWarning + fifoWarning, 2, true},
		// A clean scan prints libclamav warnings by the hundred.
		{"libclamav warnings", summary(2), "LibClamAV Warning: cli_realpath: Invalid arguments.\n" + socketWarning + fifoWarning, 2, true},
		{"clamd also dropped the connection", summary(2), socketWarning + fifoWarning + "ERROR: Communication error\n", 2, false},
		// clamd closed the connection without a reply after the walk had
		// passed the socket: clamdscan left the rest unscanned and counted
		// only the socket.
		{"clamd hung up after a socket", summary(1), socketWarning + walkAborted + walkAborted, 1, false},
		{"clamd could not scan a file", "/home/budi/big.zip: Can't read file ERROR\n" + summary(2), socketWarning, 1, false},
		{"a file could not be opened to quarantine it", summary(2), socketWarning + "WARNING: Can't open file /home/budi/x.php for safe quarantine action.\n", 1, false},
		{"a file could not be opened to scan it", "/home/budi/gone.php: Failed to open file\n" + summary(2), socketWarning, 1, false},
		// A socket named "x: Not supported file type\nWARNING: /home/budi/y"
		// prints two warnings, but a file that failed to open still shows.
		{"a file name with a line break", "/home/budi/gone.php: Failed to open file\n" + summary(2), "WARNING: /home/budi/x: Not supported file type\nWARNING: /home/budi/y: Not supported file type\n", 2, false},
		{"more errors than unscannable files", summary(3), socketWarning + fifoWarning, 2, false},
		{"one socket reported twice", summary(2), socketWarning + socketWarning, 1, false},
		{"no summary", "", socketWarning, 1, false},
		{"an error count outside the summary", "", socketWarning + "Total errors: 1\n", 1, false},
		{"a count that is not a number", "Total errors: two\n", socketWarning, 1, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			skipped, only := onlyUnscannable([]byte(test.stdout), []byte(test.stderr))
			if skipped != test.skipped || only != test.only {
				t.Errorf("onlyUnscannable = %d, %v; want %d, %v", skipped, only, test.skipped, test.only)
			}
		})
	}
}

func TestScanCommandCountsARunThatOnlySkippedSocketsAsClean(t *testing.T) {
	program, argsFile := fakeClamdscan(t, summary(2), socketWarning+fifoWarning, 2)
	args := []string{"--fdpass", "--multiscan", "--move=/var/lib/rayxo/clamav/quarantine/staging", "/home"}

	var stdout, stderr bytes.Buffer
	if code := runScan(context.Background(), program, args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}

	// clamdscan gets its arguments as they are, and its output reaches the
	// journal, where the agent reads the summary.
	if got, _ := os.ReadFile(argsFile); string(got) != strings.Join(args, "\n")+"\n" {
		t.Errorf("clamdscan got %q, want %q", got, args)
	}

	if !strings.Contains(stdout.String(), "Total errors: 2") || !strings.HasSuffix(stdout.String(), "RAYXO: the scan counts as clean; its only errors were files that cannot be scanned (sockets, FIFOs or devices): 2\n") {
		t.Errorf("stdout lacks the summary or the note:\n%s", stdout.String())
	}

	if stderr.String() != socketWarning+fifoWarning {
		t.Errorf("stderr = %q, want clamdscan's warnings", stderr.String())
	}
}

func TestScanCommandKeepsARealErrorFailed(t *testing.T) {
	tests := []struct {
		name, stdout, stderr string
	}{
		{"clamd dropped the connection", summary(2), socketWarning + fifoWarning + "ERROR: Communication error\n"},
		{"clamd hung up after a socket", summary(1), socketWarning + walkAborted + walkAborted},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			program, _ := fakeClamdscan(t, test.stdout, test.stderr, 2)

			var stdout, stderr bytes.Buffer
			if code := runScan(context.Background(), program, nil, &stdout, &stderr); code != 2 {
				t.Fatalf("exit code %d, want 2", code)
			}

			if strings.Contains(stdout.String(), "RAYXO:") {
				t.Errorf("a failed run got the clean note:\n%s", stdout.String())
			}
		})
	}
}

func TestScanCommandPassesCleanAndInfectedRunsThrough(t *testing.T) {
	for _, code := range []int{0, 1} {
		program, _ := fakeClamdscan(t, "/home: OK\n", "", code)

		if got := runScan(context.Background(), program, nil, &bytes.Buffer{}, &bytes.Buffer{}); got != code {
			t.Errorf("clamdscan exit %d: exit code %d", code, got)
		}
	}
}

func TestScanCommandFailsWhenClamdscanCannotStart(t *testing.T) {
	var stderr bytes.Buffer
	if code := runScan(context.Background(), filepath.Join(t.TempDir(), "clamdscan"), nil, &bytes.Buffer{}, &stderr); code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}

	// The agent shows the admin the first ERROR: line of the run.
	if !strings.HasPrefix(stderr.String(), "ERROR: ") {
		t.Errorf("stderr = %q, want an ERROR: line", stderr.String())
	}
}

// fakeClamdscan writes a program that prints stdout and stderr as clamdscan
// would, saves its arguments one per line in argsFile and exits with code.
func fakeClamdscan(t *testing.T, stdout, stderr string, code int) (program, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	program = filepath.Join(dir, "clamdscan")
	argsFile = filepath.Join(dir, "args")

	for name, content := range map[string]string{"stdout": stdout, "stderr": stderr} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > '" + argsFile + "'\n" +
		"cat '" + filepath.Join(dir, "stdout") + "'\n" +
		"cat '" + filepath.Join(dir, "stderr") + "' >&2\n" +
		"exit " + strconv.Itoa(code) + "\n"

	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	return program, argsFile
}
