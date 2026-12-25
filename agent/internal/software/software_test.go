package software

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/ioncube"
	"rayxo/agent/internal/webserver"
)

// server is a pretend server: its packages, the repository, its commands
// and its files.
type server struct {
	t   *testing.T
	cfg Config

	installed  map[string]string
	repository map[string]string
	// needs is what else goes when a package is removed.
	needs map[string][]string
	// broken extensions keep PHP from starting; silent ones do not load.
	broken, silent []string
	// php is what the command php runs.
	php string
	// active says whether the job's unit runs.
	active bool
	// failing makes apt-get fail for this command ("update", "install"), and
	// failingPackage for an installation of this package.
	failing, failingPackage string
	// installing runs once packages are installed.
	installing func()

	calls []string
	log   bytes.Buffer

	inUse   []string
	ioncube []string
}

func newServer(t *testing.T) *server {
	t.Helper()

	dir := t.TempDir()
	s := &server{t: t, installed: map[string]string{}, repository: map[string]string{}, needs: map[string][]string{}, php: "/usr/bin/php8.4"}

	s.cfg = Config{
		Program:        "/usr/local/rayxo/bin/rayxo",
		Unit:           "rayxo-software",
		LogFile:        filepath.Join(dir, "software.log"),
		StateFile:      filepath.Join(dir, "software.json"),
		VersionsFile:   filepath.Join(dir, "php-versions"),
		ExtensionsFile: filepath.Join(dir, "php-extensions"),
		PolicyFile:     filepath.Join(dir, "policy-rc.d"),
		ApacheConfDir:  filepath.Join(dir, "conf-enabled"),
		ReleaseDir:     filepath.Join(dir, "current"),
		PHPFPMDir:      "/usr/sbin",
		Run:            s.run,
		Apt:            s.apt,
		Websites:       s,
		IonCube:        s,
	}

	for _, version := range []string{"7.4", "8.3", "8.4", "8.6"} {
		for _, name := range basePackages {
			s.repository[packageName(version, name)] = "1:" + version + ".9-1+deb.sury.org~1"
		}

		for _, extension := range extensions {
			s.repository[packageName(version, extension.name)] = "3.4.0-3"
		}
	}

	// PHP 8.6 has opcache built in, and no package of tidy yet.
	delete(s.repository, "php8.6-opcache")
	delete(s.repository, "php8.6-tidy")

	for _, version := range []string{"7.4", "8.3", "8.4"} {
		s.have(version)
	}

	s.write(s.cfg.VersionsFile, "7.4\n8.3\n8.4\n")

	return s
}

func (s *server) have(version string) {
	for _, name := range basePackages {
		s.installed[packageName(version, name)] = s.repository[packageName(version, name)]
	}
}

func (s *server) write(path, content string) {
	s.t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *server) read(path string) string {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "(missing)"
	}

	if err != nil {
		s.t.Fatal(err)
	}

	return string(content)
}

func (s *server) extensionsOf(version string) []extension {
	var have []extension
	for _, extension := range extensions {
		if _, ok := s.installed[packageName(version, extension.name)]; ok {
			have = append(have, extension)
		}
	}

	return have
}

