// Package pyapp runs a hosting account's Python web application as a systemd
// service: one service per domain, gunicorn from the account's own virtualenv
// in the domain's folder, run as the account's own user in its resource slice
// (rayxo-<user>.slice). A WSGI app (Django, Flask) runs in gunicorn's own
// workers, an ASGI app (FastAPI, Starlette) in uvicorn's gunicorn worker. The
// app listens on a per-account unix socket Nginx reverse-proxies the domain
// to, never on a TCP port another tenant could reach on 127.0.0.1.
//
// The account brings its own code and requirements.txt; Venv makes the
// virtualenv (.venv in the domain's folder) and installs them, with gunicorn,
// as the account itself (see accountcmd), so the work runs in its slice and
// can touch only what the account can. Each app's environment, including its
// secrets, is written 0600 and owned by the account, outside /etc/rayxo so the
// app's own user can read it.
//
// A suspended account's apps are stopped and cannot start again until it is
// unsuspended: the unit refuses to start while the account's suspended.inc
// exists, the same file that stops its PHP-FPM pools.
package pyapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	osuser "os/user"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/template"
	"time"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/runner"
	"rayxo/agent/internal/validate"
)

//go:embed templates/pyapp.service.tmpl
var unitTemplate string

const (
	systemctlProgram  = "/usr/bin/systemctl"
	journalctlProgram = "/usr/bin/journalctl"
	pythonBinary      = "/usr/bin/python3"
	// unitPrefix starts every Python app unit; the domain follows, e.g.
	// rayxo-pyapp-example.com.service.
	unitPrefix = "rayxo-pyapp-"
	// SocketRoot holds one 2710 <user>:rayxo-nginx subdirectory per account,
	// each with that account's app sockets. Only the account (owner) and Nginx
	// (group rayxo-nginx) can enter it; another tenant cannot, so it can never
	// connect to the app. The web server proxies to the same paths
	// (SocketPath).
	SocketRoot = "/run/rayxo-pyapp"
	// nginxGroup owns the socket directory as group, so Nginx (which runs as
	// rayxo-nginx) can reach the socket in it.
	nginxGroup = "rayxo-nginx"
	// nginxDir holds one directory per account; the web server writes
	// <nginxDir>/<user>/suspended.inc while the account is suspended
	// (webserver.Config.NginxDir).
	nginxDir = "/etc/nginx/rayxo"
	// mailGroup is the group Postfix's setgid postdrop and postqueue run as.
	mailGroup = "postdrop"
	// VenvDir is the virtualenv's folder inside the app's folder.
	VenvDir = ".venv"
	// maxSocketPath is the longest path a unix socket address holds (108
	// bytes with the closing NUL).
	maxSocketPath = 107
	// maxUnitName is the longest name systemd accepts for a unit.
	maxUnitName = 255
	// maxModule bounds a module:object reference.
	maxModule = 255
	// defaultWorkers is how many gunicorn workers an app runs unless the
	// account sets WEB_CONCURRENCY or workers in its gunicorn.conf.py.
	defaultWorkers = "2"
	// defaultStartTimeout is how long Provision and Restart wait for an app
	// to answer before they leave it to start in its own time.
	defaultStartTimeout = 30 * time.Second
)

// The kinds of app: a WSGI app runs in gunicorn's own (sync) workers, an
// ASGI app in uvicorn's worker for gunicorn.
const (
	TypeWSGI = "wsgi"
	TypeASGI = "asgi"
)

// asgiWorker is the gunicorn worker class an ASGI app runs in, from the
// uvicorn-worker package (uvicorn's own uvicorn.workers is deprecated).
const asgiWorker = "uvicorn_worker.UvicornWorker"

