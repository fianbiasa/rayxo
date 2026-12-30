package clamav

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ScanCommand is the rayxo command that the scheduled scan unit runs: rayxo
// clamav-scan, followed by its own options, those for clamdscan and the folder
// that holds the home folders. It belongs to rayxo rather than rayxod because every older
// rayxo refuses a command it does not know, so after a downgrade the scan only
// fails; an older rayxod would start a second agent on the agent's socket
// instead.
const ScanCommand = "clamav-scan"

// rayxoProgram is the rayxo command of the active release.
const rayxoProgram = "/usr/local/rayxo/bin/rayxo"

// The scan's own options; every other is clamdscan's.
const (
	// recordOption names the file that the scan keeps its record in.
	recordOption = "--record="
	// retryOption says how long after the others the home folders are scanned
	// again whose scan stopped with an error, such as while clamd restarts.
	retryOption = "--retry-after="
)

const (
	// maxSession is how many files clamd is given in one session. clamd
	// numbers them and answers "<number>: fd[<descriptor>]: OK"; it then takes
	// the length of an answer of 21 bytes for its own error code 21, a
	// timeout, and hangs up without a word (scanfd in clamd/scanner.c, at least
	// from ClamAV 1.0 to 1.5). That is the length from file 1,000,000 on, as
	// soon as clamd happens to have 100 or more files open. Accounts go on
	// adding files while a scan runs, so this stays far below.
	maxSession = 500_000

	// maxArguments is how many bytes of paths one clamdscan is given.
	maxArguments = 256 << 10
)

// scanRecord is what the scheduled scan writes down while it runs and when it
// is done.
type scanRecord struct {
	// StartedAt and FinishedAt are Unix seconds; 0 while it runs.
	StartedAt  int64 `json:"started_at"`
	FinishedAt int64 `json:"finished_at"`
	// Retrying: some home folders wait for their second try.
	Retrying bool `json:"retrying"`
	// Accounts is how many home folders there are, and Done how many of them
	// were scanned.
	Accounts int           `json:"accounts"`
	Done     int           `json:"done"`
	Infected int           `json:"infected"`
	Failed   []scanFailure `json:"failed"`
}

// scanFailure is a home folder that was not scanned to its end.
type scanFailure struct {
	Account string `json:"account"`
	Error   string `json:"error"`
}

// homeScan scans every home folder on its own, so that one that cannot be
// scanned does not keep the others from it.
type homeScan struct {
	program string
	options []string // clamdscan's
	home    string
	record  string // where to write the record; "" for nowhere

	maxSession     int
	retryDelay     time.Duration
	stdout, stderr io.Writer
}

// ScanMain scans the home folders, passing clamdscan's output through. It
// exits with clamdscan's codes: 0 when all is clean, 1 when there were
// infected files and 2 when a home folder was not scanned to its end.
func ScanMain(args []string) int {
	scan := homeScan{program: clamdscanProgram, maxSession: maxSession, stdout: os.Stdout, stderr: os.Stderr}
	folders := 0

	var retryErr error

	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, recordOption):
			scan.record = strings.TrimPrefix(arg, recordOption)
		case strings.HasPrefix(arg, retryOption):
			scan.retryDelay, retryErr = time.ParseDuration(strings.TrimPrefix(arg, retryOption))
		case strings.HasPrefix(arg, "-"):
			scan.options = append(scan.options, arg)
		default:
			scan.home = arg
			folders++
		}
	}

	if folders != 1 || retryErr != nil {
		fmt.Fprintln(os.Stderr, "usage: rayxo "+ScanCommand+" [--record=file] [--retry-after=15m] [clamdscan's options] /home")

		return 2
	}

	return scan.run(context.Background())
}

func (s homeScan) run(ctx context.Context) int {
	options, cleanup, err := withoutDepthLimit(s.options)
	if err != nil {
		fmt.Fprintf(s.stderr, "ERROR: %v\n", err)

		return 2
	}
	defer cleanup()

	s.options = options

	entries, err := os.ReadDir(s.home)
	if err != nil {
		fmt.Fprintf(s.stderr, "ERROR: %v\n", err)

		return 2
	}

	var names []string

	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink == 0 {
			names = append(names, entry.Name())
		}
	}

	record := scanRecord{StartedAt: time.Now().Unix(), Accounts: len(names)}
	s.scanAll(ctx, names, &record)

	if len(record.Failed) > 0 {
		names = nil
		for _, failure := range record.Failed {
			names = append(names, failure.Account)
		}

		fmt.Fprintf(s.stdout, "RAYXO: not scanned to the end, trying again in %s: %s\n", s.retryDelay, strings.Join(names, ", "))

		record.Retrying = true
		s.save(record)

		select {
		case <-ctx.Done():
			return 2
		case <-time.After(s.retryDelay):
		}

		record.Retrying, record.Failed = false, nil
		s.scanAll(ctx, names, &record)
	}

	record.FinishedAt = time.Now().Unix()
	s.save(record)

	fmt.Fprintf(s.stdout, "RAYXO: scanned %d of %d home folders, infected files: %d\n", record.Done, record.Accounts, record.Infected)

	switch {
	case len(record.Failed) > 0:
		return 2
	case record.Infected > 0:
		return 1
	}

	return 0
}

