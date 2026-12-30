// Package worker keeps the background processes of hosting accounts running:
// a command such as Laravel's queue worker, or Laravel Reverb. Each copy of
// one is a systemd service of its own (rayxo-worker-<user>-<id>-<copy>), run
// as the account's own user in its resource slice (rayxo-<user>.slice), that
// starts with the server and starts again whenever it ends.
//
// Reverb answers visitors through a website of the account: it listens on a
// unix socket only Nginx and the account can reach, never on a TCP port
// another tenant could connect to on 127.0.0.1.
//
// The processes of a suspended account are stopped and cannot start again
// until it is unsuspended: their units refuse to start while the account's
// suspended.inc exists, the same file that stops its PHP-FPM pools.
package worker

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	osuser "os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"rayxo/agent/internal/cron"
	"rayxo/agent/internal/envfile"
	"rayxo/agent/internal/runner"
	"rayxo/agent/internal/socketdir"
	"rayxo/agent/internal/validate"
)

//go:embed templates/worker.service.tmpl
var unitTemplate string

const (
	// KindCommand runs a command of the account's own.
	KindCommand = "command"
	// KindReverb runs Laravel Reverb, the WebSocket server of a Laravel app.
	KindReverb = "reverb"

	// MaxCopies is the most copies of one process.
	MaxCopies = 10

	// SocketRoot holds one subdirectory per account (socketdir.Prepare), each
	// with the sockets of that account's Reverb servers.
	SocketRoot = "/run/rayxo-worker"

	systemctlProgram = "/usr/bin/systemctl"
	// unitPrefix starts every unit; the account, the process and the copy
	// follow, e.g. rayxo-worker-budi-12-1.service. A username holds letters
	// and digits only, so a name never reads two ways.
	unitPrefix = "rayxo-worker-"
	// nginxGroup owns the socket directories as group, so Nginx can connect.
	nginxGroup = "rayxo-nginx"
	// nginxDir holds one directory per account; the web server writes
	// <nginxDir>/<user>/suspended.inc while the account is suspended.
	nginxDir = "/etc/nginx/rayxo"
	// mailGroup is the group Postfix's setgid postdrop and postqueue run as.
	mailGroup = "postdrop"

	// suspendGrace is how long the processes of an account that is being
	// suspended get to finish; what still runs then is killed with
	// everything else of the account.
	suspendGrace = 20 * time.Second
	// removeGrace is how long the agent waits for a process it removes, which
	// may take longer to finish its job.
	removeGrace = 5 * time.Second
)

// Error is a failure about the account's own process, to show as it is.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// Config sets where the manager writes files and how it runs programs.
type Config struct {
	// ConfDir holds one <user>-<id>.env per process, and php/<version>/php,
	// the php a process finds first in its PATH.
	ConfDir string
	// UnitDir holds the rendered systemd units.
	UnitDir string
	// SocketRoot holds a directory per account with its Reverb sockets.
	SocketRoot string
	// NginxDir is the web server's directory of account directories; a
	// process does not start while <NginxDir>/<user>/suspended.inc exists.
	NginxDir string
	// MailGroup is a group the process also runs in, so it can still queue
	// mail through sendmail (see the nodeapp package). Empty adds none.
	MailGroup string
	// PHPBinary returns the path of a PHP version's command line program.
	PHPBinary func(version string) string
	// Run runs a program; nil uses the real runner. Tests inject a fake.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
}

// DefaultConfig is the configuration for the real server.
func DefaultConfig() Config {
	config := Config{
		// Outside /etc/rayxo (root:rayxo 0750): the account's own user must
		// be able to follow the link to its PHP here.
		ConfDir:    "/etc/rayxo-worker",
		UnitDir:    "/etc/systemd/system",
		SocketRoot: SocketRoot,
		NginxDir:   nginxDir,
	}

	// Only when it exists: a unit naming a missing group does not start.
	if _, err := osuser.LookupGroup(mailGroup); err == nil {
		config.MailGroup = mailGroup
	}

	return config
}

