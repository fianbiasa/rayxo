// Package wordpress installs and looks after the WordPress sites of hosting
// accounts with WP-CLI.
//
// Every WP-CLI run happens as the account itself (see accountcmd): in its
// resource slice, sandboxed, with the PHP version of the site's domain. The
// files of a site are listed, read and removed through the files helper, as
// the account too, so a link the account planted can never make the agent
// touch anything outside its own home. Secrets (the admin and database
// passwords) reach WP-CLI on stdin, never as arguments.
package wordpress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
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
	wpCLIProgram = "/usr/local/bin/wp"
	findProgram  = "/usr/bin/find"

	installTimeout = 10 * time.Minute
	updateTimeout  = 15 * time.Minute
	quickTimeout   = 3 * time.Minute
	scanTimeout    = 2 * time.Minute

	// maxListed bounds the plugins, themes and admins one report holds.
	maxListed = 500
	// maxFound bounds how many sites one scan reports.
	maxFound = 100
	// maxMessage bounds a WP-CLI error shown to the account.
	maxMessage = 300
)

// corePaths are what a WordPress install puts in its folder; deleting a site
// removes these and nothing else, so other files the account keeps there
// stay.
var corePaths = []string{
	"wp-admin", "wp-includes", "wp-content",
	"index.php", "license.txt", "readme.html", "xmlrpc.php",
	"wp-activate.php", "wp-blog-header.php", "wp-comments-post.php",
	"wp-config.php", "wp-config-sample.php", "wp-cron.php",
	"wp-links-opml.php", "wp-load.php", "wp-login.php", "wp-mail.php",
	"wp-settings.php", "wp-signup.php", "wp-trackback.php",
	".maintenance",
}

var (
	versionPattern  = regexp.MustCompile(`\$wp_version\s*=\s*'([0-9][0-9A-Za-z.\-]{0,31})'`)
	dbNamePattern   = regexp.MustCompile(`define\(\s*['"]DB_NAME['"]\s*,\s*['"]([A-Za-z0-9_]{1,64})['"]\s*\)`)
	ansiPattern     = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	slugPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
	wpBlockPattern  = regexp.MustCompile(`(?s)# BEGIN WordPress.*?# END WordPress`)
	safePathPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
)

// Error is a failure the account may read: it is about its own site.
type Error struct {
	Message string
}

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// Account is the hosting account a site belongs to.
type Account struct {
	User string
	UID  int
	GID  int
	Home string
}

func (a Account) files() files.Account {
	return files.Account{UID: a.UID, GID: a.GID, Home: a.Home}
}

// Site is one WordPress installation of an account.
type Site struct {
	Account Account
	// Root is the folder the domain serves, relative to the home, such as
	// domains/example.com/public_html; Path is the folder inside it
	// WordPress lives in, empty for the root itself.
	Root string
	Path string
	// PHPVersion is the PHP version of the domain, such as "8.3"; WP-CLI
	// runs with it.
	PHPVersion string
}

// Folder is where the site lives, relative to the home.
func (s Site) Folder() string {
	if s.Path == "" {
		return s.Root
	}

	return s.Root + "/" + s.Path
}

func (s Site) dir() string { return s.Account.Home + "/" + s.Folder() }

// InstallOptions are what a new site is set up with.
type InstallOptions struct {
	URL           string
	Title         string
	AdminUser     string
	AdminEmail    string
	AdminPassword string
	// Locale is the language WordPress is downloaded and set up in, such as
	// id_ID.
	Locale string
	// Version is the WordPress version to download; empty for the latest.
	Version     string
	DBName      string
	DBUser      string
	DBPassword  string
	TablePrefix string
}

// UpdateOptions say what to update: the core (to the newest release, or
// with CoreMinor only to the newest of its own major version), and all or
// some plugins and themes (by their slugs).
type UpdateOptions struct {
	Core       bool
	CoreMinor  bool
	AllPlugins bool
	Plugins    []string
	AllThemes  bool
	Themes     []string
}

