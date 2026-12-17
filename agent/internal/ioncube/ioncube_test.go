package ioncube

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// loaderArchive is an archive of loaders like ionCube's, for PHP 8.3 and
// 8.4 (and a thread-safe build, which is not taken), whose loaders hold
// content and their version.
func loaderArchive(t *testing.T, content string) []byte {
	t.Helper()

	var out bytes.Buffer

	compressed := gzip.NewWriter(&out)
	writer := tar.NewWriter(compressed)

	for _, file := range []struct{ name, content string }{
		{"ioncube/ioncube_loader_lin_8.3.so", content + " 8.3"},
		{"ioncube/ioncube_loader_lin_8.4.so", content + " 8.4"},
		{"ioncube/ioncube_loader_lin_8.4_ts.so", "thread safe"},
		{"ioncube/LICENSE.txt", "license"},
	} {
		if err := writer.WriteHeader(&tar.Header{Name: file.name, Mode: 0o755, Size: int64(len(file.content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}

		if _, err := writer.Write([]byte(file.content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

type env struct {
	manager  *Manager
	php      string
	reloaded []string
	broken   map[string]bool
	// requests counts what ionCube's server was asked.
	requests atomic.Int32
}

// newEnv serves ionCube's archive of Version, the one its Config trusts,
// and lays out /etc/php for PHP 7.4, 8.3 and 8.4. A PHP in broken does not
// start with the loader.
func newEnv(t *testing.T) *env {
	t.Helper()

	e := &env{php: t.TempDir(), broken: map[string]bool{}}
	data := loaderArchive(t, "loader")

	for _, version := range []string{"7.4", "8.3", "8.4"} {
		for _, dir := range []string{"mods-available", "fpm/conf.d", "cli/conf.d"} {
			if err := os.MkdirAll(filepath.Join(e.php, version, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}

	e.manager = New(Config{
		SHA256:  sha256Hex(data),
		Version: Version,
		LibDir:  filepath.Join(t.TempDir(), "ioncube"),
		PHPDir:  e.php,
		PHP: func(_ context.Context, version string, _ ...string) (string, error) {
			if e.broken[version] {
				return "", errors.New("PHP Fatal error: failed to load the loader")
			}

			if _, err := os.Stat(filepath.Join(e.php, version, "cli", "conf.d", linkName)); err != nil {
				return "PHP " + version + ".0 (cli)", nil
			}

			return "PHP " + version + ".0 (cli)\n    with the ionCube PHP Loader v" + Version + ", Copyright (c) 2002-2026, by ionCube Ltd.", nil
		},
		Reload: func(_ context.Context, version string) error {
			e.reloaded = append(e.reloaded, version)

			return nil
		},
	})

	e.serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })

	return e
}

// serve makes ionCube's server answer with handler.
func (e *env) serve(t *testing.T, handler http.HandlerFunc) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.requests.Add(1)
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	e.manager.cfg.URL = server.URL + "/loader_downloads/ioncube_loaders_lin_x86-64_" + Version + ".tar.gz"
	e.manager.cfg.Client = server.Client()
}

// assertNothingInstalled fails t if one of versions loads the loader, the
// loaders' folder (with a download in it) was left behind, or PHP-FPM was
// reloaded.
func (e *env) assertNothingInstalled(t *testing.T, versions ...string) {
	t.Helper()

	for _, version := range versions {
		for _, path := range []string{
			filepath.Join(e.php, version, "fpm", "conf.d", linkName),
			filepath.Join(e.php, version, "cli", "conf.d", linkName),
			filepath.Join(e.php, version, "mods-available", iniName),
		} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s was written", path)
			}
		}
	}

	if _, err := os.Lstat(e.manager.cfg.LibDir); !errors.Is(err, os.ErrNotExist) {
		names, _ := filepath.Glob(filepath.Join(e.manager.cfg.LibDir, "*"))
		t.Errorf("%s stayed, holding %v", e.manager.cfg.LibDir, names)
	}

	if len(e.reloaded) != 0 {
		t.Errorf("reloaded = %v, want no reload", e.reloaded)
	}
}

func TestTheLoaderIsTurnedOnForEachVersionIonCubeMakesOneFor(t *testing.T) {
	e := newEnv(t)

	state, err := e.manager.Enable(context.Background(), []string{"7.4", "8.3", "8.4"})
	if err != nil {
		t.Fatal(err)
	}

	if !state.Enabled || !slices.Equal(state.Versions, []string{"8.3", "8.4"}) || !slices.Equal(state.Missing, []string{"7.4"}) || state.Loader != Version {
		t.Errorf("state = %+v", state)
	}

	ini, _ := os.ReadFile(filepath.Join(e.php, "8.4", "mods-available", iniName))
	if !strings.Contains(string(ini), "zend_extension="+filepath.Join(e.manager.cfg.LibDir, "ioncube_loader_lin_8.4.so")) {
		t.Errorf("ini = %q", ini)
	}

	for _, sapi := range []string{"fpm", "cli"} {
		if target, err := os.Readlink(filepath.Join(e.php, "8.4", sapi, "conf.d", linkName)); err != nil || target != filepath.Join(e.php, "8.4", "mods-available", iniName) {
			t.Errorf("%s link = %q, %v", sapi, target, err)
		}
	}

	if loader, _ := os.ReadFile(filepath.Join(e.manager.cfg.LibDir, "ioncube_loader_lin_8.3.so")); string(loader) != "loader 8.3" {
		t.Errorf("loader = %q", loader)
	}

	if names, _ := filepath.Glob(filepath.Join(e.manager.cfg.LibDir, "*")); len(names) != 2 {
		t.Errorf("only the loaders of the versions here are kept, not the download: %v", names)
	}

	if !slices.Equal(e.reloaded, []string{"7.4", "8.3", "8.4"}) {
		t.Errorf("reloaded = %v", e.reloaded)
	}

	if status := e.manager.Status(context.Background(), []string{"7.4", "8.3", "8.4"}); !status.Enabled || !slices.Equal(status.Versions, []string{"8.3", "8.4"}) || status.Loader != Version {
		t.Errorf("status = %+v", status)
	}
}

func TestAPHPThatDoesNotStartWithTheLoaderGoesWithout(t *testing.T) {
	e := newEnv(t)
	e.broken["8.4"] = true

	state, err := e.manager.Enable(context.Background(), []string{"8.3", "8.4"})
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(state.Versions, []string{"8.3"}) || !slices.Equal(state.Missing, []string{"8.4"}) {
		t.Errorf("state = %+v", state)
	}

	if _, err := os.Lstat(filepath.Join(e.php, "8.4", "fpm", "conf.d", linkName)); !errors.Is(err, os.ErrNotExist) {
		t.Error("PHP 8.4 must not keep loading the loader")
	}
}

func TestTurningTheLoaderOffTakesItAway(t *testing.T) {
	e := newEnv(t)

	if _, err := e.manager.Enable(context.Background(), []string{"8.3", "8.4"}); err != nil {
		t.Fatal(err)
	}

	e.reloaded = nil

	state, err := e.manager.Disable(context.Background(), []string{"8.3", "8.4"})
	if err != nil || state.Enabled {
		t.Fatalf("state = %+v, err = %v", state, err)
	}

	for _, path := range []string{
		filepath.Join(e.php, "8.4", "fpm", "conf.d", linkName),
		filepath.Join(e.php, "8.4", "cli", "conf.d", linkName),
		filepath.Join(e.php, "8.4", "mods-available", iniName),
		e.manager.cfg.LibDir,
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s stayed", path)
		}
	}

	if !slices.Equal(e.reloaded, []string{"8.3", "8.4"}) || e.manager.Status(context.Background(), []string{"8.3", "8.4"}).Enabled {
		t.Errorf("reloaded = %v", e.reloaded)
	}
}

func TestADownloadThatIsNotThePinnedArchiveInstallsNothing(t *testing.T) {
	good := loaderArchive(t, "loader")
	other := loaderArchive(t, "tampered")
	page := []byte("<html>ionCube</html>")

	for name, c := range map[string]struct {
		handler http.HandlerFunc
		// sum is the download's SHA-256 a ChecksumError names, or empty
		// when the download fails before it is checked.
		sum string
	}{
		"another archive": {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(other) }, sha256Hex(other)},
		"a web page":      {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(page) }, sha256Hex(page)},
		"cut short":       {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(good[:len(good)/2]) }, sha256Hex(good[:len(good)/2])},
		"lost on the way": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(good)))
			_, _ = w.Write(good[:len(good)/2])
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.serve(t, c.handler)

			_, err := e.manager.Enable(context.Background(), []string{"8.3", "8.4"})

			var mismatch *ChecksumError
			switch {
			case err == nil:
				t.Fatal("the download was installed")
			case c.sum == "" && errors.As(err, &mismatch):
				t.Errorf("err = %v, want the failed download", err)
			case c.sum != "" && (!errors.As(err, &mismatch) || mismatch.SHA256 != c.sum || mismatch.Version != Version):
				t.Errorf("err = %v, want a checksum error for %s", err, c.sum)
			}

			e.assertNothingInstalled(t, "8.3", "8.4")
		})
	}
}