func (s *server) run(_ context.Context, _ []string, program string, args ...string) ([]byte, error) {
	name := filepath.Base(program)
	call := strings.Join(append([]string{name}, args...), " ")

	if version, ok := strings.CutPrefix(name, "php-fpm"); ok {
		if _, ok := s.installed[packageName(version, "fpm")]; !ok {
			return nil, errors.New("no such file or directory")
		}

		output := "[PHP Modules]\nCore\n"
		for _, extension := range s.extensionsOf(version) {
			if slices.Contains(s.broken, extension.name) {
				return nil, errors.New("segmentation fault")
			}

			if slices.Contains(s.silent, extension.name) {
				output += "PHP Warning:  PHP Startup: Unable to load dynamic library '" + extension.name + "'\n"
			} else {
				output += extension.module + "\n"
			}
		}

		return []byte(output), nil
	}

	var output strings.Builder

	switch {
	case strings.HasPrefix(call, "apt-cache pkgnames"):
		for _, name := range append(slices.Collect(maps.Keys(s.repository)), "php9.9-common", "php") {
			fmt.Fprintln(&output, name)
		}
	case strings.HasPrefix(call, "apt-cache policy"):
		for _, name := range args[1:] {
			installed, candidate := s.installed[name], s.repository[name]
			if installed == "" && candidate == "" {
				continue
			}

			fmt.Fprintf(&output, "%s:\n  Installed: %s\n  Candidate: %s\n  Version table:\n     %s 500\n", name,
				orNone(installed), orNone(candidate), candidate)
		}
	case name == "dpkg-query":
		for _, pattern := range args[3:] {
			for _, name := range slices.Sorted(maps.Keys(s.installed)) {
				if ok, _ := filepath.Match(pattern, name); ok {
					fmt.Fprintf(&output, "%s\t%s\tinstalled\n", name, s.installed[name])
				}
			}
		}

		fmt.Fprintln(&output, "php7.4-old\t1\tconfig-files")

		return []byte(output.String()), errors.New("exit status 1")
	case strings.HasPrefix(call, "apt-get -s remove"):
		for _, name := range args[2:] {
			fmt.Fprintf(&output, "Remv %s [1]\n", name)

			for _, other := range s.needs[name] {
				fmt.Fprintf(&output, "Remv %s [1]\n", other)
			}
		}
	case strings.HasPrefix(call, "update-alternatives --query"):
		if args[1] != "php" {
			return nil, errors.New("exit status 2")
		}

		fmt.Fprintf(&output, "Name: php\nStatus: auto\nBest: %s\nValue: %s\n", s.php, s.php)
	case strings.HasPrefix(call, "update-alternatives --set php "):
		s.php = args[2]
		s.calls = append(s.calls, call)
	case strings.HasPrefix(call, "systemctl is-active"):
		if !s.active {
			return nil, errors.New("exit status 3")
		}
	case name == "composer":
		return []byte("Composer version 2.11.4 2026-12-09 16:36:26\nPHP version 8.4.29\n"), nil
	case name == "wp":
		return []byte("WP-CLI 2.12.0\n"), nil
	default:
		s.calls = append(s.calls, call)
	}

	return []byte(output.String()), nil
}

func orNone(version string) string {
	if version == "" {
		return "(none)"
	}

	return version
}

func (s *server) apt(_ context.Context, out io.Writer, args ...string) error {
	s.calls = append(s.calls, "apt-get "+strings.Join(args, " "))
	fmt.Fprintln(out, "Reading package lists...")

	if args[0] == s.failing {
		return errors.New("exit status 100")
	}

	switch args[0] {
	case "install":
		if !strings.Contains(s.read(s.cfg.PolicyFile), "exit 101") {
			s.t.Error("packages could start services while they were installed")
		}

		for _, name := range args[2:] {
			if strings.HasPrefix(name, "--") {
				continue
			}

			if s.repository[name] == "" {
				return errors.New("unable to locate package " + name)
			}

			if name == s.failingPackage {
				return errors.New("exit status 100")
			}

			s.installed[name] = s.repository[name]
		}

		if s.installing != nil {
			s.installing()
		}

		// The newest PHP takes over the command php, as Debian's does.
		if _, ok := s.installed["php8.6-cli"]; ok {
			s.php = "/usr/bin/php8.6"
		}
	case "remove":
		for _, name := range args[1:] {
			delete(s.installed, name)
		}
	}

	return nil
}

func (s *server) PHPVersions() ([]string, error) {
	var versions []string
	for _, version := range []string{"7.4", "8.3", "8.4", "8.6"} {
		if _, ok := s.installed[packageName(version, "fpm")]; ok {
			versions = append(versions, version)
		}
	}

	return versions, nil
}

