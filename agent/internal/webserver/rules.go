package webserver

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/worker"
)

// The Nginx rules of a website are what its owner may set about how Nginx
// answers for it, as values and never as configuration: Nginx reads its
// configuration as root, so a line a customer wrote could create files
// anywhere, or send requests to the PHP pool of another account. Every value
// is checked here, whatever the panel checked before.
//
// The administrator's additions for one website (Site.CustomNginx and
// CustomApache) are configuration, and only the administrator writes them.

const (
	// MaxHeaderRules, MaxRoutes and MaxStaticFolders are the most of each
	// one site may have.
	MaxHeaderRules   = 30
	MaxRoutes        = 20
	MaxWorkerRoutes  = 20
	MaxStaticFolders = 20
	// MaxCustomConfig is the largest addition of the administrator for one
	// website, in bytes.
	MaxCustomConfig = 64 << 10

	// maxHeaderValue is the longest value of a header, as Nginx reads it:
	// one value of its configuration must stay below 4 KB.
	maxHeaderValue = 2000
	// maxCacheSeconds is one year, the longest browsers keep a file.
	maxCacheSeconds = 31536000

	defaultAppTimeout = 300
	minAppTimeout     = 10
	maxAppTimeout     = 3600
	maxAppBodyMB      = 1024

	cacheControl = "Cache-Control"

	customFilePrefix = "custom."
)

// HeaderRule sets a response header of the site for a path and everything
// under it, in place of the one the website or its app sends.
type HeaderRule struct {
	// Path is "/" for the whole site, or a path like /fonts/web.
	Path string
	// Name is the header's name, not one of managedHeaders.
	Name string
	// Value is what it says; empty takes the header out of the answer.
	Value string
}

// Route sends a path of the site, and everything under it, to another
// website of the same account, with the address unchanged: /api/users stays
// /api/users.
type Route struct {
	// Path is a path like /api, never the whole site.
	Path string
	// Target is the domain of that website.
	Target string
}

// WorkerRoute sends a path of the site, and everything under it, to a
// background process of the account: its Laravel Reverb server.
type WorkerRoute struct {
	// Path is a path like /app, never the whole site.
	Path string
	// Worker is the number of the process (worker.Worker.ID).
	Worker int
}

// StaticFolder has Nginx answer a path of a site that runs an app straight
// from disk, without asking the app. It does nothing on a site that runs no
// app, whose files Nginx serves from disk already.
type StaticFolder struct {
	// Path is a path like /_next/static.
	Path string
	// Folder is the folder of its files below the document root, such as
	// .next/static.
	Folder string
	// CacheSeconds is how long browsers may keep the files; 0 leaves it to
	// them.
	CacheSeconds int
}

