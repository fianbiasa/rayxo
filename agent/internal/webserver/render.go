package webserver

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"rayxo/agent/internal/fpmpool"
	"rayxo/agent/internal/pyapp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
)

// The default templates, built into the binary.
//
//go:embed templates/*.tmpl
var templateFiles embed.FS

var templates = template.Must(template.New("").Option("missingkey=error").ParseFS(templateFiles, "templates/*.tmpl"))

var phpVersionDirPattern = regexp.MustCompile(`^[0-9]\.[0-9]$`)

// nodeSocketRoot is where the nodeapp package puts each account's app sockets
// (nodeapp.socketRoot). Nginx reverse-proxies a Node app domain to
// nodeSocketRoot/<user>/<domain>.sock; both sides must agree on the path.
const nodeSocketRoot = "/run/rayxo-nodeapp"

// siteData is what the vhost and index.html templates see.
type siteData struct {
	User         string
	Domain       string
	DocumentRoot string
	LogDir       string
	// WordpressLoginLog also logs the website's WordPress sign-ins, for
	// fail2ban; empty for none.
	WordpressLoginLog string
	NginxAccountDir   string
	// Backend and TLSBackend are the addresses of the website's Apache
	// vhosts: plain for the requests that came over HTTP, TLS for those
	// that came over HTTPS.
	Backend    string
	TLSBackend string
	// ProxyTo is where Nginx sends the requests Apache answers: Backend,
	// or in the HTTPS server (OverTLS) tlsProxyTo, Apache over TLS.
	ProxyTo    string
	tlsProxyTo string
	// CustomNginx and CustomApache are the administrator's additions every
	// website's vhosts include; empty for none.
	CustomNginx  string
	CustomApache string
	// Listen are the addresses the site's servers listen on, each followed
	// by the port: "" (every IPv4 address), "[::]:" (every IPv6 address),
	// or "192.0.2.10:" and "[2001:db8::10]:" for its own.
	Listen []string
	// PHP is set when the website runs PHP, in the PHP-FPM pool Socket and
	// PoolName identify.
	PHP      bool
	Socket   string
	PoolName string
	// ClientMaxBodySize is the largest request body Nginx accepts, enough
	// for the website's POST limit.
	ClientMaxBodySize string
	// AcmeDir is the webroot of Let's Encrypt challenges.
	AcmeDir string
	// SSL adds a server on port 443 with Certificate and CertificateKey;
	// ForceHTTPS redirects port 80 to it.
	SSL        bool
	ForceHTTPS bool
	// WWW is "www" or "bare" when one of the site's two names redirects
	// to the other, else empty.
	WWW            string
	Certificate    string
	CertificateKey string
	// ForwardTo is the domain a forward redirects every request to; empty
	// for a site that serves a folder.
	ForwardTo string
	// Redirects are the site's URL redirects, in the order Nginx checks
	// them.
	Redirects []redirectData
	// ErrorPages are the site's own error pages, by status.
	ErrorPages []errorPageData
	// Protected are the folders that ask for a login.
	Protected []protectedData
	// Hotlink, when set, refuses other websites' requests for some files.
	Hotlink *hotlinkData
	// StaticPattern matches the files Nginx serves from disk, and
	// StaticTypes are the content types the site sets for some of them.
	StaticPattern string
	StaticTypes   []mimeData
	// MIMETypes are every content type the site sets, for Apache.
	MIMETypes []mimeData
	// PHPPattern matches the files Apache runs as PHP.
	PHPPattern string
	// CGI runs the scripts in cgi-bin as User.
	CGI bool
	// Suspended answers every request with the unavailable page.
	Suspended bool
	// App reverse-proxies the domain to the account's Node.js or Python app
	// instead of to Apache; AppProxyTo is that app's unix socket address.
	// AppMaxBodySize is the largest request body Nginx passes to the app.
	App            bool
	AppProxyTo     string
	AppMaxBodySize string
	// AppTimeout is how many seconds Nginx waits for the app, and
	// AppStreaming passes on what the app sends at once.
	AppTimeout   int
	AppStreaming bool
	// Headers are the response headers the site sets, and HeaderMaps pick
	// the values of those that differ by path.
	Headers    []headerData
	HeaderMaps []headerMapData
	// Rules are the site's routes and static folders, as its HTTP server
	// sees them; tlsRules as its HTTPS server does (OverTLS).
	Rules    []ruleData
	tlsRules []ruleData
	// Routed is set while a path of another website leads to the site.
	Routed bool
	// SiteNginx and SiteApache are the files with the administrator's
	// additions for this website; empty for none.
	SiteNginx  string
	SiteApache string
	// ModSecEngine is the SecRuleEngine value for a per-site WAF override
	// ("Off", "DetectionOnly" or "On"); empty inherits the server-wide
	// default, so the vhost emits no override.
	ModSecEngine string
	// ModSecAuditLog is the per-domain ModSecurity audit log path, so events
	// land in a file the account can read from the log viewer.
	ModSecAuditLog string
}

