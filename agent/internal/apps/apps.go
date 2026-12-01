// Package apps installs web applications into the folders of hosting
// accounts' domains from recipes; Laravel is the first, made with
// Composer.
//
// Like WordPress (see the wordpress package), every step runs as the
// account itself (see accountcmd): in its resource slice, sandboxed, with
// the PHP version the app is to run on. Its files are read and written
// through the files helper, as the account too, and a database password
// is written into the app's .env that way, never passed as an argument.
//
// The app's folder sits beside the website folder of its domain
// (domains/<domain>/<name>); the panel then serves the domain from its
// public folder, whose .htaccess sends every request to index.php.
package apps

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/files"
)

const (
	composerProgram = "/usr/local/bin/composer"

	createTimeout  = 20 * time.Minute
	artisanTimeout = 10 * time.Minute

	// maxMessage bounds an error shown to the account.
	maxMessage = 300

	// mysqlSocket is where MariaDB answers on the server.
	mysqlSocket = "/run/mysqld/mysqld.sock"
)

// RecipeLaravel is a Laravel app, made from the laravel/laravel project.
const RecipeLaravel = "laravel"

// recipe is how an app is made.
type recipe struct {
	// project is the Composer project created.
	project string
	// minimumPHP is the oldest PHP version its newest release runs on.
	minimumPHP string
}

var recipes = map[string]recipe{
	RecipeLaravel: {project: "laravel/laravel", minimumPHP: "8.3"},
}

var (
	folderNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	versionPattern    = regexp.MustCompile(`\b([0-9]+\.[0-9]+\.[0-9]+)\b`)
	ansiPattern       = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
)

// Error is a failure the account may read: it is about its own app.
type Error struct {
	Message string
}

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// Account is the hosting account an app belongs to.
type Account struct {
	User string
	UID  int
	GID  int
	Home string
}

func (a Account) files() files.Account {
	return files.Account{UID: a.UID, GID: a.GID, Home: a.Home}
}

// InstallOptions say how an app is set up.
type InstallOptions struct {
	Recipe string
	// Folder is where the app goes, relative to the home: a folder of a
	// domain's folder, such as domains/example.com/laravel. It must be
	// missing or empty.
	Folder     string
	PHPVersion string
	// URL is the address the app answers on.
	URL string
	// Database, DatabaseUser and DatabasePassword are the MySQL database the
	// app uses; without them it keeps the recipe's own (SQLite).
	Database         string
	DatabaseUser     string
	DatabasePassword string
}

// Installed is what an install reports.
type Installed struct {
	// Version is the framework's version, such as 13.2.0.
	Version string `json:"version"`
}

// Commands runs a program as an account; *accountcmd.Runner is one.
type Commands interface {
	Run(ctx context.Context, cmd accountcmd.Command) (accountcmd.Result, error)
}

// Files runs a files-helper operation as an account; files.Runner is one.
type Files interface {
	Run(ctx context.Context, account files.Account, op string, params any, data *os.File, result any) error
}

// Config sets the programs the manager uses and how it runs them.
type Config struct {
	// Composer is the Composer phar.
	Composer string
	// PHPBinary is the PHP CLI of a version.
	PHPBinary func(version string) string
	// PHPInstalled reports whether a PHP version is on the server.
	PHPInstalled func(version string) bool
	Commands     Commands
	Files        Files
}

// Manager installs and removes apps.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager {
	if cfg.Composer == "" {
		cfg.Composer = composerProgram
	}

	if cfg.PHPBinary == nil {
		cfg.PHPBinary = func(version string) string { return "/usr/bin/php" + version }
	}

	if cfg.PHPInstalled == nil {
		binary := cfg.PHPBinary
		cfg.PHPInstalled = func(version string) bool {
			info, err := os.Stat(binary(version))

			return err == nil && info.Mode().IsRegular()
		}
	}

	return &Manager{cfg: cfg}
}

// ValidRecipe reports whether name is a recipe.
func ValidRecipe(name string) bool {
	_, ok := recipes[name]

	return ok
}

// RunsOn reports whether recipe name runs on PHP version.
func RunsOn(name, version string) bool {
	r, ok := recipes[name]

	return ok && !olderVersion(version, r.minimumPHP)
}

