package clamav

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// ScanCommand is the rayxo command that the scheduled scan unit runs: rayxo
// clamav-scan, followed by clamdscan's arguments. It belongs to rayxo rather
// than rayxod because every older rayxo refuses a command it does not know,
// so after a downgrade the scan only fails; an older rayxod would start a
// second agent on the agent's socket instead.
const ScanCommand = "clamav-scan"

// rayxoProgram is the rayxo command of the active release.
const rayxoProgram = "/usr/local/rayxo/bin/rayxo"

// unscannableWarning ends the line clamdscan prints for a socket, a FIFO or a
// device. It skips such a file, as it should, but counts it as an error and
// exits 2, as it does when a scan fails.
const unscannableWarning = ": Not supported file type"

// ScanMain runs clamdscan with args, passing its output through, and exits as
// clamdscan did, except that a run whose only errors are unscannable files
// counts as clean. Programs that hosting accounts run keep sockets in their
// home folder (PM2 does, for one), and every scan would fail over them.
func ScanMain(args []string) int {
	return runScan(context.Background(), clamdscanProgram, args, os.Stdout, os.Stderr)
}

func runScan(ctx context.Context, program string, args []string, stdout, stderr io.Writer) int {
	var out, errOut bytes.Buffer

	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdout = io.MultiWriter(stdout, &out)
	cmd.Stderr = io.MultiWriter(stderr, &errOut)

	code := 0

	var exitErr *exec.ExitError

	switch err := cmd.Run(); {
	case err == nil:
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
		code = exitErr.ExitCode()
	default:
		// The agent shows the admin a scan's first ERROR: line.
		fmt.Fprintf(stderr, "ERROR: %s: %v\n", program, err)

		return 2
	}

	// clamdscan exits 1 whenever it found a virus, errors or not, so a run
	// that exits 2 found none: it is clean once its errors are excused.
	if code == 2 {
		if skipped, only := onlyUnscannable(out.Bytes(), errOut.Bytes()); only {
			fmt.Fprintf(stdout, "RAYXO: the scan counts as clean; its only errors were files that cannot be scanned (sockets, FIFOs or devices): %d\n", skipped)

			return 0
		}
	}

	return code
}

// onlyUnscannable reports how many unscannable files a clamdscan run that
// exited 2 skipped, and whether they were every error it counted. The run's
// summary is read from stdout; pass all output there when stdout and stderr
// are one stream.
//
// Every other error clamdscan counts prints its own sign, which keeps the run
// failed: an ERROR: line (such as a lost connection to clamd), a file clamd
// could not scan (a line ending in " ERROR"), or a file clamdscan could not
// open, to scan or to quarantine it. A walk that stopped early keeps it failed
// too, though clamdscan counts no error for it: when clamd hangs up without a
// reply, as it does when it stops or restarts mid-scan, clamdscan leaves every
// file it had not reached unscanned, and only libclamav, which walks the
// folders, says so, in a "LibClamAV Error:" line. libclamav prints such a
// line only for a failure; its warnings, which a clean scan prints as well,
// are no sign. A file name may hold a line break and so add lines, but it
// cannot remove a sign, which comes before the name or after it in
// clamdscan's message; added lines can only add a sign or make the count
// disagree, which keeps the run failed too.
func onlyUnscannable(stdout, stderr []byte) (int, bool) {
	total, failed := -1, false
	skipped := map[string]bool{}

	for stream, output := range [][]byte{stdout, stderr} {
		lines := bufio.NewScanner(bytes.NewReader(output))
		lines.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for lines.Scan() {
			line := strings.TrimSuffix(lines.Text(), "\r")

			switch {
			case strings.HasPrefix(line, "ERROR:"),
				strings.HasPrefix(line, "LibClamAV Error:"),
				strings.HasSuffix(line, " ERROR"),
				strings.HasSuffix(line, ": Failed to open file"),
				strings.Contains(line, "for safe quarantine action"):
				failed = true
			case strings.HasPrefix(line, "WARNING: ") && strings.HasSuffix(line, unscannableWarning):
				skipped[strings.TrimSuffix(strings.TrimPrefix(line, "WARNING: "), unscannableWarning)] = true
			case stream == 0 && strings.HasPrefix(line, "Total errors:"):
				// The summary is printed last, so the last count is the run's.
				count, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Total errors:")))
				failed = failed || err != nil
				total = count
			}
		}

		failed = failed || lines.Err() != nil
	}

	return len(skipped), !failed && total > 0 && total == len(skipped)
}
