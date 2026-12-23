package jail

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeServer is a server root with the files a jail is made from, and a
// mount table the fake mount and unmount keep.
type fakeServer struct {
	t         *testing.T
	server    string
	mountInfo string
	mounts    []Mount
	unmounts  []string
	// chowns is who each path, relative to the server, was given to.
	chowns map[string]string
	// keepMounts makes unmount do nothing, like a mount that will not go.
	keepMounts bool
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()

	server := t.TempDir()

	for path, content := range map[string]string{
		"etc/passwd":                      "root:x:0:0::/root:/bin/bash\nsari:x:1001:1001:rayxo:/home/sari:/bin/bash\n",
		"etc/group":                       "root:x:0:\nsari:x:1001:\n",
		"etc/resolv.conf":                 "nameserver 127.0.0.53\n",
		"etc/nsswitch.conf":               "passwd: files systemd\n",
		"etc/ssh/ssh_config":              "Host *\n",
		"etc/ssh/sshd_config":             "secret server settings\n",
		"etc/ssl/openssl.cnf":             "",
		"etc/php/8.3/cli/php.ini":         "",
		"etc/php/8.3/mods-available/x":    "",
		"etc/php/8.3/fpm/pool.d/sari.ini": "[sari]\n",
		"etc/python3/debian_config":       "",
		"etc/python3.12/sitecustomize.py": "",
		"etc/python3-sample.txt":          "",
		"usr/bin/bash":                    "",
		"dev/null":                        "",
		"home/budi/public_html/index.php": "<?php\n",
	} {
		full := filepath.Join(server, path)
		must(t, os.MkdirAll(filepath.Dir(full), 0o755))
		must(t, os.WriteFile(full, []byte(content), 0o644))
	}

	must(t, os.MkdirAll(filepath.Join(server, "dev/pts"), 0o755))
	must(t, os.MkdirAll(filepath.Join(server, "run/mysqld"), 0o755))
	must(t, os.MkdirAll(filepath.Join(server, "var/lib/rayxo"), 0o750))
	must(t, os.Symlink("usr/bin", filepath.Join(server, "bin")))

	fake := &fakeServer{t: t, server: server, mountInfo: filepath.Join(t.TempDir(), "mountinfo"), chowns: map[string]string{}}
	must(t, os.WriteFile(fake.mountInfo, []byte("22 1 8:1 / / rw - ext4 /dev/sda1 rw\n"), 0o644))

	return fake
}

func (f *fakeServer) manager() *Manager {
	return New(Config{
		Root:      filepath.Join(f.server, "var/lib/rayxo/jail"),
		Server:    f.server,
		MountInfo: f.mountInfo,
		Mount: func(m Mount, target string) error {
			f.mounts = append(f.mounts, m)
			f.setMounted(target, true)

			return nil
		},
		Unmount: func(target string) error {
			f.unmounts = append(f.unmounts, target)
			if !f.keepMounts {
				f.setMounted(target, false)
			}

			return nil
		},
		Chown: func(path string, uid, gid int) error {
			rel, err := filepath.Rel(f.server, path)
			must(f.t, err)
			f.chowns[rel] = fmt.Sprintf("%d:%d", uid, gid)

			return nil
		},
	})
}

func (f *fakeServer) setMounted(target string, mounted bool) {
	content, err := os.ReadFile(f.mountInfo)
	must(f.t, err)

	var lines []string

	for line := range strings.Lines(string(content)) {
		if strings.Fields(line)[4] != strings.ReplaceAll(target, " ", `\040`) {
			lines = append(lines, line)
		}
	}

	if mounted {
		lines = append(lines, "90 22 8:1 /x "+strings.ReplaceAll(target, " ", `\040`)+" rw - ext4 /dev/sda1 rw\n")
	}

	must(f.t, os.WriteFile(f.mountInfo, []byte(strings.Join(lines, "")), 0o644))
}

func (f *fakeServer) budi() Account {
	return Account{Name: "budi", UID: 1002, GID: 1002, Home: "/home/budi"}
}

