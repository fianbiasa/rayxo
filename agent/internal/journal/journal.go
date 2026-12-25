// Package journal reads the systemd journal in pieces: each read starts
// where the previous one stopped, by the cursor the caller kept.
package journal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"rayxo/agent/internal/runner"
)

const program = "/usr/bin/journalctl"

// cursorPattern matches the cursors journalctl gives.
var cursorPattern = regexp.MustCompile(`^s=[0-9a-f]{32};i=[0-9a-f]{1,16};b=[0-9a-f]{32};m=[0-9a-f]{1,16};t=[0-9a-f]{1,16};x=[0-9a-f]{1,16}$`)

// ValidateCursor returns an error unless cursor is empty or looks like one
// journalctl gave.
func ValidateCursor(cursor string) error {
	if cursor != "" && !cursorPattern.MatchString(cursor) {
		return errors.New("not a cursor of the journal")
	}

	return nil
}

// Query says which entries to read.
type Query struct {
	// Matches are the entries wanted: each group is fields that all apply
	// (FIELD=value), and an entry of any group counts. Only fields that
	// start with an underscore are filled in by the journal itself; every
	// user can write entries with the others.
	Matches [][]string
	// After is the cursor of the last entry read before; empty for a first
	// read.
	After string
	// Since is where a first read starts.
	Since time.Time
	// Lines is how many entries one read returns at most, the oldest first.
	Lines int
}

// Entry is one entry of the journal.
type Entry struct {
	Time time.Time
	// Identifier is the name the program gave itself, such as
	// postfix/smtpd.
	Identifier string
	Message    string
}

// Page is the entries of one read.
type Page struct {
	Entries []Entry
	// Cursor is where the next read starts: the last entry's, or the one
	// this read started from when there was nothing new.
	Cursor string
	// Complete is false when there may be more entries by now.
	Complete bool
}

// Reader reads the journal.
type Reader struct {
	// Run runs a program and returns its output; nil uses runner.RunInput.
	Run func(ctx context.Context, input []byte, program string, args ...string) ([]byte, error)
}

// Read returns the entries of query. Entries that are not text are left
// out.
func (r Reader) Read(ctx context.Context, query Query) (Page, error) {
	if err := ValidateCursor(query.After); err != nil {
		return Page{}, err
	}

	if len(query.Matches) == 0 || query.Lines < 1 {
		return Page{}, errors.New("a read of the journal needs matches and a number of lines")
	}

	run := r.Run
	if run == nil {
		run = runner.RunInput
	}

	args := []string{
		"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE,SYSLOG_IDENTIFIER",
		"--lines=+" + strconv.Itoa(query.Lines),
	}

	if query.After != "" {
		args = append(args, "--after-cursor="+query.After)
	} else {
		args = append(args, "--since=@"+strconv.FormatInt(query.Since.Unix(), 10))
	}

	for i, group := range query.Matches {
		if i > 0 {
			args = append(args, "+")
		}

		args = append(args, group...)
	}

	output, err := run(ctx, nil, program, args...)
	if err != nil {
		return Page{}, err
	}

	return parse(output, query)
}

// line is an entry as journalctl prints it. A message that is not text is
// a list of numbers, and one that is too long is null.
type line struct {
	Cursor     string          `json:"__CURSOR"`
	Time       string          `json:"__REALTIME_TIMESTAMP"`
	Identifier json.RawMessage `json:"SYSLOG_IDENTIFIER"`
	Message    json.RawMessage `json:"MESSAGE"`
}

func parse(output []byte, query Query) (Page, error) {
	page := Page{Cursor: query.After}
	read := 0

	for raw := range bytes.Lines(output) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}

		var entry line
		if err := json.Unmarshal(raw, &entry); err != nil {
			return Page{}, fmt.Errorf("unreadable journal output: %w", err)
		}

		read++
		page.Cursor = entry.Cursor

		micros, err := strconv.ParseInt(entry.Time, 10, 64)
		if err != nil {
			continue
		}

		var message, identifier *string
		if json.Unmarshal(entry.Message, &message) != nil || json.Unmarshal(entry.Identifier, &identifier) != nil || message == nil || identifier == nil {
			continue
		}

		page.Entries = append(page.Entries, Entry{Time: time.UnixMicro(micros), Identifier: *identifier, Message: *message})
	}

	if err := ValidateCursor(page.Cursor); err != nil {
		return Page{}, err
	}

	page.Complete = read < query.Lines

	return page, nil
}
