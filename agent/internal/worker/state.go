package worker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"rayxo/agent/internal/appstate"
)

const (
	journalctlProgram = "/usr/bin/journalctl"

	// Stopping: it was told to stop or restart and finishes its job first.
	Stopping = "stopping"

	// settled is how long a copy is up before it counts as running; one that
	// ends sooner cannot do its work, whatever its exit code says.
	settled = 10 * time.Second
	// restartDelay is RestartSec of the unit, rounded up.
	restartDelay = 5 * time.Second

	// MaxLines is the most lines of output Output returns.
	MaxLines = 300
	// maxLine is how much of one line it returns, in characters.
	maxLine = 1000
	// journalLines is how much of a copy's journal its message is read from.
	journalLines = "200"
)

// State is how a process is doing.
type State struct {
	ID int `json:"id"`
	// State is appstate's Running, Starting, Restarting or Stopped, or
	// Stopping: that of the copy that does worst.
	State string `json:"state"`
	// Running is how many copies run, Copies how many there are.
	Running int `json:"running"`
	Copies  int `json:"copies"`
	// Message is what the copy last printed that says why it stopped.
	Message string `json:"message"`
}

// severity orders the states of copies: the highest is that of the process.
var severity = map[string]int{appstate.Running: 1, Stopping: 2, appstate.Starting: 3, appstate.Stopped: 4, appstate.Restarting: 5}

// unitState is what systemd says about one unit.
type unitState struct {
	active, sub string
	restarts    int
	// since is when it last became active; started and ended are when its
	// main process last did.
	since, started, ended time.Time
}

// Status says how the processes ids of user are doing right now. One that is
// not on the server is stopped, without copies.
func (m *Manager) Status(ctx context.Context, user string, ids []int) ([]State, error) {
	wanted := map[int]bool{}
	for _, id := range ids {
		wanted[id] = true
	}

	units, err := m.units(user, func(id, _ int) bool { return wanted[id] })
	if err != nil {
		return nil, err
	}

	found := map[string]unitState{}

	if len(units) > 0 {
		out, err := m.cfg.Run(ctx, systemctlProgram, append([]string{"show", "--timestamp=unix",
			"--property=Id,ActiveState,SubState,NRestarts,ActiveEnterTimestamp,ExecMainStartTimestamp,ExecMainExitTimestamp"}, units...)...)
		if err != nil {
			return nil, fmt.Errorf("systemctl show: %w", err)
		}

		found = parseUnits(string(out))
	}

	now := time.Now()
	states := make([]State, 0, len(ids))

	for _, id := range ids {
		state := State{ID: id}

		for _, unit := range units {
			if other, _, _ := parseUnitName(unit, user); other != id {
				continue
			}

			state.Copies++

			copyState := m.stateOf(ctx, unit, found[unit], now)
			if copyState == appstate.Running {
				state.Running++
			}

			if severity[copyState] > severity[state.State] {
				state.State = copyState

				if copyState == appstate.Restarting {
					state.Message = m.message(ctx, unit)
				}
			}
		}

		if state.State == "" {
			state.State = appstate.Stopped
		}

		states = append(states, state)
	}

	return states, nil
}

// stateOf reads the state of one copy. A worker that ends after a while and is
// started again does its work (queue:work --max-time); one that ends right
// after each start does not.
func (m *Manager) stateOf(ctx context.Context, unit string, state unitState, now time.Time) string {
	switch {
	case state.active == "active" && now.Sub(state.since) >= settled:
		return appstate.Running
	case state.active == "active" && state.restarts > 0 && m.endedSoon(ctx, unit):
		return appstate.Restarting
	case state.active == "active":
		return appstate.Starting
	case state.active == "deactivating":
		return Stopping
	case strings.HasPrefix(state.sub, "auto-restart") || (state.active == "activating" && state.restarts > 0):
		if !state.ended.IsZero() && state.ended.Sub(state.started) >= settled {
			return appstate.Starting
		}

		return appstate.Restarting
	case state.active == "activating":
		return appstate.Starting
	default:
		return appstate.Stopped
	}
}

// parseUnits reads what systemctl show printed for several units, a blank
// line between them.
func parseUnits(output string) map[string]unitState {
	units := map[string]unitState{}

	for block := range strings.SplitSeq(output, "\n\n") {
		var name string

		var state unitState

		for line := range strings.Lines(block) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), "=")

			switch key {
			case "Id":
				name = value
			case "ActiveState":
				state.active = value
			case "SubState":
				state.sub = value
			case "NRestarts":
				state.restarts, _ = strconv.Atoi(value)
			case "ActiveEnterTimestamp":
				state.since = unixTime(value)
			case "ExecMainStartTimestamp":
				state.started = unixTime(value)
			case "ExecMainExitTimestamp":
				state.ended = unixTime(value)
			}
		}

		if name != "" {
			units[name] = state
		}
	}

	return units
}

