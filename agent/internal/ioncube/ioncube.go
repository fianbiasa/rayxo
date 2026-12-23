// Package ioncube installs the ionCube Loader, which PHP needs to run
// software encoded with ionCube, such as WHMCS. The loader is ionCube's own
// closed software, free to use: it is only downloaded, from ionCube over
// HTTPS, once the administrator turns it on in the panel, and taken away
// again when it is turned off.
//
// Every RAYXO version installs one release of the loader, Version, and
// trusts only the archive of it whose SHA-256 it carries for the server's
// architecture. ionCube publishes no checksums, and its unversioned archive
// always holds its latest build, so the archive is ionCube's versioned one.
// It is downloaded whole and checked before anything in it is used: a
// download that does not match installs nothing. A newer loader comes with
// a newer RAYXO version.
//
// The loader of each installed PHP version that ionCube makes one for goes
// into LibDir, root's and read-only for everyone else, and PHP loads it
// first of all its extensions, for the websites (fpm) and the command line
// (cli, which cron jobs and SSH use inside their jails): through
// mods-available/ioncube.ini, linked from conf.d as 00-ioncube.ini. A
// version whose PHP does not start with it goes without it.
package ioncube

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"rayxo/agent/internal/runner"
)

// Version is the release of the ionCube Loader this RAYXO version installs.
//
// To move to a newer one, take its version from
// https://www.ioncube.com/loaders.php, download
// ioncube_loaders_lin_<arch>_<version>.tar.gz from ionCube's loader_downloads
// for each architecture in pins, and put its SHA-256 there.
const Version = "15.5.1"

// downloads is where ionCube keeps its archives of loaders.
const downloads = "https://downloads.ioncube.com/loader_downloads/"

// pins are ionCube's archives of Version for the architectures RAYXO runs
// on, by Go's name for them: ionCube's name, and the archive's SHA-256.
var pins = map[string]struct{ arch, sha256 string }{
	"amd64": {"x86-64", "739962bd012e77ee82bf01f77a9641f050e4be057f0a5d1a95fe59ce11fd62ba"},
	"arm64": {"aarch64", "b091974aa80a76bd798d71fd5209797d93749b0be13eaff978a3dbe0106b9e1f"},
}

const (
	// maxArchive bounds the download: ionCube's archive is about 30 MB.
	maxArchive = 256 << 20
	// maxLoader bounds one loader in it.
	maxLoader = 64 << 20
	// iniName is the file PHP reads in mods-available, linked from conf.d
	// as linkName.
	iniName  = "ioncube.ini"
	linkName = "00-ioncube.ini"
)

// loaderPattern is a loader in ionCube's archive, for PHP <version>; the
// thread-safe builds (_ts) are not for PHP-FPM.
var loaderPattern = regexp.MustCompile(`^ioncube/ioncube_loader_lin_([0-9]+\.[0-9]+)\.so$`)

// versionPattern finds the loader's version in what php -v prints.
var versionPattern = regexp.MustCompile(`ionCube PHP Loader(?: \+ ionCube24)? v?([0-9]+(?:\.[0-9]+)+)`)

// Config says where the loader comes from and goes.
type Config struct {
	// URL is ionCube's archive of the loaders of Version for this machine.
	URL string
	// SHA256 is that archive's SHA-256, in lowercase hex: nothing is
	// installed from a download that does not have it, nor without one.
	SHA256 string
	// Version is the release of the loaders in the archive.
	Version string
	// LibDir holds the loaders.
	LibDir string
	// PHPDir holds the settings of every PHP version, /etc/php.
	PHPDir string
	// Client downloads the archive, without following redirects.
	Client *http.Client
	// PHP runs php<version> with args and returns what it printed.
	PHP func(ctx context.Context, version string, args ...string) (string, error)
	// Reload makes the PHP-FPM pools of version read their settings again.
	Reload func(ctx context.Context, version string) error
}

// DefaultConfig is the real server's: ionCube's archive of Version for its
// architecture, and the loaders in /usr/local/lib/rayxo/ioncube.
func DefaultConfig(php func(ctx context.Context, version string, args ...string) (string, error), reload func(ctx context.Context, version string) error) Config {
	return configFor(runtime.GOARCH, php, reload)
}

