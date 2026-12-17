//go:build integration && linux

package isolation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/client"
	"rayxo/agent/internal/ioncube"
	"rayxo/agent/internal/rpc"
)

// TestTheIonCubeLoaderIsInstalledOnlyFromTheArchiveRAYXOTrusts downloads
// ionCube's real archive of the loader release this RAYXO version pins.
// Checked against a SHA-256 it does not have, the download must install
// nothing. Turned on through the agent, as the panel does, it must pass the
// SHA-256 RAYXO carries, and every installed PHP that ionCube makes a loader
// for must start with that release, for the websites (PHP-FPM) and the
// command line. Turned off again, nothing of it may stay.
func TestTheIonCubeLoaderIsInstalledOnlyFromTheArchiveRAYXOTrusts(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	versions := installedPHP(t)

	// The server starts and ends with the loader off.
	if _, err := setIonCube(false); err != nil {
		t.Fatalf("turn the ionCube Loader off: %v", err)
	}

	t.Cleanup(func() { _, _ = setIonCube(false) })

	untrusted := ioncube.DefaultConfig(runPHP, func(context.Context, string) error { return nil })
	untrusted.SHA256 = strings.Repeat("0", 64)
	untrusted.Client = &http.Client{Timeout: 5 * time.Minute}

	var (
		mismatch    *ioncube.ChecksumError
		unavailable *ioncube.UnavailableError
	)

	err := withRetries(t, func() error {
		_, err := ioncube.New(untrusted).Enable(context.Background(), versions)

		return err
	}, func(err error) bool { return errors.As(err, &mismatch) || errors.As(err, &unavailable) })
	if !errors.As(err, &mismatch) {
		t.Fatalf("a download checked against another SHA-256: err = %v, want a checksum error", err)
	}

	t.Logf("checked against another SHA-256: %v", err)
	assertIonCubeOff(t, versions)

	var state ioncube.State

	err = withRetries(t, func() error {
		var err error
		state, err = setIonCube(true)

		return err
	}, func(err error) bool { return agentReason(err) != "" })
	if err != nil {
		t.Fatalf("turn the ionCube Loader on: %v (reason %q)", err, agentReason(err))
	}

	t.Logf("turned on: %+v", state)

	if !state.Enabled || state.Loader != ioncube.Version || !slices.Contains(state.Versions, "8.4") {
		t.Fatalf("state = %+v, want ionCube Loader %s for PHP 8.4 at least", state, ioncube.Version)
	}

	// The loaders for PHP 7.4 and older also name ionCube24.
	runsTheLoader := regexp.MustCompile(`ionCube PHP Loader(?: \+ ionCube24)? v?` + regexp.QuoteMeta(ioncube.Version) + `\b`)

	for _, version := range state.Versions {
		for _, binary := range []string{"/usr/bin/php" + version, "/usr/sbin/php-fpm" + version} {
			output, err := exec.Command(binary, "-v").CombinedOutput()
			if err != nil || !runsTheLoader.Match(output) {
				t.Errorf("%s -v: %v\n%s", binary, err, output)

				continue
			}

			t.Logf("%s -v: %s", binary, runsTheLoader.Find(output))
		}
	}

	if state, err = setIonCube(false); err != nil || state.Enabled {
		t.Fatalf("turn the ionCube Loader off: state = %+v, err = %v", state, err)
	}

	assertIonCubeOff(t, versions)
}

// installedPHP is every installed PHP version websites can use.
func installedPHP(t *testing.T) []string {
	t.Helper()

	result, err := callAgent("php.versions", map[string]any{})
	if err != nil {
		t.Fatalf("php.versions: %v", err)
	}

	var installed struct {
		Versions []string `json:"versions"`
	}
	if err := json.Unmarshal(result, &installed); err != nil || len(installed.Versions) == 0 {
		t.Fatalf("php.versions: %s, %v", result, err)
	}

	return installed.Versions
}

// setIonCube turns the ionCube Loader on or off through the agent, as the
// panel does: the download alone may take minutes.
func setIonCube(enabled bool) (ioncube.State, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	defer cancel()

	result, err := client.Call(ctx, *socketPath, "php.ioncube", map[string]any{"enabled": enabled})
	if err != nil {
		return ioncube.State{}, err
	}

	var state ioncube.State
	err = json.Unmarshal(result, &state)

	return state, err
}

// agentReason is the reason the agent gave for refusing a call, if any.
func agentReason(err error) string {
	var refused *rpc.Error
	if !errors.As(err, &refused) {
		return ""
	}

	data, _ := refused.Data.(map[string]any)
	reason, _ := data["reason"].(string)

	return reason
}

// withRetries runs try until it succeeds or fails for good, three times at
// most: ionCube's download server does not always answer.
func withRetries(t *testing.T, try func() error, final func(error) bool) error {
	t.Helper()

	var err error

	for attempt := 1; attempt <= 3; attempt++ {
		if err = try(); err == nil || final(err) {
			return err
		}

		t.Logf("attempt %d failed: %v", attempt, err)
		time.Sleep(10 * time.Second)
	}

	return err
}

func runPHP(ctx context.Context, version string, args ...string) (string, error) {
	output, err := exec.CommandContext(ctx, "/usr/bin/php"+version, args...).CombinedOutput()

	return string(output), err
}

// assertIonCubeOff fails t if a PHP version of versions loads the ionCube
// Loader, or a loader or download is left on the server.
func assertIonCubeOff(t *testing.T, versions []string) {
	t.Helper()

	server := ioncube.DefaultConfig(nil, nil)

	for _, version := range versions {
		for _, path := range []string{
			filepath.Join(server.PHPDir, version, "fpm", "conf.d", "00-ioncube.ini"),
			filepath.Join(server.PHPDir, version, "cli", "conf.d", "00-ioncube.ini"),
			filepath.Join(server.PHPDir, version, "mods-available", "ioncube.ini"),
		} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s is there (%v)", path, err)
			}
		}
	}

	if _, err := os.Lstat(server.LibDir); !errors.Is(err, os.ErrNotExist) {
		names, _ := filepath.Glob(filepath.Join(server.LibDir, "*"))
		t.Errorf("%s is there, holding %v", server.LibDir, names)
	}
}
