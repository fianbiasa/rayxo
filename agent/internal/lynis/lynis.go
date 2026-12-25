// Package lynis checks the server's own settings with Lynis, an audit tool
// that only reports: it changes and blocks nothing. An administrator turns it
// on; a systemd timer then repeats the audit every week.
package lynis

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"rayxo/agent/internal/runner"
)

const (
	systemctlProgram = "/usr/bin/systemctl"

	auditService = "rayxo-lynis.service"
	auditTimer   = "rayxo-lynis.timer"
	// packageTimer is the package's own, which would audit every day into
	// a report nobody reads.
	packageTimer = "lynis.timer"

	prodDir = "/var/lib/rayxo/lynis"
)

// Packages are the distribution's packages Lynis consists of.
var Packages = []string{"lynis"}

const auditServiceUnit = `# Written by rayxod; changes are overwritten.
[Unit]
Description=RAYXO security audit of the server (Lynis)

[Service]
Type=oneshot
UMask=0077
ExecStart=/usr/sbin/lynis audit system --cronjob --quiet --report-file ` + prodDir + `/report.dat --logfile ` + prodDir + `/lynis.log
Nice=19
IOSchedulingClass=best-effort
IOSchedulingPriority=7
TimeoutStartSec=30min
`

const auditTimerUnit = `# Written by rayxod; changes are overwritten.
[Unit]
Description=RAYXO weekly security audit of the server

[Timer]
OnCalendar=Sun *-*-* 05:00:00
RandomizedDelaySec=1800
Persistent=true

[Install]
WantedBy=timers.target
`

// Config sets where the manager keeps files and how it runs programs.
type Config struct {
	Dir     string // /var/lib/rayxo/lynis
	UnitDir string // /etc/systemd/system
	Run     func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Install installs packages that are missing, without starting them.
	Install func(ctx context.Context, out io.Writer, packages ...string) error
}

// DefaultConfig is the configuration for the real server.
func DefaultConfig(install func(ctx context.Context, out io.Writer, packages ...string) error) Config {
	return Config{Dir: prodDir, UnitDir: "/etc/systemd/system", Run: runner.Run, Install: install}
}

// Manager turns the audit on and off, starts one and reads its report.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager { return &Manager{cfg: cfg} }

// Finding is one thing Lynis would have done differently.
type Finding struct {
	// Test is Lynis's name for the check, such as SSH-7408.
	Test string `json:"test"`
	Text string `json:"text"`
	// Details are the settings it is about, if it names any.
	Details []string `json:"details"`
}

// Report is the last finished audit.
type Report struct {
	// Score is Lynis's hardening index, 0 to 100.
	Score      int   `json:"score"`
	Tests      int   `json:"tests"`
	FinishedAt int64 `json:"finished_at"`
	// Warnings need a look; Suggestions would harden the server further.
	Warnings    []Finding `json:"warnings"`
	Suggestions []Finding `json:"suggestions"`
}

// Status is what the panel shows.
type Status struct {
	Enabled bool `json:"enabled"`
	Running bool `json:"running"`
	// Report is nil before the first audit has finished.
	Report *Report `json:"report"`
}

// Status reports whether the audit is on, whether one runs, and the last one.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	_, enabledErr := m.cfg.Run(ctx, systemctlProgram, "is-enabled", "--quiet", auditTimer)
	status := Status{Enabled: enabledErr == nil}

	out, _ := m.cfg.Run(ctx, systemctlProgram, "show", auditService, "--property=ActiveState", "--value")
	status.Running = strings.TrimSpace(string(out)) == "activating"

	path := filepath.Join(m.cfg.Dir, "report.dat")

	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return status, nil
	}

	if err != nil {
		return Status{}, err
	}

	status.Report = parseReport(string(content))

	if info, err := os.Stat(path); err == nil && status.Report != nil {
		status.Report.FinishedAt = info.ModTime().Unix()
	}

	return status, nil
}

