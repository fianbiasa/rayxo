// Package appstate says how the service of a Node.js or Python app is doing
// right now, and what the app last printed when it is not running.
package appstate

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// How an app is doing.
const (
	// Running: it has been up for a while.
	Running = "running"
	// Starting: it was started moments ago, so it may still stop.
	Starting = "starting"
	// Restarting: it stopped with an error, and systemd starts it again, or
	// just did.
	Restarting = "restarting"
	// Stopped: it is not running and systemd leaves it so, such as after it
	// ended without an error or while its account is suspended.
	Stopped = "stopped"
)

const (
	systemctlProgram  = "/usr/bin/systemctl"
	journalctlProgram = "/usr/bin/journalctl"

	// settled is how long an app is up before it counts as running. An app
	// that cannot start stops well before, and systemd waits 2 seconds
	// before it starts it again.
	settled = 10 * time.Second
	// maxMessage bounds what is shown of the app's own output.
	maxMessage = 300
	// journalLines is how much of the app's journal its message is read from.
	journalLines = "200"
)

var (
	// linePrefix starts every line gunicorn logs ([time] [pid] [LEVEL]) and
	// systemd's lines about the service (its name).
	linePrefix = regexp.MustCompile(`^(\[[^\]]*\] \[[0-9]+\] \[[A-Z]+\]|rayxo-[a-z]+-[^ ]+\.service:) `)
	// exceptionLine is the line of a Python traceback or a Node.js stack
	// trace that says what went wrong, such as "ModuleNotFoundError: No
	// module named 'flask'" or "Error: Cannot find module 'express'".
	exceptionLine = regexp.MustCompile(`^(Uncaught )?([A-Za-z0-9_.]*(Error|Exception|Exit|Interrupt)( \[[A-Za-z0-9_]+\])?(: .*)?|error: .*)$`)
	// startedLine is systemd's line for each start of an app's service.
	startedLine = regexp.MustCompile(`^Started rayxo-[a-z]+-`)
)

// noise are parts of lines that say nothing about why an app stopped:
// gunicorn starting and stopping, what is around a traceback or a stack
// trace, and systemd's own lines about the service.
var noise = []string{
	"Starting gunicorn", "Listening at:", "Using worker:", "Booting worker", "Worker exiting",
	"Worker (pid:", "Shutting down: Master", "Reason: ", "Exception in worker process",
	"Traceback (most recent call last)", "Handling signal",
	"Main process exited", "Failed with result", "Scheduled restart job", "Start request repeated",
	"Started ", "Starting ", "Stopped ", "Stopping ", "Deactivated successfully", "Consumed ",
	"-- No entries --",
}

// stackTrace matches the lines Node.js prints around an error that are not
// indented: where it was thrown, "throw err;", the modules that asked for a
// missing one, the end of the error's properties and its own version.
var stackTrace = regexp.MustCompile(`^(node:[^ ]+:[0-9]+|/[^ ]+:[0-9]+|file://[^ ]+:[0-9]+|throw .*|\^+|\}|Require stack:|- /.*|Node\.js v[0-9.]+)$`)

// Run runs a program and returns what it printed.
type Run func(ctx context.Context, program string, args ...string) ([]byte, error)

// State is how an app is doing.
type State struct {
	Running bool   `json:"running"`
	State   string `json:"state"`
	// Message is the line of the app's own output that best says why it
	// stopped, or else the last one; empty while it runs or when it printed
	// nothing.
	Message string `json:"message"`
}

// Read says how the app that unit runs is doing at now.
func Read(ctx context.Context, run Run, unit string, now time.Time) (State, error) {
	out, err := run(ctx, systemctlProgram, "show", "--timestamp=unix",
		"--property=ActiveState,SubState,NRestarts,ActiveEnterTimestamp", unit)
	if err != nil {
		return State{}, fmt.Errorf("systemctl show %s: %w", unit, err)
	}

	state := of(string(out), now)

	if state.State == Restarting || state.State == Stopped {
		state.Message = lastMessage(ctx, run, unit)
	}

	return state, nil
}

// of reads the state from what systemctl show printed.
func of(properties string, now time.Time) State {
	var active, sub string

	var restarts int

	var since time.Time

	for line := range strings.Lines(properties) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")

		switch key {
		case "ActiveState":
			active = value
		case "SubState":
			sub = value
		case "NRestarts":
			restarts, _ = strconv.Atoi(value)
		case "ActiveEnterTimestamp":
			if seconds, err := strconv.ParseInt(strings.TrimPrefix(value, "@"), 10, 64); err == nil {
				since = time.Unix(seconds, 0)
			}
		}
	}

	switch {
	case active == "active" && now.Sub(since) >= settled:
		return State{Running: true, State: Running}
	case active == "active" && restarts > 0:
		return State{Running: true, State: Restarting}
	case active == "active":
		return State{Running: true, State: Starting}
	case sub == "auto-restart" || (active == "activating" && restarts > 0):
		return State{State: Restarting}
	case active == "activating", active == "reloading":
		return State{State: Starting}
	default:
		return State{State: Stopped}
	}
}

func lastMessage(ctx context.Context, run Run, unit string) string {
	out, err := run(ctx, journalctlProgram, "--unit="+unit, "--no-pager", "--output=cat", "--lines="+journalLines)
	if err != nil {
		slog.Warn("could not read the journal of an app", "unit", unit, "error", err)

		return ""
	}

	return Message(string(out))
}

// Message picks the line of an app's journal that says why it stopped, from
// the last start that printed anything of use: the last line that names an
// error, such as "ModuleNotFoundError: No module named 'flask'" or "Error:
// Cannot find module 'express'", otherwise the last line that is not noise,
// such as gunicorn's "Failed to find attribute 'app' in 'main'.".
func Message(journal string) string {
	var message, exception, last string

	// settle keeps what the start read so far said, if anything.
	settle := func() {
		message = cmp.Or(exception, last, message)
		exception, last = "", ""
	}

	for raw := range strings.Lines(journal) {
		line := strings.TrimRight(raw, "\r\n")

		if startedLine.MatchString(line) {
			settle()

			continue
		}

		// The frames of a traceback or a stack trace are indented.
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}

		line = strings.TrimSpace(linePrefix.ReplaceAllString(line, ""))
		if line == "" || isNoise(line) {
			continue
		}

		// Node.js ends an error that has properties with " {".
		if named := strings.TrimSuffix(line, " {"); exceptionLine.MatchString(named) {
			exception = named
		}

		last = line
	}

	settle()

	return Clean(message)
}

func isNoise(line string) bool {
	if stackTrace.MatchString(line) {
		return true
	}

	for _, text := range noise {
		if strings.Contains(line, text) {
			return true
		}
	}

	return false
}

// Clean makes text an app printed safe to show: no control characters, and
// not longer than a few lines.
func Clean(text string) string {
	var b strings.Builder

	count := 0

	for _, r := range text {
		if count == maxMessage {
			b.WriteString("…")

			break
		}

		if unicode.IsControl(r) {
			continue
		}

		b.WriteRune(r)
		count++
	}

	return strings.TrimSpace(b.String())
}
