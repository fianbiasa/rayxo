package certrestore

import (
	"fmt"
	"io"
	"os"
)

// Command is the rayxo command setup.sh --restore-system runs, followed by
// the server's hostname and the folder the backup was unpacked in.
const Command = "restore-certificates"

// Main puts the certificates back and exits as a program does.
func Main(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: rayxo "+Command+" <hostname> <folder>")

		return 2
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "rayxo "+Command+" must run as root")

		return 1
	}

	report, err := Restore(DefaultConfig(), args[1], args[0])

	write(os.Stdout, report)

	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}

// write tells what happened for setup.sh to read: a line per word, with why
// a certificate was left out. The details of an error go to stderr.
func write(out io.Writer, report Report) {
	fmt.Fprintf(out, "restored %d\nkept %d\n", len(report.Restored), len(report.Kept))

	if !report.LetsEncrypt {
		fmt.Fprintln(out, "no-letsencrypt")
	}

	for _, skipped := range report.Skipped {
		fmt.Fprintf(out, "skipped %s %s\n", skipped.Name, skipped.Reason)

		if skipped.Err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", skipped.Name, skipped.Err)
		}
	}
}