// NewSystem is the real server's ionCube Loader: php<version> runs PHP, and
// every running PHP-FPM pool of a version reloads. The pools of suspended
// accounts stay stopped.
func NewSystem() *Manager {
	php := func(ctx context.Context, version string, args ...string) (string, error) {
		output, err := runner.Run(ctx, "/usr/bin/php"+version, args...)

		return string(output), err
	}

	reload := func(ctx context.Context, version string) error {
		_, err := runner.Run(ctx, "/usr/bin/systemctl", "try-reload-or-restart", "rayxo-php"+strings.ReplaceAll(version, ".", "")+"@*.service")

		return err
	}

	return New(DefaultConfig(php, reload))
}

// configFor is the real server's Config on the architecture goarch. One
// RAYXO has no pin for gets no archive, which Enable refuses.
func configFor(goarch string, php func(ctx context.Context, version string, args ...string) (string, error), reload func(ctx context.Context, version string) error) Config {
	cfg := Config{
		Version: Version,
		LibDir:  "/usr/local/lib/rayxo/ioncube",
		PHPDir:  "/etc/php",
		Client:  &http.Client{Timeout: 10 * time.Minute},
		PHP:     php,
		Reload:  reload,
	}

	if pin, ok := pins[goarch]; ok {
		cfg.URL = downloads + "ioncube_loaders_lin_" + pin.arch + "_" + Version + ".tar.gz"
		cfg.SHA256 = pin.sha256
	}

	return cfg
}

// ChecksumError is a download that is not the archive this RAYXO version
// trusts: nothing in it was installed.
type ChecksumError struct {
	Version string
	// SHA256 is the download's.
	SHA256 string
}

func (e *ChecksumError) Error() string {
	return "the ionCube Loader " + e.Version + " download does not have the SHA-256 this RAYXO version expects (it has " +
		e.SHA256 + "), so nothing was installed"
}

// UnavailableError is an archive ionCube no longer offers: it answers HTTP
// 404 or 410, or a redirect, which is what it sends for a download it does
// not have (to its home page).
type UnavailableError struct {
	Version string
	Status  int
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("ionCube no longer offers the ionCube Loader %s that this RAYXO version installs (HTTP %d); update RAYXO to install a newer one",
		e.Version, e.Status)
}

// Manager turns the loader on and off.
type Manager struct {
	cfg Config
}

