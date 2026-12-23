// Package detached runs long changes of the server, such as setup.sh or
// apt, in a transient systemd unit of their own (systemd-run). They outlive
// the call that started them and a restart of the agent, which some of them
// cause; their output and exit code go to files the agent reads back for
// the panel.
package detached

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"rayxo/agent/internal/runner"
)

const (
	// SystemdRun and Systemctl are the programs a Job runs.
	SystemdRun = "/usr/bin/systemd-run"
	Systemctl  = "/usr/bin/systemctl"

	// LogLines is how much of a job's output Status returns.
	LogLines = 40

	// Script runs a job's command (the arguments after the log and exit
	// file), its output to the log and its exit code to the exit file, both
	// readable by root only. The values arrive as positional parameters,
	// never inside the script text.
	Script = `umask 077; log=$1; exit_file=$2; shift 2; "$@" >"$log" 2>&1; echo $? >"$exit_file"`
)

// failurePrefixes start the line that says why a job stopped: the one die()
// of setup.sh prints, and that of rayxo's own jobs.
var failurePrefixes = []string{"GAGAL: ", "FAILED: "}

// ErrRunning means the job is still running from an earlier request.
var ErrRunning = errors.New("the job is already running")

// Job is one kind of detached work, of which one runs at a time.
type Job struct {
	// Unit names the transient systemd service the job runs in, and
	// Description says what it does.
	Unit        string
	Description string
	// LogFile receives the job's output; StateFile records what was asked
	// and when, and StateFile+".exit" the exit code.
	LogFile   string
	StateFile string
	// Run runs a program without a shell; nil means runner.Run.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// Run is the latest run of a job. A job's own state embeds it next to what
// was asked, which gives both one flat JSON object.
type Run struct {
	StartedAt time.Time `json:"started_at"`
	Running   bool      `json:"running"`
	// ExitCode is nil while the job runs, or when its end was not recorded.
	ExitCode *int `json:"exit_code"`
	// Error is why the job stopped, from the last line that says so.
	Error string `json:"error"`
	// Log is the end of the job's output.
	Log []string `json:"log"`
}

// Started returns the Run to record for a job that starts now.
func (j Job) Started() Run {
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}

	return Run{StartedAt: now().UTC()}
}

// Start runs command in the job's unit, in the background, and records
// state, which embeds Started's Run. It refuses while an earlier run is
// still going (ErrRunning).
func (j Job) Start(ctx context.Context, state any, command ...string) error {
	if j.Running(ctx) {
		return ErrRunning
	}

	for _, path := range []string{j.LogFile, j.exitFile()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}

	content, err := json.Marshal(state)
	if err != nil {
		return err
	}

	if err := os.WriteFile(j.StateFile, content, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", j.StateFile, err)
	}

	args := append([]string{
		"--unit=" + j.Unit, "--collect", "--quiet", "--description=" + j.Description,
		"/bin/sh", "-c", Script, j.Unit, j.LogFile, j.exitFile(),
	}, command...)

	if _, err := j.run(ctx, SystemdRun, args...); err != nil {
		return fmt.Errorf("start %s: %w", j.Unit, err)
	}

	return nil
}

// Status reads the recorded state of the latest run into state, and how
// that run is going into run, which is the Run state embeds. It reports
// false when the job never ran.
func (j Job) Status(ctx context.Context, state any, run *Run) (bool, error) {
	content, err := os.ReadFile(j.StateFile)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("read %s: %w", j.StateFile, err)
	}

	if err := json.Unmarshal(content, state); err != nil {
		return false, fmt.Errorf("parse %s: %w", j.StateFile, err)
	}

	run.Running = j.Running(ctx)
	run.Log = tail(j.LogFile, LogLines)

	for _, line := range run.Log {
		for _, prefix := range failurePrefixes {
			if message, ok := strings.CutPrefix(line, prefix); ok {
				run.Error = message
			}
		}
	}

	if code, err := os.ReadFile(j.exitFile()); err == nil && !run.Running {
		if value, err := strconv.Atoi(strings.TrimSpace(string(code))); err == nil {
			run.ExitCode = &value
		}
	}

	return true, nil
}

// Running reports whether the job's unit is still active.
func (j Job) Running(ctx context.Context) bool {
	_, err := j.run(ctx, Systemctl, "is-active", "--quiet", j.Unit+".service")

	return err == nil
}

func (j Job) run(ctx context.Context, program string, args ...string) ([]byte, error) {
	if j.Run != nil {
		return j.Run(ctx, program, args...)
	}

	return runner.Run(ctx, program, args...)
}

func (j Job) exitFile() string {
	return j.StateFile + ".exit"
}

// tail returns the last n non-empty lines of the file at path, each at most
// 300 bytes; a missing file has none.
func tail(path string, n int) []string {
	file, err := os.Open(path)
	if err != nil {
		return []string{}
	}
	defer file.Close()

	lines := []string{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}

		if len(line) > 300 {
			line = line[:300]
		}

		lines = append(lines, line)
		if len(lines) > n {
			lines = lines[1:]
		}
	}

	return lines
}
