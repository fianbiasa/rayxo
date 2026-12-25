//go:build integration && linux

package isolation

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/software"
)

// phpReport is a page that says which PHP answers and whether it has
// Memcached's extension: "8.3 -" or "8.3 memcached".
const phpReport = `<?php echo PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION, extension_loaded('memcached') ? ' memcached' : ' -';`

// TestPHPVersionsAndExtensionsComeAndGo changes the server's PHP through the
// agent as the panel's Software page does, with the real package repository.
// A version a website runs on must stay, and go once the website moves. An
// extension must reach a running website and leave it again, and so must an
// update of PHP, whose old program stays in memory until then. A version that
// is not installed by default must serve a website, without becoming the
// command "php" or bringing the distribution's shared pool. Nothing else may
// change the server meanwhile. In the end the server has what it had.
func TestPHPVersionsAndExtensionsComeAndGo(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	before := softwareOverview(t)
	installed := installedPHP(t)
	oldest := installed[0]

	if oldest == software.PanelPHP {
		t.Fatalf("the test needs a PHP version besides the panel's; installed: %v", installed)
	}

	site := createAccount(t, "soft"+randomHex(t, 3), oldest)
	report := filepath.Join(site.docroot(), "report.php")
	writeAs(t, site, report, phpReport)
	waitForAnswer(t, site.domain, "/report.php", 200, oldest+" -")

	t.Run("a version in use stays", func(t *testing.T) {
		_, err := callAgent("software.start", change(software.RemovePHP, oldest))
		if agentReason(err) != "in_use" {
			t.Fatalf("remove PHP %s with a website on it: err = %v, want reason in_use", oldest, err)
		}

		waitForAnswer(t, site.domain, "/report.php", 200, oldest+" -")
	})

	t.Run("an extension comes and goes", func(t *testing.T) {
		makeChange(t, change(software.SetExtensions, oldest, "memcached"))
		waitForAnswer(t, site.domain, "/report.php", 200, oldest+" memcached")

		if got := listed(t, "/etc/rayxo/php-extensions"); !slices.Contains(got, oldest+" memcached") {
			t.Errorf("an update of the panel would forget the extension: %q", got)
		}

		makeChange(t, change(software.SetExtensions, oldest))
		waitForAnswer(t, site.domain, "/report.php", 200, oldest+" -")
	})

	// The next test removes this version, and with it the package made here.
	t.Run("an update reaches the running websites", func(t *testing.T) {
		publishNewerFPM(t, oldest)
		makeChange(t, change(software.CheckPHP, ""))

		if php := phpNamed(t, oldest); php.UpdatePackages != 1 || php.UpdateRelease != php.Release {
			t.Fatalf("the page offers no update of one package: %+v", php)
		}

		makeChange(t, change(software.UpdatePHP, oldest))
		waitForAnswer(t, site.domain, "/report.php", 200, oldest+" -")

		if php := phpNamed(t, oldest); php.UpdatePackages != 0 {
			t.Errorf("the update is still on offer: %+v", php)
		}

		// The program of a pool that was not reloaded is "… (deleted)".
		unit := "rayxo-php" + strings.ReplaceAll(oldest, ".", "") + "@" + site.Username + ".service"

		pid, err := exec.Command("systemctl", "show", "--property=MainPID", "--value", unit).Output()
		if err != nil {
			t.Fatal(err)
		}

		program, err := os.Readlink(filepath.Join("/proc", strings.TrimSpace(string(pid)), "exe"))
		if err != nil || program != "/usr/sbin/php-fpm"+oldest {
			t.Errorf("%s runs %q, %v", unit, program, err)
		}

		servesWebsites(t, site, oldest)
	})

	t.Run("a version goes and comes back", func(t *testing.T) {
		movePHP(t, site, software.PanelPHP)

		if _, err := callAgent("software.start", change(software.RemovePHP, oldest)); err != nil {
			t.Fatalf("remove PHP %s: %v", oldest, err)
		}

		for method, params := range map[string]any{
			"software.start": change(software.SetExtensions, software.PanelPHP),
			"php.ioncube":    map[string]any{"enabled": false},
		} {
			if _, err := callAgent(method, params); agentReason(err) != "busy" {
				t.Errorf("%s while PHP is being removed: err = %v, want reason busy", method, err)
			}
		}

		waitForChange(t)

		if versions := installedPHP(t); slices.Contains(versions, oldest) {
			t.Errorf("PHP %s is still installed: %v", oldest, versions)
		}

		if slices.Contains(listed(t, "/etc/rayxo/php-versions"), oldest) {
			t.Errorf("an update of the panel would bring PHP %s back", oldest)
		}

		// systemctl fails when nothing matches, so only what it prints counts.
		units, _ := exec.Command("systemctl", "list-unit-files", "--no-legend", "php"+oldest+"*", "rayxo-php"+strings.ReplaceAll(oldest, ".", "")+"*").Output()
		if strings.TrimSpace(string(units)) != "" {
			t.Errorf("units of PHP %s stayed:\n%s", oldest, units)
		}

		waitForAnswer(t, site.domain, "/report.php", 200, software.PanelPHP+" -")

		makeChange(t, change(software.InstallPHP, oldest))
		servesWebsites(t, site, oldest)
	})

	t.Run("a version beyond the default ones", func(t *testing.T) {
		var other string
		for _, php := range before.PHP {
			if !php.Installed {
				other = php.Version
			}
		}

		if other == "" {
			t.Skip("the package repository has no other version")
		}

		makeChange(t, change(software.InstallPHP, other))
		servesWebsites(t, site, other)
		movePHP(t, site, software.PanelPHP)
		makeChange(t, change(software.RemovePHP, other))
	})

	after := softwareOverview(t)
	if got, want := installedPHP(t), installed; !slices.Equal(got, want) {
		t.Errorf("installed PHP versions: %v, before the test %v", got, want)
	}

	if after.CommandLine != before.CommandLine {
		t.Errorf("the command php runs %s, before the test %s", after.CommandLine, before.CommandLine)
	}

	if _, err := os.Stat("/usr/sbin/policy-rc.d"); err == nil {
		t.Error("/usr/sbin/policy-rc.d stayed: packages cannot start their services any more")
	}

	for _, program := range after.Software {
		t.Logf("%s %s", program.Name, program.Version)
	}
}