// New returns a Manager for cfg.
func New(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// State is which PHP versions load the loader, and its version.
type State struct {
	Enabled  bool     `json:"enabled"`
	Versions []string `json:"versions"`
	// Missing are the versions ionCube makes no loader for, or whose PHP
	// does not start with it.
	Missing []string `json:"missing"`
	Loader  string   `json:"loader"`
}

// Status reports which of versions load the loader now.
func (m *Manager) Status(ctx context.Context, versions []string) State {
	state := State{Versions: []string{}, Missing: []string{}}

	for _, version := range versions {
		if !m.installed(version) {
			continue
		}

		state.Versions = append(state.Versions, version)

		if state.Loader == "" {
			state.Loader = m.loaderVersion(ctx, version)
		}
	}

	state.Enabled = len(state.Versions) > 0

	return state
}

// Enable downloads ionCube's loaders and turns them on for each of
// versions it has one for, then reloads their PHP-FPM pools. A download
// that is not the archive of Config.SHA256 changes nothing.
func (m *Manager) Enable(ctx context.Context, versions []string) (State, error) {
	if m.cfg.URL == "" || m.cfg.SHA256 == "" {
		return State{}, fmt.Errorf("this RAYXO version has no checksum of the ionCube Loader for this server's architecture (%s), so it installs none", runtime.GOARCH)
	}

	if err := os.MkdirAll(m.cfg.LibDir, 0o755); err != nil {
		return State{}, fmt.Errorf("create %s: %w", m.cfg.LibDir, err)
	}

	m.removeTemp()

	found, err := m.download(ctx, versions)
	if err != nil {
		// Turning the loader on for the first time leaves no empty folder.
		_ = os.Remove(m.cfg.LibDir)

		return State{}, err
	}

	state := State{Enabled: true, Versions: []string{}, Missing: []string{}}

	for _, version := range versions {
		if !found[version] {
			state.Missing = append(state.Missing, version)
			m.remove(version)

			continue
		}

		if err := m.link(version); err != nil {
			return state, err
		}

		// A PHP that does not start with the loader goes without it.
		loader := m.loaderVersion(ctx, version)
		if loader == "" {
			m.remove(version)
			state.Missing = append(state.Missing, version)

			continue
		}

		state.Versions = append(state.Versions, version)
		state.Loader = loader
	}

	state.Enabled = len(state.Versions) > 0

	return state, m.reload(ctx, versions)
}

// Disable takes the loader away from every one of versions and reloads
// their PHP-FPM pools.
func (m *Manager) Disable(ctx context.Context, versions []string) (State, error) {
	for _, version := range versions {
		m.remove(version)
	}

	m.removeTemp()
	_ = os.Remove(m.cfg.LibDir)

	return State{Versions: []string{}, Missing: []string{}}, m.reload(ctx, versions)
}

// download fetches ionCube's archive, checks it, and keeps the loader of
// each of versions it holds, replacing the one there.
func (m *Manager) download(ctx context.Context, versions []string) (map[string]bool, error) {
	archive, err := m.fetch(ctx)
	if err != nil {
		return nil, err
	}

	defer discard(archive)

	return m.extract(archive, versions)
}

// fetch downloads ionCube's archive into a file of LibDir, which it
// returns rewound once the archive has the SHA-256 of Config. A download
// that does not, whole or cut short, is deleted before anything in it is
// read. A redirect is not followed: ionCube sends a download it does not
// have to its home page.
func (m *Manager) fetch(ctx context.Context) (*os.File, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, m.cfg.URL, nil)
	if err != nil {
		return nil, err
	}

	client := *m.cfg.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download the ionCube Loader %s: %w", m.cfg.Version, err)
	}
	defer response.Body.Close()

	switch status := response.StatusCode; {
	case status == http.StatusOK:
	case status == http.StatusNotFound || status == http.StatusGone || (status >= 300 && status < 400):
		return nil, &UnavailableError{Version: m.cfg.Version, Status: status}
	default:
		return nil, fmt.Errorf("download the ionCube Loader %s: HTTP %d", m.cfg.Version, status)
	}

	archive, err := os.CreateTemp(m.cfg.LibDir, ".archive-*")
	if err != nil {
		return nil, fmt.Errorf("save the ionCube Loader download: %w", err)
	}

	hash := sha256.New()

	if _, err := io.Copy(io.MultiWriter(archive, hash), io.LimitReader(response.Body, maxArchive)); err != nil {
		discard(archive)

		return nil, fmt.Errorf("download the ionCube Loader %s: %w", m.cfg.Version, err)
	}

	if sum := hex.EncodeToString(hash.Sum(nil)); sum != m.cfg.SHA256 {
		discard(archive)

		return nil, &ChecksumError{Version: m.cfg.Version, SHA256: sum}
	}

	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		discard(archive)

		return nil, fmt.Errorf("read the ionCube Loader download: %w", err)
	}

	return archive, nil
}

// extract keeps the loader of each of versions that archive holds,
// replacing the one there.
func (m *Manager) extract(archive io.Reader, versions []string) (map[string]bool, error) {
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return nil, fmt.Errorf("the ionCube Loader download is damaged: %w", err)
	}
	defer compressed.Close()

	found := map[string]bool{}
	reader := tar.NewReader(compressed)

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return found, nil
		}

		if err != nil {
			return nil, fmt.Errorf("the ionCube Loader download is damaged: %w", err)
		}

		match := loaderPattern.FindStringSubmatch(strings.TrimPrefix(header.Name, "./"))
		if match == nil || header.Typeflag != tar.TypeReg || header.Size > maxLoader || !slices.Contains(versions, match[1]) {
			continue
		}

		if err := m.keep(match[1], reader, header.Size); err != nil {
			return nil, err
		}

		found[match[1]] = true
	}
}