// ValidFolder reports whether folder, relative to the home, is one an app
// may go in: a folder of a domain's folder, domains/<domain>/<name>, other
// than the website folder RAYXO makes (public_html).
func ValidFolder(folder string, validDomain func(string) error) bool {
	parts := strings.Split(folder, "/")

	return len(parts) == 3 && parts[0] == "domains" && validDomain(parts[1]) == nil &&
		folderNamePattern.MatchString(parts[2]) && parts[2] != "public_html"
}

// Install makes the app in its folder from its recipe, sets it up for its
// address and database, and reports its version. The folder must be
// missing or empty; when a step fails, the folder goes again.
func (m *Manager) Install(ctx context.Context, account Account, opts InstallOptions) (Installed, error) {
	r, ok := recipes[opts.Recipe]
	if !ok {
		return Installed{}, errorf("%q is not an app RAYXO installs", opts.Recipe)
	}

	if !m.cfg.PHPInstalled(opts.PHPVersion) {
		return Installed{}, errorf("PHP %s is not installed on this server; choose another PHP version", opts.PHPVersion)
	}

	if !RunsOn(opts.Recipe, opts.PHPVersion) {
		return Installed{}, errorf("%s needs PHP %s or newer", opts.Recipe, r.minimumPHP)
	}

	if err := m.prepare(ctx, account, opts.Folder); err != nil {
		return Installed{}, err
	}

	installed, err := m.install(ctx, account, r, opts)
	if err != nil {
		if cleanErr := m.Delete(context.WithoutCancel(ctx), account, opts.Folder); cleanErr != nil {
			slog.Warn("could not remove a failed app install", "user", account.User, "folder", opts.Folder, "error", cleanErr)
		}

		return Installed{}, err
	}

	return installed, nil
}

func (m *Manager) install(ctx context.Context, account Account, r recipe, opts InstallOptions) (Installed, error) {
	if _, err := m.php(ctx, account, path.Dir(opts.Folder), opts.PHPVersion, createTimeout,
		m.cfg.Composer, "create-project", "--no-interaction", "--no-progress", "--prefer-dist", "--no-dev",
		r.project, account.Home+"/"+opts.Folder,
	); err != nil {
		return Installed{}, err
	}

	if err := m.configure(ctx, account, opts); err != nil {
		return Installed{}, err
	}

	artisan := account.Home + "/" + opts.Folder + "/artisan"

	if opts.Database != "" {
		if _, err := m.php(ctx, account, opts.Folder, opts.PHPVersion, artisanTimeout, artisan, "migrate", "--force", "--no-interaction"); err != nil {
			return Installed{}, err
		}
	}

	out, err := m.php(ctx, account, opts.Folder, opts.PHPVersion, artisanTimeout, artisan, "--version", "--no-ansi")
	if err != nil {
		return Installed{}, err
	}

	version := ""
	if match := versionPattern.FindStringSubmatch(string(out)); match != nil {
		version = match[1]
	}

	return Installed{Version: version}, nil
}

// prepare makes sure folder is missing or empty, and the domain's folder it
// goes in is there.
func (m *Manager) prepare(ctx context.Context, account Account, folder string) error {
	var listing files.Listing

	err := m.cfg.Files.Run(ctx, account.files(), files.OpList, files.PathParams{Path: path.Dir(folder)}, nil, &listing)
	if isNotFound(err) {
		return errorf("the folder %s is missing; is the domain set up?", path.Dir(folder))
	}

	if err != nil {
		return err
	}

	err = m.cfg.Files.Run(ctx, account.files(), files.OpList, files.PathParams{Path: folder}, nil, &listing)
	if isNotFound(err) {
		return nil
	}

	if err != nil {
		return err
	}

	if len(listing.Entries) > 0 {
		return errorf("the folder %s is not empty; choose another name", folder)
	}

	return nil
}

