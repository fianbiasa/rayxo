// Package software shows what the server runs websites with and changes the
// part an administrator may choose: the PHP versions and their extensions.
//
// A change is a run of apt, which takes minutes and may outlive the agent.
// So Start only checks it and hands it to "rayxo software-job" in a systemd
// unit of its own (package detached), and Apply is what that command does.
// setup.sh reads the two lists Apply keeps, so an update of the panel neither
// brings back what was removed nor forgets what was added.
package software

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/ioncube"
	"rayxo/agent/internal/runner"
	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/webserver"
)

const (
	aptGetProgram       = "/usr/bin/apt-get"
	aptCacheProgram     = "/usr/bin/apt-cache"
	dpkgQueryProgram    = "/usr/bin/dpkg-query"
	alternativesProgram = "/usr/bin/update-alternatives"
	systemctlProgram    = "/usr/bin/systemctl"
	a2disconfProgram    = "/usr/sbin/a2disconf"
	composerProgram     = "/usr/local/bin/composer"
	wpProgram           = "/usr/local/bin/wp"
)

// ErrRunning means an earlier change is still running.
var ErrRunning = detached.ErrRunning

// websites is what a change needs of the websites' PHP-FPM pools.
// webserver.Manager implements it.
type websites interface {
	PHPVersions() ([]string, error)
	CheckPHPUnused(version string) error
	RemovePools(ctx context.Context, version string) error
}

// loader is the ionCube Loader. ioncube.Manager implements it.
type loader interface {
	Status(ctx context.Context, versions []string) ioncube.State
	Enable(ctx context.Context, versions []string) (ioncube.State, error)
	Disable(ctx context.Context, versions []string) (ioncube.State, error)
}