func TestEnableBuildsAJailThatOnlyKnowsTheAccount(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	root := jails.Path("budi")

	if got := read(t, root, "etc/passwd"); got != "root:x:0:0:root:/root:/usr/sbin/nologin\nbudi:x:1002:1002::/home/budi:/bin/bash\n" {
		t.Errorf("passwd = %q", got)
	}

	if got := read(t, root, "etc/group"); got != "root:x:0:\nbudi:x:1002:\n" {
		t.Errorf("group = %q", got)
	}

	if got := read(t, root, "etc/nsswitch.conf"); !strings.HasPrefix(got, "passwd: files\n") {
		t.Errorf("nsswitch.conf = %q", got)
	}

	if got := read(t, root, "etc/resolv.conf"); got != "nameserver 127.0.0.53\n" {
		t.Errorf("resolv.conf = %q", got)
	}

	if got := read(t, root, "etc/ssh/ssh_config"); got != "Host *\n" {
		t.Errorf("ssh_config = %q", got)
	}

	if _, err := os.Lstat(filepath.Join(root, "etc/ssh/sshd_config")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("sshd_config is in the jail: %v", err)
	}

	if link, _ := os.Readlink(filepath.Join(root, "bin")); link != "usr/bin" {
		t.Errorf("bin links to %q", link)
	}

	for _, dir := range []string{"tmp", "var/tmp"} {
		info, err := os.Lstat(filepath.Join(root, dir))
		if err != nil || info.Mode().Perm() != 0o777 || info.Mode()&fs.ModeSticky == 0 {
			t.Errorf("%s is %v (%v), want a sticky 0777 folder", dir, info.Mode(), err)
		}
	}

	targets := mountTargets(fake.mounts)
	for _, want := range []string{"usr", "etc/ssl", "etc/php/8.3/cli", "etc/php/8.3/mods-available", "etc/python3", "etc/python3.12", "dev/null", "dev/ptmx", "dev/pts", "proc", "run/mysqld", "run/rayxo-redis/budi", "home/budi"} {
		if !slices.Contains(targets, want) {
			t.Errorf("%s is not mounted; mounts: %v", want, targets)
		}
	}

	if slices.ContainsFunc(targets, func(target string) bool { return strings.Contains(target, "fpm") }) {
		t.Errorf("the PHP-FPM pools, which name every account, are mounted: %v", targets)
	}

	// Only folders are mounted: a file next to them is not.
	if slices.Contains(targets, "etc/python3-sample.txt") {
		t.Errorf("a file of /etc is mounted: %v", targets)
	}

	for _, mount := range fake.mounts {
		if strings.HasPrefix(mount.Target, "etc/python3") && (!mount.ReadOnly || !mount.NoSuid || !mount.NoDev) {
			t.Errorf("%s is mounted as %+v, want read-only without setuid and devices", mount.Target, mount)
		}
	}

	usr, home, proc := fake.mounts[0], fake.mounts[len(fake.mounts)-1], fake.mounts[slices.Index(targets, "proc")]
	if !usr.ReadOnly || !usr.NoSuid || usr.Source != filepath.Join(fake.server, "usr") {
		t.Errorf("/usr is mounted as %+v, want read-only without setuid", usr)
	}

	if home.ReadOnly || !home.NoSuid || !home.NoDev || home.Source != "/home/budi" {
		t.Errorf("the home is mounted as %+v, want writable without setuid and devices", home)
	}

	if !proc.Proc {
		t.Errorf("/proc is mounted as %+v", proc)
	}

	if !jails.Exists("budi") || jails.Exists("sari") {
		t.Error("Exists does not tell the jails apart")
	}
}

func TestEnablingAgainOnlyMountsWhatIsMissingAndLeavesTheHomeAlone(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	first := len(fake.mounts)
	home := filepath.Join(jails.Path("budi"), "home/budi")

	// The mounted home has the account's own mode, which must stay.
	must(t, os.Chmod(home, 0o710))
	fake.setMounted(filepath.Join(jails.Path("budi"), "proc"), false)

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	if got := mountTargets(fake.mounts[first:]); !slices.Equal(got, []string{"proc"}) {
		t.Errorf("enabling again mounted %v, want only proc", got)
	}

	if info, _ := os.Stat(home); info.Mode().Perm() != 0o710 {
		t.Errorf("the mounted home became %v", info.Mode().Perm())
	}
}

