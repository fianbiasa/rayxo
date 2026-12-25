package software

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"rayxo/agent/internal/validate"
)

// JobCommand is the rayxo command a change runs in, followed by the
// operation, the PHP version and the extensions. It belongs to rayxo rather
// than rayxod because every older rayxo refuses a command it does not know.
const JobCommand = "software-job"

// policyMarker marks the PolicyFile setup.sh and this package write, so
// either recognizes one an interrupted run of the other left behind.
const policyMarker = "# rayxo setup.sh: temporary"

// JobMain makes the change args name and exits as a program does. Its output
// is the log the panel shows.
func JobMain(args []string) int {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: rayxo "+JobCommand+" <operation> <php-version> [extension...]")

		return 2
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "rayxo "+JobCommand+" must run as root")

		return 1
	}

	// The unit's shell keeps its log to root; what is installed is for
	// everyone.
	syscall.Umask(0o022)

	// When the server shuts down, apt gets the signal too and stops; this
	// waits for it, to leave no PolicyFile behind. (Ignoring the signals
	// would make apt ignore them as well.)
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTERM, syscall.SIGHUP)

	change := Change{Operation: args[0], PHPVersion: args[1], Extensions: args[2:]}
	if err := New(DefaultConfig()).Apply(context.Background(), change, os.Stdout); err != nil {
		fmt.Printf("FAILED: %v\n", err)

		return 1
	}

	return 0
}

// Apply makes change, telling out what it does.
func (m *Manager) Apply(ctx context.Context, change Change, out io.Writer) error {
	if err := change.Validate(); err != nil {
		return err
	}

	switch change.Operation {
	case InstallPHP:
		return m.installPHP(ctx, change.PHPVersion, out)
	case RemovePHP:
		return m.removePHP(ctx, change.PHPVersion, out)
	case UpdatePHP:
		return m.updatePHP(ctx, change.PHPVersion, out)
	case CheckPHP:
		return m.checkPHP(ctx, out)
	default:
		return m.setExtensions(ctx, change.PHPVersion, change.Extensions, out)
	}
}

// installPHP installs a PHP version as setup.sh does: the packages every
// version gets, without the distribution's own PHP-FPM service, which would
// run a pool shared by everyone.
func (m *Manager) installPHP(ctx context.Context, version string, out io.Writer) error {
	step(out, "Installing PHP %s", version)
	m.updateLists(ctx, out)

	names := make([]string, 0, len(basePackages))
	for _, name := range basePackages {
		names = append(names, packageName(version, name))
	}

	found, err := m.packages(ctx, names)
	if err != nil {
		return err
	}

	if found[packageName(version, "fpm")].candidate == "" {
		return fmt.Errorf("the package repository has no PHP %s", version)
	}

	names = slices.DeleteFunc(names, func(name string) bool { return found[name].candidate == "" })

	// The newest version installed would become what "php" runs in every
	// terminal and cron job.
	commands := map[string]string{}
	for _, name := range []string{"php", "phar", "phar.phar"} {
		commands[name] = m.alternative(ctx, name)
	}

	if err := m.install(ctx, out, names); err != nil {
		return err
	}

	for _, name := range slices.Sorted(maps.Keys(commands)) {
		if before := commands[name]; before != "" && m.alternative(ctx, name) != before {
			if _, err := m.cfg.Run(ctx, nil, alternativesProgram, "--set", name, before); err != nil {
				return fmt.Errorf("keep %s as the command %s: %w", before, name, err)
			}
		}
	}

	if err := m.disableSharedPool(ctx, version); err != nil {
		return err
	}

	if _, err := m.modules(ctx, version); err != nil {
		return fmt.Errorf("PHP %s does not start: %w", version, err)
	}

	if err := m.changeVersions(func(versions []string) []string { return append(versions, version) }); err != nil {
		return err
	}

	m.followIonCube(ctx, version, out)
	step(out, "PHP %s is ready for websites", version)

	return nil
}