// configure sets the app's .env up for the web: production, no debug
// output, its own address, and its MySQL database when it has one.
func (m *Manager) configure(ctx context.Context, account Account, opts InstallOptions) error {
	envPath := opts.Folder + "/.env"

	var env files.Content
	if err := m.cfg.Files.Run(ctx, account.files(), files.OpRead, files.PathParams{Path: envPath}, nil, &env); err != nil {
		return err
	}

	values := [][2]string{
		{"APP_ENV", "production"},
		{"APP_DEBUG", "false"},
		{"APP_URL", strings.TrimRight(opts.URL, "/")},
	}

	if opts.Database != "" {
		values = append(values,
			[2]string{"DB_CONNECTION", "mysql"},
			[2]string{"DB_HOST", "localhost"},
			[2]string{"DB_PORT", "3306"},
			[2]string{"DB_SOCKET", mysqlSocket},
			[2]string{"DB_DATABASE", opts.Database},
			[2]string{"DB_USERNAME", opts.DatabaseUser},
			[2]string{"DB_PASSWORD", opts.DatabasePassword},
		)
	}

	var written files.Content

	return m.cfg.Files.Run(ctx, account.files(), files.OpWrite, files.WriteParams{Path: envPath, Content: setEnv(env.Content, values), Version: env.Version}, nil, &written)
}

// setEnv sets keys of a .env file: the first line that sets a key, or a
// commented-out one, becomes the new value; a key not there is added.
// Values are plain words and addresses, so they need no quoting.
func setEnv(env string, values [][2]string) string {
	for _, pair := range values {
		key, line := pair[0], pair[0]+"="+pair[1]
		pattern := regexp.MustCompile(`(?m)^#?[ \t]*` + key + `=.*$`)

		if at := pattern.FindStringIndex(env); at != nil {
			env = env[:at[0]] + line + env[at[1]:]

			continue
		}

		if env != "" && !strings.HasSuffix(env, "\n") {
			env += "\n"
		}

		env += line + "\n"
	}

	return env
}

// Delete removes folder, relative to the home, with all the app holds.
func (m *Manager) Delete(ctx context.Context, account Account, folder string) error {
	var outcome files.Outcome

	if err := m.cfg.Files.Run(ctx, account.files(), files.OpRemove, files.PathsParams{Paths: []string{folder}}, nil, &outcome); err != nil {
		return err
	}

	for _, failure := range outcome.Failed {
		if failure.Reason != files.ReasonNotFound {
			return errorf("could not remove %s: %s", failure.Path, failure.Message)
		}
	}

	return nil
}

// php runs program (a PHP script) with args as the account, in folder dir
// of its home, with PHP version, and returns its output; a run that fails
// is an *Error with the end of what it said.
func (m *Manager) php(ctx context.Context, account Account, dir, version string, timeout time.Duration, program string, args ...string) ([]byte, error) {
	result, err := m.cfg.Commands.Run(ctx, accountcmd.Command{
		User:    account.User,
		UID:     account.UID,
		GID:     account.GID,
		Home:    account.Home,
		Dir:     account.Home + "/" + dir,
		Program: m.cfg.PHPBinary(version),
		Args:    append([]string{program}, args...),
		Env: []string{
			"COMPOSER_NO_INTERACTION=1",
			"COMPOSER_DISABLE_XDEBUG_WARN=1",
		},
		Timeout: timeout,
	})
	if errors.Is(err, accountcmd.ErrTimeout) {
		return nil, errorf("%s took too long and was stopped", path.Base(program))
	}

	if err != nil {
		return nil, err
	}

	if result.ExitCode != 0 {
		return result.Stdout, failure(path.Base(program), result)
	}

	return result.Stdout, nil
}

// failure turns a failed run into an *Error with the last lines it wrote
// that say something.
func failure(program string, result accountcmd.Result) *Error {
	lines := strings.Split(ansiPattern.ReplaceAllString(string(result.Stderr)+"\n"+string(result.Stdout), ""), "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })

	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}

	message := clean(strings.Join(lines, " "), maxMessage)
	if message == "" {
		return errorf("%s failed with exit code %d", program, result.ExitCode)
	}

	return errorf("%s failed: %s", program, message)
}

// clean makes text safe to show: no control characters, at most limit
// runes.
func clean(text string, limit int) string {
	var b strings.Builder

	count := 0

	for _, r := range text {
		if count == limit {
			b.WriteString("…")

			break
		}

		if unicode.IsControl(r) {
			r = ' '
		}

		b.WriteRune(r)
		count++
	}

	return strings.Join(strings.Fields(b.String()), " ")
}

func isNotFound(err error) bool {
	var failure *files.Error

	return errors.As(err, &failure) && failure.Reason == files.ReasonNotFound
}

// olderVersion reports whether dotted version a is older than b.
func olderVersion(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")

	for i := range max(len(as), len(bs)) {
		var x, y int

		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}

		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}

		if x != y {
			return x < y
		}
	}

	return false
}