// Config holds what the package reads and changes.
type Config struct {
	// Program is the rayxo command of the active release, and Unit the
	// transient systemd service it runs a change in.
	Program   string
	Unit      string
	LogFile   string
	StateFile string
	// VersionsFile lists the PHP versions websites can use, one per line,
	// and ExtensionsFile what was added to them, "<version> <extension>"
	// per line. setup.sh installs both on every run.
	VersionsFile   string
	ExtensionsFile string
	// PolicyFile keeps packages from starting services while it exists.
	PolicyFile string
	// ApacheConfDir holds the configuration snippets Apache loads.
	ApacheConfDir string
	// ReleaseDir is the active release, with phpMyAdmin and Roundcube.
	ReleaseDir string
	// PHPFPMDir holds the PHP-FPM binary of every version.
	PHPFPMDir string
	// Run runs a program with env added to a fixed environment, and
	// returns its standard output.
	Run func(ctx context.Context, env []string, program string, args ...string) ([]byte, error)
	// Apt runs apt-get, everything it prints going to out.
	Apt func(ctx context.Context, out io.Writer, args ...string) error
	// Websites and IonCube are the server's own.
	Websites websites
	IonCube  loader
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// DefaultConfig returns the locations and operations used on a server.
func DefaultConfig() Config {
	return Config{
		Program:        "/usr/local/rayxo/bin/rayxo",
		Unit:           "rayxo-software",
		LogFile:        "/var/log/rayxo/software.log",
		StateFile:      "/var/lib/rayxo/software.json",
		VersionsFile:   "/etc/rayxo/php-versions",
		ExtensionsFile: "/etc/rayxo/php-extensions",
		PolicyFile:     "/usr/sbin/policy-rc.d",
		ApacheConfDir:  "/etc/apache2/conf-enabled",
		ReleaseDir:     "/usr/local/rayxo/current",
		PHPFPMDir:      "/usr/sbin",
		Run: func(ctx context.Context, env []string, program string, args ...string) ([]byte, error) {
			return runner.RunEnv(ctx, env, nil, program, args...)
		},
		Apt:      apt,
		Websites: webserver.New(webserver.DefaultConfig()),
		IonCube:  ioncube.NewSystem(),
	}
}

// apt runs apt-get without questions, keeping changed configuration files as
// setup.sh does. needrestart stays out of it: adding an extension is no
// reason to restart the database, and Apply reloads the pools it concerns.
func apt(ctx context.Context, out io.Writer, args ...string) error {
	options := []string{
		"-y", "-q",
		"-o", "DPkg::Lock::Timeout=300",
		"-o", "Dpkg::Options::=--force-confdef",
		"-o", "Dpkg::Options::=--force-confold",
		"-o", "Dpkg::Use-Pty=0",
		"-o", "Acquire::Retries=3",
	}

	cmd := exec.CommandContext(ctx, aptGetProgram, append(options, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C",
		"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1",
	}
	cmd.Stdout = out
	cmd.Stderr = out

	return cmd.Run()
}

// Manager shows the server's software and changes it.
type Manager struct {
	cfg Config
}

// New returns a Manager for cfg. It does not touch the system.
func New(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// State is the latest change.
type State struct {
	Change
	detached.Run
}

func (m *Manager) job() detached.Job {
	return detached.Job{
		Unit:        m.cfg.Unit,
		Description: "RAYXO: change the server's software",
		LogFile:     m.cfg.LogFile,
		StateFile:   m.cfg.StateFile,
		Run: func(ctx context.Context, program string, args ...string) ([]byte, error) {
			return m.cfg.Run(ctx, nil, program, args...)
		},
		Now: m.cfg.Now,
	}
}

// Start makes change in the background. It refuses while an earlier one is
// still going (ErrRunning). A PHP version that goes loses its pools first,
// and stays while a website runs on it (*webserver.PHPInUseError).
func (m *Manager) Start(ctx context.Context, change Change) error {
	if err := change.Validate(); err != nil {
		return err
	}

	job := m.job()

	if job.Running(ctx) {
		return ErrRunning
	}

	if change.Operation == RemovePHP {
		if err := m.cfg.Websites.RemovePools(ctx, change.PHPVersion); err != nil {
			return err
		}
	}

	if change.Extensions == nil {
		change.Extensions = []string{}
	}

	command := append([]string{m.cfg.Program, JobCommand, change.Operation, change.PHPVersion}, change.Extensions...)

	return job.Start(ctx, State{Change: change, Run: job.Started()}, command...)
}

// Status reports the latest change, or nil when there was none.
func (m *Manager) Status(ctx context.Context) (*State, error) {
	var state State

	if found, err := m.job().Status(ctx, &state, &state.Run); err != nil || !found {
		return nil, err
	}

	return &state, nil
}

// Running reports whether a change is still running.
func (m *Manager) Running(ctx context.Context) bool {
	return m.job().Running(ctx)
}

// Overview is what the server runs websites with.
type Overview struct {
	PHP []PHP `json:"php"`
	// CommandLine is the version "php" runs in a terminal and in cron jobs
	// that name none; empty when there is no such command.
	CommandLine string        `json:"command_line"`
	IonCube     ioncube.State `json:"ioncube"`
	Software    []Program     `json:"software"`
}

// PHP is one PHP version, installed or on offer in the package repository.
type PHP struct {
	Version string `json:"version"`
	// Release is the full version, such as 8.3.38: the installed one, or
	// the one an installation would give.
	Release   string `json:"release"`
	Installed bool   `json:"installed"`
	// UpdateRelease is the full version an update gives, and UpdatePackages
	// how many packages it replaces; empty and 0 when there is none. Both
	// versions are the same when only a build or an extension is newer.
	UpdateRelease  string `json:"update_release"`
	UpdatePackages int    `json:"update_packages"`
	// Panel marks the version the panel runs on.
	Panel bool `json:"panel"`
	// Extensions are those that can be added to an installed version.
	Extensions []Extension `json:"extensions"`
}

// Extension is an extension of one PHP version.
type Extension struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
}

// Program is other software of the server and its version.
type Program struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// fpmPackagePattern matches the PHP-FPM package of a PHP version.
var fpmPackagePattern = regexp.MustCompile(`(?m)^php([0-9]\.[0-9])-fpm$`)

// Overview lists the PHP versions, oldest first, with their extensions, and
// the other software. It changes nothing.
func (m *Manager) Overview(ctx context.Context) (Overview, error) {
	names, err := m.cfg.Run(ctx, nil, aptCacheProgram, "pkgnames", "php")
	if err != nil {
		return Overview{}, fmt.Errorf("list the PHP packages: %w", err)
	}

	var versions []string
	for _, match := range fpmPackagePattern.FindAllStringSubmatch(string(names), -1) {
		if validate.PHPVersion(match[1]) == nil {
			versions = append(versions, match[1])
		}
	}

	slices.Sort(versions)
	versions = slices.Compact(versions)

	var wanted []string
	for _, version := range versions {
		wanted = append(wanted, packageName(version, "fpm"))
		for _, extension := range extensions {
			wanted = append(wanted, packageName(version, extension.name))
		}
	}

	packages, err := m.packages(ctx, wanted)
	if err != nil {
		return Overview{}, err
	}

	updates, err := m.phpUpdates(ctx)
	if err != nil {
		return Overview{}, err
	}

	overview := Overview{PHP: []PHP{}, CommandLine: commandLineVersion(m.alternative(ctx, "php"))}

	var installed []string

	for _, version := range versions {
		fpm := packages[packageName(version, "fpm")]
		php := PHP{Version: version, Installed: fpm.installed != "", Panel: version == PanelPHP, Extensions: []Extension{}}

		switch {
		case php.Installed:
			php.Release = release(fpm.installed)
			installed = append(installed, version)

			if packages := len(updates[version]); packages > 0 {
				php.UpdateRelease, php.UpdatePackages = release(fpm.candidate), packages
			}
		case fpm.candidate != "":
			php.Release = release(fpm.candidate)
		default:
			// Only other packages speak of it.
			continue
		}

		if php.Installed {
			for _, extension := range extensions {
				found := packages[packageName(version, extension.name)]
				if found.installed != "" || found.candidate != "" {
					php.Extensions = append(php.Extensions, Extension{Name: extension.name, Installed: found.installed != ""})
				}
			}
		}

		overview.PHP = append(overview.PHP, php)
	}

	overview.IonCube = m.cfg.IonCube.Status(ctx, installed)
	if overview.IonCube.Enabled {
		for _, version := range installed {
			if !slices.Contains(overview.IonCube.Versions, version) {
				overview.IonCube.Missing = append(overview.IonCube.Missing, version)
			}
		}
	}

	overview.Software = m.programs(ctx)

	return overview, nil
}

// aptPackage is what apt knows of a package: the version installed and the
// one it would install, each empty when there is none.
type aptPackage struct {
	installed string
	candidate string
}

// packages looks names up; those apt does not know are missing.
func (m *Manager) packages(ctx context.Context, names []string) (map[string]aptPackage, error) {
	found := map[string]aptPackage{}
	if len(names) == 0 {
		return found, nil
	}

	output, err := m.cfg.Run(ctx, nil, aptCacheProgram, append([]string{"policy"}, names...)...)
	if err != nil {
		return nil, fmt.Errorf("look up packages: %w", err)
	}

	name := ""

	for line := range strings.Lines(string(output)) {
		line = strings.TrimRight(line, "\n")

		if !strings.HasPrefix(line, " ") {
			name = strings.TrimSuffix(line, ":")

			continue
		}

		key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
		if value == "(none)" {
			value = ""
		}

		entry := found[name]

		switch key {
		case "Installed":
			entry.installed = value
		case "Candidate":
			entry.candidate = value
		default:
			continue
		}

		found[name] = entry
	}

	return found, nil
}

// packageName is the package of extension or part name of a PHP version.
func packageName(version, name string) string {
	return "php" + version + "-" + name
}

// release shortens a package version to the version of the software itself:
// 1:7.4.33-43+deb.sury.org~1 to 7.4.33.
func release(version string) string {
	if _, rest, ok := strings.Cut(version, ":"); ok {
		version = rest
	}

	if end := strings.IndexAny(version, "-+~"); end >= 0 {
		version = version[:end]
	}

	return version
}

// alternative is the program the system's command name runs, or empty.
func (m *Manager) alternative(ctx context.Context, name string) string {
	output, err := m.cfg.Run(ctx, nil, alternativesProgram, "--query", name)
	if err != nil {
		return ""
	}

	for line := range strings.Lines(string(output)) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Value: "); ok && value != "none" {
			return value
		}
	}

	return ""
}