// disableSharedPool turns off the PHP-FPM service the package of version
// brings, and its use by Apache. The panel's own version keeps its service.
func (m *Manager) disableSharedPool(ctx context.Context, version string) error {
	if version == PanelPHP {
		return nil
	}

	service := packageName(version, "fpm")

	if _, err := m.cfg.Run(ctx, nil, systemctlProgram, "disable", "--now", service+".service"); err != nil {
		return fmt.Errorf("turn off the shared pool of PHP %s: %w", version, err)
	}

	if _, err := os.Lstat(filepath.Join(m.cfg.ApacheConfDir, service+".conf")); err != nil {
		return nil
	}

	if _, err := m.cfg.Run(ctx, nil, a2disconfProgram, "-q", service); err != nil {
		return fmt.Errorf("turn off the shared pool of PHP %s in Apache: %w", version, err)
	}

	return nil
}

// followIonCube gives version the ionCube Loader when the others have it.
// PHP works without it, so a failure is only told.
func (m *Manager) followIonCube(ctx context.Context, version string, out io.Writer) {
	versions, err := m.cfg.Websites.PHPVersions()
	if err != nil || !m.cfg.IonCube.Status(ctx, versions).Enabled {
		return
	}

	step(out, "Installing the ionCube Loader for PHP %s", version)

	state, err := m.cfg.IonCube.Enable(ctx, []string{version})

	switch {
	case err != nil:
		note(out, "The ionCube Loader was not installed: %v", err)
	case len(state.Versions) == 0:
		note(out, "ionCube has no loader for PHP %s yet", version)
	default:
		note(out, "ionCube Loader %s", state.Loader)
	}
}

// checkPHP refreshes what the repositories offer, which Overview compares
// the installed packages with.
func (m *Manager) checkPHP(ctx context.Context, out io.Writer) error {
	step(out, "Checking for PHP updates")

	if err := m.cfg.Apt(ctx, out, "update"); err != nil {
		return fmt.Errorf("the package lists could not be updated: %w", err)
	}

	updates, err := m.phpUpdates(ctx)
	if err != nil {
		return err
	}

	for _, version := range slices.Sorted(maps.Keys(updates)) {
		note(out, "PHP %s: %d packages to update", version, len(updates[version]))
	}

	if len(updates) == 0 {
		note(out, "Every PHP version is up to date")
	}

	return nil
}

// phpUpdates lists the installed packages of every PHP version that the
// repository has a newer one of, by version.
func (m *Manager) phpUpdates(ctx context.Context) (map[string][]string, error) {
	versions := map[string]string{}

	for name := range m.installedPackages(ctx, "php*", "libapache2-mod-php*", "libphp*") {
		if version := phpVersionOf(name); version != "" {
			versions[name] = version
		}
	}

	found, err := m.packages(ctx, slices.Sorted(maps.Keys(versions)))
	if err != nil {
		return nil, err
	}

	updates := map[string][]string{}

	for _, name := range slices.Sorted(maps.Keys(versions)) {
		// apt's candidate is never older than what is installed.
		if entry := found[name]; entry.installed != "" && entry.candidate != "" && entry.candidate != entry.installed {
			updates[versions[name]] = append(updates[versions[name]], name)
		}
	}

	return updates, nil
}

// updatePHP updates one PHP version or, when wanted is empty, every one that
// has something new. They go one by one, so one that fails does not keep the
// others from their security fixes.
func (m *Manager) updatePHP(ctx context.Context, wanted string, out io.Writer) error {
	step(out, "Looking for PHP updates")
	m.updateLists(ctx, out)

	updates, err := m.phpUpdates(ctx)
	if err != nil {
		return err
	}

	versions := slices.Sorted(maps.Keys(updates))
	if wanted != "" {
		versions = slices.DeleteFunc(versions, func(version string) bool { return version != wanted })
	}

	if len(versions) == 0 {
		note(out, "Nothing to update")

		return nil
	}

	var failed []error

	for _, version := range versions {
		if err := m.updateVersion(ctx, version, updates[version], out); err != nil {
			note(out, "%v", err)
			failed = append(failed, err)
		}
	}

	return errors.Join(failed...)
}