// Manager applies and removes the background processes of accounts.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager {
	if cfg.Run == nil {
		cfg.Run = runner.Run
	}

	if cfg.SocketRoot == "" {
		cfg.SocketRoot = SocketRoot
	}

	if cfg.NginxDir == "" {
		cfg.NginxDir = nginxDir
	}

	if cfg.PHPBinary == nil {
		cfg.PHPBinary = func(version string) string { return "/usr/bin/php" + version }
	}

	return &Manager{cfg: cfg}
}

// Worker is one background process of an account.
type Worker struct {
	User string
	UID  int
	GID  int
	Home string
	// ID is the panel's number of the process.
	ID   int
	Kind string
	// Folder is where it runs, relative to the home.
	Folder string
	// Command is what bash runs, one line; empty for Reverb.
	Command string
	// Path is what Reverb's addresses start with, such as /reverb; empty for
	// none. A command has none.
	Path string
	// PHP is the version "php" stands for in the command.
	PHP string
	// Copies is how many of it run side by side.
	Copies int
}

// pathPattern is a prefix of Reverb's addresses: folder names as in the rules
// of a website, none of which starts with a dot.
var pathPattern = regexp.MustCompile(`^(/[A-Za-z0-9_-][A-Za-z0-9._-]*)+$`)

// Validate returns an error unless every setting of the process is one the
// agent takes, whatever the panel checked before: they end up in a systemd
// unit.
func (w Worker) Validate() error {
	if w.ID < 1 {
		return errors.New("the process needs its number")
	}

	if w.Copies < 1 || w.Copies > MaxCopies {
		return fmt.Errorf("a process runs 1 to %d times side by side", MaxCopies)
	}

	if err := validate.PHPVersion(w.PHP); err != nil {
		return err
	}

	switch w.Kind {
	case KindCommand:
		if w.Path != "" {
			return errors.New("only Reverb answers visitors")
		}

		return cron.ValidateCommand(w.Command)
	case KindReverb:
		if w.Command != "" || w.Copies != 1 {
			return errors.New("Reverb runs once, with a command of its own")
		}

		if w.Path != "" && (len(w.Path) > 100 || !pathPattern.MatchString(w.Path)) {
			return fmt.Errorf("the path %q may only hold folder names of letters, digits and ._-", w.Path)
		}

		return nil
	default:
		return fmt.Errorf("a process is of the kind %s or %s, not %q", KindCommand, KindReverb, w.Kind)
	}
}

// SocketPath is where Nginx reaches the Reverb server of an account.
func SocketPath(root, user string, id int) string {
	return filepath.Join(root, user, strconv.Itoa(id)+".sock")
}

// Apply makes the process run as it is set, with as many copies: it starts
// what does not run yet, restarts what changed and stops copies there are too
// many of. Applying the same settings again changes nothing. It does not wait
// for the process: one that finishes its job first may take a while, and
// Status says how it is doing.
func (m *Manager) Apply(ctx context.Context, w Worker) error {
	if err := m.checkFolder(w); err != nil {
		return err
	}

	if err := m.linkPHP(w.PHP); err != nil {
		return err
	}

	env := m.renderEnv(w)
	envPath := m.envPath(w.User, w.ID)
	envChanged := !sameContent(envPath, env)

	if envChanged {
		// systemd reads it as root; the account's own user may see its command.
		if err := writeOwned(envPath, env, 0o600, w.UID, w.GID); err != nil {
			return err
		}
	}

	var changed, same []string

	reload := false

	for number := 1; number <= w.Copies; number++ {
		unit, err := m.renderUnit(w, number)
		if err != nil {
			return err
		}

		name := unitName(w.User, w.ID, number)
		path := filepath.Join(m.cfg.UnitDir, name)

		if !sameContent(path, unit) {
			if err := writeOwned(path, unit, 0o644, 0, 0); err != nil {
				return err
			}

			reload = true
			changed = append(changed, name)
		} else if envChanged {
			changed = append(changed, name)
		} else {
			same = append(same, name)
		}
	}

	extra, err := m.units(w.User, func(id, number int) bool { return id == w.ID && number > w.Copies })
	if err != nil {
		return err
	}

	if err := m.removeUnits(ctx, extra); err != nil {
		return err
	}

	if reload || len(extra) > 0 {
		if err := m.systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}

	if err := m.systemctl(ctx, append([]string{"enable"}, append(slices.Clone(changed), same...)...)...); err != nil {
		return err
	}

	// While the account is suspended neither starts it: the condition of the
	// unit fails, which systemctl does not report as an error.
	if len(changed) > 0 {
		if err := m.systemctl(ctx, append([]string{"restart", "--no-block"}, changed...)...); err != nil {
			return err
		}
	}

	if len(same) > 0 {
		return m.systemctl(ctx, append([]string{"start", "--no-block"}, same...)...)
	}

	return nil
}