// Info is what the panel shows about a site.
type Info struct {
	Version string `json:"version"`
	SiteURL string `json:"site_url"`
	// CoreUpdate is the newest WordPress version on offer, empty when the
	// site has it.
	CoreUpdate  string      `json:"core_update"`
	Plugins     []Extension `json:"plugins"`
	Themes      []Extension `json:"themes"`
	Admins      []Admin     `json:"admins"`
	Maintenance bool        `json:"maintenance"`
}

// Extension is a plugin or theme.
type Extension struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version string `json:"version"`
	// Update is the version on offer, empty when there is none.
	Update string `json:"update"`
}

// Admin is a user with the administrator role.
type Admin struct {
	ID    int    `json:"id"`
	Login string `json:"login"`
	Email string `json:"email"`
}

// Found is a WordPress site a scan found.
type Found struct {
	// Root is the domain folder it was found in, Path the folder inside it.
	Root    string `json:"root"`
	Path    string `json:"path"`
	Version string `json:"version"`
	// DBName is the database its wp-config.php names, when it could be read.
	DBName string `json:"db_name"`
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
	// WPCLI is the WP-CLI phar.
	WPCLI string
	// PHPBinary is the PHP CLI of a version.
	PHPBinary func(version string) string
	// PHPInstalled reports whether a PHP version is on the server.
	PHPInstalled func(version string) bool
	Commands     Commands
	Files        Files
	// Databases dumps and loads databases, for staging copies.
	Databases Databases
}

// Manager installs and looks after WordPress sites.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager {
	if cfg.WPCLI == "" {
		cfg.WPCLI = wpCLIProgram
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

// Install downloads WordPress into site's folder, writes its wp-config.php
// and sets it up. The folder must be empty or hold only what RAYXO puts in
// a new website; its default index.html goes once WordPress is in. When a
// step fails, what the install put there is removed again.
func (m *Manager) Install(ctx context.Context, site Site, opts InstallOptions) (Info, error) {
	if err := m.checkPHP(site); err != nil {
		return Info{}, err
	}

	defaultIndex, err := m.prepareFolder(ctx, site)
	if err != nil {
		return Info{}, err
	}

	if err := m.install(ctx, site, opts); err != nil {
		if cleanErr := m.removeCore(ctx, site); cleanErr != nil {
			slog.Warn("could not remove a failed WordPress install", "user", site.Account.User, "folder", site.Folder(), "error", cleanErr)
		}

		return Info{}, err
	}

	if defaultIndex {
		if err := m.removePaths(ctx, site.Account, []string{site.Folder() + "/index.html"}); err != nil {
			slog.Warn("could not remove the default index.html", "user", site.Account.User, "folder", site.Folder(), "error", err)
		}
	}

	return m.Info(ctx, site)
}

func (m *Manager) install(ctx context.Context, site Site, opts InstallOptions) error {
	download := []string{"core", "download", "--locale=" + opts.Locale}
	if opts.Version != "" {
		download = append(download, "--version="+opts.Version)
	}

	if _, err := m.wp(ctx, site, installTimeout, nil, download...); err != nil {
		return err
	}

	if _, err := m.wp(ctx, site, quickTimeout, []byte(opts.DBPassword+"\n"),
		"config", "create",
		"--dbname="+opts.DBName,
		"--dbuser="+opts.DBUser,
		"--dbhost=localhost",
		"--dbprefix="+opts.TablePrefix,
		"--prompt=dbpass",
	); err != nil {
		return err
	}

	_, err := m.wp(ctx, site, quickTimeout, []byte(opts.AdminPassword+"\n"),
		"core", "install",
		"--url="+opts.URL,
		"--title="+opts.Title,
		"--admin_user="+opts.AdminUser,
		"--admin_email="+opts.AdminEmail,
		"--locale="+opts.Locale,
		"--skip-email",
		"--prompt=admin_password",
	)

	return err
}

// prepareFolder makes sure site's folder holds nothing WordPress would clash
// with: it may be missing (it is created), empty, or hold only what RAYXO
// puts in a new website (its default index.html, .well-known, cgi-bin). It
// reports whether the default index.html is there.
func (m *Manager) prepareFolder(ctx context.Context, site Site) (bool, error) {
	var listing files.Listing

	err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpList, files.PathParams{Path: site.Folder()}, nil, &listing)

	var failure *files.Error
	if errors.As(err, &failure) && failure.Reason == files.ReasonNotFound {
		return false, m.mkdirAll(ctx, site)
	}

	if err != nil {
		return false, err
	}

	defaultIndex := false
	var clashes []string

	for _, entry := range listing.Entries {
		switch {
		case entry.Type == files.TypeDirectory && (entry.Name == ".well-known" || entry.Name == "cgi-bin"):
			continue
		case entry.Type == files.TypeFile && entry.Name == "index.html" && m.isDefaultIndex(ctx, site):
			defaultIndex = true

			continue
		}

		clashes = append(clashes, entry.Name)
	}

	if len(clashes) > 0 {
		shown := clashes
		if len(shown) > 5 {
			shown = shown[:5]
		}

		return false, errorf("the folder %s is not empty (%s); pick an empty folder", site.Folder(), strings.Join(shown, ", "))
	}

	return defaultIndex, nil
}