func TestOnlyHostingAccountsGetAJail(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	for name, account := range map[string]Account{
		"a system user":       {Name: "www-data", UID: 33, GID: 33, Home: "/home/www-data"},
		"a home elsewhere":    {Name: "budi", UID: 1002, GID: 1002, Home: "/"},
		"a name with a slash": {Name: "../etc", UID: 1002, GID: 1002, Home: "/home/../etc"},
	} {
		if err := jails.Enable(account); err == nil {
			t.Errorf("%s got a jail", name)
		}
	}

	if len(fake.mounts) != 0 {
		t.Errorf("mounted %v", mountTargets(fake.mounts))
	}

	if _, err := os.Lstat(filepath.Join(fake.server, "run/rayxo-redis")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a Redis folder was made for accounts that get no jail: %v", err)
	}
}

func TestTheJailHasOnlyTheAccountsOwnRedisFolder(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	// Another account's Redis folder, which the jail must not show.
	must(t, os.MkdirAll(filepath.Join(fake.server, "run/rayxo-redis/sari"), 0o700))

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	targets := mountTargets(fake.mounts)
	index := slices.Index(targets, "run/rayxo-redis/budi")

	if index < 0 {
		t.Fatalf("the account's Redis folder is not mounted; mounts: %v", targets)
	}

	redis := fake.mounts[index]
	if redis.Source != filepath.Join(fake.server, "run/rayxo-redis/budi") || !redis.ReadOnly || !redis.NoSuid || !redis.NoDev || !redis.NoExec {
		t.Errorf("the Redis folder is mounted as %+v, want the account's own, read-only, without setuid, devices or programs", redis)
	}

	if slices.ContainsFunc(targets, func(target string) bool { return strings.Contains(target, "sari") }) {
		t.Errorf("another account's Redis folder is mounted: %v", targets)
	}

	if _, err := os.Lstat(filepath.Join(jails.Path("budi"), "run/rayxo-redis/sari")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the jail shows another account's Redis folder: %v", err)
	}

	// Made as the Redis unit makes it, so the jail can mount it before Redis
	// ever ran; a Redis turned on later puts its socket in it.
	for path, want := range map[string]struct {
		mode  fs.FileMode
		owner string
	}{
		"run/rayxo-redis":      {0o755, "0:0"},
		"run/rayxo-redis/budi": {0o700, "1002:1002"},
	} {
		info, err := os.Stat(filepath.Join(fake.server, path))
		if err != nil {
			t.Errorf("%s: %v", path, err)

			continue
		}

		if !info.IsDir() || info.Mode().Perm() != want.mode {
			t.Errorf("%s is %v, want a %v folder", path, info.Mode(), want.mode)
		}

		if got := fake.chowns[path]; got != want.owner {
			t.Errorf("%s is given to %q, want %q", path, got, want.owner)
		}
	}
}

func TestRestoreMakesTheRedisFolderAgainAfterAReboot(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	// A reboot empties /run and leaves nothing mounted, and the account's
	// Redis may only start after the agent mounted the jails again.
	must(t, os.RemoveAll(filepath.Join(fake.server, "run/rayxo-redis")))
	must(t, os.WriteFile(fake.mountInfo, []byte("22 1 8:1 / / rw - ext4 /dev/sda1 rw\n"), 0o644))
	fake.mounts = nil

	if err := jails.Restore(func(string) (Account, bool, error) { return fake.budi(), true, nil }); err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(mountTargets(fake.mounts), "run/rayxo-redis/budi") {
		t.Errorf("the Redis folder was not mounted again: %v", mountTargets(fake.mounts))
	}

	if info, err := os.Stat(filepath.Join(fake.server, "run/rayxo-redis/budi")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the Redis folder was not made again: %v", err)
	}
}

func TestDisableUnmountsEverythingAndRemovesTheJail(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	// Something mounted inside the home has to go before the home.
	nested, home := filepath.Join(jails.Path("budi"), "home/budi/backup"), filepath.Join(jails.Path("budi"), "home/budi")
	fake.setMounted(nested, true)

	if err := jails.Disable("budi"); err != nil {
		t.Fatal(err)
	}

	if len(fake.unmounts) != len(fake.mounts)+1 {
		t.Errorf("unmounted %d of %d mounts", len(fake.unmounts), len(fake.mounts)+1)
	}

	if slices.Index(fake.unmounts, nested) > slices.Index(fake.unmounts, home) {
		t.Errorf("the home was unmounted before what is mounted in it: %v", fake.unmounts)
	}

	if jails.Exists("budi") {
		t.Error("the jail is still there")
	}

	if _, err := os.Stat(filepath.Join(fake.server, "home/budi/public_html/index.php")); err != nil {
		t.Errorf("the account's own files are gone: %v", err)
	}

	if err := jails.Disable("budi"); err != nil {
		t.Errorf("disabling a jail that is gone: %v", err)
	}
}