// updateVersion brings the packages names of a PHP version up to date. The
// pools run on with the old PHP, which stays in memory, until they are
// reloaded; that only happens when the new one starts and still loads
// everything the old one did.
func (m *Manager) updateVersion(ctx context.Context, version string, names []string, out io.Writer) error {
	step(out, "Updating PHP %s", version)

	// A PHP that does not start may be just what the update repairs.
	before, _ := m.modules(ctx, version)

	// Nothing new comes along that an update does not need, such as what a
	// package recommends since.
	options := []string{"--only-upgrade", "--no-install-recommends"}
	if err := m.aptInstall(ctx, out, append(options, names...)); err != nil {
		return fmt.Errorf("apt could not update PHP %s, and its websites run on as before: %w", version, err)
	}

	after, err := m.modules(ctx, version)
	if err != nil {
		return fmt.Errorf("PHP %s does not start after the update, so its running websites were left on the old one: %w", version, err)
	}

	lost := slices.DeleteFunc(before, func(module string) bool { return slices.Contains(after, module) })
	if len(lost) > 0 {
		return fmt.Errorf("PHP %s no longer loads %s after the update, so its running websites were left on the old one", version, strings.Join(lost, ", "))
	}

	if err := m.disableSharedPool(ctx, version); err != nil {
		return err
	}

	if err := m.reloadPools(ctx, version); err != nil {
		return err
	}

	fpm := packageName(version, "fpm")
	step(out, "PHP %s is up to date (%s)", version, release(m.installedPackages(ctx, fpm)[fpm]))

	return nil
}

// phpPackagePattern matches every package that belongs to one PHP version.
var phpPackagePattern = regexp.MustCompile(`^(?:php|libapache2-mod-php|libphp)([0-9]\.[0-9])(?:-.+)?$`)

// phpVersionOf is the PHP version a package belongs to, or empty.
func phpVersionOf(name string) string {
	if match := phpPackagePattern.FindStringSubmatch(name); match != nil {
		return match[1]
	}

	return ""
}