// commandLineVersion is the PHP version of program, /usr/bin/php8.4.
func commandLineVersion(program string) string {
	version := strings.TrimPrefix(filepath.Base(program), "php")
	if validate.PHPVersion(version) != nil {
		return ""
	}

	return version
}

// serverPackages are the other software of the server, by package.
var serverPackages = []struct{ name, packageName string }{
	{"Nginx", "nginx"},
	{"Apache", "apache2"},
	{"MariaDB", "mariadb-server"},
	{"PostgreSQL", "postgresql"},
	{"Redis", "redis-server"},
	{"PowerDNS", "pdns-server"},
	{"Postfix", "postfix"},
	{"Dovecot", "dovecot-core"},
	{"Rspamd", "rspamd"},
	{"ClamAV", "clamav-daemon"},
	{"Pure-FTPd", "pure-ftpd-mysql"},
	{"Node.js", "nodejs"},
	{"Python", "python3"},
}

// roundcubePattern finds Roundcube's version in its source.
var roundcubePattern = regexp.MustCompile(`define\('RCMAIL_VERSION', '([0-9][^']*)'\)`)

// toolPattern finds the version Composer and WP-CLI print.
var toolPattern = regexp.MustCompile(`(?m)^(?:Composer version|WP-CLI) ([0-9][0-9A-Za-z.\-]*)`)