// mkdirAll creates site's folder and the folders above it inside the
// domain's folder that are missing.
func (m *Manager) mkdirAll(ctx context.Context, site Site) error {
	folder := site.Root

	for name := range strings.SplitSeq(site.Path, "/") {
		if name == "" {
			continue
		}

		folder += "/" + name

		err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpMkdir, files.PathParams{Path: folder}, nil, nil)

		var failure *files.Error
		if err != nil && !(errors.As(err, &failure) && failure.Reason == files.ReasonExists) {
			return err
		}
	}

	return nil
}

// isDefaultIndex reports whether the index.html in site's folder is the page
// RAYXO puts in a new website.
func (m *Manager) isDefaultIndex(ctx context.Context, site Site) bool {
	var content files.Content

	if err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpRead, files.PathParams{Path: site.Folder() + "/index.html"}, nil, &content); err != nil {
		return false
	}

	return content.Size < 4096 &&
		strings.Contains(content.Content, " is ready</h1>") &&
		strings.Contains(content.Content, "This website is set up and working.")
}

// Info reports site's version, plugins, themes, admins and whether it is in
// maintenance mode, and what updates are on offer.
func (m *Manager) Info(ctx context.Context, site Site) (Info, error) {
	if err := m.checkPHP(site); err != nil {
		return Info{}, err
	}

	var info Info

	version, err := m.wpQuiet(ctx, site, "core", "version")
	if err != nil {
		return Info{}, err
	}

	info.Version = firstLine(version)

	siteURL, err := m.wpQuiet(ctx, site, "option", "get", "siteurl")
	if err != nil {
		return Info{}, err
	}

	info.SiteURL = firstLine(siteURL)

	updates, err := m.wpQuiet(ctx, site, "core", "check-update", "--format=json", "--fields=version,update_type")
	if err != nil {
		return Info{}, err
	}

	info.CoreUpdate = newestCoreUpdate(updates)

	if info.Plugins, err = m.extensions(ctx, site, "plugin"); err != nil {
		return Info{}, err
	}

	if info.Themes, err = m.extensions(ctx, site, "theme"); err != nil {
		return Info{}, err
	}

	if info.Admins, err = m.admins(ctx, site); err != nil {
		return Info{}, err
	}

	if info.Maintenance, err = m.maintenance(ctx, site); err != nil {
		return Info{}, err
	}

	return info, nil
}