// unixTime reads a time as systemctl --timestamp=unix prints it, such as
// @1766786400; the zero time when there is none.
func unixTime(value string) time.Time {
	seconds, err := strconv.ParseInt(strings.TrimPrefix(value, "@"), 10, 64)
	if err != nil || seconds == 0 {
		return time.Time{}
	}

	return time.Unix(seconds, 0)
}

// endedSoon reports whether the run before the current one of unit ended right
// after it started: its last two starts are close together. When the journal
// does not hold two, it counts as such.
func (m *Manager) endedSoon(ctx context.Context, unit string) bool {
	entries, err := m.journal(ctx, []string{unit}, 40, "SYSLOG_IDENTIFIER=systemd")
	if err != nil {
		slog.Warn("could not read the journal of a background process", "unit", unit, "error", err)

		return true
	}

	var starts []time.Time

	for _, entry := range entries {
		if entry.system && strings.HasPrefix(entry.text, "Started ") {
			starts = append(starts, entry.time)
		}
	}

	if len(starts) < 2 {
		return true
	}

	return starts[len(starts)-1].Sub(starts[len(starts)-2]) < settled+restartDelay
}

// message is the line of the last start that best says why it stopped.
func (m *Manager) message(ctx context.Context, unit string) string {
	out, err := m.cfg.Run(ctx, journalctlProgram, "--unit="+unit, "--no-pager", "--output=cat", "--lines="+journalLines)
	if err != nil {
		slog.Warn("could not read the journal of a background process", "unit", unit, "error", err)

		return ""
	}

	return Message(string(out))
}

var (
	// startedLine is systemd's line for each start of a process.
	startedLine = regexp.MustCompile(`^Started ` + unitPrefix)
	// laravelException is the class of an exception as Laravel's console shows
	// it, alone on an indented line; what it says is on the next one.
	laravelException = regexp.MustCompile(`^\s+([A-Za-z_][A-Za-z0-9_]*\\)*[A-Za-z_][A-Za-z0-9_]*(Exception|Error)\s*$`)
	// laravelError is an error Laravel's console shows on one line, with its
	// kind before it.
	laravelError = regexp.MustCompile(`^\s+ERROR\s+(\S.*)$`)
	// phpError is an error PHP itself prints; to its log and to the output.
	phpError = regexp.MustCompile(`^(PHP )?(Fatal|Parse|Uncaught|Recoverable fatal) error: +(.+)$`)
	// phpTrace is a line of the stack trace below it.
	phpTrace = regexp.MustCompile(`(?m)^(#[0-9]+ .*|Stack trace:)$\n?`)
)

// Message picks the line of a process's journal that says why it stopped: the
// exception Laravel's console shows or PHP's own fatal error, of the last
// start that printed one, and otherwise what appstate.Message finds, such as
// bash's "command not found".
func Message(journal string) string {
	var found, current string

	expect := false

	for raw := range strings.Lines(journal) {
		line := strings.TrimRight(raw, " \r\n")

		switch {
		case startedLine.MatchString(line):
			found, current = cmp.Or(current, found), ""
			expect = false
		case laravelException.MatchString(line):
			expect = true
		case expect && strings.TrimSpace(line) != "":
			current = strings.TrimSpace(line)
			expect = false
		case laravelError.MatchString(line):
			current = laravelError.FindStringSubmatch(line)[1]
		default:
			if match := phpError.FindStringSubmatch(line); match != nil {
				current = match[3]
			}
		}
	}

	if message := cmp.Or(current, found); message != "" {
		return appstate.Clean(message)
	}

	return appstate.Message(phpTrace.ReplaceAllString(journal, ""))
}

// What happened to a copy, in Line.Event.
const (
	EventStarted = "started"
	EventStopped = "stopped"
)

// Line is one line a process printed, or what systemd did to it.
type Line struct {
	Time time.Time `json:"time"`
	// Copy is which copy it is of.
	Copy int    `json:"copy"`
	Text string `json:"text"`
	// Event is EventStarted or EventStopped when it is not output; Code is
	// then how it ended: an exit code, or a signal such as KILL.
	Event string `json:"event,omitempty"`
	Code  string `json:"code,omitempty"`
}