func (s *server) CheckPHPUnused(version string) error {
	if slices.Contains(s.inUse, version) {
		return &webserver.PHPInUseError{Version: version, Accounts: []string{"budi"}}
	}

	return nil
}

func (s *server) RemovePools(_ context.Context, version string) error {
	if err := s.CheckPHPUnused(version); err != nil {
		return err
	}

	s.calls = append(s.calls, "remove pools of "+version)

	return nil
}

func (s *server) Status(_ context.Context, versions []string) ioncube.State {
	state := ioncube.State{Versions: []string{}, Missing: []string{}}
	for _, version := range versions {
		if slices.Contains(s.ioncube, version) {
			state.Versions = append(state.Versions, version)
			state.Enabled = true
		}
	}

	return state
}

func (s *server) Enable(_ context.Context, versions []string) (ioncube.State, error) {
	s.calls = append(s.calls, "ioncube on "+strings.Join(versions, " "))

	return ioncube.State{Enabled: true, Versions: versions, Loader: "15.5.1"}, nil
}

func (s *server) Disable(_ context.Context, versions []string) (ioncube.State, error) {
	s.calls = append(s.calls, "ioncube off "+strings.Join(versions, " "))

	return ioncube.State{}, nil
}

func (s *server) apply(operation, version string, extensions ...string) error {
	s.t.Helper()
	s.calls = nil
	s.log.Reset()

	err := New(s.cfg).Apply(s.t.Context(), Change{Operation: operation, PHPVersion: version, Extensions: extensions}, &s.log)

	if s.read(s.cfg.PolicyFile) != "(missing)" {
		s.t.Error("services cannot start any more: the policy file stayed")
	}

	return err
}

