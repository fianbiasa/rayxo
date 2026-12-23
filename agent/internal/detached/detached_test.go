package detached

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type asked struct {
	What string `json:"what"`
	Run
}

func newJob(t *testing.T, active *bool) Job {
	t.Helper()

	dir := t.TempDir()

	return Job{
		Unit:      "rayxo-test",
		LogFile:   filepath.Join(dir, "test.log"),
		StateFile: filepath.Join(dir, "test.json"),
		Run: func(_ context.Context, program string, _ ...string) ([]byte, error) {
			if program == Systemctl && !*active {
				return nil, errors.New("exit status 3")
			}

			return nil, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC) },
	}
}

func TestAJobIsFollowedFromStartToFailure(t *testing.T) {
	active := false
	job := newJob(t, &active)

	var state asked
	if found, err := job.Status(t.Context(), &state, &state.Run); found || err != nil {
		t.Fatalf("before any run: %v, %v", found, err)
	}

	if err := job.Start(t.Context(), asked{What: "this", Run: job.Started()}, "/bin/true"); err != nil {
		t.Fatal(err)
	}

	active = true

	if found, err := job.Status(t.Context(), &state, &state.Run); !found || err != nil || !state.Running || state.What != "this" || state.ExitCode != nil {
		t.Fatalf("while it runs: %+v, %v", state, err)
	}

	if err := job.Start(t.Context(), asked{}, "/bin/true"); !errors.Is(err, ErrRunning) {
		t.Fatalf("a second start: err = %v, want ErrRunning", err)
	}

	active = false

	for path, content := range map[string]string{job.LogFile: strings.Repeat("line\n\n", 60) + "FAILED: no network\n", job.StateFile + ".exit": "1\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := job.Status(t.Context(), &state, &state.Run); err != nil {
		t.Fatal(err)
	}

	if state.Running || state.ExitCode == nil || *state.ExitCode != 1 || state.Error != "no network" || len(state.Log) != LogLines {
		t.Fatalf("after it failed: %+v", state)
	}

	// The next run starts with a clean slate.
	if err := job.Start(t.Context(), asked{What: "that", Run: job.Started()}, "/bin/true"); err != nil {
		t.Fatal(err)
	}

	state = asked{}
	if _, err := job.Status(t.Context(), &state, &state.Run); err != nil || state.What != "that" || state.ExitCode != nil || state.Error != "" || len(state.Log) != 0 {
		t.Fatalf("a new run: %+v, %v", state, err)
	}
}