// Remove stops the process and takes it off the server. It succeeds when
// there is none. A copy that finishes its job first ends by itself.
func (m *Manager) Remove(ctx context.Context, user string, id int) error {
	units, err := m.units(user, func(other, _ int) bool { return other == id })
	if err != nil {
		return err
	}

	if err := m.remove(ctx, units); err != nil {
		return err
	}

	if err := removeFile(m.envPath(user, id)); err != nil {
		return err
	}

	// A socket nobody listens on any more; Reverb itself leaves it behind.
	socket := SocketPath(m.cfg.SocketRoot, user, id)

	return errors.Join(removeFile(socket), removeFile(socket+":1"))
}

// Restart restarts every copy of the process, each once it finished its job,
// so it runs the code the account changed.
func (m *Manager) Restart(ctx context.Context, user string, id int) error {
	units, err := m.units(user, func(other, _ int) bool { return other == id })
	if err != nil {
		return err
	}

	if len(units) == 0 {
		return errorf("this process is not on the server; save it again")
	}

	return m.systemctl(ctx, append([]string{"restart", "--no-block"}, units...)...)
}

// StopAccount stops the processes of user, for account.suspend, before what
// the account still runs is killed: systemd starts a killed one again, but
// not one it was told to stop. The units stay enabled, but none starts while
// the account's suspended.inc exists. An account without processes succeeds.
func (m *Manager) StopAccount(ctx context.Context, user string) error {
	units, err := m.units(user, nil)
	if err != nil || len(units) == 0 {
		return err
	}

	// The caller kills what is left after that.
	return m.stop(ctx, units, suspendGrace)
}

// StartAccount starts the processes of user again, for account.unsuspend,
// once the account's suspended.inc is gone.
func (m *Manager) StartAccount(ctx context.Context, user string) error {
	units, err := m.units(user, nil)
	if err != nil || len(units) == 0 {
		return err
	}

	return m.systemctl(ctx, append([]string{"start", "--no-block"}, units...)...)
}

// RemoveAccount takes every process of user off the server, for
// account.delete, before what the account still runs is killed: systemd would
// start it again, and the user could not be deleted. An account without
// processes succeeds.
func (m *Manager) RemoveAccount(ctx context.Context, user string) error {
	units, err := m.units(user, nil)
	if err != nil {
		return err
	}

	if len(units) > 0 {
		if err := m.stop(ctx, units, removeGrace); err != nil {
			return err
		}

		// Nobody waits for its jobs any more. Killed while they have their
		// units, none stays behind as failed; most have ended, which is what
		// an error says.
		_ = m.systemctl(ctx, append([]string{"kill", "--signal=SIGKILL"}, units...)...)
	}

	if err := m.remove(ctx, units); err != nil {
		return err
	}

	files, err := filepath.Glob(m.envPathOf(user, "*"))
	if err != nil {
		return err
	}

	for _, file := range files {
		if err := removeFile(file); err != nil {
			return err
		}
	}

	// A symlink in the directory only loses the link, never what it leads to.
	if err := os.RemoveAll(m.socketDir(user)); err != nil {
		return fmt.Errorf("remove %s: %w", m.socketDir(user), err)
	}

	return nil
}

// remove is removeUnits, after which systemd forgets the units.
func (m *Manager) remove(ctx context.Context, units []string) error {
	if len(units) == 0 {
		return nil
	}

	if err := m.removeUnits(ctx, units); err != nil {
		return err
	}

	return m.systemctl(ctx, "daemon-reload")
}

