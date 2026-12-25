package lynis

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const report = `report_datetime_start=2026-12-25 08:09:12
suggestion[]=LYNIS|This release is more than 4 months old.|-|-|
warning[]=PKGS-7392|Found one or more vulnerable packages.|-|-|
suggestion[]=SSH-7408|Consider hardening SSH configuration|MaxAuthTries (set 6 to 3)|-|
suggestion[]=SSH-7408|Consider hardening SSH configuration|X11Forwarding (set YES to NO)|-|
suggestion[]=PHP-2376|Change the allow_url_fopen line to: allow_url_fopen = Off, to disable downloads via PHP|-|-|
suggestion[]=broken
lynis_tests_done=292
hardening_index=64
`

func newManager(t *testing.T) (*Manager, *[]string) {
	t.Helper()

	base := t.TempDir()
	commands := &[]string{}

	return New(Config{
		Dir: filepath.Join(base, "lynis"), UnitDir: base,
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			*commands = append(*commands, strings.Join(args, " "))

			return nil, nil
		},
		Install: func(_ context.Context, _ io.Writer, packages ...string) error {
			*commands = append(*commands, "install "+strings.Join(packages, " "))

			return nil
		},
	}), commands
}

func TestTheReportOfAFinishedAudit(t *testing.T) {
	m, _ := newManager(t)
	path := filepath.Join(m.cfg.Dir, "report.dat")

	if status, err := m.Status(t.Context()); err != nil || status.Report != nil {
		t.Errorf("before the first audit: %+v, %v", status, err)
	}

	if err := os.MkdirAll(m.cfg.Dir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Lynis writes the report as it goes, so half of one is no result.
	if err := os.WriteFile(path, []byte(report), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := m.Status(t.Context()); err != nil || status.Report != nil {
		t.Errorf("an unfinished audit has a result: %+v, %v", status.Report, err)
	}

	if err := os.WriteFile(path, []byte(report+"finish=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	status, err := m.Status(t.Context())
	if err != nil || status.Report == nil {
		t.Fatalf("status %+v, %v", status, err)
	}

	got := status.Report
	if got.Score != 64 || got.Tests != 292 || got.FinishedAt == 0 || len(got.Warnings) != 1 || len(got.Suggestions) != 2 {
		t.Fatalf("report %+v", got)
	}
	if ssh := got.Suggestions[0]; ssh.Test != "SSH-7408" || !slices.Equal(ssh.Details, []string{"MaxAuthTries (set 6 to 3)", "X11Forwarding (set YES to NO)"}) {
		t.Errorf("the settings of SSH are not together: %+v", ssh)
	}
	if php := got.Suggestions[1]; php.Text != "Change the allow_url_fopen line to: allow_url_fopen = Off, to disable downloads via PHP" || len(php.Details) != 0 {
		t.Errorf("suggestion %+v", php)
	}
}

func TestEnableReplacesTheDailyAuditOfThePackage(t *testing.T) {
	m, commands := newManager(t)

	if err := m.Disable(t.Context()); err != nil || len(*commands) != 0 {
		t.Errorf("turning off what was never on: %v, %v", err, *commands)
	}
	if err := m.Enable(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"install lynis", "disable --now lynis.timer", "daemon-reload",
		"enable --now rayxo-lynis.timer", "start --no-block rayxo-lynis.service",
	}
	if !slices.Equal(*commands, want) {
		t.Errorf("commands %q, want %q", *commands, want)
	}

	*commands = nil
	if err := m.RefreshUnits(t.Context()); err != nil || len(*commands) != 0 {
		t.Errorf("refreshing units that are current: %v, %v", err, *commands)
	}
}
