// Package updater updates the panel by running a newer release's setup.sh.
// setup.sh restarts the agent on the way, so it runs in a systemd unit of its
// own (systemd-run), never as the agent's child; its output and exit code go
// to files the agent reads back for the panel. The new setup.sh is downloaded
// from a GitHub release first, so the new release's own install steps run (the
// installed setup.sh would miss steps a newer release added).
package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/runner"
)

const (
	// downloadTimeout bounds fetching the release's setup.sh.
	downloadTimeout = 2 * time.Minute
	// maxSetupBytes caps the downloaded setup.sh (it is ~180 KB).
	maxSetupBytes = 8 << 20

	// releasePathPrefix is the only path a setup.sh may be fetched from.
	releaseHost       = "github.com"
	releasePathPrefix = "/fianbiasa/rayxo/releases/download/"
)

// ErrRunning means an update is already running from an earlier request.
var ErrRunning = detached.ErrRunning

// ErrInvalidURL means the setup.sh URL is not a RAYXO GitHub release URL.
var ErrInvalidURL = errors.New("the setup.sh URL is not a RAYXO release URL")

// Config holds where the update is recorded and how it runs.
type Config struct {
	// Unit names the transient systemd service setup.sh runs in.
	Unit string
	// LogFile receives setup.sh's output; StateFile records what was asked and
	// when, and StateFile+".exit" setup.sh's exit code.
	LogFile   string
	StateFile string
	// SetupPath is where the downloaded setup.sh is written before it runs.
	SetupPath string
	// Run runs a program without a shell, like runner.Run.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Download fetches url into dest (root-only); nil uses an HTTPS download.
	Download func(ctx context.Context, url, dest string) error
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// DefaultConfig returns the locations and operations used on a server.
func DefaultConfig() Config {
	return Config{
		Unit:      "rayxo-update",
		LogFile:   "/var/log/rayxo/update.log",
		StateFile: "/var/lib/rayxo/update.json",
		SetupPath: "/var/lib/rayxo/update-setup.sh",
		Run:       runner.Run,
		Download:  httpDownload,
	}
}

// Target is the release to update to: its version and the setup.sh to run.
type Target struct {
	Version  string `json:"version"`
	SetupURL string `json:"setup_url"`
}

// State is the latest update run.
type State struct {
	// Version is the release this run is updating to.
	Version string `json:"version"`
	detached.Run
}

// Manager downloads a release's setup.sh, runs it, and reports on it.
type Manager struct {
	cfg Config
}

// New returns a Manager for cfg. It does not touch the system.
func New(cfg Config) *Manager {
	if cfg.Run == nil {
		cfg.Run = runner.Run
	}

	if cfg.Download == nil {
		cfg.Download = httpDownload
	}

	return &Manager{cfg: cfg}
}

// job is the update's detached run of setup.sh.
func (m *Manager) job() detached.Job {
	return detached.Job{
		Unit:        m.cfg.Unit,
		Description: "RAYXO: update the panel",
		LogFile:     m.cfg.LogFile,
		StateFile:   m.cfg.StateFile,
		Run:         m.cfg.Run,
		Now:         m.cfg.Now,
	}
}

// Start updates the panel to target in the background: it downloads the
// release's setup.sh and runs it in a transient unit. It refuses while an
// earlier update is still going (ErrRunning) or when the URL is not a RAYXO
// release URL (ErrInvalidURL).
func (m *Manager) Start(ctx context.Context, target Target) error {
	if err := validateSetupURL(target.SetupURL); err != nil {
		return err
	}

	job := m.job()

	if job.Running(ctx) {
		return ErrRunning
	}

	if err := m.cfg.Download(ctx, target.SetupURL, m.cfg.SetupPath); err != nil {
		return fmt.Errorf("download setup.sh: %w", err)
	}

	// setup.sh needs bash (it uses "set -o pipefail"), so run it with /bin/bash,
	// not /bin/sh (which is dash on Debian/Ubuntu).
	return job.Start(ctx, State{Version: target.Version, Run: job.Started()}, "/bin/bash", m.cfg.SetupPath, "--yes")
}

// Status reports the latest update, or nil when none ran from here.
func (m *Manager) Status(ctx context.Context) (*State, error) {
	var state State

	if found, err := m.job().Status(ctx, &state, &state.Run); err != nil || !found {
		return nil, err
	}

	return &state, nil
}

// Running reports whether an update is still running.
func (m *Manager) Running(ctx context.Context) bool {
	return m.job().Running(ctx)
}

// validateSetupURL accepts only a RAYXO release's setup.sh over HTTPS, so the
// panel cannot make the agent fetch and run an arbitrary script.
func validateSetupURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ErrInvalidURL
	}

	if parsed.Scheme != "https" || parsed.Host != releaseHost {
		return ErrInvalidURL
	}

	// Reject any dot-segment, encoded or not, before trusting the path:
	// url.Parse does not collapse "../", and GitHub (or any HTTP frontend) may
	// resolve ".." / "%2e%2e" server-side to escape the release prefix. The
	// Clean check then guarantees the path the prefix test sees is canonical.
	if strings.Contains(strings.ToLower(parsed.EscapedPath()), "%2e") || strings.Contains(parsed.Path, "..") {
		return ErrInvalidURL
	}

	clean := path.Clean(parsed.Path)
	if clean != parsed.Path {
		return ErrInvalidURL
	}

	if !strings.HasPrefix(clean, releasePathPrefix) || path.Base(clean) != "setup.sh" {
		return ErrInvalidURL
	}

	return nil
}

// httpDownload fetches url into dest atomically, owned by the writer (root)
// and readable by root only, capped at maxSetupBytes.
func httpDownload(ctx context.Context, rawURL, dest string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", response.StatusCode)
	}

	temp, err := os.CreateTemp(filepath.Dir(dest), ".update-setup-*.sh")
	if err != nil {
		return err
	}

	defer func() {
		if err != nil {
			_ = os.Remove(temp.Name())
		}
	}()

	if err = temp.Chmod(0o700); err != nil {
		_ = temp.Close()

		return err
	}

	if _, err = io.Copy(temp, io.LimitReader(response.Body, maxSetupBytes)); err != nil {
		_ = temp.Close()

		return err
	}

	if err = temp.Close(); err != nil {
		return err
	}

	return os.Rename(temp.Name(), dest)
}
