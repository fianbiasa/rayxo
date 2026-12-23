// Package reconfigure runs the installed setup.sh again to give the server
// a new hostname or panel port. setup.sh restarts the agent on the way, so
// it runs in a
// systemd unit of its own (systemd-run), never as the agent's child; its
// output and exit code go to files the agent reads back for the panel.
package reconfigure

import (
	"context"
	"strconv"
	"time"

	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/runner"
)

// ErrRunning means setup.sh is still running from an earlier request.
var ErrRunning = detached.ErrRunning

// Config holds where setup.sh is and where its run is recorded.
type Config struct {
	// Script is the setup.sh of the installed release.
	Script string
	// Unit names the transient systemd service setup.sh runs in.
	Unit string
	// LogFile receives setup.sh's output; StateFile records what was asked
	// and when, and StateFile+".exit" setup.sh's exit code.
	LogFile   string
	StateFile string
	// Run runs a program without a shell, like runner.Run.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// DefaultConfig returns the locations and operations used on a server.
func DefaultConfig() Config {
	return Config{
		Script:    "/usr/local/rayxo/current/setup.sh",
		Unit:      "rayxo-reconfigure",
		LogFile:   "/var/log/rayxo/reconfigure.log",
		StateFile: "/var/lib/rayxo/reconfigure.json",
		Run:       runner.Run,
	}
}

// Request is what setup.sh runs again for: a new hostname, a new panel
// port, or both; the caller has validated them.
type Request struct {
	Hostname  string `json:"hostname,omitempty"`
	PanelPort int    `json:"panel_port,omitempty"`
}

// State is the latest run of setup.sh.
type State struct {
	Request
	detached.Run
}

// Manager starts setup.sh and reports on it.
type Manager struct {
	cfg Config
}

// New returns a Manager for cfg. It does not touch the system.
func New(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// job is the detached run of the installed setup.sh.
func (m *Manager) job() detached.Job {
	return detached.Job{
		Unit:        m.cfg.Unit,
		Description: "RAYXO: configure the server again",
		LogFile:     m.cfg.LogFile,
		StateFile:   m.cfg.StateFile,
		Run:         m.cfg.Run,
		Now:         m.cfg.Now,
	}
}

// Start runs setup.sh for request in the background. It refuses while an
// earlier run is still going (ErrRunning).
func (m *Manager) Start(ctx context.Context, request Request) error {
	command := []string{m.cfg.Script, "--reconfigure", "--yes"}

	if request.Hostname != "" {
		command = append(command, "--hostname", request.Hostname)
	}

	if request.PanelPort != 0 {
		command = append(command, "--panel-port", strconv.Itoa(request.PanelPort))
	}

	job := m.job()

	return job.Start(ctx, State{Request: request, Run: job.Started()}, command...)
}

// Status reports the latest run, or nil when setup.sh never ran from here.
func (m *Manager) Status(ctx context.Context) (*State, error) {
	var state State

	if found, err := m.job().Status(ctx, &state, &state.Run); err != nil || !found {
		return nil, err
	}

	return &state, nil
}

// Running reports whether setup.sh is still running.
func (m *Manager) Running(ctx context.Context) bool {
	return m.job().Running(ctx)
}