// removeUnits stops units and deletes their files. One that is still at a job
// goes on without its file: systemd remembers how to stop it.
func (m *Manager) removeUnits(ctx context.Context, units []string) error {
	if len(units) == 0 {
		return nil
	}

	if err := m.systemctl(ctx, append([]string{"disable"}, units...)...); err != nil {
		return err
	}

	// Most end at once, and how they ended is only judged by their unit while
	// it has its file: a Reverb stopped without it stays behind as failed.
	if err := m.stop(ctx, units, removeGrace); err != nil {
		return err
	}

	for _, unit := range units {
		if err := removeFile(filepath.Join(m.cfg.UnitDir, unit)); err != nil {
			return err
		}
	}

	return nil
}

// stop stops units and waits for them, but not longer than grace.
func (m *Manager) stop(ctx context.Context, units []string, grace time.Duration) error {
	stopping, cancel := context.WithTimeout(ctx, grace)
	defer cancel()

	err := m.systemctl(stopping, append([]string{"stop"}, units...)...)
	if err != nil && stopping.Err() != nil && ctx.Err() == nil {
		// systemd goes on stopping them.
		return nil
	}

	return err
}

// units returns the units of user's processes that want keeps, or all of them
// when it is nil, in the order of their process and copy.
func (m *Manager) units(user string, want func(id, number int) bool) ([]string, error) {
	if err := validate.Username(user); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(m.cfg.UnitDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("list %s: %w", m.cfg.UnitDir, err)
	}

	type unit struct {
		name       string
		id, number int
	}

	var found []unit

	for _, entry := range entries {
		id, number, ok := parseUnitName(entry.Name(), user)
		if ok && entry.Type().IsRegular() && (want == nil || want(id, number)) {
			found = append(found, unit{entry.Name(), id, number})
		}
	}

	slices.SortFunc(found, func(a, b unit) int {
		if a.id != b.id {
			return a.id - b.id
		}

		return a.number - b.number
	})

	names := make([]string, len(found))
	for i, unit := range found {
		names[i] = unit.name
	}

	return names, nil
}

func unitName(user string, id, number int) string {
	return fmt.Sprintf("%s%s-%d-%d.service", unitPrefix, user, id, number)
}

// parseUnitName reads the process and the copy from the name of a unit of
// user, and reports whether it is one.
func parseUnitName(name, user string) (id, number int, ok bool) {
	rest, ok := strings.CutPrefix(name, unitPrefix+user+"-")
	if !ok {
		return 0, 0, false
	}

	rest, ok = strings.CutSuffix(rest, ".service")
	if !ok {
		return 0, 0, false
	}

	first, second, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, 0, false
	}

	id, errID := strconv.Atoi(first)
	number, errNumber := strconv.Atoi(second)

	return id, number, errID == nil && errNumber == nil && id > 0 && number > 0 && unitName(user, id, number) == name
}

func (m *Manager) envPath(user string, id int) string {
	return m.envPathOf(user, strconv.Itoa(id))
}

func (m *Manager) envPathOf(user, id string) string {
	return filepath.Join(m.cfg.ConfDir, user+"-"+id+".env")
}

func (m *Manager) socketDir(user string) string { return filepath.Join(m.cfg.SocketRoot, user) }

// checkFolder makes sure the folder of the process is there, so a mistyped one
// is a plain message rather than a service that keeps failing. It never looks
// behind a link: rayxod runs as root and must not tell an account what is in
// another home. The process itself follows it as the account.
func (m *Manager) checkFolder(w Worker) error {
	current := w.Home

	for _, name := range strings.Split(w.Folder, "/") {
		current = filepath.Join(current, name)

		info, err := os.Lstat(current)
		if err != nil || (!info.IsDir() && info.Mode()&fs.ModeSymlink == 0) {
			return errorf("the folder %s does not exist", w.Folder)
		}

		if info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
	}

	return nil
}

