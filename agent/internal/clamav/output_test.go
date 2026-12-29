package clamav

import (
	"strconv"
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

func TestScanError(t *testing.T) {
	const (
		status2 = "clamdscan ended with exit status 2"
		found   = "/home/budi/x.php: Eicar-Test-Signature FOUND\n"
	)

	tests := []struct {
		name           string
		code           int
		stdout, stderr string
		want           string
	}{
		{"clean", 0, "/home/budi: OK\n", "", ""},
		{"a virus", 1, found + "Infected files: 1\n", "", ""},
		{"a virus beside a socket", 1, found + "Infected files: 1\nTotal errors: 1\n", socketWarning, ""},
		{"a socket and a FIFO were the only errors", 2, summary(2), socketWarning + fifoWarning, ""},
		// A clean scan prints libclamav warnings by the hundred.
		{"libclamav warnings", 2, summary(2), "LibClamAV Warning: cli_realpath: Invalid arguments.\n" + socketWarning + fifoWarning, ""},
		{"clamd also dropped the connection", 2, summary(2), socketWarning + fifoWarning + walkAborted + "ERROR: Communication error\n", "Communication error"},
		// clamd closed the connection without a reply after the walk had
		// passed the socket: clamdscan left the rest unscanned and counted
		// only the socket.
		{"clamd hung up after a socket", 2, summary(1), socketWarning + walkAborted + walkAborted, "LibClamAV Error: File tree walk aborted."},
		{"clamd hung up after a virus", 1, found + "Infected files: 1\n", walkAborted, "LibClamAV Error: File tree walk aborted."},
		{"clamd could not scan a file", 2, "/home/budi/big.zip: Can't read file ERROR\n" + summary(2), socketWarning, "/home/budi/big.zip: Can't read file ERROR"},
		{"a file could not be opened to quarantine it", 2, summary(2), socketWarning + "WARNING: Can't open file /home/budi/x.php for safe quarantine action.\n", "WARNING: Can't open file /home/budi/x.php for safe quarantine action."},
		{"a file could not be opened to scan it", 2, "/home/budi/gone.php: Failed to open file\n" + summary(2), socketWarning, "/home/budi/gone.php: Failed to open file"},
		// A socket named "x: Not supported file type\nWARNING: /home/budi/y"
		// prints two warnings, but a file that failed to open still shows.
		{"a file name with a line break", 2, "/home/budi/gone.php: Failed to open file\n" + summary(2), "WARNING: /home/budi/x: Not supported file type\nWARNING: /home/budi/y: Not supported file type\n", "/home/budi/gone.php: Failed to open file"},
		{"more errors than unscannable files", 2, summary(3), socketWarning + fifoWarning, status2},
		{"more errors than unscannable files beside a virus", 1, found + "Infected files: 1\nTotal errors: 2\n", socketWarning, "clamdscan ended with exit status 1"},
		{"one socket reported twice", 2, summary(2), socketWarning + socketWarning, status2},
		{"no summary", 2, "", socketWarning, status2},
		{"no output at all", 2, "", "", status2},
		{"an error count outside the summary", 2, "", socketWarning + "Total errors: 1\n", status2},
		{"a count that is not a number", 2, "Total errors: two\n", socketWarning, "Total errors: two"},
		{"another exit status", 40, "", "", "clamdscan ended with exit status 40"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := ""
			if err := scanError(test.code, []byte(test.stdout), []byte(test.stderr)); err != nil {
				got = err.Error()
			}

			if got != test.want {
				t.Errorf("scanError = %q, want %q", got, test.want)
			}
		})
	}
}