func (m *Manager) extensions(ctx context.Context, site Site, kind string) ([]Extension, error) {
	out, err := m.wpQuiet(ctx, site, kind, "list", "--format=json", "--fields=name,title,status,version,update_version")
	if err != nil {
		return nil, err
	}

	var listed []struct {
		Name          string `json:"name"`
		Title         string `json:"title"`
		Status        string `json:"status"`
		Version       string `json:"version"`
		UpdateVersion string `json:"update_version"`
	}

	if err := json.Unmarshal(jsonPart(out), &listed); err != nil {
		return nil, fmt.Errorf("read the %s list: %w", kind, err)
	}

	extensions := make([]Extension, 0, min(len(listed), maxListed))

	for _, item := range listed {
		if len(extensions) == maxListed {
			break
		}

		extensions = append(extensions, Extension{
			Name:    clean(item.Name, 100),
			Title:   clean(item.Title, 200),
			Status:  clean(item.Status, 30),
			Version: clean(item.Version, 40),
			Update:  clean(item.UpdateVersion, 40),
		})
	}

	return extensions, nil
}

func (m *Manager) admins(ctx context.Context, site Site) ([]Admin, error) {
	out, err := m.wpQuiet(ctx, site, "user", "list", "--role=administrator", "--fields=ID,user_login,user_email", "--format=json")
	if err != nil {
		return nil, err
	}

	var listed []struct {
		ID    int    `json:"ID"`
		Login string `json:"user_login"`
		Email string `json:"user_email"`
	}

	if err := json.Unmarshal(jsonPart(out), &listed); err != nil {
		return nil, fmt.Errorf("read the admin list: %w", err)
	}

	admins := make([]Admin, 0, min(len(listed), maxListed))

	for _, item := range listed {
		if len(admins) == maxListed {
			break
		}

		admins = append(admins, Admin{ID: item.ID, Login: clean(item.Login, 60), Email: clean(item.Email, 100)})
	}

	return admins, nil
}

func (m *Manager) maintenance(ctx context.Context, site Site) (bool, error) {
	result, err := m.run(ctx, site, quickTimeout, nil, append(skipLoading(), "maintenance-mode", "is-active")...)
	if err != nil {
		return false, err
	}

	switch result.ExitCode {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, wpError(result)
	}
}

// Update updates what opts names, then reports the site as Info does. It
// goes on after a part fails, and then returns the failures as one error.
func (m *Manager) Update(ctx context.Context, site Site, opts UpdateOptions) (Info, error) {
	if err := m.checkPHP(site); err != nil {
		return Info{}, err
	}

	var failures []string

	if opts.Core {
		core := append(skipLoading(), "core", "update")
		if opts.CoreMinor {
			core = append(core, "--minor")
		}

		if _, err := m.wp(ctx, site, updateTimeout, nil, core...); err != nil {
			failures = append(failures, err.Error())
		} else if _, err := m.wp(ctx, site, updateTimeout, nil, append(skipLoading(), "core", "update-db")...); err != nil {
			failures = append(failures, err.Error())
		}
	}

	for _, kind := range []struct {
		name  string
		all   bool
		slugs []string
	}{{"plugin", opts.AllPlugins, opts.Plugins}, {"theme", opts.AllThemes, opts.Themes}} {
		args := append(skipLoading(), kind.name, "update")

		switch {
		case kind.all:
			args = append(args, "--all")
		case len(kind.slugs) > 0:
			args = append(args, kind.slugs...)
		default:
			continue
		}

		if _, err := m.wp(ctx, site, updateTimeout, nil, args...); err != nil {
			failures = append(failures, err.Error())
		}
	}

	info, err := m.Info(ctx, site)
	if err != nil {
		failures = append(failures, err.Error())
	}

	if len(failures) > 0 {
		return info, &Error{Message: clean(strings.Join(failures, "; "), maxMessage)}
	}

	return info, nil
}

