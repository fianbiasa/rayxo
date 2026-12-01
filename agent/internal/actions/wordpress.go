package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"rayxo/agent/internal/files"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/webserver"
	"rayxo/agent/internal/wordpress"
)

// wordpressSites is what the wordpress.* actions need.
// *wordpress.Manager implements it.
type wordpressSites interface {
	Install(ctx context.Context, site wordpress.Site, opts wordpress.InstallOptions) (wordpress.Info, error)
	Info(ctx context.Context, site wordpress.Site) (wordpress.Info, error)
	Update(ctx context.Context, site wordpress.Site, opts wordpress.UpdateOptions) (wordpress.Info, error)
	ResetPassword(ctx context.Context, site wordpress.Site, login, password string) error
	SetMaintenance(ctx context.Context, site wordpress.Site, on bool) error
	Delete(ctx context.Context, site wordpress.Site) error
	Scan(ctx context.Context, account wordpress.Account, roots []string) ([]wordpress.Found, error)
	Clone(ctx context.Context, source, target wordpress.Site, opts wordpress.CloneOptions) (wordpress.Info, error)
	Push(ctx context.Context, staging, live wordpress.Site, opts wordpress.PushOptions) (wordpress.Info, error)
	RemoveFolder(ctx context.Context, account wordpress.Account, folder string) error
}

var (
	wpAdminUserPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{2,59}$`)
	wpLoginPattern     = regexp.MustCompile(`^[A-Za-z0-9_.@][A-Za-z0-9 _.@-]{0,59}$`)
	wpEmailPattern     = regexp.MustCompile(`^[^\s@"'<>]+@[^\s@"'<>]+\.[^\s@"'<>]+$`)
	wpDBPasswordRegexp = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)
	wpTablePrefixRegex = regexp.MustCompile(`^[a-z][a-z0-9_]{0,18}_$`)
	wpVersionPattern   = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,2}$`)
	wpDBNamePattern    = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// wordpressLocales are the languages a site can be installed in, as the
// panel offers them.
var wordpressLocales = map[string]bool{"en_US": true, "id_ID": true}

// wordpressSiteParams name a site: the account, the folder its domain serves
// (relative to the home), the folder inside it WordPress lives in, and the
// domain's PHP version, which WP-CLI runs with.
type wordpressSiteParams struct {
	Username   string `json:"username"`
	Root       string `json:"root"`
	Path       string `json:"path"`
	PHPVersion string `json:"php_version"`
}

func (p wordpressSiteParams) account() string { return p.Username }

func (p wordpressSiteParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	return validateSiteFolder(p.Root, p.Path, p.PHPVersion)
}

// validateSiteFolder accepts the folder of a site: its domain's website
// folder, the folder inside it, and the domain's PHP version.
func validateSiteFolder(root, path, phpVersion string) error {
	if err := checkWebsiteFolder(root); err != nil {
		return err
	}

	if !wordpress.ValidSubPath(path) {
		return fmt.Errorf("path %q must be at most two folder names of letters, digits, dots, dashes and underscores", path)
	}

	return validate.PHPVersion(phpVersion)
}

// wordpressInstallParams are the params of wordpress.install: the site and
// what it is set up with. The passwords are plaintext: WP-CLI writes the
// database's into wp-config.php and hashes the admin's.
type wordpressInstallParams struct {
	wordpressSiteParams
	URL           string `json:"url"`
	Title         string `json:"title"`
	AdminUser     string `json:"admin_user"`
	AdminEmail    string `json:"admin_email"`
	AdminPassword string `json:"admin_password"`
	Locale        string `json:"locale"`
	Version       string `json:"version"`
	DBName        string `json:"db_name"`
	DBUser        string `json:"db_user"`
	DBPassword    string `json:"db_password"`
	TablePrefix   string `json:"table_prefix"`
}

func (p wordpressInstallParams) validate() error {
	if err := p.wordpressSiteParams.validate(); err != nil {
		return err
	}

	if err := validateSiteURL(p.URL); err != nil {
		return err
	}

	if n := utf8.RuneCountInString(p.Title); n == 0 || n > 100 || !utf8.ValidString(p.Title) || hasControl(p.Title) {
		return errors.New("title must be 1 to 100 characters without control characters")
	}

	if !wpAdminUserPattern.MatchString(p.AdminUser) {
		return errors.New("admin_user must be 3 to 60 letters, digits, dots, dashes, underscores or @")
	}

	if len(p.AdminEmail) > 100 || !wpEmailPattern.MatchString(p.AdminEmail) {
		return errors.New("admin_email is not an email address")
	}

	if err := validateWordpressPassword(p.AdminPassword); err != nil {
		return err
	}

	if !wordpressLocales[p.Locale] {
		return fmt.Errorf("locale %q is not offered", p.Locale)
	}

	if p.Version != "" && !wpVersionPattern.MatchString(p.Version) {
		return fmt.Errorf("version %q must look like 6.7 or 6.7.1", p.Version)
	}

	if !wpTablePrefixRegex.MatchString(p.TablePrefix) {
		return errors.New("table_prefix must be lowercase letters, digits and underscores ending in _")
	}

	return validateSiteDatabase(p.Username, p.DBName, p.DBUser, p.DBPassword)
}