func (s *server) assertCalls(want ...string) {
	s.t.Helper()

	if !slices.Equal(s.calls, want) {
		s.t.Fatalf("calls =\n  %s\nwant\n  %s", strings.Join(s.calls, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestInstallingAPHPVersion(t *testing.T) {
	s := newServer(t)
	s.ioncube = []string{"8.3"}
	s.write(filepath.Join(s.cfg.ApacheConfDir, "php8.6-fpm.conf"), "")

	if err := s.apply(InstallPHP, "8.6"); err != nil {
		t.Fatal(err)
	}

	s.assertCalls(
		"apt-get update",
		"apt-get install --no-remove php8.6-fpm php8.6-cli php8.6-common php8.6-mysql php8.6-pgsql php8.6-sqlite3 php8.6-mbstring php8.6-xml "+
			"php8.6-curl php8.6-intl php8.6-zip php8.6-bcmath php8.6-readline php8.6-gd php8.6-imagick php8.6-soap php8.6-redis",
		"update-alternatives --set php /usr/bin/php8.4",
		"systemctl disable --now php8.6-fpm.service",
		"a2disconf -q php8.6-fpm",
		"ioncube on 8.6",
	)

	if got := s.read(s.cfg.VersionsFile); got != "7.4\n8.3\n8.4\n8.6\n" {
		t.Fatalf("versions = %q", got)
	}
}

func TestAddingPackagesInstallsOnlyThoseThatAreMissing(t *testing.T) {
	s := newServer(t)
	s.repository["lynis"], s.repository["crowdsec"] = "3.0.9-1", "1.4.6-6"
	s.installed["lynis"] = "3.0.9-1"
	manager := New(s.cfg)

	if err := manager.AddPackages(t.Context(), &s.log, "lynis"); err != nil {
		t.Fatal(err)
	}
	s.assertCalls()

	if err := manager.AddPackages(t.Context(), &s.log, "lynis", "crowdsec"); err != nil {
		t.Fatal(err)
	}
	s.assertCalls("apt-get update", "apt-get install --no-remove --no-install-recommends crowdsec")

	if got := s.read(s.cfg.PolicyFile); got != "(missing)" {
		t.Errorf("services stay kept from starting: %q", got)
	}
}

func TestInstallingAPHPVersionTheRepositoryLacks(t *testing.T) {
	s := newServer(t)

	if err := s.apply(InstallPHP, "8.9"); err == nil || !strings.Contains(err.Error(), "has no PHP 8.9") {
		t.Fatalf("err = %v", err)
	}

	s.assertCalls("apt-get update")

	// A repository that cannot be reached: the version is not recorded.
	s.failing = "install"

	if err := s.apply(InstallPHP, "8.6"); err == nil {
		t.Fatal("no error")
	}

	if got := s.read(s.cfg.VersionsFile); got != "7.4\n8.3\n8.4\n" {
		t.Fatalf("versions = %q", got)
	}
}

func TestRemovingAPHPVersion(t *testing.T) {
	s := newServer(t)
	s.write(s.cfg.ExtensionsFile, "7.4 apcu\n8.3 memcached\n")
	s.installed["php7.4-apcu"], s.installed["php7.4-igbinary"] = "1", "1"

	if err := s.apply(RemovePHP, "7.4"); err != nil {
		t.Fatal(err)
	}

	for name := range s.installed {
		if strings.HasPrefix(name, "php7.4") {
			t.Errorf("%s is still installed", name)
		}
	}

	if len(s.installed) != 2*len(basePackages) {
		t.Fatalf("other packages went too: %d left", len(s.installed))
	}

	if s.calls[len(s.calls)-1] != "ioncube off 7.4" || strings.Contains(strings.Join(s.calls, "\n"), "php7.4-old") {
		t.Fatalf("calls = %q", s.calls)
	}

	if versions, added := s.read(s.cfg.VersionsFile), s.read(s.cfg.ExtensionsFile); versions != "8.3\n8.4\n" || added != "8.3 memcached\n" {
		t.Fatalf("setup.sh would install %q with %q", versions, added)
	}
}

func TestAPHPVersionStaysWhileSomethingNeedsIt(t *testing.T) {
	s := newServer(t)
	before := len(s.installed)

	// Another package goes with it.
	s.needs["php7.4-cli"] = []string{"some-tool"}

	if err := s.apply(RemovePHP, "7.4"); err == nil || !strings.Contains(err.Error(), "some-tool") {
		t.Fatalf("err = %v", err)
	}

	// A website moved to it after the change began.
	s.inUse = []string{"7.4"}

	var inUse *webserver.PHPInUseError
	if err := s.apply(RemovePHP, "7.4"); !errors.As(err, &inUse) {
		t.Fatalf("err = %v", err)
	}

	// The panel runs on it.
	if err := s.apply(RemovePHP, PanelPHP); !errors.Is(err, ErrPanelPHP) {
		t.Fatalf("err = %v", err)
	}

	if len(s.installed) != before || s.read(s.cfg.VersionsFile) != "7.4\n8.3\n8.4\n" {
		t.Fatal("something was removed")
	}
}

func TestChangingTheExtensionsOfAPHPVersion(t *testing.T) {
	s := newServer(t)
	s.write(s.cfg.ExtensionsFile, "8.3 tidy\n8.4 apcu\n")
	s.installed["php8.3-tidy"] = "1"

	if err := s.apply(SetExtensions, "8.3", "memcached", "sybase"); err != nil {
		t.Fatal(err)
	}

	s.assertCalls(
		"apt-get update",
		"apt-get install --no-remove php8.3-memcached php8.3-sybase",
		"apt-get remove php8.3-tidy",
		"systemctl try-reload-or-restart rayxo-php83@*.service",
	)

	if got := s.read(s.cfg.ExtensionsFile); got != "8.3 memcached\n8.3 sybase\n8.4 apcu\n" {
		t.Fatalf("extensions = %q", got)
	}

	// The panel's own service loads those of its version as well.
	if err := s.apply(SetExtensions, PanelPHP, "gmp"); err != nil {
		t.Fatal(err)
	}

	if got := s.calls[len(s.calls)-1]; got != "systemctl try-reload-or-restart rayxo-php84@*.service php8.4-fpm.service" {
		t.Fatalf("reload = %q", got)
	}

	// The same extensions again change nothing.
	if err := s.apply(SetExtensions, PanelPHP, "gmp"); err != nil {
		t.Fatal(err)
	}

	s.assertCalls("apt-get update")
}

func TestExtensionsPHPDoesNotStartWithAreTakenAwayAgain(t *testing.T) {
	for name, breakIt := range map[string]func(*server){
		"does not start": func(s *server) { s.broken = []string{"mongodb"} },
		"does not load":  func(s *server) { s.silent = []string{"mongodb"} },
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			breakIt(s)

			if err := s.apply(SetExtensions, "8.3", "mongodb"); err == nil {
				t.Fatal("no error")
			}

			s.assertCalls(
				"apt-get update",
				"apt-get install --no-remove php8.3-mongodb",
				"apt-get remove php8.3-mongodb",
				"systemctl try-reload-or-restart rayxo-php83@*.service",
			)

			if got := s.read(s.cfg.ExtensionsFile); got != "(missing)" {
				t.Fatalf("extensions = %q", got)
			}
		})
	}
}

func TestPoolsAreLeftAloneWhenPHPNoLongerStarts(t *testing.T) {
	s := newServer(t)
	s.installed["php8.3-mongodb"], s.broken = "1", []string{"mongodb"}

	// Even without the new one, PHP does not start.
	if err := s.apply(SetExtensions, "8.3", "mongodb", "apcu"); err == nil || !strings.Contains(err.Error(), "left alone") {
		t.Fatalf("err = %v", err)
	}

	for _, call := range s.calls {
		if strings.HasPrefix(call, "systemctl") {
			t.Fatalf("a pool was reloaded: %q", s.calls)
		}
	}
}

// publish puts a newer build of every installed package of version in the
// repository, and returns their names.
func (s *server) publish(version, release string) []string {
	var names []string

	for _, name := range slices.Sorted(maps.Keys(s.installed)) {
		if strings.HasPrefix(name, "php"+version+"-") {
			s.repository[name] = release
			names = append(names, name)
		}
	}

	return names
}

func TestUpdatingAPHPVersion(t *testing.T) {
	s := newServer(t)
	s.installed["php8.3-apcu"] = "3.4.0-3"
	names := s.publish("8.3", "8.3.38-1+deb.sury.org~1")
	s.publish("7.4", "1:7.4.33-43+deb.sury.org~1")

	if err := s.apply(UpdatePHP, "8.3"); err != nil {
		t.Fatal(err)
	}

	s.assertCalls(
		"apt-get update",
		"apt-get install --no-remove --only-upgrade --no-install-recommends "+strings.Join(names, " "),
		"systemctl disable --now php8.3-fpm.service",
		"systemctl try-reload-or-restart rayxo-php83@*.service",
	)

	if !strings.Contains(s.log.String(), "PHP 8.3 is up to date (8.3.38)") {
		t.Errorf("log = %s", &s.log)
	}

	if s.installed["php7.4-fpm"] != "1:7.4.9-1+deb.sury.org~1" || s.read(s.cfg.VersionsFile) != "7.4\n8.3\n8.4\n" || s.read(s.cfg.ExtensionsFile) != "(missing)" {
		t.Error("the update changed something else")
	}

	// Once it is there, another update has nothing to do.
	if err := s.apply(UpdatePHP, "8.3"); err != nil {
		t.Fatal(err)
	}

	s.assertCalls("apt-get update")
}

func TestUpdatingEveryPHPVersionGoesOnAfterOneThatFails(t *testing.T) {
	s := newServer(t)
	s.publish("7.4", "1:7.4.33-43+deb.sury.org~1")
	names := s.publish("8.4", "8.4.30-1+deb.sury.org~1")
	s.failingPackage = "php7.4-fpm"

	err := s.apply(UpdatePHP, "")
	if err == nil || !strings.Contains(err.Error(), "could not update PHP 7.4") || strings.Contains(err.Error(), "8.4") {
		t.Fatalf("err = %v", err)
	}

	// Nothing of 7.4 is reloaded; the panel's own service runs on 8.4, so it
	// is reloaded and not turned off.
	if want := []string{
		"apt-get install --no-remove --only-upgrade --no-install-recommends " + strings.Join(names, " "),
		"systemctl try-reload-or-restart rayxo-php84@*.service php8.4-fpm.service",
	}; !slices.Equal(s.calls[2:], want) {
		t.Fatalf("calls = %q", s.calls)
	}
}

func TestWebsitesStayOnTheOldPHPWhenTheNewOneIsBroken(t *testing.T) {
	for name, test := range map[string]struct {
		breaks func(s *server)
		want   string
	}{
		"does not start":     {func(s *server) { s.broken = []string{"apcu"} }, "does not start after the update"},
		"loses an extension": {func(s *server) { s.silent = []string{"apcu"} }, "no longer loads apcu after the update"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.installed["php8.3-apcu"] = "3.4.0-3"
			s.publish("8.3", "8.3.38-1")
			s.installing = func() { test.breaks(s) }

			if err := s.apply(UpdatePHP, "8.3"); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v", err)
			}

			if len(s.calls) != 2 {
				t.Fatalf("calls = %q", s.calls)
			}
		})
	}
}