func TestAnUntrustedDownloadLeavesTheLoaderThatIsOnAlone(t *testing.T) {
	e := newEnv(t)

	if _, err := e.manager.Enable(context.Background(), []string{"8.3", "8.4"}); err != nil {
		t.Fatal(err)
	}

	e.reloaded = nil

	other := loaderArchive(t, "tampered")
	e.serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(other) })

	_, err := e.manager.Enable(context.Background(), []string{"8.3", "8.4"})

	var mismatch *ChecksumError
	if !errors.As(err, &mismatch) || !strings.Contains(err.Error(), "the ionCube Loader "+Version+" download does not have the SHA-256 this RAYXO version expects") {
		t.Fatalf("err = %v", err)
	}

	if loader, _ := os.ReadFile(filepath.Join(e.manager.cfg.LibDir, "ioncube_loader_lin_8.4.so")); string(loader) != "loader 8.4" {
		t.Errorf("loader = %q, want the one that was on", loader)
	}

	if names, _ := filepath.Glob(filepath.Join(e.manager.cfg.LibDir, "*")); len(names) != 2 {
		t.Errorf("the download must not stay: %v", names)
	}

	if status := e.manager.Status(context.Background(), []string{"8.3", "8.4"}); !status.Enabled || !slices.Equal(status.Versions, []string{"8.3", "8.4"}) {
		t.Errorf("status = %+v", status)
	}

	if len(e.reloaded) != 0 {
		t.Errorf("reloaded = %v, want no reload", e.reloaded)
	}
}