// validateSiteDatabase accepts a database and user of the account, and the
// user's password, which goes into wp-config.php as it is.
func validateSiteDatabase(username, name, user, password string) error {
	if err := validateAccountDatabase(username, name); err != nil {
		return err
	}

	prefix := username + "_"

	if len(user) > 32 || !strings.HasPrefix(user, prefix) || !wpDBNamePattern.MatchString(user) {
		return errors.New("db_user must be one of the account's database users")
	}

	if !wpDBPasswordRegexp.MatchString(password) {
		return errors.New("db_password must be 16 to 64 letters and digits")
	}

	return nil
}

func validateAccountDatabase(username, name string) error {
	if len(name) > 64 || !strings.HasPrefix(name, username+"_") || !wpDBNamePattern.MatchString(name) {
		return fmt.Errorf("database %q must be one of the account's databases", name)
	}

	return nil
}

// wordpressFolderParams name another site of the same account: the folder
// its domain serves, the folder inside it, and the domain's PHP version.
type wordpressFolderParams struct {
	Root       string `json:"root"`
	Path       string `json:"path"`
	PHPVersion string `json:"php_version"`
}

func (p wordpressFolderParams) validate() error {
	return validateSiteFolder(p.Root, p.Path, p.PHPVersion)
}

// validateExclude accepts folders inside a site's folder, relative to it.
func validateExclude(paths []string) error {
	if len(paths) > files.MaxMirrorExclude {
		return fmt.Errorf("exclude may name at most %d folders", files.MaxMirrorExclude)
	}

	for _, path := range paths {
		if path == "" || files.CheckPath(path) != nil {
			return fmt.Errorf("exclude: %q is not a folder inside the site's folder", path)
		}
	}

	return nil
}

// wordpressCloneParams are the params of wordpress.clone: the staging copy
// to make (the site named at the top), the site it copies, the address the
// copy answers on, its own database and user, and the folders inside the
// site's folder that belong to something else.
type wordpressCloneParams struct {
	wordpressSiteParams
	Source           wordpressFolderParams `json:"source"`
	URL              string                `json:"url"`
	SourceDatabase   string                `json:"source_database"`
	Database         string                `json:"database"`
	DatabaseUser     string                `json:"database_user"`
	DatabasePassword string                `json:"database_password"`
	Exclude          []string              `json:"exclude"`
}

func (p wordpressCloneParams) validate() error {
	if err := p.wordpressSiteParams.validate(); err != nil {
		return err
	}

	if err := p.Source.validate(); err != nil {
		return fmt.Errorf("source: %w", err)
	}

	if p.Source.Root == p.Root && p.Source.Path == p.Path {
		return errors.New("a site cannot be copied onto itself")
	}

	if err := validateSiteURL(p.URL); err != nil {
		return err
	}

	if err := validateAccountDatabase(p.Username, p.SourceDatabase); err != nil {
		return err
	}

	if p.SourceDatabase == p.Database {
		return errors.New("the copy needs a database of its own")
	}

	if err := validateSiteDatabase(p.Username, p.Database, p.DatabaseUser, p.DatabasePassword); err != nil {
		return err
	}

	return validateExclude(p.Exclude)
}

// wordpressSnapshotParams are the backup a push takes of the site first:
// its name in ~/backups, and the manifest and settings every backup of the
// account starts with.
type wordpressSnapshotParams struct {
	Name     string          `json:"name"`
	Manifest json.RawMessage `json:"manifest"`
	Settings json.RawMessage `json:"settings"`
}

// wordpressPushParams are the params of wordpress.push: the staging copy
// (the site named at the top), the site it replaces, both databases, the
// folders inside the site's folder that belong to something else, and the
// snapshot taken first.
type wordpressPushParams struct {
	wordpressSiteParams
	Live         wordpressFolderParams   `json:"live"`
	Database     string                  `json:"database"`
	LiveDatabase string                  `json:"live_database"`
	Exclude      []string                `json:"exclude"`
	Snapshot     wordpressSnapshotParams `json:"snapshot"`
}