// exitLine is systemd's line for a main process that ended with an error.
var exitLine = regexp.MustCompile(`Main process exited, code=[a-z]+, status=([0-9]+)/([A-Z0-9_]+)`)

// Output returns the last lines the process printed, the oldest first, with
// its starts and stops between them.
func (m *Manager) Output(ctx context.Context, user string, id int) ([]Line, error) {
	units, err := m.units(user, func(other, _ int) bool { return other == id })
	if err != nil || len(units) == 0 {
		return []Line{}, err
	}

	// More than are returned: most of what systemd says is left out.
	entries, err := m.journal(ctx, units, 2*MaxLines)
	if err != nil {
		return nil, err
	}

	lines := make([]Line, 0, len(entries))

	for _, entry := range entries {
		_, number, ok := parseUnitName(entry.unit, user)
		if !ok {
			continue
		}

		line := Line{Time: entry.time.UTC(), Copy: number, Text: entry.text}

		if entry.system {
			line.Text = ""

			switch match := exitLine.FindStringSubmatch(entry.text); {
			case strings.HasPrefix(entry.text, "Started "):
				line.Event = EventStarted
			case match != nil && strings.Contains(entry.text, "code=exited"):
				line.Event, line.Code = EventStopped, match[1]
			case match != nil:
				line.Event, line.Code = EventStopped, match[2]
			case strings.HasSuffix(entry.text, "Deactivated successfully."):
				line.Event, line.Code = EventStopped, "0"
			default:
				continue
			}
		}

		lines = append(lines, line)
	}

	return lines[max(0, len(lines)-MaxLines):], nil
}

// entry is one entry of the journal about a unit.
type entry struct {
	time time.Time
	unit string
	// system is whether systemd itself wrote it. Only the journal fills in
	// _PID, so a process cannot pass for systemd.
	system bool
	text   string
}

// journal reads the last entries about units, the oldest first, that also
// match every one of matches.
func (m *Manager) journal(ctx context.Context, units []string, lines int, matches ...string) ([]entry, error) {
	args := []string{"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE,_SYSTEMD_UNIT,UNIT,_PID", "--lines=" + strconv.Itoa(lines)}
	for _, unit := range units {
		args = append(args, "--unit="+unit)
	}

	out, err := m.cfg.Run(ctx, journalctlProgram, append(args, matches...)...)
	if err != nil {
		return nil, fmt.Errorf("read the journal: %w", err)
	}

	var entries []entry

	for raw := range strings.Lines(string(out)) {
		read, err := parseEntry([]byte(raw))
		if err != nil {
			return nil, err
		}

		entries = append(entries, read)
	}

	return entries, nil
}

func parseEntry(raw []byte) (entry, error) {
	var fields struct {
		Time    string          `json:"__REALTIME_TIMESTAMP"`
		Message json.RawMessage `json:"MESSAGE"`
		By      string          `json:"_SYSTEMD_UNIT"`
		About   string          `json:"UNIT"`
		PID     string          `json:"_PID"`
	}

	if err := json.Unmarshal(raw, &fields); err != nil {
		return entry{}, fmt.Errorf("read an entry of the journal: %w", err)
	}

	micros, err := strconv.ParseInt(fields.Time, 10, 64)
	if err != nil {
		return entry{}, errors.New("an entry of the journal has no time")
	}

	read := entry{time: time.UnixMicro(micros), unit: fields.By, system: fields.PID == "1"}
	if read.system {
		read.unit = fields.About
	}

	read.text = clean(messageText(fields.Message))

	return read, nil
}

// messageText is the message of an entry: a string, or a list of bytes when it
// is not text; the journal leaves out one that is too long.
func messageText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}

	var numbers []byte

	var list []int
	if json.Unmarshal(raw, &list) == nil {
		for _, number := range list {
			numbers = append(numbers, byte(number))
		}
	}

	return strings.ToValidUTF8(string(numbers), "�")
}

// escapeSequence is what a program writes to color or move text in a terminal.
var escapeSequence = regexp.MustCompile("\x1b(\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(\x07|\x1b\\\\)?|[@-_])")

// clean makes a line safe to show: no colors or control characters, and not
// longer than maxLine characters.
func clean(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		default:
			return r
		}
	}, escapeSequence.ReplaceAllString(text, ""))

	text = strings.TrimRight(text, " ")

	if utf8.RuneCountInString(text) > maxLine {
		text = string([]rune(text)[:maxLine]) + "…"
	}

	return text
}