// ResetPassword gives the WordPress user login a new password.
func (m *Manager) ResetPassword(ctx context.Context, site Site, login, password string) error {
	if err := m.checkPHP(site); err != nil {
		return err
	}

	_, err := m.wp(ctx, site, quickTimeout, []byte(password+"\n"),
		append(skipLoading(), "user", "update", login, "--skip-email", "--prompt=user_pass")...)

	return err
}

// SetMaintenance turns site's maintenance mode on or off.
func (m *Manager) SetMaintenance(ctx context.Context, site Site, on bool) error {
	if err := m.checkPHP(site); err != nil {
		return err
	}

	current, err := m.maintenance(ctx, site)
	if err != nil {
		return err
	}

	if current == on {
		return nil
	}

	command := "deactivate"
	if on {
		command = "activate"
	}

	_, err = m.wp(ctx, site, quickTimeout, nil, append(skipLoading(), "maintenance-mode", command)...)

	return err
}

// Delete removes site's WordPress files and folders, and its .htaccess when
// that holds only WordPress's own rules; other files in the folder stay. A
// folder inside the domain's folder goes too once it is empty. The database
// is the panel's to remove.
func (m *Manager) Delete(ctx context.Context, site Site) error {
	if err := m.removeCore(ctx, site); err != nil {
		return err
	}

	m.removeWordPressHtaccess(ctx, site)

	if site.Path == "" {
		return nil
	}

	var listing files.Listing
	if err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpList, files.PathParams{Path: site.Folder()}, nil, &listing); err != nil {
		// The folder is gone already, or cannot be read; either way the site
		// itself is removed.
		return nil
	}

	if len(listing.Entries) == 0 {
		return m.removePaths(ctx, site.Account, []string{site.Folder()})
	}

	return nil
}

// removeCore removes what a WordPress install puts in site's folder.
func (m *Manager) removeCore(ctx context.Context, site Site) error {
	paths := make([]string, len(corePaths))
	for i, name := range corePaths {
		paths[i] = site.Folder() + "/" + name
	}

	return m.removePaths(ctx, site.Account, paths)
}

// removeWordPressHtaccess removes the .htaccess in site's folder when, apart
// from WordPress's own block, it holds nothing.
func (m *Manager) removeWordPressHtaccess(ctx context.Context, site Site) {
	var content files.Content

	path := site.Folder() + "/.htaccess"
	if err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpRead, files.PathParams{Path: path}, nil, &content); err != nil {
		return
	}

	if !wpBlockPattern.MatchString(content.Content) || strings.TrimSpace(wpBlockPattern.ReplaceAllString(content.Content, "")) != "" {
		return
	}

	if err := m.removePaths(ctx, site.Account, []string{path}); err != nil {
		slog.Warn("could not remove WordPress's .htaccess", "user", site.Account.User, "folder", site.Folder(), "error", err)
	}
}

// removePaths removes paths for good as account; one that is not there
// already counts as removed.
func (m *Manager) removePaths(ctx context.Context, account Account, paths []string) error {
	var outcome files.Outcome

	if err := m.cfg.Files.Run(ctx, account.files(), files.OpRemove, files.PathsParams{Paths: paths}, nil, &outcome); err != nil {
		return err
	}

	for _, failure := range outcome.Failed {
		if failure.Reason != files.ReasonNotFound {
			return errorf("could not remove %s: %s", failure.Path, failure.Message)
		}
	}

	return nil
}