// discard closes and deletes a downloaded archive.
func discard(archive *os.File) {
	_ = archive.Close()
	_ = os.Remove(archive.Name())
}

// removeTemp deletes what a download that a restart of the agent cut short
// left in LibDir: the archive, and the loader it was saving.
func (m *Manager) removeTemp() {
	for _, pattern := range []string{".archive-*", ".loader-*"} {
		names, _ := filepath.Glob(filepath.Join(m.cfg.LibDir, pattern))

		for _, name := range names {
			_ = os.Remove(name)
		}
	}
}

// keep writes the loader of version from content, then renames it into
// place, so PHP never loads half of one.
func (m *Manager) keep(version string, content io.Reader, size int64) error {
	temp, err := os.CreateTemp(m.cfg.LibDir, ".loader-*")
	if err != nil {
		return fmt.Errorf("save the ionCube Loader for PHP %s: %w", version, err)
	}

	defer func() { _ = os.Remove(temp.Name()) }()

	_, err = io.CopyN(temp, content, size)
	if err == nil {
		err = temp.Chmod(0o644)
	}

	if closed := temp.Close(); err == nil {
		err = closed
	}

	if err == nil {
		err = os.Rename(temp.Name(), m.loaderPath(version))
	}

	if err != nil {
		return fmt.Errorf("save the ionCube Loader for PHP %s: %w", version, err)
	}

	return nil
}

// link writes the settings that load the loader of version, and links
// them into the settings of PHP-FPM and of the command line.
func (m *Manager) link(version string) error {
	ini := filepath.Join(m.cfg.PHPDir, version, "mods-available", iniName)
	content := "; Written by rayxod: the ionCube Loader, turned on in the panel's server settings.\n" +
		"zend_extension=" + m.loaderPath(version) + "\n"

	if err := os.WriteFile(ini, []byte(content), 0o644); err != nil {
		return fmt.Errorf("turn on the ionCube Loader for PHP %s: %w", version, err)
	}

	for _, sapi := range []string{"fpm", "cli"} {
		dir := filepath.Join(m.cfg.PHPDir, version, sapi, "conf.d")
		if _, err := os.Stat(dir); err != nil {
			continue
		}

		link := filepath.Join(dir, linkName)
		_ = os.Remove(link)

		if err := os.Symlink(ini, link); err != nil {
			return fmt.Errorf("turn on the ionCube Loader for PHP %s: %w", version, err)
		}
	}

	return nil
}

// remove takes the loader of version away: its settings and the loader.
func (m *Manager) remove(version string) {
	for _, sapi := range []string{"fpm", "cli"} {
		_ = os.Remove(filepath.Join(m.cfg.PHPDir, version, sapi, "conf.d", linkName))
	}

	_ = os.Remove(filepath.Join(m.cfg.PHPDir, version, "mods-available", iniName))
	_ = os.Remove(m.loaderPath(version))
}

// installed reports whether PHP version loads the loader.
func (m *Manager) installed(version string) bool {
	_, link := os.Stat(filepath.Join(m.cfg.PHPDir, version, "fpm", "conf.d", linkName))
	_, loader := os.Stat(m.loaderPath(version))

	return link == nil && loader == nil
}

// loaderVersion is the version of the loader PHP version runs with, or
// empty when it does not start with it.
func (m *Manager) loaderVersion(ctx context.Context, version string) string {
	output, err := m.cfg.PHP(ctx, version, "-v")
	if err != nil {
		return ""
	}

	if match := versionPattern.FindStringSubmatch(output); match != nil {
		return match[1]
	}

	return ""
}

func (m *Manager) reload(ctx context.Context, versions []string) error {
	var errs []error

	for _, version := range versions {
		errs = append(errs, m.cfg.Reload(ctx, version))
	}

	return errors.Join(errs...)
}

func (m *Manager) loaderPath(version string) string {
	return filepath.Join(m.cfg.LibDir, "ioncube_loader_lin_"+version+".so")
}