// linkPHP makes php/<version>/php, the program "php" stands for in a command.
func (m *Manager) linkPHP(version string) error {
	directory := m.phpDir(version)

	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", directory, err)
	}

	// The account's own user goes through these, also under a tight umask.
	for _, dir := range []string{m.cfg.ConfDir, filepath.Dir(directory), directory} {
		if err := os.Chmod(dir, 0o755); err != nil {
			return fmt.Errorf("set mode on %s: %w", dir, err)
		}
	}

	link, target := filepath.Join(directory, "php"), m.cfg.PHPBinary(version)

	if current, err := os.Readlink(link); err == nil && current == target {
		return nil
	}

	if err := removeFile(link); err != nil {
		return err
	}

	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("link %s: %w", link, err)
	}

	return nil
}

func (m *Manager) phpDir(version string) string {
	return filepath.Join(m.cfg.ConfDir, "php", version)
}

// renderEnv writes the systemd EnvironmentFile of the process. Its command is
// a variable of it: a unit would read a %, a $ or a quote in it its own way.
func (m *Manager) renderEnv(w Worker) []byte {
	var buf bytes.Buffer

	fmt.Fprintf(&buf, "# Background process %d of %s. Written by rayxod; changes are overwritten.\n", w.ID, w.User)
	fmt.Fprintf(&buf, "PATH=%s:/usr/local/bin:/usr/bin:/bin\n", m.phpDir(w.PHP))
	buf.WriteString("SHELL=/bin/bash\nLANG=C.UTF-8\n")

	if w.Command != "" {
		buf.WriteString("RAYXO_COMMAND=" + envfile.Value(w.Command) + "\n")
	}

	if w.Path != "" {
		// Its --path only leads requests; what they are signed with is checked
		// against its configuration, which this sets.
		buf.WriteString("REVERB_SERVER_PATH=" + envfile.Value(w.Path) + "\n")
	}

	return buf.Bytes()
}

// renderUnit fills the systemd unit of one copy.
func (m *Manager) renderUnit(w Worker, number int) ([]byte, error) {
	tmpl, err := template.New("worker.service").Parse(unitTemplate)
	if err != nil {
		return nil, fmt.Errorf("parse worker.service template: %w", err)
	}

	socket := SocketPath(m.cfg.SocketRoot, w.User, w.ID)

	var buf bytes.Buffer

	data := struct {
		User, Group, MailGroup, WorkDir, EnvFile, SuspendedFile, PHPBinary, Path string
		MakeSocketDir, Socket, SocketName                                        string
		ID, Copy                                                                 int
		Reverb                                                                   bool
	}{
		User:          w.User,
		Group:         nginxGroup,
		MailGroup:     m.cfg.MailGroup,
		WorkDir:       filepath.Join(w.Home, w.Folder),
		EnvFile:       m.envPath(w.User, w.ID),
		SuspendedFile: filepath.Join(m.cfg.NginxDir, w.User, "suspended.inc"),
		PHPBinary:     m.cfg.PHPBinary(w.PHP),
		Path:          w.Path,
		MakeSocketDir: socketdir.Prepare(m.cfg.SocketRoot, m.socketDir(w.User), w.User, nginxGroup),
		Socket:        socket,
		SocketName:    filepath.Base(socket),
		ID:            w.ID,
		Copy:          number,
		Reverb:        w.Kind == KindReverb,
	}

	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render worker.service: %w", err)
	}

	return buf.Bytes(), nil
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	if _, err := m.cfg.Run(ctx, systemctlProgram, args...); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
	}

	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}

	return nil
}

// sameContent reports whether path already holds exactly content.
func sameContent(path string, content []byte) bool {
	current, err := os.ReadFile(path)

	return err == nil && bytes.Equal(current, content)
}

// writeOwned writes content to path atomically with mode, then gives it to
// uid:gid. A uid and gid of 0 leaves it owned by the writer (root).
func writeOwned(path string, content []byte, mode os.FileMode, uid, gid int) (err error) {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	defer func() {
		if err != nil {
			_ = os.Remove(temp.Name())
		}
	}()

	if _, err = temp.Write(content); err == nil {
		err = temp.Chmod(mode)
	}

	if err == nil && (uid != 0 || gid != 0) {
		err = os.Chown(temp.Name(), uid, gid)
	}

	if err == nil {
		err = temp.Sync()
	}

	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		err = os.Rename(temp.Name(), path)
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}