func (p wordpressPushParams) validate() error {
	if err := p.wordpressSiteParams.validate(); err != nil {
		return err
	}

	if err := p.Live.validate(); err != nil {
		return fmt.Errorf("live: %w", err)
	}

	if p.Live.Root == p.Root && p.Live.Path == p.Path {
		return errors.New("a copy cannot replace itself")
	}

	for _, name := range []string{p.Database, p.LiveDatabase} {
		if err := validateAccountDatabase(p.Username, name); err != nil {
			return err
		}
	}

	if p.Database == p.LiveDatabase {
		return errors.New("the copy and the site cannot share a database")
	}

	if err := validateBackupName(p.Snapshot.Name); err != nil {
		return err
	}

	for name, value := range map[string]json.RawMessage{"manifest": p.Snapshot.Manifest, "settings": p.Snapshot.Settings} {
		if len(value) > maxBackupJSON || !json.Valid(value) || !bytes.HasPrefix(bytes.TrimSpace(value), []byte("{")) {
			return fmt.Errorf("snapshot %s must be a JSON object of at most %d bytes", name, maxBackupJSON)
		}
	}

	return validateExclude(p.Exclude)
}

// wordpressDeleteParams are the params of wordpress.delete: the site, and
// for a staging copy the website folder made for it, which goes whole.
type wordpressDeleteParams struct {
	wordpressSiteParams
	RemoveFolder string `json:"remove_folder"`
}

func (p wordpressDeleteParams) validate() error {
	if err := p.wordpressSiteParams.validate(); err != nil {
		return err
	}

	if p.RemoveFolder == "" {
		return nil
	}

	name, ok := strings.CutPrefix(p.RemoveFolder, "domains/")
	if !ok || validate.Domain(name) != nil {
		return fmt.Errorf("remove_folder %q must be the folder of a website, domains/<name>", p.RemoveFolder)
	}

	if !strings.HasPrefix(p.Root+"/", p.RemoveFolder+"/") {
		return errors.New("remove_folder must hold the site")
	}

	return nil
}

// wordpressUpdateParams are the params of wordpress.update: the site and
// what to update. CoreMinor keeps the core to its major version.
type wordpressUpdateParams struct {
	wordpressSiteParams
	Core       bool     `json:"core"`
	CoreMinor  bool     `json:"core_minor"`
	AllPlugins bool     `json:"all_plugins"`
	Plugins    []string `json:"plugins"`
	AllThemes  bool     `json:"all_themes"`
	Themes     []string `json:"themes"`
}

func (p wordpressUpdateParams) validate() error {
	if err := p.wordpressSiteParams.validate(); err != nil {
		return err
	}

	for _, slugs := range [][]string{p.Plugins, p.Themes} {
		if len(slugs) > 200 {
			return errors.New("too many plugins or themes at once")
		}

		for _, slug := range slugs {
			if !wordpress.ValidSlug(slug) {
				return fmt.Errorf("%q is not a plugin or theme name", slug)
			}
		}
	}

	return nil
}

// wordpressPasswordParams are the params of wordpress.reset_password.
type wordpressPasswordParams struct {
	wordpressSiteParams
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (p wordpressPasswordParams) validate() error {
	if err := p.wordpressSiteParams.validate(); err != nil {
		return err
	}

	if !wpLoginPattern.MatchString(p.Login) {
		return errors.New("login is not a WordPress username")
	}

	return validateWordpressPassword(p.Password)
}

// wordpressMaintenanceParams are the params of wordpress.maintenance.
type wordpressMaintenanceParams struct {
	wordpressSiteParams
	Enabled bool `json:"enabled"`
}

// wordpressScanParams are the params of wordpress.scan: the account and the
// folders its domains serve.
type wordpressScanParams struct {
	Username string   `json:"username"`
	Roots    []string `json:"roots"`
}

func (p wordpressScanParams) account() string { return p.Username }

func (p wordpressScanParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	if len(p.Roots) > 500 {
		return errors.New("too many website folders")
	}

	for _, root := range p.Roots {
		if err := checkWebsiteFolder(root); err != nil {
			return err
		}
	}

	return nil
}

// checkWebsiteFolder accepts the folder a website is served from, relative to
// the home: never empty here, since the panel always names it.
func checkWebsiteFolder(root string) error {
	if root == "" {
		return errors.New("root must name the website's folder")
	}

	return webserver.CheckRoot(root)
}

// validateSiteURL accepts the http(s) address a new site answers on.
func validateSiteURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || hasControl(raw) || strings.ContainsAny(raw, " \"'<>\\") {
		return errors.New("url is not a website address")
	}

	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("url must be a plain http or https address")
	}

	if err := validate.Domain(strings.ToLower(parsed.Hostname())); err != nil {
		return fmt.Errorf("url: %w", err)
	}

	return nil
}

