package actions

import (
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

	if err := checkWebsiteFolder(p.Root); err != nil {
		return err
	}

	if !wordpress.ValidSubPath(p.Path) {
		return fmt.Errorf("path %q must be at most two folder names of letters, digits, dots, dashes and underscores", p.Path)
	}

	return validate.PHPVersion(p.PHPVersion)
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

	prefix := p.Username + "_"

	if len(p.DBName) > 64 || !strings.HasPrefix(p.DBName, prefix) || !wpDBNamePattern.MatchString(p.DBName) {
		return errors.New("db_name must be one of the account's databases")
	}

	if len(p.DBUser) > 32 || !strings.HasPrefix(p.DBUser, prefix) || !wpDBNamePattern.MatchString(p.DBUser) {
		return errors.New("db_user must be one of the account's database users")
	}

	if !wpDBPasswordRegexp.MatchString(p.DBPassword) {
		return errors.New("db_password must be 16 to 64 letters and digits")
	}

	if !wpTablePrefixRegex.MatchString(p.TablePrefix) {
		return errors.New("table_prefix must be lowercase letters, digits and underscores ending in _")
	}

	return nil
}

// wordpressUpdateParams are the params of wordpress.update: the site and
// what to update.
type wordpressUpdateParams struct {
	wordpressSiteParams
	Core       bool     `json:"core"`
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
		"wordpress.delete":         {Handler: actions.remove, LockKey: webLockKey[wordpressSiteParams]},
		"wordpress.scan":           {Handler: actions.scan, LockKey: webLockKey[wordpressScanParams]},
	}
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
// other files in its folder stay.
func (w wordpressActions) remove(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[wordpressSiteParams](raw)
	if err != nil {
		return nil, err
	}

	site, err := w.site(ctx, params)
	if err != nil {
		return nil, err
	}

	if err := w.sites.Delete(ctx, site); err != nil {
		return nil, wordpressError(err, "remove the WordPress site of "+params.Username)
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