// staticData is what the template of the static files location sees.
type staticData struct {
	// Indent goes before every line, for a location nested in another.
	Indent  string
	Pattern string
	Types   []mimeData
}

// OverTLS is the site as its HTTPS server sees it: what Apache answers goes
// to Apache over TLS, so Apache, PHP and every .htaccess see HTTPS as the
// visitor does (%{HTTPS} on, port 443, Apache's own redirects to https://).
// A site's force-HTTPS rule would otherwise redirect forever.
func (d siteData) OverTLS() siteData {
	d.ProxyTo = d.tlsProxyTo
	d.Rules = d.tlsRules

	return d
}

// OnlyStatic is the site without its routes. A path of another website that
// leads to it never leads on to a third one, so no two websites can send a
// request around in circles.
func (d siteData) OnlyStatic() siteData {
	d.Rules = slices.DeleteFunc(slices.Clone(d.Rules), func(rule ruleData) bool { return rule.Target != "" })

	return d
}

// Static is the static files location of the site, indented by indent.
func (d siteData) Static(indent string) staticData {
	return staticData{Indent: indent, Pattern: d.StaticPattern, Types: d.StaticTypes}
}

// poolData is what the pool section template sees: the PHP-FPM pool of
// one website, or the single pool of a whole account from before websites
// had pools of their own.
type poolData struct {
	User       string
	PHPVersion string
	PHPTag     string
	Home       string
	// Section names the pool: the website's domain (the username for the
	// old pool of the account).
	Section  string
	Socket   string
	PoolName string
	// GuardFile is the account's prepend (auto_prepend_file), run before every
	// request to reject one routed to this pool from another account.
	GuardFile string
	// DisableFunctions are the PHP functions the pool refuses: every one
	// that starts a program (programFunctions), except proc_open on a
	// website that allows it.
	DisableFunctions string
	Settings         []phpSetting
	// LimitExtensions are the only files the pool runs: .php, .phtml and
	// the website's own PHP extensions.
	LimitExtensions string
	// Manager are the process manager settings (fpmpool).
	Manager []fpmpool.Setting
}

// masterData is what the account's main PHP-FPM configuration of one
// version sees.
type masterData struct {
	User       string
	PHPVersion string
	PHPTag     string
	RunDir     string
	// Name is the master's pid file and syslog name, php84-budi.
	Name string
	// SectionDir holds the pool section of every website of the account on
	// this version.
	SectionDir string
	// Include loads them; empty in the configuration PHP-FPM checks, which
	// has them inline.
	Include string
}

// unitData is what the systemd template unit sees.
type unitData struct {
	PHPVersion       string
	PHPTag           string
	Binary           string
	PoolDir          string
	NginxDir         string
	RuntimeDirectory string
	// CustomPHPDir holds the administrator's php.ini additions for this
	// version; empty for none.
	CustomPHPDir string
}

// accountData is what the suspended page template sees.
type accountData struct {
	User string
}

// render executes the named template with data.
func render(name string, data any) ([]byte, error) {
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, name, data); err != nil {
		return nil, fmt.Errorf("render %s: %w", name, err)
	}

	return out.Bytes(), nil
}