var (
	// Nginx keeps the names in a table whose entries hold 46 characters.
	headerNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,45}$`)
	// A value goes between double quotes in Nginx's configuration, where a
	// $ starts a variable and cannot be escaped: every other printable
	// character may be used, but no backslash.
	headerValuePattern = regexp.MustCompile(`^[ !"#%-\[\]-~]*$`)
	staticNamePattern  = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,100}$`)
)

// managedHeaders are the headers Nginx or the protocol itself makes; setting
// one would break the answer. So would Set-Cookie: it would replace every
// cookie of the website.
var managedHeaders = []string{
	"accept-ranges", "connection", "content-encoding", "content-length", "content-range", "content-type", "date",
	"etag", "keep-alive", "last-modified", "location", "proxy-authenticate", "proxy-connection", "server",
	"set-cookie", "status", "te", "trailer", "transfer-encoding", "upgrade", "www-authenticate",
}

// neverStatic are folders a static folder never serves: they hold the source
// and history of the website.
var neverStatic = []string{".git", ".svn", ".hg"}

// validateRules checks the Nginx rules of site and the administrator's
// additions for it. A forward answers every request itself, so it has none.
func validateRules(site Site) error {
	if site.kind() == KindForward && (len(site.Headers) > 0 || len(site.Routes) > 0 || len(site.WorkerRoutes) > 0 || len(site.StaticFolders) > 0 ||
		site.AppMaxBodyMB != 0 || site.AppTimeout != 0 || site.AppStreaming || site.CustomNginx != "" || site.CustomApache != "") {
		return errors.New("a forwarding pointer answers every request itself, so it has no Nginx rules")
	}

	return errors.Join(
		validateHeaders(site.Headers),
		validatePathRules(site),
		validateAppLimits(site),
		validateCustomConfig("Nginx", site.CustomNginx),
		validateCustomConfig("Apache", site.CustomApache),
	)
}

func validateHeaders(headers []HeaderRule) error {
	if len(headers) > MaxHeaderRules {
		return fmt.Errorf("a site may set at most %d headers", MaxHeaderRules)
	}

	for i, header := range headers {
		if err := validateRulePath(header.Path); err != nil {
			return err
		}

		name := strings.ToLower(header.Name)

		if !headerNamePattern.MatchString(header.Name) {
			return fmt.Errorf("header %q must be 1 to 46 letters, digits or dashes, starting with a letter", header.Name)
		}

		if slices.Contains(managedHeaders, name) || strings.HasPrefix(name, "x-accel-") {
			return fmt.Errorf("the web server makes the header %s itself", header.Name)
		}

		if !headerValuePattern.MatchString(header.Value) || len(quoted(header.Value)) > maxHeaderValue {
			return fmt.Errorf("the value of header %s may only hold printable characters other than $ and \\, less than %d", header.Name, maxHeaderValue)
		}

		if header.Value != strings.TrimSpace(header.Value) {
			return fmt.Errorf("the value of header %s may not start or end with a space", header.Name)
		}

		if slices.ContainsFunc(headers[:i], func(other HeaderRule) bool {
			return other.Path == header.Path && strings.EqualFold(other.Name, header.Name)
		}) {
			return fmt.Errorf("header %s is set twice for %s", header.Name, header.Path)
		}
	}

	return nil
}

// validatePathRules checks the routes, the paths of background processes and
// the static folders of site: together they never name one path twice.
func validatePathRules(site Site) error {
	if len(site.Routes) > MaxRoutes {
		return fmt.Errorf("a site may send at most %d paths to other websites", MaxRoutes)
	}

	if len(site.WorkerRoutes) > MaxWorkerRoutes {
		return fmt.Errorf("a site may send at most %d paths to background processes", MaxWorkerRoutes)
	}

	if len(site.StaticFolders) > MaxStaticFolders {
		return fmt.Errorf("a site may have at most %d static folders", MaxStaticFolders)
	}

	var paths []string

	use := func(path string) error {
		if path == "/" {
			return errors.New("the path / is the whole website")
		}

		if err := validateRulePath(path); err != nil {
			return err
		}

		if slices.Contains(paths, path) {
			return fmt.Errorf("the path %s is used twice", path)
		}

		paths = append(paths, path)

		return nil
	}

	for _, route := range site.Routes {
		if err := use(route.Path); err != nil {
			return err
		}

		if err := validate.Domain(route.Target); err != nil {
			return fmt.Errorf("the website for %s: %w", route.Path, err)
		}

		if route.Target == site.Domain || route.Target == site.Parent {
			return fmt.Errorf("the path %s cannot lead to the website it belongs to", route.Path)
		}
	}

	for _, route := range site.WorkerRoutes {
		if err := use(route.Path); err != nil {
			return err
		}

		if route.Worker < 1 {
			return fmt.Errorf("the path %s needs the number of its background process", route.Path)
		}
	}

	for _, static := range site.StaticFolders {
		if err := use(static.Path); err != nil {
			return err
		}

		if err := validateStaticFolder(static.Folder); err != nil {
			return err
		}

		if static.CacheSeconds < 0 || static.CacheSeconds > maxCacheSeconds {
			return fmt.Errorf("browsers may keep the files of %s for at most a year", static.Path)
		}
	}

	return nil
}

// validateRulePath returns an error unless path is "/" or folder names like
// those of a protected directory: no name starts with a dot, so no rule ever
// covers a hidden file or Let's Encrypt's checks.
func validateRulePath(path string) error {
	if validateProtectedPath(path) != nil {
		return fmt.Errorf("the path %q must be / or names of letters, digits and ._- that do not start with a dot, like /assets/img, at most 255 characters", path)
	}

	return nil
}

// validateStaticFolder checks a folder below the document root. It is never
// the document root itself, which holds the app's own files.
func validateStaticFolder(folder string) error {
	names := strings.Split(folder, "/")

	if len(folder) > 200 || len(names) > 16 {
		return fmt.Errorf("the folder %q may be at most 200 characters and 16 folders deep", folder)
	}

	for _, name := range names {
		if !staticNamePattern.MatchString(name) || name == "." || name == ".." {
			return fmt.Errorf("the folder %q may only hold folder names of letters, digits and ._@+-", folder)
		}

		if slices.Contains(neverStatic, strings.ToLower(name)) {
			return fmt.Errorf("the folder %q holds the history of the source code, which is never served", folder)
		}
	}

	return nil
}

func validateAppLimits(site Site) error {
	if site.AppMaxBodyMB < 0 || site.AppMaxBodyMB > maxAppBodyMB {
		return fmt.Errorf("the largest upload must be 1 to %d MB", maxAppBodyMB)
	}

	if site.AppTimeout != 0 && (site.AppTimeout < minAppTimeout || site.AppTimeout > maxAppTimeout) {
		return fmt.Errorf("the app may be given %d to %d seconds to answer", minAppTimeout, maxAppTimeout)
	}

	return nil
}

func validateCustomConfig(server, content string) error {
	if len(content) > MaxCustomConfig {
		return fmt.Errorf("the %s configuration may be %d KB at most", server, MaxCustomConfig>>10)
	}

	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return fmt.Errorf("the %s configuration must be text", server)
	}

	return nil
}

// headerData is one header of a site as the Nginx template sees it.
type headerData struct {
	Name string
	// Value is the value as Nginx reads it, in quotes or a variable; empty
	// only takes the website's own header out.
	Value string
	// Always also sends it with errors.
	Always bool
}

// headerMapData picks the value of a header that is not the same for the
// whole site.
type headerMapData struct {
	Name     string
	Variable string
	// Upstream is the variable of the header the website or app itself
	// sent, which stays wherever no rule applies.
	Upstream string
	Entries  []headerMapEntry
}

type headerMapEntry struct {
	// Pattern matches the path and everything under it.
	Pattern string
	Value   string
}

// headersData returns the headers of site, by name, and the maps some of
// them need. The rule with the longest path counts, so /fonts goes before /.
func headersData(site Site) ([]headerData, []headerMapData) {
	names := map[string][]HeaderRule{}

	for _, rule := range append(slices.Clone(site.Headers), cacheRules(site)...) {
		key := strings.ToLower(rule.Name)
		names[key] = append(names[key], rule)
	}

	var (
		headers []headerData
		choices []headerMapData
	)

	for i, key := range slices.Sorted(maps.Keys(names)) {
		rules := names[key]
		slices.SortStableFunc(rules, func(a, b HeaderRule) int { return byLongestPath(a.Path, b.Path) })

		// An error is not kept like the page it stands in for.
		header := headerData{Name: rules[0].Name, Always: key != "cache-control" && key != "expires"}

		if len(rules) == 1 && rules[0].Path == "/" {
			if rules[0].Value != "" {
				header.Value = quoted(rules[0].Value)
			}

			headers = append(headers, header)

			continue
		}

		choice := headerMapData{
			Name:     header.Name,
			Variable: "rayxo_" + siteKey(site.Domain) + "_h" + strconv.Itoa(i),
			Upstream: "upstream_http_" + strings.ReplaceAll(key, "-", "_"),
		}

		for _, rule := range rules {
			choice.Entries = append(choice.Entries, headerMapEntry{Pattern: protectedLocation(rule.Path), Value: quoted(rule.Value)})
		}

		header.Value = "$" + choice.Variable
		headers = append(headers, header)
		choices = append(choices, choice)
	}

	return headers, choices
}

// cacheRules are how long browsers keep the files of the static folders of
// site, which is a header too. One the owner set for the same path goes
// first.
func cacheRules(site Site) []HeaderRule {
	if !site.app() {
		return nil
	}

	var rules []HeaderRule

	for _, static := range site.StaticFolders {
		set := slices.ContainsFunc(site.Headers, func(rule HeaderRule) bool {
			return rule.Path == static.Path && strings.EqualFold(rule.Name, cacheControl)
		})

		if static.CacheSeconds == 0 || set {
			continue
		}

		value := "public, max-age=" + strconv.Itoa(static.CacheSeconds)

		// What may be kept for a year has a name that changes with its
		// content, so browsers need not even ask whether it changed.
		if static.CacheSeconds == maxCacheSeconds {
			value += ", immutable"
		}

		rules = append(rules, HeaderRule{Path: static.Path, Name: cacheControl, Value: value})
	}

	return rules
}

// quoted is value between double quotes, as Nginx's configuration reads it.
func quoted(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}

// byLongestPath sorts the longer of two paths first, so the rule of a folder
// goes before that of the folder around it.
func byLongestPath(a, b string) int {
	return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
}

// ruleData is a route, the path of a background process or a static folder as
// the Nginx template sees it: one location, which carries the logins of the
// protected directories it covers.
// Nginx answers from one location only, so without them the rule would open
// those directories to everyone.
type ruleData struct {
	Path     string
	Location string
	// Target is the domain a route leads to, and Include the file with what
	// that website answers (routeFile). Empty for the others.
	Target  string
	Include string
	// Proxy is the socket of the background process a path leads to; empty
	// for the others.
	Proxy string
	// Directory holds the files of a static folder.
	Directory string
	// Auth is the protected directory the whole path is in, if any, and
	// Protected those below it.
	Auth      *protectedData
	Protected []protectedData
	// Match is how Nginx compares Protected: "~", or "~*" in any case.
	Match string
}

// rulesData returns the routes, the paths of background processes and the
// static folders of site, the longest path first: Nginx takes the first that
// matches. include names the file with what another website answers.
func rulesData(site Site, documentRoot string, protected []protectedData, include func(target string) string) []ruleData {
	var rules []ruleData

	for _, route := range site.Routes {
		rules = append(rules, ruleData{
			Path:     route.Path,
			Location: protectedLocation(route.Path),
			Target:   route.Target,
			Include:  include(route.Target),
		})
	}

	for _, route := range site.WorkerRoutes {
		rules = append(rules, ruleData{
			Path:     route.Path,
			Location: protectedLocation(route.Path),
			Proxy:    "http://unix:" + worker.SocketPath(worker.SocketRoot, site.User, route.Worker) + ":",
		})
	}

	if site.app() {
		for _, static := range site.StaticFolders {
			rules = append(rules, ruleData{
				Path:      static.Path,
				Location:  staticLocation(static.Path),
				Directory: documentRoot + "/" + static.Folder,
			})
		}
	}

	slices.SortStableFunc(rules, func(a, b ruleData) int { return byLongestPath(a.Path, b.Path) })

	for i := range rules {
		// What answers a route may be an app, and most of them answer /Admin
		// as they do /admin, also when this site itself is PHP.
		rules[i].protect(protected, site.app() || rules[i].Target != "" || rules[i].Proxy != "")
	}

	return rules
}

// staticLocation matches the files under path, and keeps the rest of the
// address in $rayxo_static. PHP files are left to the app, which does not
// know them: from disk Nginx would send their source.
func staticLocation(path string) string {
	return "^" + strings.ReplaceAll(path, ".", `\.`) +
		`/(?!(?i:.*\.(?:php[0-9]?|phtml|phar)(?:/|$)))(?<rayxo_static>.+)$`
}

// protect gives the rule the logins of the protected directories of its
// site: that of the first one its whole path is in, and those below its path
// that come before it, just as Nginx takes the first location that matches.
func (r *ruleData) protect(protected []protectedData, anyCase bool) {
	r.Match = "~"
	if anyCase {
		r.Match = "~*"
	}

	for _, directory := range protected {
		switch {
		case pathWithin(r.Path, directory.Path, anyCase):
			r.Auth = &directory

			return
		case pathWithin(directory.Path, r.Path, anyCase):
			r.Protected = append(r.Protected, directory)
		}
	}
}

// pathWithin reports whether path is parent or something under it.
func pathWithin(path, parent string, anyCase bool) bool {
	if anyCase {
		path, parent = strings.ToLower(path), strings.ToLower(parent)
	}

	return parent == "/" || path == parent || strings.HasPrefix(path, parent+"/")
}

// Every website has two small files beside its Nginx vhost with what it
// answers when a path of another website of the account leads to it: one for
// requests that came over HTTP and one for HTTPS, as Apache is reached
// differently for each. They are written with the vhost, so a website that
// starts to run an app, asks for a login or reaches its limit does so through
// the other website too.
//
// Their names start with what they are and not with the domain: the vhosts of
// an account include suspended*.inc, which the files of suspended.example.com
// would match.

func (m *Manager) routeFile(user, domain string, overTLS bool) string {
	name := "route."
	if overTLS {
		name = "route-tls."
	}

	return m.nginxAccountDir(user) + "/" + name + domain + ".inc"
}

// routeInclude is routeFile as an Nginx include. It is a pattern, though it
// only matches that one file: Nginx refuses a missing file, but not a pattern
// without matches, and one website that is gone must not stop the others.
func (m *Manager) routeInclude(user, domain string, overTLS bool) string {
	return strings.TrimSuffix(m.routeFile(user, domain, overTLS), "c") + "[c]"
}

// routeChanges are the two route files of a site; an alias and a forward
// have none, since no path can lead to them.
func (m *Manager) routeChanges(site Site, data siteData) ([]fileChange, error) {
	if site.kind() != KindDomain {
		return nil, nil
	}

	changes := make([]fileChange, 0, 2)

	for _, overTLS := range []bool{false, true} {
		routed := data
		if overTLS && site.SSL {
			routed = data.OverTLS()
		}

		routed.Routed = true

		content, err := render("nginx-route.inc.tmpl", routed)
		if err != nil {
			return nil, err
		}

		changes = append(changes, fileChange{path: m.routeFile(site.User, site.Domain, overTLS), content: content})
	}

	return changes, nil
}

// The administrator's additions for one website are files of their own, which
// its vhosts include: a brace too many cannot close the vhost around it, and
// the servers name the line when they refuse one. Only root may read them, as
// they may hold passwords.

func (m *Manager) customNginxFile(user, domain string) string {
	return m.nginxAccountDir(user) + "/" + customFilePrefix + domain + ".inc"
}

func (m *Manager) customApacheFile(user, domain string) string {
	return m.apacheAccountDir(user) + "/" + customFilePrefix + domain + ".inc"
}

// customChanges writes the administrator's additions for site, or removes
// them.
func (m *Manager) customChanges(site Site) []fileChange {
	return []fileChange{
		{path: m.customNginxFile(site.User, site.Domain), content: customContent(site.CustomNginx), mode: 0o600},
		{path: m.customApacheFile(site.User, site.Domain), content: customContent(site.CustomApache), mode: 0o600},
	}
}

// customContent is content as a file: nil without any, and with a last line
// that ends.
func customContent(content string) []byte {
	if strings.TrimSpace(content) == "" {
		return nil
	}

	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	return []byte(content)
}

// ruleFileRemovals removes every file the rules of domain and the
// administrator's additions for it left beside its vhosts.
func (m *Manager) ruleFileRemovals(user, domain string) []fileChange {
	return []fileChange{
		{path: m.routeFile(user, domain, false)},
		{path: m.routeFile(user, domain, true)},
		{path: m.customNginxFile(user, domain), mode: 0o600},
		{path: m.customApacheFile(user, domain), mode: 0o600},
	}
}

// Vhosts returns the Nginx and Apache configuration of a website as it is on
// the server; empty for one it does not have.
func (m *Manager) Vhosts(user, domain string) (nginx, apache string, err error) {
	if err := checkNames(user, domain); err != nil {
		return "", "", err
	}

	contents := make([]string, 2)

	for i, path := range []string{m.nginxVhost(user, domain), m.apacheVhost(user, domain)} {
		content, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("read %s: %w", path, err)
		}

		contents[i] = string(content)
	}

	return contents[0], contents[1], nil
}