func TestAnUpdateMayRepairAPHPVersion(t *testing.T) {
	for name, broken := range map[string]func(s *server, extensions ...string){
		"that does not start":           func(s *server, extensions ...string) { s.broken = extensions },
		"that warns about an extension": func(s *server, extensions ...string) { s.silent = extensions },
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.installed["php8.3-apcu"] = "3.4.0-3"
			s.publish("8.3", "8.3.38-1")
			broken(s, "apcu")
			s.installing = func() { broken(s) }

			if err := s.apply(UpdatePHP, "8.3"); err != nil {
				t.Fatal(err)
			}

			if last := s.calls[len(s.calls)-1]; last != "systemctl try-reload-or-restart rayxo-php83@*.service" {
				t.Fatalf("calls = %q", s.calls)
			}
		})
	}
}

func TestCheckingForPHPUpdatesInstallsNothing(t *testing.T) {
	s := newServer(t)
	names := s.publish("8.3", "8.3.38-1")

	if err := s.apply(CheckPHP, ""); err != nil {
		t.Fatal(err)
	}

	s.assertCalls("apt-get update")

	if want := fmt.Sprintf("PHP 8.3: %d packages to update", len(names)); !strings.Contains(s.log.String(), want) {
		t.Errorf("log = %s", &s.log)
	}

	// Lists that could not be refreshed would call an old PHP up to date.
	s.failing = "update"

	if err := s.apply(CheckPHP, ""); err == nil {
		t.Error("a check without an answer worked")
	}
}