func (m *Manager) siteData(site Site) siteData {
	pool := m.sitePoolData(site)

	var forwardTo string
	if site.kind() == KindForward {
		forwardTo = site.Parent
	}

	certificate, certificateKey := m.certificateFile(site.Domain), m.certificateKeyFile(site.Domain)
	if site.CertificateDomain != "" {
		certificate, certificateKey = m.certificateFile(site.CertificateDomain), m.certificateKeyFile(site.CertificateDomain)
	}

	if site.CustomCertificate {
		certificate, certificateKey = m.customCertificateFile(site.Domain), m.customCertificateKeyFile(site.Domain)
	}

	documentRoot := m.siteDocumentRoot(site)
	protected := m.protectedData(site, documentRoot)
	headers, headerMaps := headersData(site)

	rules := func(overTLS bool) []ruleData {
		return rulesData(site, documentRoot, protected, func(target string) string {
			return m.routeInclude(site.User, target, overTLS)
		})
	}

	var siteNginx, siteApache string

	if customContent(site.CustomNginx) != nil {
		siteNginx = m.customNginxFile(site.User, site.Domain)
	}

	if customContent(site.CustomApache) != nil {
		siteApache = m.customApacheFile(site.User, site.Domain)
	}

	return siteData{
		User:              site.User,
		Domain:            site.Domain,
		DocumentRoot:      documentRoot,
		ForwardTo:         forwardTo,
		Redirects:         redirectsData(site.Redirects),
		LogDir:            m.cfg.LogDir,
		WordpressLoginLog: m.cfg.WordpressLoginLog,
		NginxAccountDir:   m.nginxAccountDir(site.User),
		Backend:           m.cfg.Backend,
		TLSBackend:        m.cfg.TLSBackend,
		ProxyTo:           "http://" + m.cfg.Backend,
		tlsProxyTo:        "https://" + m.cfg.TLSUpstream,
		Listen:            m.listenAddresses(site),
		PHP:               !site.NoPHP,
		Socket:            pool.Socket,
		PoolName:          pool.PoolName,
		ClientMaxBodySize: clientMaxBodySize(site.PHPSettings),
		AcmeDir:           m.cfg.AcmeDir,
		SSL:               site.SSL,
		ForceHTTPS:        site.ForceHTTPS,
		WWW:               wwwRedirect(site.WWW),
		Certificate:       certificate,
		CertificateKey:    certificateKey,
		ErrorPages:        errorPagesData(site.ErrorPages),
		Protected:         protected,
		Hotlink:           hotlinkTemplateData(site.Domain, site.Hotlink),
		StaticPattern:     strings.Join(StaticExtensions, "|"),
		StaticTypes:       mimeTypesData(site.MIMETypes, isStaticExtension),
		MIMETypes:         mimeTypesData(site.MIMETypes, nil),
		PHPPattern:        phpPattern(site.PHPExtensions),
		CGI:               site.CGI,
		Suspended:         site.Suspended,
		App:               site.app(),
		AppProxyTo:        appProxyTo(site),
		AppMaxBodySize:    appMaxBodySize(site),
		AppTimeout:        cmp.Or(site.AppTimeout, defaultAppTimeout),
		AppStreaming:      site.AppStreaming,
		Headers:           headers,
		HeaderMaps:        headerMaps,
		Rules:             rules(false),
		tlsRules:          rules(true),
		SiteNginx:         siteNginx,
		SiteApache:        siteApache,
		ModSecEngine:      site.ModSecurity.EngineDirective(),
		ModSecAuditLog:    filepath.Join(m.cfg.LogDir, site.Domain+".modsec_audit.log"),
		CustomNginx:       m.cfg.CustomNginx,
		CustomApache:      m.cfg.CustomApache,
	}
}

// appProxyTo is the address of the domain's Node.js or Python app, or "" when
// the domain runs no app. The app listens on a per-account unix socket, not a
// loopback TCP port, so no other tenant can reach it; the path matches the one
// the nodeapp package points a Node.js app at (socketRoot/<user>/<domain>.sock)
// and the one pyapp.SocketPath gives a Python app. An alias has no app of its
// own: it shows the website of its parent, so it proxies to the parent's app.
// The trailing colon ends the socket path in Nginx's http://unix:<path>:
// syntax.
func appProxyTo(site Site) string {
	app := site.Domain
	if site.kind() == KindAlias {
		app = site.Parent
	}

	switch {
	case site.NodeApp:
		return "http://unix:" + nodeSocketRoot + "/" + site.User + "/" + app + ".sock:"
	case site.PythonApp:
		return "http://unix:" + pyapp.SocketPath(pyapp.SocketRoot, site.User, app) + ":"
	default:
		return ""
	}
}

// appMaxBodySize is the largest request body Nginx passes to the domain's
// Node.js or Python app: the one its owner chose, or that of a PHP website
// (256 MB, or its POST limit when larger), as Nginx's own 1 MB would refuse
// an upload before it reached the app.
func appMaxBodySize(site Site) string {
	if !site.NodeApp && !site.PythonApp {
		return ""
	}

	if site.AppMaxBodyMB > 0 {
		return strconv.Itoa(site.AppMaxBodyMB) + "m"
	}

	return clientMaxBodySize(site.PHPSettings)
}

