package clamav

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// unscannableWarning ends the line clamdscan prints for a socket, a FIFO or a
// device. It skips such a file, as it should, but counts it as an error and
// exits 2, as it does when a scan fails.
const unscannableWarning = ": Not supported file type"

// scanError tells why a clamdscan run that exited with code did not scan all it
// was given; nil when it did. Files that cannot be scanned do not count:
// programs that hosting accounts run keep sockets in their home folder (PM2
// does, for one). clamdscan exits 1 whenever it found a virus, errors or not,
// so such a run may have stopped early too. Pass all output as stdout when
// stdout and stderr are one stream.
func scanError(code int, stdout, stderr []byte) error {
	if code == 0 {
		return nil
	}

	output := readOutput(stdout, stderr)

	// Without a count, only a run that found a virus had no error.
	if output.sign == "" && (code == 1 || code == 2 && output.errors > 0) && output.errors == output.unscannable {
		return nil
	}

	return errors.New(cmp.Or(output.sign, fmt.Sprintf("clamdscan ended with exit status %d", code)))
}

// scanOutput is what clamdscan's output says about the errors of a run.
type scanOutput struct {
	// errors is how many errors the run's summary counts.
	errors int
	// unscannable is how many files it skipped that cannot be scanned.
	unscannable int
	// sign is the first sign of any other error, "" without one.
	sign string
}

// readOutput reads clamdscan's output.
//
// Every error clamdscan counts, other than for a file that cannot be scanned,
// prints its own sign: an ERROR: line (such as a lost connection to clamd), a
// file clamd could not scan (a line ending in " ERROR"), or a file clamdscan
// could not open, to scan or to quarantine it. A walk that stopped early prints
// one too, though clamdscan counts no error for it: when clamd hangs up without
// a reply, as it does when it stops or restarts mid-scan, clamdscan leaves every
// file it had not reached unscanned, and only libclamav, which walks the
// folders, says so, in a "LibClamAV Error:" line. libclamav prints such a line
// only for a failure; its warnings, which a clean scan prints as well, are no
// sign. A file name may hold a line break and so add lines, but it cannot remove
// a sign, which comes before the name or after it in clamdscan's message; added
// lines can only add a sign or make the count disagree, which fails the run too.
func readOutput(stdout, stderr []byte) scanOutput {
	var (
		output scanOutput
		// aborted is the sign of libclamav, which says less than others.
		aborted string
	)

	skipped := map[string]bool{}

	for stream, content := range [][]byte{stdout, stderr} {
		lines := bufio.NewScanner(bytes.NewReader(content))
		lines.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for lines.Scan() {
			line := strings.TrimSuffix(lines.Text(), "\r")

			switch {
			case strings.HasPrefix(line, "ERROR:"):
				output.sign = cmp.Or(output.sign, strings.TrimSpace(strings.TrimPrefix(line, "ERROR:")), line)
			case strings.HasSuffix(line, " ERROR"),
				strings.HasSuffix(line, ": Failed to open file"),
				strings.Contains(line, "for safe quarantine action"):
				output.sign = cmp.Or(output.sign, line)
			case strings.HasPrefix(line, "LibClamAV Error:"):
				aborted = cmp.Or(aborted, line)
			case strings.HasPrefix(line, "WARNING: ") && strings.HasSuffix(line, unscannableWarning):
				skipped[strings.TrimSuffix(strings.TrimPrefix(line, "WARNING: "), unscannableWarning)] = true
			case stream == 0 && strings.HasPrefix(line, "Total errors:"):
				// The summary is printed last, so the last count is the run's.
				count, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Total errors:")))
				if err != nil {
					output.sign = cmp.Or(output.sign, line)
				}

				output.errors = count
			}
		}

		if err := lines.Err(); err != nil {
			output.sign = cmp.Or(output.sign, "read clamdscan's output: "+err.Error())
		}
	}

	output.sign = cmp.Or(output.sign, aborted)
	output.unscannable = len(skipped)

	return output
}