func TestExtensionsOfAPHPVersionThatIsNotThere(t *testing.T) {
	s := newServer(t)

	if err := s.apply(SetExtensions, "8.6", "apcu"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("err = %v", err)
	}

	s.have("8.6")

	if err := s.apply(SetExtensions, "8.6", "tidy"); err == nil || !strings.Contains(err.Error(), "no tidy") {
		t.Fatalf("err = %v", err)
	}
}

func TestSomeoneElsesPolicyFileStays(t *testing.T) {
	s := newServer(t)
	s.write(s.cfg.PolicyFile, "#!/bin/sh\n# the administrator's own\nexit 101\n")

	if err := New(s.cfg).Apply(t.Context(), Change{Operation: InstallPHP, PHPVersion: "8.6"}, io.Discard); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(s.read(s.cfg.PolicyFile), "the administrator's own") {
		t.Fatal("the administrator's policy file is gone")
	}

	// One an interrupted run left behind goes.
	s.write(s.cfg.PolicyFile, "#!/bin/sh\n"+policyMarker+", removed when it finishes.\nexit 101\n")

	if err := s.apply(SetExtensions, "8.6", "apcu"); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyKnownChangesAreMade(t *testing.T) {
	for _, change := range []Change{
		{Operation: "apt", PHPVersion: "8.3"},
		{Operation: InstallPHP, PHPVersion: "8.3; reboot"},
		{Operation: InstallPHP, PHPVersion: "--all"},
		{Operation: InstallPHP, PHPVersion: "8.3", Extensions: []string{"apcu"}},
		{Operation: SetExtensions, PHPVersion: "8.3", Extensions: []string{"xdebug"}},
		{Operation: SetExtensions, PHPVersion: "8.3", Extensions: []string{"../apcu"}},
		{Operation: SetExtensions, PHPVersion: "8.3", Extensions: []string{"apcu", "apcu"}},
		{Operation: RemovePHP, PHPVersion: PanelPHP},
		{Operation: InstallPHP},
		{Operation: RemovePHP},
		{Operation: SetExtensions},
		{Operation: UpdatePHP, PHPVersion: "8.3 8.4"},
		{Operation: UpdatePHP, Extensions: []string{"apcu"}},
		{Operation: CheckPHP, PHPVersion: "8.3"},
	} {
		s := newServer(t)

		if err := New(s.cfg).Apply(t.Context(), change, io.Discard); err == nil {
			t.Errorf("Apply(%+v) worked", change)
		}

		if err := New(s.cfg).Start(t.Context(), change); err == nil {
			t.Errorf("Start(%+v) worked", change)
		}

		if len(s.calls) != 0 {
			t.Errorf("%+v ran %q", change, s.calls)
		}
	}
}

func TestStartHandsTheChangeToItsOwnUnit(t *testing.T) {
	s := newServer(t)
	manager := New(s.cfg)

	if err := manager.Start(t.Context(), Change{Operation: SetExtensions, PHPVersion: "8.3", Extensions: []string{"apcu", "gmp"}}); err != nil {
		t.Fatal(err)
	}

	if got := s.calls[0]; !strings.HasPrefix(got, "systemd-run --unit=rayxo-software ") ||
		!strings.HasSuffix(got, " /usr/local/rayxo/bin/rayxo software-job php_extensions 8.3 apcu gmp") {
		t.Fatalf("call = %q", got)
	}

	s.active = true

	state, err := manager.Status(t.Context())
	if err != nil || state == nil || !state.Running || state.Operation != SetExtensions || state.PHPVersion != "8.3" || !slices.Equal(state.Extensions, []string{"apcu", "gmp"}) {
		t.Fatalf("state = %+v, %v", state, err)
	}

	// Nothing else starts, and no pool goes, while it runs.
	s.calls = nil

	if err := manager.Start(t.Context(), Change{Operation: RemovePHP, PHPVersion: "7.4"}); !errors.Is(err, detached.ErrRunning) {
		t.Fatalf("err = %v", err)
	}

	s.assertCalls()
}

func TestStartRemovesThePoolsOfAVersionThatGoes(t *testing.T) {
	s := newServer(t)

	if err := New(s.cfg).Start(t.Context(), Change{Operation: RemovePHP, PHPVersion: "7.4"}); err != nil {
		t.Fatal(err)
	}

	if len(s.calls) != 2 || s.calls[0] != "remove pools of 7.4" {
		t.Fatalf("calls = %q", s.calls)
	}

	s.inUse, s.calls = []string{"8.3"}, nil

	var inUse *webserver.PHPInUseError
	if err := New(s.cfg).Start(t.Context(), Change{Operation: RemovePHP, PHPVersion: "8.3"}); !errors.As(err, &inUse) {
		t.Fatalf("err = %v", err)
	}

	s.assertCalls()
}

func TestOverview(t *testing.T) {
	s := newServer(t)
	s.installed["php8.3-memcached"] = "3.4.0-3"
	s.installed["mariadb-server"] = "1:10.11.14-0ubuntu0.24.04.1"
	s.installed["postgresql"] = "16+257build1.1"
	s.ioncube = []string{"7.4", "8.3"}

	// A new release of 8.3, and only a new build of an extension of 7.4;
	// Apache's PHP module is installed but held back by apt's preferences.
	names := s.publish("8.3", "8.3.38-1+deb.sury.org~1")
	s.repository["php7.4-redis"] = "6.3.0-2"
	s.installed["libapache2-mod-php8.4"] = "8.4.9-1"
	s.write(filepath.Join(s.cfg.ReleaseDir, "phpmyadmin/RELEASE-DATE-5.2.3"), "")
	s.write(filepath.Join(s.cfg.ReleaseDir, "roundcube/program/include/iniset.php"), "<?php\ndefine('RCMAIL_VERSION', '1.7.6');\n")

	overview, err := New(s.cfg).Overview(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	var lines []string
	for _, php := range overview.PHP {
		var has []string
		for _, extension := range php.Extensions {
			if extension.Installed {
				has = append(has, extension.Name)
			}
		}

		lines = append(lines, fmt.Sprintf("%s %s installed=%t panel=%t on offer=%d has=%v update=%d %s", php.Version, php.Release, php.Installed, php.Panel, len(php.Extensions), has, php.UpdatePackages, php.UpdateRelease))
	}

	want := []string{
		fmt.Sprintf("7.4 7.4.9 installed=true panel=false on offer=%d has=[] update=1 7.4.9", len(extensions)),
		fmt.Sprintf("8.3 8.3.9 installed=true panel=false on offer=%d has=[memcached] update=%d 8.3.38", len(extensions), len(names)),
		fmt.Sprintf("8.4 8.4.9 installed=true panel=true on offer=%d has=[] update=0 ", len(extensions)),
		"8.6 8.6.9 installed=false panel=false on offer=0 has=[] update=0 ",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("PHP =\n  %s\nwant\n  %s", strings.Join(lines, "\n  "), strings.Join(want, "\n  "))
	}

	if overview.CommandLine != "8.4" || !slices.Equal(overview.IonCube.Missing, []string{"8.4"}) {
		t.Fatalf("command line %q, ionCube %+v", overview.CommandLine, overview.IonCube)
	}

	wantSoftware := []Program{
		{"MariaDB", "10.11.14"}, {"PostgreSQL", "16"}, {"Composer", "2.11.4"}, {"WP-CLI", "2.12.0"}, {"phpMyAdmin", "5.2.3"}, {"Roundcube", "1.7.6"},
	}
	if !slices.Equal(overview.Software, wantSoftware) {
		t.Fatalf("software = %+v", overview.Software)
	}
}

func TestBasePackagesAreThoseOfSetup(t *testing.T) {
	setup, err := os.ReadFile("../../../installer/setup.sh")
	if err != nil {
		t.Fatal(err)
	}

	match := regexp.MustCompile(`(?m)^readonly SITE_PHP_PACKAGES="([^"]*)"$`).FindSubmatch(setup)
	if match == nil || string(match[1]) != strings.Join(basePackages, " ") {
		t.Fatalf("setup.sh installs %q, this package %q", match, strings.Join(basePackages, " "))
	}

	marker := regexp.MustCompile(`(?m)^readonly POLICY_RC_MARKER="([^"]*)"$`).FindSubmatch(setup)
	if marker == nil || string(marker[1]) != policyMarker {
		t.Fatalf("setup.sh marks its policy file with %q, this package with %q", marker, policyMarker)
	}
}