// validateWordpressPassword keeps a password one line of printable text, so
// it reaches WP-CLI on stdin whole.
func validateWordpressPassword(password string) error {
	if n := len(password); n < 12 || n > 128 || !utf8.ValidString(password) || hasControl(password) {
		return errors.New("the password must be 12 to 128 characters without control characters")
	}

	return nil
}

func hasControl(text string) bool {
	return strings.ContainsFunc(text, unicode.IsControl)
}

// wordpressActions implements the wordpress.* methods.
type wordpressActions struct {
	accounts accountActions
	sites    wordpressSites
}

// wordpressMethods returns the wordpress.* methods by name. Each locks the
// account, like the account.* methods, and runs no longer than its work
// may take.
func wordpressMethods(system accountSystem, sites wordpressSites) map[string]rpc.Method {
	actions := wordpressActions{accounts: accountActions{system: system}, sites: sites}

	return map[string]rpc.Method{
		"wordpress.install":        {Handler: actions.install, LockKey: webLockKey[wordpressInstallParams], Timeout: 25 * time.Minute},
		"wordpress.info":           {Handler: actions.info, LockKey: webLockKey[wordpressSiteParams], Timeout: 30 * time.Minute},
		"wordpress.update":         {Handler: actions.update, LockKey: webLockKey[wordpressUpdateParams], Timeout: time.Hour},
		"wordpress.reset_password": {Handler: actions.resetPassword, LockKey: webLockKey[wordpressPasswordParams]},
		"wordpress.maintenance":    {Handler: actions.maintenance, LockKey: webLockKey[wordpressMaintenanceParams]},
		"wordpress.delete":         {Handler: actions.remove, LockKey: webLockKey[wordpressDeleteParams]},
		"wordpress.scan":           {Handler: actions.scan, LockKey: webLockKey[wordpressScanParams]},
		// A copy moves the whole site and its database, twice for a push
		// (its snapshot first).
		"wordpress.clone": {Handler: actions.clone, LockKey: webLockKey[wordpressCloneParams], Timeout: 2 * time.Hour},
		"wordpress.push":  {Handler: actions.push, LockKey: webLockKey[wordpressPushParams], Timeout: 3 * time.Hour},
	}
}

// otherSite makes the site of the same account that folder names.
func otherSite(site wordpress.Site, folder wordpressFolderParams) wordpress.Site {
	return wordpress.Site{Account: site.Account, Root: folder.Root, Path: folder.Path, PHPVersion: folder.PHPVersion}
}

// clone implements wordpress.clone: make a staging copy of a site, with its
// own database, answering on its own address.
func (w wordpressActions) clone(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressCloneParams](raw)
	if err != nil {
		return nil, err
	}

	target, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	info, err := w.sites.Clone(ctx, otherSite(target, params.Source), target, wordpress.CloneOptions{
		URL:              params.URL,
		SourceDatabase:   params.SourceDatabase,
		Database:         params.Database,
		DatabaseUser:     params.DatabaseUser,
		DatabasePassword: params.DatabasePassword,
		Exclude:          params.Exclude,
	})
	if err != nil {
		return nil, wordpressError(err, "copy a WordPress site of "+params.Username)
	}

	return info, nil
}

// push implements wordpress.push: back up the site, then make it what its
// staging copy is; reports the site as wordpress.info does.
func (w wordpressActions) push(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressPushParams](raw)
	if err != nil {
		return nil, err
	}

	staging, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	info, err := w.sites.Push(ctx, staging, otherSite(staging, params.Live), wordpress.PushOptions{
		Database:     params.Database,
		LiveDatabase: params.LiveDatabase,
		Exclude:      params.Exclude,
		Snapshot: wordpress.Snapshot{
			Name:     params.Snapshot.Name,
			Manifest: params.Snapshot.Manifest,
			Settings: params.Snapshot.Settings,
		},
	})
	if err != nil {
		return nil, wordpressError(err, "push a WordPress staging copy of "+params.Username)
	}

	return info, nil
}