// scanAll scans the home folders names one after the other and adds how that
// went to record.
func (s homeScan) scanAll(ctx context.Context, names []string, record *scanRecord) {
	for _, name := range names {
		s.save(*record)

		infected := 0
		err := scanPath(filepath.Join(s.home, name), s.maxSession, func(paths []string) error {
			var out, errOut bytes.Buffer

			cmd := exec.CommandContext(ctx, s.program, slices.Concat(s.options, paths)...)
			cmd.Stdout = io.MultiWriter(s.stdout, &out)
			cmd.Stderr = io.MultiWriter(s.stderr, &errOut)

			code := 0

			var exitErr *exec.ExitError

			switch err := cmd.Run(); {
			case err == nil:
			case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
				code = exitErr.ExitCode()
			default:
				return err
			}

			infected += summaryCount(out.Bytes(), "Infected files:")

			return scanError(code, out.Bytes(), errOut.Bytes())
		})

		record.Infected += infected

		if err != nil {
			fmt.Fprintf(s.stdout, "RAYXO: %s was not scanned to the end: %v\n", name, err)

			record.Failed = append(record.Failed, scanFailure{Account: name, Error: err.Error()})

			continue
		}

		record.Done++
	}
}

// save writes the record. The scan goes on without it, as finding viruses
// matters more than telling how far it is.
func (s homeScan) save(record scanRecord) {
	if s.record == "" {
		return
	}

	content, err := json.Marshal(record)
	if err == nil {
		err = writeFile(s.record, content, 0o600)
	}

	if err != nil {
		fmt.Fprintf(s.stderr, "WARNING: %v\n", err)
	}
}

// readRecord reads the record of the scheduled scan.
func readRecord(path string) (scanRecord, error) {
	var record scanRecord

	content, err := os.ReadFile(path)
	if err != nil {
		return record, err
	}

	return record, json.Unmarshal(content, &record)
}

// scanPath has run scan all of path, a few paths at a time, in sessions of at
// most limit files each. It goes on after an error and returns the first.
func scanPath(path string, limit int, run func(paths []string) error) error {
	var first error

	// clamdscan opens a session for every path it is given.
	for paths := range batches(sessions(path, limit)) {
		if err := run(paths); err != nil && first == nil {
			first = err
		}
	}

	return first
}

// sessions divides path into parts of at most limit files: only path when it
// has no more, else the folders in it that have no more, and one by one the
// files beside a folder that was divided. Like clamdscan it follows no
// symbolic links. What cannot be read counts as nothing; clamdscan reports it.
func sessions(path string, limit int) []string {
	var (
		parts []string
		count func(dir string) (files int, divided bool)
	)

	count = func(dir string) (int, bool) {
		entries, _ := os.ReadDir(dir)
		total := 0
		done := map[string]bool{}

		for _, entry := range entries {
			switch {
			case entry.Type()&fs.ModeSymlink != 0:
			case entry.IsDir():
				files, divided := count(filepath.Join(dir, entry.Name()))
				if divided {
					done[entry.Name()] = true
				}

				total += files
			default:
				total++
			}
		}

		if total <= limit && len(done) == 0 {
			return total, false
		}

		for _, entry := range entries {
			if entry.Type()&fs.ModeSymlink == 0 && !done[entry.Name()] {
				parts = append(parts, filepath.Join(dir, entry.Name()))
			}
		}

		return 0, true
	}

	if _, divided := count(path); !divided {
		return []string{path}
	}

	return parts
}

// batches yields paths in groups that fit on a command line.
func batches(paths []string) func(yield func([]string) bool) {
	return func(yield func([]string) bool) {
		start, size := 0, 0

		for index, path := range paths {
			// The kernel counts the zero byte after the path and a pointer to
			// it as well.
			length := len(path) + 9

			if size += length; size > maxArguments && index > start {
				if !yield(paths[start:index]) {
					return
				}

				start, size = index, length
			}
		}

		if start < len(paths) {
			yield(paths[start:])
		}
	}
}

// withoutDepthLimit returns clamdscan's options with a configuration that is
// clamd's own except that clamdscan enters folders at any depth. By default it
// leaves out, with only a warning, all that is more than 15 folders deep. The
// setting is clamdscan's alone: clamd is given open files and walks no folders.
// cleanup removes the configuration.
func withoutDepthLimit(options []string) (changed []string, cleanup func(), err error) {
	const option = "--config-file="

	config := clamdConfig

	for _, arg := range options {
		if value, found := strings.CutPrefix(arg, option); found {
			config = value
		} else {
			changed = append(changed, arg)
		}
	}

	content, err := os.ReadFile(config)
	if err != nil {
		return nil, nil, err
	}

	file, err := os.CreateTemp("", "rayxo-clamdscan-*.conf")
	if err != nil {
		return nil, nil, err
	}

	cleanup = func() { _ = os.Remove(file.Name()) }

	// ClamAV takes the first value of a setting. 0 is no limit.
	_, err = file.Write(append([]byte("MaxDirectoryRecursion 0\n"), content...))
	if err = errors.Join(err, file.Close()); err != nil {
		cleanup()

		return nil, nil, err
	}

	return append(changed, option+file.Name()), cleanup, nil
}

// summaryCount reads a count such as "Infected files: 2" from the summary at
// the end of clamdscan's output; 0 without one.
func summaryCount(stdout []byte, name string) int {
	count := 0

	// A file name may hold a line break and so forge a line, but the summary
	// comes last.
	for line := range strings.Lines(string(stdout)) {
		if value, found := strings.CutPrefix(line, name); found {
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				count = n
			}
		}
	}

	return count
}