// sitePoolData returns the pool of site: named after its domain, with a
// socket named after a hash of it, so even the longest domain fits in a
// socket path.
func (m *Manager) sitePoolData(site Site) poolData {
	name := m.masterName(site.User, site.PHPVersion) + "-" + siteKey(site.Domain)

	return poolData{
		User:       site.User,
		PHPVersion: site.PHPVersion,
		PHPTag:     phpTag(site.PHPVersion),
		Home:       m.home(site.User),
		Section:    site.Domain,
		Socket:     m.cfg.RunDir + "/" + name + ".sock",
		PoolName:   name,
		GuardFile:  m.guardFile(site.User),
		// The website may let PHP start programs with proc_open, and with
		// nothing else.
		DisableFunctions: disableFunctions(site.ProcOpen),
		Settings:         phpSettingsData(site.PHPSettings),
		// Apache hands the pool exactly these files (phpPattern).
		LimitExtensions: limitExtensions(site.PHPExtensions),
		Manager:         m.poolManager(),
	}
}

// legacyPoolData returns the single pool every website of user on version
// used before websites had pools of their own. It is kept, with the
// default settings, while an Apache vhost of user still sends PHP to it.
func (m *Manager) legacyPoolData(user, version string) poolData {
	name := m.masterName(user, version)

	return poolData{
		User:             user,
		PHPVersion:       version,
		PHPTag:           phpTag(version),
		Home:             m.home(user),
		Section:          user,
		Socket:           m.cfg.RunDir + "/" + name + ".sock",
		PoolName:         name,
		GuardFile:        m.guardFile(user),
		DisableFunctions: disableFunctions(false),
		Settings:         phpSettingsData(nil),
		LimitExtensions:  limitExtensions(nil),
		Manager:          m.poolManager(),
	}
}

func (m *Manager) masterData(user, version string, include bool) masterData {
	data := masterData{
		User:       user,
		PHPVersion: version,
		PHPTag:     phpTag(version),
		RunDir:     m.cfg.RunDir,
		Name:       m.masterName(user, version),
		SectionDir: m.poolSectionDir(user, version),
	}

	if include {
		data.Include = data.SectionDir + "/*.conf"
	}

	return data
}

// programFunctions are the PHP functions that start a program. No website
// may call them, except proc_open on one that allows it (Site.ProcOpen).
var programFunctions = []string{"exec", "passthru", "shell_exec", "system", "proc_open", "popen", "pcntl_exec"}

// disableFunctions is the pool's disable_functions: programFunctions, less
// proc_open when procOpen is set.
func disableFunctions(procOpen bool) string {
	disabled := make([]string, 0, len(programFunctions))

	for _, function := range programFunctions {
		if procOpen && function == "proc_open" {
			continue
		}

		disabled = append(disabled, function)
	}

	return strings.Join(disabled, ",")
}

// masterName names the PHP-FPM master of user for version, php84-budi.
func (m *Manager) masterName(user, version string) string {
	return "php" + phpTag(version) + "-" + user
}

// siteKey is a short, fixed-length name for domain: the start of its
// SHA-256 in hex.
func siteKey(domain string) string {
	sum := sha256.Sum256([]byte(domain))

	return hex.EncodeToString(sum[:])[:12]
}

// poolManager returns the process manager settings of the administrator's
// pool template; one that cannot be read gives the defaults, as the panel
// only saves valid ones.
func (m *Manager) poolManager() []fpmpool.Setting {
	settings, err := fpmpool.Load(m.cfg.PoolTemplate)
	if err != nil {
		m.logger().Error("the PHP-FPM pool template cannot be read; the defaults are used", "error", err)

		return fpmpool.Defaults
	}

	return settings
}

func (m *Manager) unitData(version string) unitData {
	customPHPDir := ""
	if m.cfg.CustomPHPDir != "" {
		customPHPDir = filepath.Join(m.cfg.CustomPHPDir, version)
	}

	return unitData{
		CustomPHPDir:     customPHPDir,
		PHPVersion:       version,
		PHPTag:           phpTag(version),
		Binary:           m.phpFPMBinary(version),
		PoolDir:          m.poolVersionDir(version),
		NginxDir:         m.cfg.NginxDir,
		RuntimeDirectory: filepath.Base(m.cfg.RunDir),
	}
}

func (m *Manager) accountData(user string) accountData {
	return accountData{User: user}
}

// listenAddresses returns where the site's servers listen (siteData.Listen):
// its own addresses, or every address of a version it has none of. IPv6
// is left out on a server without it.
func (m *Manager) listenAddresses(site Site) []string {
	listen := []string{""}
	if site.IPv4Address != "" {
		listen[0] = site.IPv4Address + ":"
	}

	switch {
	case site.IPv6Address != "":
		listen = append(listen, "["+site.IPv6Address+"]:")
	case m.hasIPv6():
		listen = append(listen, "[::]:")
	}

	return listen
}