// site looks up the account of params and makes the site it names.
func (w wordpressActions) site(ctx context.Context, params wordpressSiteParams) (wordpress.Site, error) {
	user, err := w.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return wordpress.Site{}, err
	}

	return wordpress.Site{
		Account:    wordpress.Account{User: user.Name, UID: user.UID, GID: user.GID, Home: user.Home},
		Root:       params.Root,
		Path:       params.Path,
		PHPVersion: params.PHPVersion,
	}, nil
}

// install implements wordpress.install: download WordPress into an empty
// folder of the domain, write its wp-config.php and set it up, then report
// it as wordpress.info does.
func (w wordpressActions) install(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressInstallParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	info, err := w.sites.Install(ctx, site, wordpress.InstallOptions{
		URL:           params.URL,
		Title:         params.Title,
		AdminUser:     params.AdminUser,
		AdminEmail:    params.AdminEmail,
		AdminPassword: params.AdminPassword,
		Locale:        params.Locale,
		Version:       params.Version,
		DBName:        params.DBName,
		DBUser:        params.DBUser,
		DBPassword:    params.DBPassword,
		TablePrefix:   params.TablePrefix,
	})
	if err != nil {
		return nil, wordpressError(err, "install WordPress for "+params.Username)
	}

	return info, nil
}

// info implements wordpress.info: the site's version, plugins, themes and
// admins, and the updates on offer.
func (w wordpressActions) info(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressSiteParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params)
	if err != nil {
		return nil, err
	}

	info, err := w.sites.Info(ctx, site)
	if err != nil {
		return nil, wordpressError(err, "read the WordPress site of "+params.Username)
	}

	return info, nil
}

// update implements wordpress.update: update the core and the plugins and
// themes named, then report the site as wordpress.info does.
func (w wordpressActions) update(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressUpdateParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	info, err := w.sites.Update(ctx, site, wordpress.UpdateOptions{
		Core:       params.Core,
		CoreMinor:  params.CoreMinor,
		AllPlugins: params.AllPlugins,
		Plugins:    params.Plugins,
		AllThemes:  params.AllThemes,
		Themes:     params.Themes,
	})
	if err != nil {
		return nil, wordpressError(err, "update the WordPress site of "+params.Username)
	}

	return info, nil
}

// resetPassword implements wordpress.reset_password.
func (w wordpressActions) resetPassword(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressPasswordParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	if err := w.sites.ResetPassword(ctx, site, params.Login, params.Password); err != nil {
		return nil, wordpressError(err, "change a WordPress password of "+params.Username)
	}

	return struct{}{}, nil
}

// maintenance implements wordpress.maintenance.
func (w wordpressActions) maintenance(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressMaintenanceParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	if err := w.sites.SetMaintenance(ctx, site, params.Enabled); err != nil {
		return nil, wordpressError(err, "change the maintenance mode of "+params.Username)
	}

	return map[string]any{"maintenance": params.Enabled}, nil
}

// remove implements wordpress.delete: remove the site's WordPress files;
// other files in its folder stay, unless it is a staging copy whose
// website folder goes whole.
func (w wordpressActions) remove(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressDeleteParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params.wordpressSiteParams)
	if err != nil {
		return nil, err
	}

	if err := w.sites.Delete(ctx, site); err != nil {
		return nil, wordpressError(err, "remove the WordPress site of "+params.Username)
	}

	if params.RemoveFolder != "" {
		if err := w.sites.RemoveFolder(ctx, site.Account, params.RemoveFolder); err != nil {
			return nil, wordpressError(err, "remove the folder of a WordPress staging copy of "+params.Username)
		}
	}

	return struct{}{}, nil
}

// scan implements wordpress.scan: look for WordPress sites in the folders of
// the account's domains.
func (w wordpressActions) scan(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressScanParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := w.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	account := wordpress.Account{User: user.Name, UID: user.UID, GID: user.GID, Home: user.Home}

	found, err := w.sites.Scan(ctx, account, params.Roots)
	if err != nil {
		return nil, wordpressError(err, "look for WordPress sites of "+params.Username)
	}

	return map[string]any{"sites": found}, nil
}

// wordpressError passes on what the account may read (WP-CLI's message
// about its own site, a files error about its own home) and logs anything
// else, which the panel reports without system details.
func wordpressError(err error, what string) error {
	var site *wordpress.Error
	if errors.As(err, &site) {
		return rpc.Errorf(rpc.CodeActionFailed, "%s", site.Message)
	}

	var failure *files.Error
	if errors.As(err, &failure) {
		return fileError(err)
	}

	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) {
		return rpcErr
	}

	slog.Error("WordPress action failed", "task", what, "error", err)

	return rpc.Errorf(rpc.CodeActionFailed, "could not %s; the agent log has the details", what)
}