// removePHP removes every package of a PHP version and nothing else. Its
// settings in /etc/php stay, for when it is installed again.
func (m *Manager) removePHP(ctx context.Context, version string, out io.Writer) error {
	step(out, "Removing PHP %s", version)

	// Start removed the pools; a website may have moved to it since.
	if err := m.cfg.Websites.CheckPHPUnused(version); err != nil {
		return err
	}

	var names []string
	for name := range m.installedPackages(ctx, "php"+version+"*", "libapache2-mod-php"+version+"*", "libphp"+version+"*") {
		if phpVersionOf(name) == version {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	if len(names) > 0 {
		if err := m.remove(ctx, out, names); err != nil {
			return err
		}
	}

	if _, err := m.cfg.IonCube.Disable(ctx, []string{version}); err != nil {
		note(out, "The ionCube Loader of PHP %s was not removed: %v", version, err)
	}

	if err := m.changeVersions(func(versions []string) []string {
		return slices.DeleteFunc(versions, func(v string) bool { return v == version })
	}); err != nil {
		return err
	}

	if err := m.recordExtensions(version, nil); err != nil {
		return err
	}

	step(out, "PHP %s is removed", version)

	return nil
}

// setExtensions gives an installed PHP version exactly the extensions wanted
// of those on offer, then has its pools load them. Extensions PHP does not
// start with are taken away again before any pool is reloaded.
func (m *Manager) setExtensions(ctx context.Context, version string, wanted []string, out io.Writer) error {
	step(out, "Changing the extensions of PHP %s", version)
	m.updateLists(ctx, out)

	names := []string{packageName(version, "fpm")}
	for _, extension := range extensions {
		names = append(names, packageName(version, extension.name))
	}

	found, err := m.packages(ctx, names)
	if err != nil {
		return err
	}

	if found[packageName(version, "fpm")].installed == "" {
		return fmt.Errorf("PHP %s is not installed", version)
	}

	var add, drop []string

	for _, extension := range extensions {
		name := packageName(version, extension.name)
		installed := found[name].installed != ""

		switch {
		case slices.Contains(wanted, extension.name) && !installed:
			if found[name].candidate == "" {
				return fmt.Errorf("the package repository has no %s for PHP %s", extension.name, version)
			}

			add = append(add, name)
		case !slices.Contains(wanted, extension.name) && installed:
			drop = append(drop, name)
		}
	}

	if len(add) == 0 && len(drop) == 0 {
		note(out, "Nothing to change")

		return m.recordExtensions(version, wanted)
	}

	changeErr := m.changeExtensions(ctx, version, add, drop, out)

	// What is installed now is what an update must keep, also when only
	// part of the change worked.
	installed := m.installedPackages(ctx, names...)

	var kept []string
	for _, extension := range extensions {
		if _, ok := installed[packageName(version, extension.name)]; ok {
			kept = append(kept, extension.name)
		}
	}

	if err := errors.Join(changeErr, m.recordExtensions(version, kept), m.reloadPools(ctx, version)); err != nil {
		return err
	}

	step(out, "PHP %s has its new extensions", version)

	return nil
}

// changeExtensions installs the packages add and removes the packages drop.
func (m *Manager) changeExtensions(ctx context.Context, version string, add, drop []string, out io.Writer) error {
	if len(add) > 0 {
		if err := m.install(ctx, out, add); err != nil {
			return err
		}

		if err := m.checkExtensions(ctx, version, add); err != nil {
			note(out, "Taking the new extensions away again")

			return errors.Join(err, m.remove(ctx, out, add))
		}
	}

	if len(drop) > 0 {
		return m.remove(ctx, out, drop)
	}

	return nil
}

// checkExtensions fails unless PHP starts and loads the extensions of
// packages.
func (m *Manager) checkExtensions(ctx context.Context, version string, packages []string) error {
	loaded, err := m.modules(ctx, version)
	if err != nil {
		return fmt.Errorf("PHP %s does not start with the new extensions: %w", version, err)
	}

	for _, extension := range extensions {
		if slices.Contains(packages, packageName(version, extension.name)) && !slices.Contains(loaded, strings.ToLower(extension.module)) {
			return fmt.Errorf("PHP %s does not load %s", version, extension.name)
		}
	}

	return nil
}

// modulePattern matches a line of "php -m" that names a module, unlike the
// headings between them and the warnings of an extension that does not load.
var modulePattern = regexp.MustCompile(`^[a-z][a-z0-9_ ]*$`)

// modules lists, in lower case, what the PHP-FPM of version loads.
func (m *Manager) modules(ctx context.Context, version string) ([]string, error) {
	output, err := m.cfg.Run(ctx, nil, filepath.Join(m.cfg.PHPFPMDir, "php-fpm"+version), "-m")
	if err != nil {
		return nil, err
	}

	var modules []string

	for line := range strings.Lines(strings.ToLower(string(output))) {
		if line = strings.TrimSpace(line); modulePattern.MatchString(line) {
			modules = append(modules, line)
		}
	}

	return modules, nil
}

// reloadPools has the pools of version that run load its extensions; those
// of suspended accounts stay stopped. The panel's own service is one of them
// for the version it runs on. A PHP that does not start would take every
// website on it down, so then they keep running as they are.
func (m *Manager) reloadPools(ctx context.Context, version string) error {
	if _, err := m.modules(ctx, version); err != nil {
		return fmt.Errorf("PHP %s does not start, so its running pools were left alone: %w", version, err)
	}

	units := []string{"rayxo-php" + strings.ReplaceAll(version, ".", "") + "@*.service"}
	if version == PanelPHP {
		units = append(units, packageName(version, "fpm")+".service")
	}

	if _, err := m.cfg.Run(ctx, nil, systemctlProgram, append([]string{"try-reload-or-restart"}, units...)...); err != nil {
		return fmt.Errorf("reload the pools of PHP %s: %w", version, err)
	}

	return nil
}

// updateLists refreshes what the repositories offer. Without it apt may ask
// for a package file that is gone; apt then says so itself.
func (m *Manager) updateLists(ctx context.Context, out io.Writer) {
	if err := m.cfg.Apt(ctx, out, "update"); err != nil {
		note(out, "The package lists could not be updated (%v); going on with the ones here", err)
	}
}

// install installs packages without starting services and without removing
// any other package.
func (m *Manager) install(ctx context.Context, out io.Writer, names []string) error {
	if err := m.aptInstall(ctx, out, names); err != nil {
		return fmt.Errorf("apt could not install %s: %w", strings.Join(names, " "), err)
	}

	return nil
}

// aptInstall is install with apt's own error, for options and packages.
func (m *Manager) aptInstall(ctx context.Context, out io.Writer, args []string) error {
	restore, err := m.blockServiceStarts()
	if err != nil {
		return err
	}
	defer restore()

	return m.cfg.Apt(ctx, out, append([]string{"install", "--no-remove"}, args...)...)
}

// AddPackages installs those of packages that are missing, with only what they
// need, for other changes of the server. Nothing they bring is started.
func (m *Manager) AddPackages(ctx context.Context, out io.Writer, packages ...string) error {
	installed := m.installedPackages(ctx, packages...)

	missing := slices.DeleteFunc(slices.Clone(packages), func(name string) bool { return installed[name] != "" })
	if len(missing) == 0 {
		return nil
	}

	m.updateLists(ctx, out)

	return m.install(ctx, out, append([]string{"--no-install-recommends"}, missing...))
}

// removedPattern finds the packages a simulated apt-get would remove.
var removedPattern = regexp.MustCompile(`(?m)^Remv (\S+)`)

// remove removes packages, after apt has said that nothing else goes with
// them.
func (m *Manager) remove(ctx context.Context, out io.Writer, names []string) error {
	plan, err := m.cfg.Run(ctx, nil, aptGetProgram, append([]string{"-s", "remove"}, names...)...)
	if err != nil {
		return fmt.Errorf("apt cannot remove %s: %w", strings.Join(names, " "), err)
	}

	var others []string

	for _, match := range removedPattern.FindAllStringSubmatch(string(plan), -1) {
		// Another architecture's package is named with it: name:arm64.
		if name, _, _ := strings.Cut(match[1], ":"); !slices.Contains(names, name) {
			others = append(others, name)
		}
	}

	if len(others) > 0 {
		return fmt.Errorf("other packages need what would be removed, so nothing was: %s", strings.Join(others, ", "))
	}

	if err := m.cfg.Apt(ctx, out, append([]string{"remove"}, names...)...); err != nil {
		return fmt.Errorf("apt could not remove %s: %w", strings.Join(names, " "), err)
	}

	return nil
}

// blockServiceStarts keeps the packages installed next from starting
// services, until restore is called. Someone else's PolicyFile stays as it
// is.
func (m *Manager) blockServiceStarts() (restore func(), err error) {
	current, err := os.ReadFile(m.cfg.PolicyFile)

	switch {
	case errors.Is(err, os.ErrNotExist):
		content := "#!/bin/sh\n" + policyMarker + ", removed when it finishes.\nexit 101\n"
		if err := os.WriteFile(m.cfg.PolicyFile, []byte(content), 0o755); err != nil {
			return nil, fmt.Errorf("write %s: %w", m.cfg.PolicyFile, err)
		}
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", m.cfg.PolicyFile, err)
	case !strings.Contains(string(current), policyMarker):
		return func() {}, nil
	}

	return func() { _ = os.Remove(m.cfg.PolicyFile) }, nil
}

// changeVersions rewrites the list of PHP versions, sorted. Without one, the
// installed versions are the list.
func (m *Manager) changeVersions(change func(versions []string) []string) error {
	content, err := os.ReadFile(m.cfg.VersionsFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", m.cfg.VersionsFile, err)
	}

	versions := strings.Fields(string(content))
	if len(versions) == 0 {
		if versions, err = m.cfg.Websites.PHPVersions(); err != nil {
			return err
		}
	}

	versions = change(versions)
	slices.Sort(versions)

	return writeLines(m.cfg.VersionsFile, slices.Compact(versions))
}

// recordExtensions replaces the extensions of version in the list setup.sh
// installs; those of other versions stay.
func (m *Manager) recordExtensions(version string, names []string) error {
	content, err := os.ReadFile(m.cfg.ExtensionsFile)
	if errors.Is(err, os.ErrNotExist) && len(names) == 0 {
		return nil
	}

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", m.cfg.ExtensionsFile, err)
	}

	var lines []string

	for line := range strings.Lines(string(content)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] != version && validate.PHPVersion(fields[0]) == nil {
			lines = append(lines, fields[0]+" "+fields[1])
		}
	}

	for _, name := range names {
		lines = append(lines, version+" "+name)
	}

	slices.Sort(lines)

	return writeLines(m.cfg.ExtensionsFile, slices.Compact(lines))
}

// writeLines replaces the file at path at once, readable by everyone.
func writeLines(path string, lines []string) error {
	temp := path + ".tmp"

	content := ""
	for _, line := range lines {
		content += line + "\n"
	}

	if err := os.WriteFile(temp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

// step and note tell the log what happens.
func step(out io.Writer, format string, args ...any) {
	fmt.Fprintf(out, "==> "+format+"\n", args...)
}

func note(out io.Writer, format string, args ...any) {
	fmt.Fprintf(out, "    "+format+"\n", args...)
}