// Enable installs Lynis when it is missing, has it run every week and starts
// the first audit. out is the log of the job it runs in.
func (m *Manager) Enable(ctx context.Context, out io.Writer) error {
	fmt.Fprintln(out, "==> Installing Lynis")

	if err := m.cfg.Install(ctx, out, Packages...); err != nil {
		return err
	}

	if err := m.systemctl(ctx, "disable", "--now", packageTimer); err != nil {
		return err
	}

	if err := os.MkdirAll(m.cfg.Dir, 0o700); err != nil {
		return err
	}

	if _, err := m.writeUnits(); err != nil {
		return err
	}

	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}

	if err := m.systemctl(ctx, "enable", "--now", auditTimer); err != nil {
		return err
	}

	fmt.Fprintln(out, "==> Starting the first audit")

	return m.Start(ctx)
}

// Disable ends the weekly audit. The last report stays.
func (m *Manager) Disable(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(m.cfg.UnitDir, auditTimer)); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return m.systemctl(ctx, "disable", "--now", auditTimer)
}

// Start starts an audit in the background; one that runs goes on.
func (m *Manager) Start(ctx context.Context) error {
	return m.systemctl(ctx, "start", "--no-block", auditService)
}

// RefreshUnits brings the installed units up to what this agent writes; a
// server where the audit was never turned on has none.
func (m *Manager) RefreshUnits(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(m.cfg.UnitDir, auditTimer)); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	changed, err := m.writeUnits()
	if err != nil || !changed {
		return err
	}

	return m.systemctl(ctx, "daemon-reload")
}

func (m *Manager) writeUnits() (changed bool, err error) {
	for name, content := range map[string]string{auditService: auditServiceUnit, auditTimer: auditTimerUnit} {
		path := filepath.Join(m.cfg.UnitDir, name)

		if current, err := os.ReadFile(path); err == nil && string(current) == content {
			continue
		}

		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return changed, fmt.Errorf("write %s: %w", path, err)
		}

		changed = true
	}

	return changed, nil
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	if _, err := m.cfg.Run(ctx, systemctlProgram, args...); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
	}

	return nil
}

// parseReport reads Lynis's report, or returns nil when the audit that wrote
// it did not finish: Lynis writes the report as it goes.
func parseReport(content string) *Report {
	report := &Report{Warnings: []Finding{}, Suggestions: []Finding{}}
	finished := false

	for line := range strings.Lines(content) {
		key, value, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "=")

		switch key {
		case "finish":
			finished = value == "true"
		case "hardening_index":
			report.Score, _ = strconv.Atoi(value)
		case "lynis_tests_done":
			report.Tests, _ = strconv.Atoi(value)
		case "warning[]":
			report.Warnings = addFinding(report.Warnings, value)
		case "suggestion[]":
			report.Suggestions = addFinding(report.Suggestions, value)
		}
	}

	if !finished {
		return nil
	}

	return report
}

// addFinding adds a finding, <test>|<text>|<detail>|<solution>|, to list. Of
// those with the same test and text, such as the settings of SSH, one is
// left, with all details.
func addFinding(list []Finding, value string) []Finding {
	fields := strings.Split(value, "|")
	if len(fields) < 2 || fields[0] == "LYNIS" {
		// LYNIS is about Lynis itself: that a newer version is out.
		return list
	}

	detail := ""
	if len(fields) > 2 && fields[2] != "-" {
		detail = strings.TrimSpace(fields[2])
	}

	for i := range list {
		if list[i].Test == fields[0] && list[i].Text == fields[1] {
			if detail != "" {
				list[i].Details = append(list[i].Details, detail)
			}

			return list
		}
	}

	finding := Finding{Test: fields[0], Text: fields[1], Details: []string{}}
	if detail != "" {
		finding.Details = append(finding.Details, detail)
	}

	return append(list, finding)
}