func TestAJailIsKeptWhileAnythingIsLeftInIt(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	if err := jails.Enable(fake.budi()); err != nil {
		t.Fatal(err)
	}

	fake.keepMounts = true

	if err := jails.Disable("budi"); err == nil || !strings.Contains(err.Error(), "still has mounts") {
		t.Errorf("Disable with a mount left = %v", err)
	}

	// Unmounted, yet the home's place has files: something was wrong.
	fake.keepMounts = false
	must(t, os.WriteFile(filepath.Join(jails.Path("budi"), "home/budi/index.php"), nil, 0o644))

	if err := jails.Disable("budi"); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("Disable with files in the home's place = %v", err)
	}

	if !jails.Exists("budi") {
		t.Error("the jail was removed")
	}
}

func TestAJailIsNotRemovedWhileSomethingStartsInIt(t *testing.T) {
	fake := newFakeServer(t)
	manager := fake.manager()

	must(t, manager.Enable(fake.budi()))

	root, leave, err := manager.Enter("budi")
	must(t, err)

	if root != manager.Path("budi") {
		t.Errorf("root = %s", root)
	}

	// Entering twice is fine: an account may open two terminals at once.
	_, leaveToo, err := manager.Enter("budi")
	must(t, err)
	leaveToo()

	removed := make(chan error, 1)

	go func() { removed <- manager.Disable("budi") }()

	select {
	case err := <-removed:
		t.Fatalf("the jail was removed under the process starting in it (%v)", err)
	case <-time.After(50 * time.Millisecond):
	}

	if !manager.Exists("budi") {
		t.Error("the jail is gone already")
	}

	leave()
	must(t, <-removed)

	if _, _, err := manager.Enter("budi"); !errors.Is(err, ErrNoJail) {
		t.Errorf("entering a removed jail = %v, want ErrNoJail", err)
	}

	if _, _, err := manager.Enter("../budi"); err == nil {
		t.Error("a path was taken for an account")
	}

	// Being refused must not leave the gate shut.
	must(t, manager.Enable(fake.budi()))
	must(t, manager.Disable("budi"))
}

func TestRestoreMountsTheJailsOfAccountsAndRemovesTheRest(t *testing.T) {
	fake := newFakeServer(t)
	jails := fake.manager()

	gone := Account{Name: "gone", UID: 1003, GID: 1003, Home: "/home/gone"}
	must(t, os.MkdirAll(filepath.Join(fake.server, "home/gone"), 0o755))

	for _, account := range []Account{fake.budi(), gone} {
		if err := jails.Enable(account); err != nil {
			t.Fatal(err)
		}
	}

	// A reboot: nothing is mounted any more.
	must(t, os.WriteFile(fake.mountInfo, []byte("22 1 8:1 / / rw - ext4 /dev/sda1 rw\n"), 0o644))
	fake.mounts = nil

	err := jails.Restore(func(name string) (Account, bool, error) {
		if name == "budi" {
			return fake.budi(), true, nil
		}

		return Account{}, false, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(mountTargets(fake.mounts), "home/budi") {
		t.Errorf("the jail of budi was not mounted again: %v", mountTargets(fake.mounts))
	}

	if slices.Contains(mountTargets(fake.mounts), "home/gone") || jails.Exists("gone") {
		t.Error("the jail of a deleted account is still there")
	}
}

func TestUnescapeMountInfoPaths(t *testing.T) {
	if got := unescape(`/var/lib/a\040b\134c`); got != `/var/lib/a b\c` {
		t.Errorf("unescape = %q", got)
	}
}

func mountTargets(mounts []Mount) []string {
	targets := make([]string, 0, len(mounts))
	for _, m := range mounts {
		targets = append(targets, m.Target)
	}

	return targets
}

func read(t *testing.T, root, path string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(root, path))
	must(t, err)

	return string(content)
}

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}
