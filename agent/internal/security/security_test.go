package security

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"rayxo/agent/internal/detached"
)

func TestAJobRunsTheCommandOfItsTool(t *testing.T) {
	var command []string

	jobs := &Jobs{Program: "/bin/rayxo", Job: detached.Job{
		Unit: "rayxo-security", LogFile: filepath.Join(t.TempDir(), "security.log"), StateFile: filepath.Join(t.TempDir(), "security.json"),
		Run: func(_ context.Context, program string, args ...string) ([]byte, error) {
			if program == detached.Systemctl {
				return nil, errors.New("the unit does not run")
			}

			command = args

			return nil, nil
		},
	}}

	if state, err := jobs.Status(t.Context()); err != nil || state != nil {
		t.Errorf("before the first job: %+v, %v", state, err)
	}
	if err := jobs.Start(t.Context(), "nmap"); err == nil || command != nil {
		t.Errorf("started an unknown tool: %v, %q", err, command)
	}
	if err := jobs.Start(t.Context(), CrowdSec); err != nil {
		t.Fatal(err)
	}
	if n := len(command); n < 3 || !slices.Equal(command[n-3:], []string{"/bin/rayxo", JobCommand, CrowdSec}) {
		t.Errorf("command %q", command)
	}

	state, err := jobs.Status(t.Context())
	if err != nil || state == nil || state.Tool != CrowdSec {
		t.Errorf("state %+v, %v", state, err)
	}
}

func TestTheJobCommandRefusesWhatItDoesNotKnow(t *testing.T) {
	stderr := os.Stderr
	os.Stderr, _ = os.Open(os.DevNull)
	t.Cleanup(func() { os.Stderr = stderr })

	for _, args := range [][]string{nil, {"nmap"}, {CrowdSec, Lynis}} {
		if code := JobMain(args); code != 2 {
			t.Errorf("%q: exit code %d", args, code)
		}
	}
}