// publishNewerFPM offers the server's own PHP-FPM package of version again
// with a higher version number, from a repository in a folder.
func publishNewerFPM(t *testing.T, version string) {
	t.Helper()

	const source = "/etc/apt/sources.list.d/rayxo-test.list"

	t.Cleanup(func() { _ = os.Remove(source) })

	output, err := exec.Command("bash", "-euc", `
cd "$1"
chmod 0755 .
apt-get download -q "php$2-fpm"
dpkg-deb -R ./*.deb tree
sed -i 's/^Version: .*/&+rayxotest1/' tree/DEBIAN/control
mkdir repo
dpkg-deb -b tree repo/newer.deb
{
    cat tree/DEBIAN/control
    echo "Filename: ./newer.deb"
    echo "Size: $(stat -c %s repo/newer.deb)"
    echo "SHA256: $(sha256sum repo/newer.deb | cut -d" " -f1)"
} >repo/Packages
echo "deb [trusted=yes] file:$1/repo ./" >"$3"
`, "publish", t.TempDir(), version, source).CombinedOutput()
	if err != nil {
		t.Fatalf("make a newer package: %v\n%s", err, output)
	}
}

// phpNamed is what the Software page knows of an installed PHP version.
func phpNamed(t *testing.T, version string) software.PHP {
	t.Helper()

	for _, php := range softwareOverview(t).PHP {
		if php.Version == version {
			return php
		}
	}

	t.Fatalf("PHP %s is not there", version)

	return software.PHP{}
}

func change(operation, version string, extensions ...string) software.Change {
	if extensions == nil {
		extensions = []string{}
	}

	return software.Change{Operation: operation, PHPVersion: version, Extensions: extensions}
}

// makeChange makes a change and waits until it has worked.
func makeChange(t *testing.T, wanted software.Change) {
	t.Helper()

	if _, err := callAgent("software.start", wanted); err != nil {
		t.Fatalf("software.start %+v: %v", wanted, err)
	}

	waitForChange(t)
}

func waitForChange(t *testing.T) {
	t.Helper()

	started := time.Now()

	for time.Since(started) < 10*time.Minute {
		var result struct {
			Job *software.State `json:"job"`
		}
		if err := json.Unmarshal(mustCallAgent(t, "software.job", map[string]any{}), &result); err != nil || result.Job == nil {
			t.Fatalf("software.job: %+v, %v", result, err)
		}

		job := result.Job
		if job.Running {
			time.Sleep(time.Second)

			continue
		}

		if job.ExitCode == nil || *job.ExitCode != 0 {
			t.Fatalf("%s %s failed: %s\n%s", job.Operation, job.PHPVersion, job.Error, strings.Join(job.Log, "\n"))
		}

		t.Logf("%s %s %v took %s", job.Operation, job.PHPVersion, job.Extensions, time.Since(started).Round(time.Second))

		return
	}

	t.Fatal("the change is still running after 10 minutes")
}

// movePHP moves a website to another PHP version and waits until that
// version answers.
func movePHP(t *testing.T, site account, version string) {
	t.Helper()

	mustCallAgent(t, "web.apply_domain", map[string]any{"username": site.Username, "domain": site.domain, "php_version": version})
	waitForAnswer(t, site.domain, "/report.php", 200, version+" -")
}

// servesWebsites checks a version that was just installed: a website runs
// on it, in the account's own pool only.
func servesWebsites(t *testing.T, site account, version string) {
	t.Helper()

	movePHP(t, site, version)

	if !slices.Contains(listed(t, "/etc/rayxo/php-versions"), version) {
		t.Errorf("an update of the panel does not know PHP %s", version)
	}

	service := "php" + version + "-fpm.service"
	for _, state := range []string{"is-active", "is-enabled"} {
		if err := exec.Command("systemctl", state, "--quiet", service).Run(); err == nil {
			t.Errorf("systemctl %s %s: the distribution's shared pool is on", state, service)
		}
	}
}

func softwareOverview(t *testing.T) software.Overview {
	t.Helper()

	var overview software.Overview
	if err := json.Unmarshal(mustCallAgent(t, "software.status", map[string]any{}), &overview); err != nil {
		t.Fatalf("software.status: %v", err)
	}

	return overview
}

// listed is the lines of a list setup.sh reads.
func listed(t *testing.T, path string) []string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return strings.Split(strings.TrimSpace(string(content)), "\n")
}