// programs lists the other software that is installed and its versions.
func (m *Manager) programs(ctx context.Context) []Program {
	names := make([]string, 0, len(serverPackages))
	for _, entry := range serverPackages {
		names = append(names, entry.packageName)
	}

	installed := m.installedPackages(ctx, names...)
	programs := []Program{}

	add := func(name, version string) {
		if version != "" {
			programs = append(programs, Program{Name: name, Version: version})
		}
	}

	for _, entry := range serverPackages {
		add(entry.name, release(installed[entry.packageName]))
	}

	tool := func(program string, args ...string) string {
		// Both run as root here only to say their version, and Composer
		// wants a home even for that.
		output, err := m.cfg.Run(ctx, []string{"COMPOSER_HOME=/root/.config/composer", "COMPOSER_ALLOW_SUPERUSER=1"}, program, args...)
		if err != nil {
			return ""
		}

		if match := toolPattern.FindSubmatch(output); match != nil {
			return string(match[1])
		}

		return ""
	}

	add("Composer", tool(composerProgram, "--version", "--no-ansi", "--no-interaction"))
	add("WP-CLI", tool(wpProgram, "--version", "--allow-root"))

	if dates, _ := filepath.Glob(filepath.Join(m.cfg.ReleaseDir, "phpmyadmin", "RELEASE-DATE-*")); len(dates) > 0 {
		add("phpMyAdmin", strings.TrimPrefix(filepath.Base(dates[0]), "RELEASE-DATE-"))
	}

	if source, err := os.ReadFile(filepath.Join(m.cfg.ReleaseDir, "roundcube/program/include/iniset.php")); err == nil {
		if match := roundcubePattern.FindSubmatch(source); match != nil {
			add("Roundcube", string(match[1]))
		}
	}

	return programs
}

// installedPackages returns the versions of the installed packages that
// match patterns, by name. A pattern may match none.
func (m *Manager) installedPackages(ctx context.Context, patterns ...string) map[string]string {
	installed := map[string]string{}

	// dpkg-query fails when a pattern matches nothing, but still lists the
	// others.
	output, _ := m.cfg.Run(ctx, nil, dpkgQueryProgram,
		append([]string{"-W", "-f", "${Package}\t${Version}\t${db:Status-Status}\n"}, patterns...)...)

	for line := range strings.Lines(string(output)) {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) == 3 && fields[2] == "installed" {
			installed[fields[0]] = fields[1]
		}
	}

	return installed
}