// The packages Venv installs for the server of each kind, and the import
// names checkVenv looks for in the virtualenv before an app starts.
var (
	serverPackages = map[string][]string{
		TypeWSGI: {"gunicorn"},
		TypeASGI: {"gunicorn", "uvicorn-worker"},
	}
	serverModules = map[string][]string{
		TypeWSGI: {"gunicorn"},
		TypeASGI: {"gunicorn", "uvicorn_worker"},
	}
)

var (
	// modulePattern is gunicorn's module:object, both dotted Python names,
	// with an optional "()" to call an app factory such as create_app(). It
	// becomes one argument of the unit's ExecStart, so it holds nothing systemd
	// or gunicorn would read as anything else (no spaces, "$", "%" or quotes).
	modulePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*(\(\))?$`)
	// envKeyPattern matches an environment variable name.
	envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Error is a failure the account may read: it is about its own app.
type Error struct {
	Message string
}

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// Commands runs a program as an account; *accountcmd.Runner is one.
type Commands interface {
	Run(ctx context.Context, cmd accountcmd.Command) (accountcmd.Result, error)
}

// Config sets where the manager writes files and how it runs programs.
type Config struct {
	// ConfDir holds one <domain>.env per Python app.
	ConfDir string
	// UnitDir holds the rendered systemd units.
	UnitDir string
	// SocketRoot holds a per-account directory with the apps' listen sockets.
	SocketRoot string
	// NginxDir is the web server's directory of account directories; an app
	// does not start while <NginxDir>/<user>/suspended.inc exists.
	NginxDir string
	// MailGroup is a group the app also runs in, so it can still queue mail
	// through sendmail: NoNewPrivileges makes the setgid postdrop run without
	// its group, and it then cannot write the maildrop queue (sendmail, and
	// with it Django's sendmail backend, hangs). Empty adds none.
	MailGroup string
	// Python is the server's Python, which makes the virtualenvs.
	Python string
	// Run runs a program as root; nil uses the real runner. Tests inject a
	// fake.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Commands runs a program as the account, for Venv.
	Commands Commands
	// Probe asks the app on socket for its home page, as domain, once, and
	// returns nil when it answered with any HTTP response; nil makes a real
	// request. Tests inject a fake.
	Probe func(ctx context.Context, socket, domain string) error
	// StartTimeout is how long Provision and Restart wait for the app to
	// answer; 0 means 30 seconds.
	StartTimeout time.Duration
	// PollInterval is how often they look; 0 means a quarter second.
	PollInterval time.Duration
}

// DefaultConfig is the configuration for the real server.
func DefaultConfig() Config {
	return Config{
		// Outside /etc/rayxo (root:rayxo 0750): the app runs as the account's
		// own user, which must be able to read its own env file here.
		ConfDir:    "/etc/rayxo-pyapp",
		UnitDir:    "/etc/systemd/system",
		SocketRoot: SocketRoot,
		NginxDir:   nginxDir,
		// Postfix's group gives the app nothing more than every local user
		// has through the setgid postdrop and postqueue, as Postfix lets
		// anyone submit, list and flush mail. Only when it exists: a unit
		// naming a missing group does not start.
		MailGroup: existingGroup(mailGroup),
		Python:    pythonBinary,
		Run:       runner.Run,
		Commands:  accountcmd.New(accountcmd.DefaultConfig()),
	}
}

// existingGroup returns name when the group exists, otherwise "".
func existingGroup(name string) string {
	if _, err := osuser.LookupGroup(name); err != nil {
		return ""
	}

	return name
}

// Manager provisions and removes per-domain Python app services.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager {
	if cfg.Run == nil {
		cfg.Run = runner.Run
	}

	if cfg.Python == "" {
		cfg.Python = pythonBinary
	}

	if cfg.SocketRoot == "" {
		cfg.SocketRoot = SocketRoot
	}

	if cfg.NginxDir == "" {
		cfg.NginxDir = nginxDir
	}

	if cfg.Probe == nil {
		cfg.Probe = probe
	}

	if cfg.StartTimeout <= 0 {
		cfg.StartTimeout = defaultStartTimeout
	}

	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 250 * time.Millisecond
	}

	return &Manager{cfg: cfg}
}

// App is one domain's Python app: the account that owns it, the folder it
// runs from, what kind it is, the app object gunicorn serves and its
// environment.
type App struct {
	User string
	UID  int
	GID  int
	// Home is the account's home, /home/<user>.
	Home   string
	Domain string
	// WorkDir is the domain's document root (its own folder, or the one a
	// subdomain is served from); the app, its virtualenv and its
	// requirements.txt are there.
	WorkDir string
	// Type is TypeWSGI or TypeASGI.
	Type string
	// Module is gunicorn's module:object, such as mysite.wsgi:application.
	Module string
	// Env are the account's own variables.
	Env map[string]string
}

// ValidType reports whether kind is an app type.
func ValidType(kind string) error {
	if _, ok := serverPackages[kind]; !ok {
		return fmt.Errorf("app type %q must be %s or %s", kind, TypeWSGI, TypeASGI)
	}

	return nil
}

// ValidModule reports whether module is a module:object gunicorn may serve.
func ValidModule(module string) error {
	if len(module) > maxModule || !modulePattern.MatchString(module) {
		return fmt.Errorf("app %q must be module:object, such as main:app or mysite.wsgi:application", module)
	}

	return nil
}

// ValidEnv keeps env names well-formed and values free of line breaks, so
// each becomes exactly one KEY=value line of the systemd EnvironmentFile, and
// leaves the names RAYXO sets itself to RAYXO.
func ValidEnv(env map[string]string) error {
	for key, value := range env {
		if !envKeyPattern.MatchString(key) {
			return fmt.Errorf("environment name %q is not valid", key)
		}

		if slices.Contains(controlledEnvKeys, key) {
			return fmt.Errorf("environment name %q is set by RAYXO", key)
		}

		if strings.ContainsAny(value, "\n\r\x00") {
			return fmt.Errorf("environment value of %q must be a single line", key)
		}
	}

	return nil
}

// ValidDomain reports whether domain is short enough to name its app's
// systemd unit.
func ValidDomain(domain string) error {
	if len(unitPrefix+domain+".service") > maxUnitName {
		return fmt.Errorf("domain %s is too long to run a Python app", domain)
	}

	return nil
}

// SocketPath is where the app of domain listens, inside user's directory of
// root: <domain>.sock, or a name made from a hash of the domain when that path
// would not fit in a unix socket address. Nginx proxies the domain to the
// same path.
func SocketPath(root, user, domain string) string {
	path := filepath.Join(root, user, domain+".sock")
	if len(path) <= maxSocketPath {
		return path
	}

	sum := sha256.Sum256([]byte(domain))

	return filepath.Join(root, user, "h-"+hex.EncodeToString(sum[:16])+".sock")
}

// Provision creates or updates the domain's Python app service, starts it
// and waits until it answers. Calling it again with the same settings only
// restarts on a change, or with restart: Venv installs packages but leaves a
// running app alone, so after it the app restarts to load them. The app's
// folder must hold a virtualenv with gunicorn (Venv makes one).
func (m *Manager) Provision(ctx context.Context, app App, restart bool) error {
	if err := m.checkVenv(app); err != nil {
		return err
	}

	if err := os.MkdirAll(m.cfg.ConfDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", m.cfg.ConfDir, err)
	}

	// The account's own user traverses this directory to read its env file,
	// so it must stay world-traversable even under a tight umask.
	if err := os.Chmod(m.cfg.ConfDir, 0o755); err != nil {
		return fmt.Errorf("set mode on %s: %w", m.cfg.ConfDir, err)
	}

	env := m.renderEnv(app)
	envPath := m.envPath(app.Domain)
	envChanged := !sameContent(envPath, env)

	if envChanged {
		// The app's own user reads the env file (it holds its secrets).
		if err := writeOwned(envPath, env, 0o600, app.UID, app.GID); err != nil {
			return err
		}
	}

	unit, err := m.renderUnit(app)
	if err != nil {
		return err
	}

	unitPath := m.unitPath(app.Domain)
	unitChanged := !sameContent(unitPath, unit)

	if unitChanged {
		if err := os.MkdirAll(m.cfg.UnitDir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", m.cfg.UnitDir, err)
		}

		if err := writeOwned(unitPath, unit, 0o644, 0, 0); err != nil {
			return err
		}

		if err := m.systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}

	name := m.unitName(app.Domain)
	started := time.Now()

	// A changed app, env, folder or virtualenv only takes effect on a
	// restart, which also starts a stopped app. While the account is
	// suspended, neither this nor enable --now starts the app (the unit's
	// condition fails, which systemctl does not report as an error).
	if envChanged || unitChanged || restart {
		if err := m.systemctl(ctx, "enable", name); err != nil {
			return err
		}

		if err := m.systemctl(ctx, "restart", name); err != nil {
			return err
		}
	} else if err := m.systemctl(ctx, "enable", "--now", name); err != nil {
		return err
	}

	return m.waitForStart(ctx, app.User, app.Domain, started)
}

// Deprovision stops and removes the domain's app service. It succeeds when
// the service is already gone. The app's files and virtualenv stay: they are
// the account's own.
func (m *Manager) Deprovision(ctx context.Context, domain string) error {
	_, _ = m.cfg.Run(ctx, systemctlProgram, "disable", "--now", m.unitName(domain))

	if err := os.Remove(m.unitPath(domain)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", m.unitPath(domain), err)
	}

	if err := os.Remove(m.envPath(domain)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", m.envPath(domain), err)
	}

	// The unit file is gone; let systemd forget it.
	_, _ = m.cfg.Run(ctx, systemctlProgram, "daemon-reload")

	return nil
}

// Restart restarts the domain's app service, after the account changed its
// code or its packages, and waits until it answers again.
func (m *Manager) Restart(ctx context.Context, user, domain string) error {
	started := time.Now()

	if err := m.systemctl(ctx, "restart", m.unitName(domain)); err != nil {
		return err
	}

	return m.waitForStart(ctx, user, domain, started)
}

// Running reports whether the domain's app service is active.
func (m *Manager) Running(ctx context.Context, domain string) (bool, error) {
	_, err := m.cfg.Run(ctx, systemctlProgram, "is-active", "--quiet", m.unitName(domain))
	if err == nil {
		return true, nil
	}

	if runner.ExitCode(err) > 0 {
		return false, nil
	}

	return false, fmt.Errorf("check whether the Python app of %s is running: %w", domain, err)
}

// StopAccount stops every Python app of user, for account.suspend, before the
// account's leftover processes are killed. The units stay enabled, but none
// starts again while the account's suspended.inc exists (the unit's
// ConditionPathExists), so neither a reboot nor a re-provision brings an app
// back. A stopped unit is not restarted by Restart=on-failure, which a kill
// alone would trigger. An account without apps succeeds.
func (m *Manager) StopAccount(ctx context.Context, user string) error {
	units, err := m.accountUnits(user)
	if err != nil || len(units) == 0 {
		return err
	}

	// One call, so the apps stop side by side and a slow one does not hold up
	// the others.
	return m.systemctl(ctx, append([]string{"stop"}, units...)...)
}

// StartAccount starts every Python app of user again, for account.unsuspend,
// once the account's suspended.inc is gone. An account without apps
// succeeds.
func (m *Manager) StartAccount(ctx context.Context, user string) error {
	units, err := m.accountUnits(user)
	if err != nil || len(units) == 0 {
		return err
	}

	return m.systemctl(ctx, append([]string{"start"}, units...)...)
}

// accountUnits returns the units of user's apps: those rayxod wrote in
// UnitDir (rayxo-pyapp-<domain>.service) whose service runs as user, in name
// order. Deprovision removes a unit file, so each one is a live app.
func (m *Manager) accountUnits(user string) ([]string, error) {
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

	var units []string

	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, unitPrefix) || !strings.HasSuffix(name, ".service") {
			continue
		}

		unit, err := os.ReadFile(filepath.Join(m.cfg.UnitDir, name))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}

		if runsAs(unit, user) {
			units = append(units, name)
		}
	}

	return units, nil
}

// runsAs reports whether a unit rayxod wrote runs its service as user.
func runsAs(unit []byte, user string) bool {
	for line := range strings.Lines(string(unit)) {
		if strings.TrimSpace(line) == "User="+user {
			return true
		}
	}

	return false
}

func (m *Manager) unitName(domain string) string { return unitPrefix + domain + ".service" }

func (m *Manager) unitPath(domain string) string {
	return filepath.Join(m.cfg.UnitDir, m.unitName(domain))
}

func (m *Manager) envPath(domain string) string {
	return filepath.Join(m.cfg.ConfDir, domain+".env")
}

// socketDir is the account's socket directory (0710 <user>:rayxo-nginx),
// inside the shared socket root.
func (m *Manager) socketDir(user string) string {
	return filepath.Join(m.cfg.SocketRoot, user)
}

func (m *Manager) socketPath(user, domain string) string {
	return SocketPath(m.cfg.SocketRoot, user, domain)
}

// suspended reports whether user's suspended.inc exists, which keeps its
// apps from starting.
func (m *Manager) suspended(user string) bool {
	_, err := os.Lstat(filepath.Join(m.cfg.NginxDir, user, "suspended.inc"))

	return err == nil
}

func venvPath(app App) string { return filepath.Join(app.WorkDir, VenvDir) }

// renderUnit fills the systemd unit for one app.
func (m *Manager) renderUnit(app App) ([]byte, error) {
	tmpl, err := template.New("pyapp.service").Parse(unitTemplate)
	if err != nil {
		return nil, fmt.Errorf("parse pyapp.service template: %w", err)
	}

	worker := ""
	if app.Type == TypeASGI {
		worker = asgiWorker
	}

	var buf bytes.Buffer
	data := struct {
		User, Group, MailGroup, Domain, WorkDir, EnvFile, SuspendedFile, Python, Worker, Module, SocketRoot, SocketDir, Socket string
	}{
		User:          app.User,
		Group:         nginxGroup,
		MailGroup:     m.cfg.MailGroup,
		Domain:        app.Domain,
		WorkDir:       app.WorkDir,
		EnvFile:       m.envPath(app.Domain),
		SuspendedFile: filepath.Join(m.cfg.NginxDir, app.User, "suspended.inc"),
		Python:        filepath.Join(venvPath(app), "bin", "python3"),
		Worker:        worker,
		Module:        app.Module,
		SocketRoot:    m.cfg.SocketRoot,
		SocketDir:     m.socketDir(app.User),
		Socket:        m.socketPath(app.User, app.Domain),
	}

	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render pyapp.service: %w", err)
	}

	return buf.Bytes(), nil
}

// defaultEnv are variables the account may set itself; RAYXO's values come
// first so the account's own win.
var defaultEnv = [][2]string{
	// Its output reaches the journal as it is written.
	{"PYTHONUNBUFFERED", "1"},
	// gunicorn's default number of workers.
	{"WEB_CONCURRENCY", defaultWorkers},
}

// controlledEnvKeys are the variables RAYXO sets after the account's own, so
// they win: the virtualenv the app runs in and the socket it listens on.
var controlledEnvKeys = []string{"VIRTUAL_ENV", "PATH", "RAYXO_PYTHON_SOCKET"}

// renderEnv writes the systemd EnvironmentFile: RAYXO's defaults, then the
// account's own variables (sorted, so the file only changes when its contents
// do), then the variables RAYXO controls, which win over any the account set.
// PATH starts with the virtualenv's bin, as an activated virtualenv does, so
// the app finds its own python and tools. The account's values are quoted
// (envValue); RAYXO's own hold only paths and digits.
func (m *Manager) renderEnv(app App) []byte {
	var buf bytes.Buffer

	buf.WriteString("# Python app " + app.Domain + ". Written by rayxod; changes are overwritten.\n")

	for _, pair := range defaultEnv {
		buf.WriteString(pair[0] + "=" + pair[1] + "\n")
	}

	keys := make([]string, 0, len(app.Env))
	for key := range app.Env {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	for _, key := range keys {
		buf.WriteString(key + "=" + envValue(app.Env[key]) + "\n")
	}

	venv := venvPath(app)
	controlled := map[string]string{
		"VIRTUAL_ENV":         venv,
		"PATH":                venv + "/bin:/usr/local/bin:/usr/bin:/bin",
		"RAYXO_PYTHON_SOCKET": m.socketPath(app.User, app.Domain),
	}

	for _, key := range controlledEnvKeys {
		buf.WriteString(key + "=" + controlled[key] + "\n")
	}

	return buf.Bytes()
}

// envEscaper escapes the four characters systemd unescapes in a double-quoted
// EnvironmentFile value.
var envEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)

// envValue quotes value for the EnvironmentFile. Unquoted, systemd reads a
// value as shell-like text: it drops a backslash and keeps the character
// after it, strips quotes around the value and spaces at its ends, and joins
// the next line onto a value that ends in a backslash. A database password
// or a secret key would then reach the app changed, or swallow the variable
// after it. In double quotes with those four characters escaped, the app gets
// exactly what the account typed.
func envValue(value string) string {
	return `"` + envEscaper.Replace(value) + `"`
}

// checkVenv makes sure the app's folder has a virtualenv with gunicorn (and
// uvicorn's worker for an ASGI app) before its unit names it, so a missing one
// is a plain message rather than a service that keeps failing. Every part of
// each path is looked at without following a link: rayxod runs as root and
// must not tell an account what lies behind a link into another home.
func (m *Manager) checkVenv(app App) error {
	venv := venvPath(app)
	folder := strings.TrimPrefix(strings.TrimPrefix(venv, app.Home), "/")

	if !isRealDir(app.Home, venv) || !exists(filepath.Join(venv, "bin", "python3")) {
		return errorf("%s has no virtualenv yet; set up the virtualenv first", folder)
	}

	lib := filepath.Join(venv, "lib")
	if !isRealDir(app.Home, lib) {
		return errorf("the virtualenv %s is incomplete; set it up again", folder)
	}

	versions, err := os.ReadDir(lib)
	if err != nil {
		return errorf("the virtualenv %s is incomplete; set it up again", folder)
	}

	for _, module := range serverModules[app.Type] {
		found := false

		for _, version := range versions {
			if !version.IsDir() || !strings.HasPrefix(version.Name(), "python3") {
				continue
			}

			if isRealDir(app.Home, filepath.Join(lib, version.Name(), "site-packages", module)) {
				found = true

				break
			}
		}

		if !found {
			return errorf("%s is not installed in the virtualenv %s; set up the virtualenv again", module, folder)
		}
	}

	return nil
}

// isRealDir reports whether path, inside home, is a directory reached without
// following a link: home and every folder below it on the way are real
// directories.
func isRealDir(home, path string) bool {
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}

	current := home
	parts := []string{"."}

	if rel != "." {
		parts = append(parts, strings.Split(rel, "/")...)
	}

	for _, part := range parts {
		current = filepath.Join(current, part)

		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() {
			return false
		}
	}

	return true
}

// exists reports whether path is there, as itself (a link counts).
func exists(path string) bool {
	_, err := os.Lstat(path)

	return err == nil
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	if _, err := m.cfg.Run(ctx, systemctlProgram, args...); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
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

	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	if err = os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}