func TestAnArchiveIonCubeNoLongerOffersSaysSo(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusMovedPermanently, http.StatusNotFound, http.StatusGone} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			e := newEnv(t)
			e.serve(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/":
					_, _ = w.Write([]byte("<html>ionCube</html>"))
				case status < 400:
					// What ionCube sends for a download it does not have.
					http.Redirect(w, r, "/", status)
				default:
					w.WriteHeader(status)
				}
			})

			_, err := e.manager.Enable(context.Background(), []string{"8.4"})

			var unavailable *UnavailableError
			if !errors.As(err, &unavailable) || unavailable.Status != status || !strings.Contains(err.Error(), "ionCube no longer offers the ionCube Loader "+Version) {
				t.Fatalf("err = %v", err)
			}

			if requests := e.requests.Load(); requests != 1 {
				t.Errorf("ionCube was asked %d times: a redirect must not be followed", requests)
			}

			e.assertNothingInstalled(t, "8.4")
		})
	}
}

func TestAFailedDownloadChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })

	_, err := e.manager.Enable(context.Background(), []string{"8.4"})

	var unavailable *UnavailableError
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") || errors.As(err, &unavailable) {
		t.Errorf("err = %v", err)
	}

	e.assertNothingInstalled(t, "8.4")
}

func TestWithoutAChecksumNothingIsDownloaded(t *testing.T) {
	e := newEnv(t)
	e.manager.cfg.SHA256 = ""

	if _, err := e.manager.Enable(context.Background(), []string{"8.4"}); err == nil || !strings.Contains(err.Error(), "no checksum of the ionCube Loader") {
		t.Errorf("err = %v", err)
	}

	if requests := e.requests.Load(); requests != 0 {
		t.Errorf("ionCube was asked %d times", requests)
	}

	e.assertNothingInstalled(t, "8.4")
}

func TestWhatARestartLeftOfADownloadIsCleanedUp(t *testing.T) {
	e := newEnv(t)
	libDir := e.manager.cfg.LibDir

	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{".archive-1", ".loader-2"} {
		if err := os.WriteFile(filepath.Join(libDir, name), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := e.manager.Enable(context.Background(), []string{"8.3", "8.4"}); err != nil {
		t.Fatal(err)
	}

	if names, _ := filepath.Glob(filepath.Join(libDir, ".*")); len(names) != 0 {
		t.Errorf("left behind: %v", names)
	}

	if err := os.WriteFile(filepath.Join(libDir, ".archive-3"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := e.manager.Disable(context.Background(), []string{"8.3", "8.4"}); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(libDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s stayed", libDir)
	}
}

func TestEachArchitectureRAYXORunsOnHasAPinnedArchiveOfVersion(t *testing.T) {
	sha256Pattern := regexp.MustCompile(`^[0-9a-f]{64}$`)

	for goarch, arch := range map[string]string{"amd64": "x86-64", "arm64": "aarch64"} {
		cfg := configFor(goarch, nil, nil)

		if want := "https://downloads.ioncube.com/loader_downloads/ioncube_loaders_lin_" + arch + "_" + Version + ".tar.gz"; cfg.URL != want {
			t.Errorf("%s: URL = %q, want %q", goarch, cfg.URL, want)
		}

		if !sha256Pattern.MatchString(cfg.SHA256) || cfg.Version != Version {
			t.Errorf("%s: SHA256 = %q, Version = %q", goarch, cfg.SHA256, cfg.Version)
		}
	}

	if pins["amd64"].sha256 == pins["arm64"].sha256 {
		t.Error("each architecture has an archive of its own")
	}

	if cfg := configFor("riscv64", nil, nil); cfg.URL != "" || cfg.SHA256 != "" {
		t.Errorf("an architecture without a pin got %q, %q", cfg.URL, cfg.SHA256)
	}

	if DefaultConfig(nil, nil).URL != configFor(runtime.GOARCH, nil, nil).URL {
		t.Error("the real server's archive is its architecture's")
	}
}
