package actions

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"rayxo/agent/internal/clamav"
)

type fakeClamav struct {
	clamavServer
	calls []string
}

func (f *fakeClamav) StartScan(context.Context) error {
	f.calls = append(f.calls, "start")

	return nil
}

func (f *fakeClamav) ScanAndQuarantine(_ context.Context, path, source string) (clamav.ScanResult, error) {
	f.calls = append(f.calls, source+" "+path)

	return clamav.ScanResult{Clean: true}, nil
}

func TestAScanOfAllHomeFoldersRunsInTheBackground(t *testing.T) {
	for params, want := range map[string]struct {
		call    string
		started bool
	}{
		`{"path":"/home"}`:                      {"start", true},
		`{"path":"/home/"}`:                     {"start", true},
		`{"path":"/home/budi"}`:                 {"on-demand /home/budi", false},
		`{"path":"/home/budi","restored":true}`: {"restore /home/budi", false},
	} {
		server := &fakeClamav{}

		result, err := callMethod(t, clamavMethods(server), "clamav.scan", params)
		if err != nil {
			t.Fatalf("%s: %v", params, err)
		}

		var scan clamav.ScanResult
		if err := json.Unmarshal([]byte(result), &scan); err != nil {
			t.Fatal(err)
		}

		if scan.Started != want.started || !slices.Equal(server.calls, []string{want.call}) {
			t.Errorf("%s: %s after %v, want %+v", params, result, server.calls, want)
		}
	}
}

type fakeMalwareScan struct {
	malwareCheck
	calls []string
}

func (f *fakeMalwareScan) Start(context.Context) error {
	f.calls = append(f.calls, "all")

	return nil
}

func (f *fakeMalwareScan) StartChanged(context.Context) error {
	f.calls = append(f.calls, "changed")

	return nil
}

func TestAMalwareCheckIsOfAllOrOfTheChangedFiles(t *testing.T) {
	check := &fakeMalwareScan{}

	for _, params := range []string{`{}`, `{"changed":true}`} {
		if _, err := callMethod(t, malwareMethods(check), "malware.scan", params); err != nil {
			t.Fatalf("%s: %v", params, err)
		}
	}

	if !slices.Equal(check.calls, []string{"all", "changed"}) {
		t.Errorf("calls %v", check.calls)
	}
}