// Scan looks for WordPress sites in roots, the folders of the account's
// domains relative to its home, up to two folders deep. A site found in
// two roots (one domain's folder inside another's) counts for the deeper
// one.
func (m *Manager) Scan(ctx context.Context, account Account, roots []string) ([]Found, error) {
	if len(roots) == 0 {
		return []Found{}, nil
	}

	args := make([]string, 0, len(roots)+24)
	for _, root := range roots {
		args = append(args, account.Home+"/"+root)
	}

	args = append(args,
		"-maxdepth", "4",
		"(", "-type", "d", "(",
		"-name", "node_modules", "-o", "-name", "vendor", "-o", "-name", ".git", "-o",
		"-name", "wp-content", "-o", "-name", "wp-admin",
		")", "-prune", ")",
		"-o", "(", "-type", "f", "-path", "*/wp-includes/version.php", "-print", ")",
	)

	result, err := m.cfg.Commands.Run(ctx, accountcmd.Command{
		User:    account.User,
		UID:     account.UID,
		GID:     account.GID,
		Home:    account.Home,
		Dir:     account.Home,
		Program: findProgram,
		Args:    args,
		Timeout: scanTimeout,
	})
	if err != nil {
		return nil, err
	}

	// find exits 1 when a folder could not be read (a root that does not
	// exist yet, say); what it printed still holds.
	if result.ExitCode > 1 {
		return nil, fmt.Errorf("find exited with code %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}

	found := []Found{}

	for line := range strings.SplitSeq(string(result.Stdout), "\n") {
		if len(found) == maxFound {
			break
		}

		folder, ok := strings.CutSuffix(strings.TrimPrefix(line, account.Home+"/"), "/wp-includes/version.php")
		if !ok || line == folder {
			continue
		}

		site, ok := siteIn(account, roots, folder)
		if !ok {
			continue
		}

		found = append(found, m.describe(ctx, site))
	}

	return found, nil
}

// siteIn makes the site at folder, relative to the home, in the deepest of
// roots that holds it.
func siteIn(account Account, roots []string, folder string) (Site, bool) {
	best := ""

	for _, root := range roots {
		if (folder == root || strings.HasPrefix(folder, root+"/")) && len(root) > len(best) {
			best = root
		}
	}

	if best == "" {
		return Site{}, false
	}

	path := strings.TrimPrefix(strings.TrimPrefix(folder, best), "/")
	if !safeSubPath(path) {
		return Site{}, false
	}

	return Site{Account: account, Root: best, Path: path}, true
}

// describe reads the version and database of the site a scan found, from
// its files only: nothing of the site runs.
func (m *Manager) describe(ctx context.Context, site Site) Found {
	found := Found{Root: site.Root, Path: site.Path}

	var version files.Content
	if err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpRead, files.PathParams{Path: site.Folder() + "/wp-includes/version.php"}, nil, &version); err == nil {
		if match := versionPattern.FindStringSubmatch(version.Content); match != nil {
			found.Version = match[1]
		}
	}

	var config files.Content
	if err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpRead, files.PathParams{Path: site.Folder() + "/wp-config.php"}, nil, &config); err == nil {
		if match := dbNamePattern.FindStringSubmatch(config.Content); match != nil {
			found.DBName = match[1]
		}
	}

	return found
}

// wp runs WP-CLI with args on site and returns its standard output; a run
// that fails is an *Error with WP-CLI's own message.
func (m *Manager) wp(ctx context.Context, site Site, timeout time.Duration, stdin []byte, args ...string) ([]byte, error) {
	result, err := m.run(ctx, site, timeout, stdin, args...)
	if err != nil {
		return nil, err
	}

	if result.ExitCode != 0 {
		return result.Stdout, wpError(result)
	}

	return result.Stdout, nil
}

// wpQuiet runs a WP-CLI command that only reads the site, without loading
// its plugins and themes.
func (m *Manager) wpQuiet(ctx context.Context, site Site, args ...string) ([]byte, error) {
	return m.wp(ctx, site, quickTimeout, nil, append(skipLoading(), args...)...)
}