// hasIPv6 reports whether the server has IPv6. procfs files report size 0,
// so the content is read rather than the size checked.
func (m *Manager) hasIPv6() bool {
	content, err := os.ReadFile(m.cfg.IPv6File)

	return err == nil && len(bytes.TrimSpace(content)) > 0
}

// phpTag returns version without the dot: "84" for "8.4".
func phpTag(version string) string {
	return strings.ReplaceAll(version, ".", "")
}

// phpVersionDir reports whether name is a PHP version directory in PoolDir.
func phpVersionDir(name string) bool {
	return phpVersionDirPattern.MatchString(name)
}

// unitName returns the systemd unit of the pool of user for version.
func unitName(version, user string) string {
	return "rayxo-php" + phpTag(version) + "@" + user + ".service"
}

func (m *Manager) home(user string) string {
	return m.cfg.HomeRoot + "/" + user
}

func (m *Manager) phpFPMBinary(version string) string {
	return m.cfg.PHPFPMDir + "/php-fpm" + version
}

func (m *Manager) poolVersionDir(version string) string {
	return m.cfg.PoolDir + "/" + version
}

func (m *Manager) poolFile(user, version string) string {
	return m.poolVersionDir(version) + "/" + user + ".conf"
}

// poolSectionDir holds the pool sections of the websites of user on
// version, one <domain>.conf each.
func (m *Manager) poolSectionDir(user, version string) string {
	return m.poolVersionDir(version) + "/" + user + ".d"
}

func (m *Manager) poolSectionFile(user, version, domain string) string {
	return m.poolSectionDir(user, version) + "/" + domain + ".conf"
}

func (m *Manager) unitTemplate(version string) string {
	return m.cfg.UnitDir + "/rayxo-php" + phpTag(version) + "@.service"
}

func (m *Manager) nginxAccountDir(user string) string {
	return m.cfg.NginxDir + "/" + user
}

func (m *Manager) apacheAccountDir(user string) string {
	return m.cfg.ApacheDir + "/" + user
}

func (m *Manager) nginxVhost(user, domain string) string {
	return m.nginxAccountDir(user) + "/" + domain + ".conf"
}

func (m *Manager) apacheVhost(user, domain string) string {
	return m.apacheAccountDir(user) + "/" + domain + ".conf"
}

func (m *Manager) suspendedFile(user string) string {
	return m.nginxAccountDir(user) + "/suspended.inc"
}

// removedDomainsFile lists the domains of an account whose vhosts
// RemoveAccount removed but whose certificates may still exist. It has no
// .conf suffix, so neither web server ever loads it.
func (m *Manager) removedDomainsFile(user string) string {
	return m.nginxAccountDir(user) + "/.removed-domains"
}

// certificateDir is the folder certbot keeps the current certificate of
// domain in, as symlinks into its archive.
func (m *Manager) certificateDir(domain string) string {
	return m.cfg.LetsEncryptDir + "/live/" + domain
}

func (m *Manager) certificateFile(domain string) string {
	return m.certificateDir(domain) + "/fullchain.pem"
}

func (m *Manager) certificateKeyFile(domain string) string {
	return m.certificateDir(domain) + "/privkey.pem"
}

// renewalFile is certbot's renewal configuration of the certificate named
// domain; it exists exactly as long as certbot manages that certificate.
func (m *Manager) renewalFile(domain string) string {
	return m.cfg.LetsEncryptDir + "/renewal/" + domain + ".conf"
}

// customCertificateDir is the folder of the certificate the customer
// installed for domain.
func (m *Manager) customCertificateDir(domain string) string {
	return m.cfg.CustomCertificateDir + "/" + domain
}

func (m *Manager) customCertificateFile(domain string) string {
	return m.customCertificateDir(domain) + "/fullchain.pem"
}

func (m *Manager) customCertificateKeyFile(domain string) string {
	return m.customCertificateDir(domain) + "/privkey.pem"
}

func (m *Manager) challengeDir() string {
	return m.cfg.AcmeDir + "/.well-known/acme-challenge"
}

// wwwRedirect is the mode the vhost template redirects for: empty when the
// site serves both names.
func wwwRedirect(mode WWWMode) string {
	if mode == WWWOnly || mode == WWWBare {
		return string(mode)
	}

	return ""
}