func (m *Manager) run(ctx context.Context, site Site, timeout time.Duration, stdin []byte, args ...string) (accountcmd.Result, error) {
	result, err := m.cfg.Commands.Run(ctx, accountcmd.Command{
		User:    site.Account.User,
		UID:     site.Account.UID,
		GID:     site.Account.GID,
		Home:    site.Account.Home,
		Dir:     site.dir(),
		Program: m.cfg.PHPBinary(site.PHPVersion),
		Args:    append([]string{m.cfg.WPCLI, "--path=" + site.dir(), "--no-color"}, args...),
		Env: []string{
			"WP_CLI_CACHE_DIR=" + site.Account.Home + "/.wp-cli/cache",
			"WP_CLI_CONFIG_PATH=/dev/null",
			"WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1",
			"PAGER=cat",
		},
		Stdin:   stdin,
		Timeout: timeout,
	})
	if errors.Is(err, accountcmd.ErrTimeout) {
		return result, errorf("WP-CLI took too long and was stopped")
	}

	return result, err
}

// skipLoading are WP-CLI's flags to leave a site's plugins and themes
// unloaded, so a broken one cannot stop the command.
func skipLoading() []string {
	return []string{"--skip-plugins", "--skip-themes"}
}

func (m *Manager) checkPHP(site Site) error {
	if !m.cfg.PHPInstalled(site.PHPVersion) {
		return errorf("PHP %s is not installed on this server; choose another PHP version for the domain", site.PHPVersion)
	}

	return nil
}

// wpError turns a failed WP-CLI run into an *Error with WP-CLI's last
// "Error:" line, or a generic one when it gave none.
func wpError(result accountcmd.Result) *Error {
	var message string

	for line := range strings.SplitSeq(string(result.Stderr), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(ansiPattern.ReplaceAllString(line, "")), "Error: "); ok {
			message = rest
		}
	}

	if message == "" {
		slog.Warn("WP-CLI failed without a message", "exit_code", result.ExitCode, "stderr", clean(string(result.Stderr), 2000))

		return errorf("WP-CLI failed with exit code %d", result.ExitCode)
	}

	return &Error{Message: clean(message, maxMessage)}
}

// newestCoreUpdate picks the newest version from `wp core check-update
// --format=json`, which prints a success message instead when there is
// none.
func newestCoreUpdate(out []byte) string {
	var updates []struct {
		Version string `json:"version"`
	}

	if json.Unmarshal(jsonPart(out), &updates) != nil {
		return ""
	}

	newest := ""

	for _, update := range updates {
		if newerVersion(update.Version, newest) {
			newest = update.Version
		}
	}

	return clean(newest, 40)
}

// newerVersion reports whether dotted version a is newer than b.
func newerVersion(a, b string) bool {
	if b == "" {
		return a != ""
	}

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
			return x > y
		}
	}

	return false
}

// jsonPart is the JSON in a WP-CLI output, from its first "[": a prompt or
// notice printed before it is left out.
func jsonPart(out []byte) []byte {
	text := string(out)
	if i := strings.Index(text, "["); i >= 0 {
		return []byte(strings.TrimSpace(text[i:]))
	}

	return []byte(strings.TrimSpace(text))
}

func firstLine(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")

	return clean(line, 2000)
}

// clean makes text safe to show: no escape sequences or control
// characters, at most limit runes.
func clean(text string, limit int) string {
	text = ansiPattern.ReplaceAllString(text, "")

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

	return strings.TrimSpace(b.String())
}

// safeSubPath reports whether path is a folder inside a domain's folder a
// site may live in: at most two names of letters, digits, dots, dashes and
// underscores, not starting with a dot.
func safeSubPath(path string) bool {
	if path == "" {
		return true
	}

	names := strings.Split(path, "/")

	return len(names) <= 2 && !slices.ContainsFunc(names, func(name string) bool { return !safePathPattern.MatchString(name) })
}

// ValidSlug reports whether name is a plugin or theme slug.
func ValidSlug(name string) bool { return slugPattern.MatchString(name) }

// ValidSubPath reports whether path is a folder inside a domain's folder a
// site may be installed in.
func ValidSubPath(path string) bool { return safeSubPath(path) }
