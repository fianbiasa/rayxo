// Package webserver manages the websites of hosting accounts: an Nginx vhost
// and an Apache vhost per domain, a PHP-FPM pool per account per PHP
// version that runs as its own systemd service (rayxo-php<ver>@<user>), and
// a Let's Encrypt certificate per domain (certificate.go).
//
// Every value written into a config file comes from a validated username,
// domain or PHP version, or from Config; each method validates its inputs
// again, so a caller's mistake can never inject config syntax.
package webserver

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"rayxo/agent/internal/runner"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/validate"
)

// Programs used, by absolute path as installed on Ubuntu 24.04.
const (
	nginxProgram     = "/usr/sbin/nginx"
	apachectlProgram = "/usr/sbin/apache2ctl"
	systemctlProgram = "/usr/bin/systemctl"
	certbotProgram   = "/usr/bin/certbot"
)

var (
	// ErrConfigRejected means Nginx or Apache refused the new configuration.
	// The files were restored to what they were before and the services
	// were not reloaded.
	// It is a *RejectedError, which has the server's own explanation.
	ErrConfigRejected = errors.New("the web server rejected the configuration")
	// ErrPoolRejected means PHP-FPM refused a new pool configuration, which
	// was not installed.
	ErrPoolRejected = errors.New("PHP-FPM rejected the pool configuration")
	// ErrNoCertificate means HTTPS was asked for a domain that has no
	// certificate yet. Nothing was changed.
	ErrNoCertificate = errors.New("the domain has no certificate")
)

// RejectedError is an ErrConfigRejected with what the server said about it.
type RejectedError struct {
	// Unit is the service that refused, nginx or apache2.
	Unit string
	// Output names files of the server and quotes their lines, so it is for
	// administrators only.
	Output string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("%v (%s)", ErrConfigRejected, e.Unit)
}

func (e *RejectedError) Unwrap() error { return ErrConfigRejected }

// Config holds every location the Manager reads or writes and the
// operations it needs from the system, so tests can run without root.
type Config struct {
	// NginxDir holds one directory per account with a vhost per domain,
	// <NginxDir>/<user>/<domain>.conf, and suspended.inc while the account
	// is suspended.
	NginxDir string
	// ApacheDir holds <ApacheDir>/<user>/<domain>.conf.
	ApacheDir string
	// PoolDir holds the PHP-FPM pools, <PoolDir>/<version>/<user>.conf.
	PoolDir string
	// GuardDir holds the per-account prepend guards, <GuardDir>/<user>.php,
	// that reject a request routed to the account's pool from another account.
	GuardDir string
	// UnitDir is where the systemd template units rayxo-php<ver>@.service go.
	UnitDir string
	// LogDir holds <domain>.access.log, .error.log and .apache-error.log.
	LogDir string
	// WordpressLoginLog is where every website also logs its sign-ins to
	// WordPress (POST wp-login.php and xmlrpc.php), for fail2ban's
	// wordpress-hard jail; nginx's $rayxo_wordpress_login (setup.sh's
	// conf.d/rayxo-sites.conf) picks them out. Empty logs nothing extra.
	WordpressLoginLog string
	// LogGroup is the group of LogDir; empty leaves the group as it is.
	LogGroup string
	// WebGroup is the group Nginx and Apache run as. The user files of
	// protected directories are readable by root and this group only;
	// empty leaves them in root's group.
	WebGroup string
	// RunDir holds the pools' sockets and pid files. systemd creates it as
	// the units' RuntimeDirectory, so it must be directly inside /run.
	RunDir string
	// HomeRoot holds the account homes, <HomeRoot>/<user>.
	HomeRoot string
	// PHPFPMDir is where php-fpm<version> of every installed PHP lives.
	PHPFPMDir string
	// IPv6File has content when the server has IPv6 (/proc/net/if_inet6).
	IPv6File string
	// Backend is the address Apache listens on, behind Nginx.
	Backend string
	// TLSBackend is the address Apache serves the websites' HTTPS requests
	// on, over TLS, so Apache and every .htaccess see HTTPS as the visitor
	// does. TLSUpstream is the Nginx upstream setup.sh defines for it, which
	// keeps connections open instead of a TLS handshake per request.
	TLSBackend  string
	TLSUpstream string
	// AcmeDir is the webroot certbot puts Let's Encrypt challenges in; every
	// vhost serves its /.well-known/acme-challenge/ on port 80.
	AcmeDir string
	// LetsEncryptDir is certbot's configuration folder, with the current
	// certificates in live/<domain>/ and their settings in
	// renewal/<domain>.conf.
	LetsEncryptDir string
	// CustomCertificateDir holds the certificates customers bring
	// themselves, <CustomCertificateDir>/<domain>/{fullchain,privkey}.pem,
	// readable by root only. Nothing else may live in it: a domain could be
	// named like any other file there.
	CustomCertificateDir string
	// PanelCertificateDir holds the certificate the panel, phpMyAdmin and
	// Nginx's default server use: panel.crt and panel.key, links to the
	// hostname's Let's Encrypt certificate, or a self-signed pair setup.sh
	// made when Let's Encrypt failed.
	PanelCertificateDir string
	// FTPCertificate is the file Pure-FTPd reads its key and certificate
	// from; FTPUnit is its service, restarted when that file changes.
	FTPCertificate string
	FTPUnit        string
	// SitesDir is Nginx's sites-enabled, which gets one site per reseller
	// login domain, rayxo-login-<domain>.conf. PanelSnippet is the panel's
	// own configuration those sites include, written by setup.sh.
	SitesDir     string
	PanelSnippet string
	// The administrator's additions (internal/sysfiles): CustomNginx and
	// CustomApache are globs every website's vhosts include (empty: none),
	// CustomPHPDir holds <version>/*.ini the websites' PHP reads after the
	// system's, and PoolTemplate the process manager settings of every
	// website's pool (internal/fpmpool).
	CustomNginx  string
	CustomApache string
	CustomPHPDir string
	PoolTemplate string
	// CertificateRoots are the roots a custom certificate must chain up to
	// to count as trusted; nil means the system's.
	CertificateRoots *x509.CertPool
	// Now returns the current time; nil means time.Now.
	Now func() time.Time

	// Hostnames returns the server's own names, lowercased. No website may
	// use one of them.
	Hostnames func() []string
	// Run runs a program without a shell, like runner.Run.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// PrepareSite creates a website's folders inside a home, like
	// sysuser.System.PrepareSite.
	PrepareSite func(ctx context.Context, site sysuser.Site) error
	// DialHTTP opens the connections of the check that a domain reaches
	// this server before a certificate is requested. Defaults to dialing
	// public addresses only.
	DialHTTP func(ctx context.Context, network, address string) (net.Conn, error)
	// AcmeDNSHook is the command certbot runs, with "auth" or "cleanup", to
	// put the DNS-01 challenges of a wildcard certificate into this
	// server's DNS.
	AcmeDNSHook string
	// LookupNS returns the nameservers public DNS gives for a domain,
	// lowercase without the trailing dot.
	LookupNS func(ctx context.Context, domain string) ([]string, error)
	// Logger receives the output of rejected config tests. Defaults to
	// slog.Default().
	Logger *slog.Logger
}

// DefaultConfig returns the locations and operations used on a server.
func DefaultConfig() Config {
	return Config{
		NginxDir:  "/etc/nginx/rayxo",
		ApacheDir: "/etc/apache2/rayxo",
		PoolDir:   "/etc/rayxo/php-fpm",
		GuardDir:  "/usr/local/rayxo/guard",
		UnitDir:   "/etc/systemd/system",
		LogDir:    "/var/log/rayxo/domains",
		// Beside LogDir, so logrotate's /var/log/rayxo/*.log rotates it.
		WordpressLoginLog: "/var/log/rayxo/wordpress-login.log",
		LogGroup:          "adm",
		WebGroup:          "www-data",
		RunDir:            "/run/rayxo-php",
		HomeRoot:          "/home",
		PHPFPMDir:         "/usr/sbin",
		IPv6File:          "/proc/net/if_inet6",
		Backend:           "127.0.0.1:8080",
		TLSBackend:        "127.0.0.1:8444",
		TLSUpstream:       "rayxo_apache_tls",
		AcmeDir:           "/var/www/rayxo-acme",
		LetsEncryptDir:    "/etc/letsencrypt",
		// Root only, beside (not among) the panel's own certificate links
		// in /etc/rayxo/ssl, so no domain name can clash with them.
		CustomCertificateDir: "/etc/rayxo/ssl/domains",
		PanelCertificateDir:  "/etc/rayxo/ssl",
		FTPCertificate:       "/etc/ssl/private/pure-ftpd.pem",
		FTPUnit:              "pure-ftpd-mysql.service",
		SitesDir:             "/etc/nginx/sites-enabled",
		PanelSnippet:         "/etc/nginx/snippets/rayxo-panel.conf",
		CustomNginx:          "/etc/nginx/rayxo-custom/website*.conf",
		CustomApache:         "/etc/apache2/rayxo-custom/website*.conf",
		CustomPHPDir:         "/etc/rayxo/php",
		PoolTemplate:         "/etc/rayxo/php-fpm-pool.conf",
		Hostnames:            systemHostnames,
		Run:                  runner.Run,
		PrepareSite:          sysuser.System{}.PrepareSite,
		DialHTTP:             dialPublic,
		AcmeDNSHook:          "/usr/local/rayxo/bin/rayxo acme-dns-hook",
		LookupNS:             lookupNS,
	}
}

// lookupNS asks Google's public DNS, then Cloudflare's, for the
// nameservers of domain, as Let's Encrypt would find them.
func lookupNS(ctx context.Context, domain string) ([]string, error) {
	var lastErr error

	for _, server := range []string{"8.8.8.8:53", "1.1.1.1:53"} {
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				var dialer net.Dialer

				return dialer.DialContext(ctx, network, server)
			},
		}

		lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		records, err := resolver.LookupNS(lookupCtx, domain)

		cancel()

		if err != nil {
			lastErr = err

			continue
		}

		names := make([]string, 0, len(records))
		for _, record := range records {
			names = append(names, strings.ToLower(strings.TrimSuffix(record.Host, ".")))
		}

		return names, nil
	}

	return nil, lastErr
}

// systemHostnames returns the kernel hostname and the name setup.sh gave
// the server (stored in /etc/mailname), which may be the longer FQDN.
func systemHostnames() []string {
	var names []string

	if name, err := os.Hostname(); err == nil {
		names = append(names, normalizeHostname(name))
	}

	if data, err := os.ReadFile("/etc/mailname"); err == nil {
		line, _, _ := strings.Cut(string(data), "\n")
		names = append(names, normalizeHostname(line))
	}

	return names
}

func normalizeHostname(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

// Manager applies website configuration. Callers must make sure only one
// call changes a given account at a time (the agent's account lock); the
// Manager itself serializes what is shared between accounts.
type Manager struct {
	cfg Config

	// mu is held for every change to server-wide state: the Nginx and
	// Apache configuration, from writing the files through testing to
	// reloading (nginx -t and apache2ctl test the whole server, not one
	// file), and the unit templates every account's pools share.
	mu sync.Mutex
}

// New returns a Manager for cfg. It does not touch the system.
func New(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// ConfigLock is the lock this manager holds while it tests and reloads Nginx
// or Apache. The config-file editor shares it so editing a custom Nginx or
// Apache file never tests or reloads the server at the same moment a website's
// vhost is being applied.
func (m *Manager) ConfigLock() *sync.Mutex {
	return &m.mu
}

// Site is one domain of an account, served with one PHP version.
type Site struct {
	User       string
	UID        int
	GID        int
	Domain     string
	PHPVersion string
	// SSL serves the domain over HTTPS too, with its Let's Encrypt
	// certificate, or its custom one when CustomCertificate is set; that
	// certificate must exist.
	SSL bool
	// CustomCertificate serves HTTPS with the certificate the customer
	// installed (InstallCertificate) instead of Let's Encrypt's. It needs
	// SSL.
	CustomCertificate bool
	// CertificateDomain serves HTTPS with the Let's Encrypt certificate of
	// that domain instead of the site's own: a website of the same account
	// one label above Domain, whose certificate covers *.<it>
	// (IssueWildcardCertificate). It needs SSL and no custom certificate.
	CertificateDomain string
	// ForceHTTPS redirects HTTP to HTTPS, except Let's Encrypt challenges.
	// It needs SSL.
	ForceHTTPS bool
	// WWW is how the site treats www.<domain>; empty means WWWBoth.
	WWW WWWMode
	// NoPHP turns PHP off: the site gets no PHP-FPM pool, and its PHP files
	// are refused rather than served as text.
	NoPHP bool
	// Root is the folder the site is served from, relative to the home and
	// inside domains/ (see checkRoot); empty means domains/<domain>/
	// public_html, or the parent's for an alias. A forward has none.
	Root string
	// IPv4Address and IPv6Address are the addresses of its own the site
	// is served on, instead of every address of the server; empty means
	// every address of that version.
	IPv4Address string
	IPv6Address string
	// Kind is what the domain serves; empty means KindDomain.
	Kind Kind
	// Parent is the domain of the same account an alias shows or a
	// forward redirects to; empty for KindDomain.
	Parent string
	// Redirects are the domain's URL redirects. A forward has none.
	Redirects []Redirect
	// PHPSettings are the php.ini settings of the website's PHP-FPM pool
	// that differ from the defaults, such as "memory_limit": "512M". An
	// alias carries those of the website it shows; a forward has none.
	PHPSettings map[string]string
	// ErrorPages are the HTTP statuses, from ErrorPageStatuses, the site
	// answers with its own page, <document root>/.errors/<status>.html.
	ErrorPages []int
	// ProtectedDirectories ask for a login before their files are served,
	// or before a request for them reaches the app of the site. An alias
	// must carry those of the website it shows, or its folders would be
	// open through the alias.
	ProtectedDirectories []ProtectedDirectory
	// Hotlink keeps other websites from embedding the site's files; nil
	// turns it off.
	Hotlink *Hotlink
	// MIMETypes override the content type of file extensions.
	MIMETypes []MIMEType
	// PHPExtensions also run as PHP, on top of .php and .phtml.
	PHPExtensions []string
	// CGI runs the scripts in <document root>/cgi-bin as the account,
	// through suEXEC. An alias carries that of the website it shows.
	CGI bool
	// ProcOpen lets the website's PHP start programs with proc_open, as the
	// account, the way Laravel, Symfony and Composer do; exec, system and
	// the other functions that start programs stay disabled. An alias
	// carries that of the website it shows.
	ProcOpen bool
	// Headers, Routes and StaticFolders are the site's Nginx rules
	// (rules.go). An alias carries those of the website it shows; a forward
	// has none.
	Headers       []HeaderRule
	Routes        []Route
	StaticFolders []StaticFolder
	// AppMaxBodyMB is the largest upload Nginx passes to the site's app, in
	// MB, and AppTimeout how many seconds it waits for its answer; 0 is the
	// default. AppStreaming passes on what the app sends at once. They do
	// nothing on a site without an app.
	AppMaxBodyMB int
	AppTimeout   int
	AppStreaming bool
	// CustomNginx and CustomApache are the administrator's additions to the
	// site's vhosts, as configuration. Only an administrator may write
	// them: both servers read them as root.
	CustomNginx  string
	CustomApache string
	// Suspended answers every request with the page of a suspended
	// account: the website reached a limit of its own. An alias carries
	// that of the website it shows.
	Suspended bool
	// NodeApp serves the domain by reverse-proxying to the account's Node.js
	// app on its unix socket instead of to Apache/PHP; an alias proxies to the
	// app of the website it shows. The app runs as a systemd service the
	// nodeapp package manages; such a domain gets no PHP pool and no Apache
	// vhost.
	NodeApp bool
	// WorkerRoutes are the paths a background process of the account answers
	// instead of the website: those of its Laravel Reverb server.
	WorkerRoutes []WorkerRoute
	// PythonApp serves the domain the same way from the account's Python app
	// (gunicorn) on its unix socket, which the pyapp package manages. A domain
	// runs one kind of app at most.
	PythonApp bool
	// ModSecurity overrides the global ModSecurity (WAF) engine state for the
	// site; empty inherits the server-wide default.
	ModSecurity ModSecurityMode
	// NoDefaultPage leaves the folder made for the site empty: no default
	// index.html. A site of an account made again from a backup gets its
	// files from there, and the page would stay beside them. An alias and
	// a forward never get one anyway.
	NoDefaultPage bool
}

// ModSecurityMode overrides the global ModSecurity (WAF) engine state for one
// site. Empty inherits the server-wide default.
type ModSecurityMode string

const (
	// ModSecurityInherit uses the server-wide default engine state.
	ModSecurityInherit ModSecurityMode = ""
	// ModSecurityOff turns the WAF off for the site.
	ModSecurityOff ModSecurityMode = "off"
	// ModSecurityDetection runs the rules but only logs, never blocks.
	ModSecurityDetection ModSecurityMode = "detection"
	// ModSecurityOn runs the rules and blocks offending requests.
	ModSecurityOn ModSecurityMode = "on"
)

// EngineDirective is the SecRuleEngine value for the mode, or "" when the site
// inherits the server-wide default (so the vhost emits no override).
func (m ModSecurityMode) EngineDirective() string {
	switch m {
	case ModSecurityOff:
		return "Off"
	case ModSecurityDetection:
		return "DetectionOnly"
	case ModSecurityOn:
		return "On"
	default:
		return ""
	}
}

// app reports whether the site is served by an app of the account, a Node.js
// or a Python app, rather than by Apache and PHP.
func (s Site) app() bool { return s.NodeApp || s.PythonApp }

// kind returns the Kind of the site, KindDomain when it is not set.
func (s Site) kind() Kind {
	if s.Kind == "" {
		return KindDomain
	}

	return s.Kind
}

// Validate checks every field of the site that reaches a config file. The
// manager's methods call it too, so a caller's mistake can never inject
// config syntax.
func (s Site) Validate() error {
	if err := checkNames(s.User, s.Domain); err != nil {
		return err
	}

	if s.ForceHTTPS && !s.SSL {
		return errors.New("forcing HTTPS needs SSL")
	}

	if s.CustomCertificate && !s.SSL {
		return errors.New("a custom certificate needs SSL")
	}

	if s.NodeApp && s.PythonApp {
		return errors.New("a domain runs a Node.js app or a Python app, not both")
	}

	if s.CertificateDomain != "" {
		if !s.SSL || s.CustomCertificate {
			return errors.New("another domain's certificate needs SSL and no custom certificate")
		}

		if err := validate.Domain(s.CertificateDomain); err != nil {
			return fmt.Errorf("certificate domain: %w", err)
		}

		label, found := strings.CutSuffix(s.Domain, "."+s.CertificateDomain)
		if !found || strings.Contains(label, ".") {
			return fmt.Errorf("%s is not one label below %s, so its wildcard cannot cover it", s.Domain, s.CertificateDomain)
		}
	}

	switch s.WWW {
	case "", WWWBoth, WWWOnly, WWWBare:
	default:
		return fmt.Errorf("www mode %q must be both, www or bare", s.WWW)
	}

	switch s.ModSecurity {
	case ModSecurityInherit, ModSecurityOff, ModSecurityDetection, ModSecurityOn:
	default:
		return fmt.Errorf("modsecurity mode %q must be off, detection or on", s.ModSecurity)
	}

	if _, err := checkRoot(s.Root); err != nil {
		return err
	}

	if err := validate.PHPVersion(s.PHPVersion); err != nil {
		return err
	}

	if err := checkListenAddresses(s.IPv4Address, s.IPv6Address); err != nil {
		return err
	}

	site := s
	site.Kind = s.kind()

	if err := validateKind(site); err != nil {
		return err
	}

	if err := validatePHPSettings(s.PHPSettings); err != nil {
		return err
	}

	if err := validateWebSettings(site); err != nil {
		return err
	}

	if err := validateRules(site); err != nil {
		return err
	}

	return validateRedirects(s.Redirects)
}

// checkListenAddresses checks the addresses of its own a site is served on.
func checkListenAddresses(ipv4, ipv6 string) error {
	if ipv4 != "" {
		if ip, err := validate.IPAddress(ipv4); err != nil {
			return err
		} else if !ip.Is4() {
			return fmt.Errorf("%s is not an IPv4 address", ipv4)
		}
	}

	if ipv6 != "" {
		if ip, err := validate.IPAddress(ipv6); err != nil {
			return err
		} else if !ip.Is6() {
			return fmt.Errorf("%s is not an IPv6 address", ipv6)
		}
	}

	return nil
}

// PHPInstalled reports whether PHP-FPM of version is installed.
func (m *Manager) PHPInstalled(version string) bool {
	if validate.PHPVersion(version) != nil {
		return false
	}

	info, err := os.Stat(m.phpFPMBinary(version))

	return err == nil && info.Mode().IsRegular()
}

// IsHostname reports whether domain is one of the server's own names.
func (m *Manager) IsHostname(domain string) bool {
	for _, name := range m.cfg.Hostnames() {
		if name != "" && name == domain {
			return true
		}
	}

	return false
}

// UsedByOtherAccount reports whether an account other than user has a vhost
// that answers to domain: one for domain itself, for www.<domain>, or, when
// domain starts with www., for the name without it.
func (m *Manager) UsedByOtherAccount(domain, user string) (bool, error) {
	names := []string{domain, "www." + domain}
	if bare, ok := strings.CutPrefix(domain, "www."); ok && validate.Domain(bare) == nil {
		names = append(names, bare)
	}

	entries, err := os.ReadDir(m.cfg.NginxDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("list %s: %w", m.cfg.NginxDir, err)
	}

	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == user {
			continue
		}

		for _, name := range names {
			_, err := os.Lstat(m.nginxVhost(entry.Name(), name))
			if err == nil {
				return true, nil
			}

			if !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
		}
	}

	return false, nil
}

// DocumentRoot returns the folder domain of user is served from.
func (m *Manager) DocumentRoot(user, domain string) string {
	return m.home(user) + "/domains/" + domain + "/public_html"
}

// ApplyDomain creates the folders of site, its PHP-FPM pool and its Nginx
// and Apache vhosts, and returns its document root. An alias serves the
// folder of its parent, which is created when missing; a forward only has
// an Nginx vhost and no document root. Running it again renders the same
// configuration, so a failed call can be retried. HTTPS for a domain
// without a certificate fails with ErrNoCertificate before anything
// changes.
func (m *Manager) ApplyDomain(ctx context.Context, site Site) (string, error) {
	if err := site.Validate(); err != nil {
		return "", err
	}

	site.Kind = site.kind()

	if site.CertificateDomain != "" {
		if _, err := m.accountVhost(site.User, site.CertificateDomain); err != nil {
			return "", err
		}
	}

	if site.SSL && !m.HasSiteCertificate(site) {
		return "", fmt.Errorf("%w: %s", ErrNoCertificate, site.Domain)
	}

	if site.Kind != KindForward {
		if err := m.prepareFolders(ctx, site); err != nil {
			return "", err
		}
	}

	if err := m.ensureLogDir(); err != nil {
		return "", err
	}

	if site.Kind != KindForward && !site.NoPHP && !site.app() {
		if err := m.applyPool(ctx, site); err != nil {
			return "", err
		}
	}

	if err := m.applyVhosts(ctx, site); err != nil {
		return "", err
	}

	// A website that moved to another PHP version (or became a forward)
	// may have left the account a pool nothing uses. The website itself is
	// set up already, so a failure here is only logged; the next apply
	// tries again.
	if err := m.removeUnusedPools(ctx, site.User); err != nil {
		m.logger().Warn("could not remove unused PHP-FPM pools", "user", site.User, "error", err)
	}

	// Likewise the certificate a website switched away from: a Let's
	// Encrypt one would otherwise keep renewing.
	if site.SSL {
		if err := m.deleteOtherCertificate(ctx, site); err != nil {
			m.logger().Warn("could not delete the certificate the website no longer uses", "domain", site.Domain, "error", err)
		}
	}

	return m.siteDocumentRoot(site), nil
}

// HasSiteCertificate reports whether the certificate site asks for exists.
func (m *Manager) HasSiteCertificate(site Site) bool {
	if site.CustomCertificate {
		return m.HasCustomCertificate(site.Domain)
	}

	if site.CertificateDomain != "" {
		return m.HasCertificate(site.CertificateDomain) && m.certificateCovers(site.CertificateDomain, "*."+site.CertificateDomain)
	}

	return m.HasCertificate(site.Domain)
}

// deleteOtherCertificate deletes the certificate of site's domain that its
// HTTPS does not use: the Let's Encrypt one when it serves a custom one,
// and the other way round; both when it uses another domain's.
func (m *Manager) deleteOtherCertificate(ctx context.Context, site Site) error {
	if site.CertificateDomain != "" {
		if err := m.deleteCustomCertificate(site.Domain); err != nil {
			return err
		}

		return m.deleteCertificate(ctx, site.Domain)
	}

	if site.CustomCertificate {
		return m.deleteCertificate(ctx, site.Domain)
	}

	return m.deleteCustomCertificate(site.Domain)
}

// DefaultPage is the index.html a new folder of the website domain gets.
// A restore removes it again where the website's own files come back
// without one, by comparing it byte for byte: what it renders must never
// change, or the pages earlier versions wrote would no longer be known.
func DefaultPage(domain string) ([]byte, error) {
	return render("index.html.tmpl", siteData{Domain: domain})
}

// prepareFolders creates the folder a domain or an alias serves. A new
// folder of a domain gets a default index.html, unless the site asks for
// none; that of an alias's parent stays empty until the parent itself is
// applied.
func (m *Manager) prepareFolders(ctx context.Context, site Site) error {
	folder := site.Domain

	var index []byte

	if site.Kind == KindAlias {
		folder = site.Parent
	}

	if site.Kind != KindAlias && !site.NoDefaultPage {
		page, err := DefaultPage(site.Domain)
		if err != nil {
			return err
		}

		index = page
	}

	names := []string{"domains", folder, "public_html"}
	if site.Root != "" {
		names, _ = checkRoot(site.Root)
	}

	// The same modes as a website's own folders: domains/ and the folder of
	// a website only let the web server pass, what is below may be read.
	dirs := make([]sysuser.Dir, len(names))
	for i, name := range names {
		mode := os.FileMode(0o755)
		if i < 2 {
			mode = 0o711
		}

		dirs[i] = sysuser.Dir{Name: name, Mode: mode}
	}

	err := m.cfg.PrepareSite(ctx, sysuser.Site{
		Home:  m.home(site.User),
		Dirs:  dirs,
		UID:   site.UID,
		GID:   site.GID,
		Index: index,
	})
	if err != nil {
		return fmt.Errorf("prepare the folders of %s: %w", site.Domain, err)
	}

	return nil
}

// siteDocumentRoot returns the folder site is served from: its own, its
// parent's for an alias, or none for a forward.
func (m *Manager) siteDocumentRoot(site Site) string {
	if site.Root != "" && site.kind() != KindForward {
		return m.home(site.User) + "/" + site.Root
	}

	switch site.kind() {
	case KindAlias:
		return m.DocumentRoot(site.User, site.Parent)
	case KindForward:
		return ""
	default:
		return m.DocumentRoot(site.User, site.Domain)
	}
}

// RemoveDomain removes the Nginx and Apache vhosts of domain, reloads both,
// then deletes the domain's logs and its certificate, so a later owner of
// the same domain never inherits them and account.delete leaves nothing
// behind. The domain's files in the home are kept. Removing a domain
// without configuration succeeds.
func (m *Manager) RemoveDomain(ctx context.Context, user, domain string) error {
	if err := checkNames(user, domain); err != nil {
		return err
	}

	if err := m.removeDomainVhosts(ctx, user, domain); err != nil {
		return err
	}

	if err := m.removeLogs([]string{domain}); err != nil {
		return err
	}

	if err := m.deleteUnusedCertificates(ctx, []string{domain}); err != nil {
		return err
	}

	// The website's PHP-FPM pool goes with it; the domain is gone already,
	// so a failure is only logged and the next change of the account
	// tries again.
	if err := m.removeUnusedPools(ctx, user); err != nil {
		m.logger().Warn("could not remove unused PHP-FPM pools", "user", user, "error", err)
	}

	return nil
}

// removeDomainVhosts deletes the vhosts of domain and the user files of its
// protected directories, then tests and reloads Nginx and Apache.
func (m *Manager) removeDomainVhosts(ctx context.Context, user, domain string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	gid, err := m.webGID()
	if err != nil {
		return err
	}

	htpasswd, err := m.htpasswdFiles(user, domain)
	if err != nil {
		return err
	}

	changes := append([]fileChange{
		{path: m.nginxVhost(user, domain)},
		{path: m.apacheVhost(user, domain)},
	}, m.ruleFileRemovals(user, domain)...)

	for _, path := range htpasswd {
		changes = append(changes, fileChange{path: path, mode: 0o640, gid: gid})
	}

	return m.commit(ctx, changes, nginxService, apacheService)
}

// RemovePool stops and disables the PHP-FPM pool of user for version and
// deletes its configuration. A missing pool is not an error. A pool that an
// Apache vhost of user still uses is kept: the panel may send this call
// after a newer web.apply_domain that needs the same pool again.
func (m *Manager) RemovePool(ctx context.Context, user, version string) error {
	if err := checkPool(user, version); err != nil {
		return err
	}

	domains, err := m.domainsUsingPool(user, version)
	if err != nil {
		return err
	}

	if len(domains) > 0 {
		m.logger().Info("PHP-FPM pool still in use; not removed",
			"user", user, "php_version", version, "domains", domains)

		return nil
	}

	if err := m.stopPool(ctx, user, version); err != nil {
		return err
	}

	return m.deletePool(user, version)
}

// SuspendAccount makes every website of user answer with a "temporarily
// unavailable" page and stops the account's PHP-FPM pools.
func (m *Manager) SuspendAccount(ctx context.Context, user string) error {
	if err := validate.Username(user); err != nil {
		return err
	}

	page, err := render("suspended.inc.tmpl", m.accountData(user))
	if err != nil {
		return err
	}

	if err := m.changeSuspension(ctx, user, page); err != nil {
		return err
	}

	versions, err := m.unitVersions()
	if err != nil {
		return err
	}

	for _, version := range versions {
		if err := m.systemctl(ctx, "stop", unitName(version, user)); err != nil {
			return err
		}
	}

	return nil
}

// UnsuspendAccount serves the websites of user again and starts the
// account's PHP-FPM pools.
func (m *Manager) UnsuspendAccount(ctx context.Context, user string) error {
	if err := validate.Username(user); err != nil {
		return err
	}

	if err := m.changeSuspension(ctx, user, nil); err != nil {
		return err
	}

	versions, err := m.unitVersions()
	if err != nil {
		return err
	}

	for _, version := range versions {
		if !exists(m.poolFile(user, version)) {
			continue
		}

		if err := m.systemctl(ctx, "start", unitName(version, user)); err != nil {
			return err
		}
	}

	return nil
}

// RemoveAccount removes everything web related of user: its PHP-FPM pools
// (stopped and disabled first), the Nginx and Apache vhosts of all its
// domains, and those domains' logs and certificates. It succeeds for an
// account that has none of these, so it can be repeated; a repeat after a
// failure also finds the domains whose vhosts the failed call removed.
func (m *Manager) RemoveAccount(ctx context.Context, user string) error {
	if err := validate.Username(user); err != nil {
		return err
	}

	versions, err := m.unitVersions()
	if err != nil {
		return err
	}

	for _, version := range versions {
		if err := m.systemctl(ctx, "disable", "--now", unitName(version, user)); err != nil {
			return err
		}
	}

	poolVersions, err := m.poolVersions()
	if err != nil {
		return err
	}

	for _, version := range poolVersions {
		if err := m.deletePool(user, version); err != nil {
			return err
		}
	}

	domains, err := m.removeVhosts(ctx, user)
	if err != nil {
		return err
	}

	if err := m.removeLogs(domains); err != nil {
		return err
	}

	if err := m.deleteUnusedCertificates(ctx, domains); err != nil {
		return err
	}

	for _, dir := range []string{m.nginxAccountDir(user), m.apacheAccountDir(user)} {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("remove %s: %w", dir, err)
		}
	}

	return nil
}

// removeVhosts deletes every file in the vhost directories of user, tests
// and reloads Nginx and Apache, and returns the domains that had a vhost,
// together with those an earlier, unfinished call removed. Until the
// directories themselves are removed, they keep that list in
// removedDomainsFile, so a retry can still delete the domains' certificates.
func (m *Manager) removeVhosts(ctx context.Context, user string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	accountDirs := []string{m.nginxAccountDir(user), m.apacheAccountDir(user)}
	listFile := m.removedDomainsFile(user)

	domains, err := readDomainList(listFile)
	if err != nil {
		return nil, err
	}

	var changes []fileChange

	for _, dir := range accountDirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("list %s: %w", dir, err)
		}

		for _, entry := range entries {
			path := dir + "/" + entry.Name()
			if !entry.Type().IsRegular() || path == listFile {
				continue
			}

			change := fileChange{path: path}

			// A rejected change puts the file back as it was, and these may
			// hold passwords.
			if strings.HasPrefix(entry.Name(), customFilePrefix) && strings.HasSuffix(entry.Name(), ".inc") {
				change.mode = 0o600
			}

			changes = append(changes, change)

			domain, ok := strings.CutSuffix(entry.Name(), ".conf")
			if ok && validate.Domain(domain) == nil && !slices.Contains(domains, domain) {
				domains = append(domains, domain)
			}
		}
	}

	if len(domains) > 0 {
		if err := ensureDir(m.nginxAccountDir(user), 0o755); err != nil {
			return nil, err
		}

		// Part of the commit, so a rejected change takes the list back too.
		list := []byte(strings.Join(domains, "\n") + "\n")
		changes = append([]fileChange{{path: listFile, content: list}}, changes...)
	}

	if err := m.commit(ctx, changes, nginxService, apacheService); err != nil {
		return nil, err
	}

	return domains, nil
}

// readDomainList returns the valid domains listed one per line in path, or
// none when path does not exist.
func readDomainList(path string) ([]string, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var domains []string

	for line := range strings.Lines(string(content)) {
		domain := strings.TrimSpace(line)
		if validate.Domain(domain) == nil && !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}

	return domains, nil
}

// changeSuspension writes the suspended page of user, or removes it when
// page is nil, then tests and reloads Nginx.
func (m *Manager) changeSuspension(ctx context.Context, user string, page []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if page != nil {
		if err := ensureDir(m.nginxAccountDir(user), 0o755); err != nil {
			return err
		}
	}

	return m.commit(ctx, []fileChange{{path: m.suspendedFile(user), content: page}}, nginxService)
}

// applyVhosts writes the Nginx and Apache vhosts of site, then tests and
// reloads both servers. A forward is answered by Nginx alone, and a Node.js app
// is reverse-proxied by Nginx straight to the app, so neither has an Apache
// vhost; one left from when the domain served PHP is deleted.
func (m *Manager) applyVhosts(ctx context.Context, site Site) error {
	data := m.siteData(site)

	nginx, err := render("nginx-vhost.conf.tmpl", data)
	if err != nil {
		return err
	}

	var apache []byte

	if site.kind() != KindForward && !site.app() {
		apache, err = render("apache-vhost.conf.tmpl", data)
		if err != nil {
			return err
		}
	}

	routes, err := m.routeChanges(site, data)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, dir := range []string{m.cfg.NginxDir, m.nginxAccountDir(site.User), m.cfg.ApacheDir, m.apacheAccountDir(site.User)} {
		if err := ensureDir(dir, 0o755); err != nil {
			return err
		}
	}

	// The user files first, so the vhosts never name a file that is not
	// there yet.
	changes, err := m.htpasswdChanges(site)
	if err != nil {
		return err
	}

	changes = append(changes, m.customChanges(site)...)
	changes = append(changes, routes...)
	changes = append(changes,
		fileChange{path: m.nginxVhost(site.User, site.Domain), content: nginx},
		fileChange{path: m.apacheVhost(site.User, site.Domain), content: apache},
	)

	return m.commit(ctx, changes, nginxService, apacheService)
}

// ensureLogDir creates the per-domain log directory, root-owned with mode
// 0750 and the log group, so only administrators can read the logs.
func (m *Manager) ensureLogDir() error {
	dir := m.cfg.LogDir

	if err := ensureDir(dir, 0o750); err != nil {
		return err
	}

	if m.cfg.LogGroup == "" {
		return nil
	}

	gid, err := lookupGroup(m.cfg.LogGroup)
	if err != nil {
		return err
	}

	if err := os.Lchown(dir, -1, gid); err != nil {
		return fmt.Errorf("chown %s: %w", dir, err)
	}

	return nil
}

// systemctl runs systemctl with args.
func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	if _, err := m.cfg.Run(ctx, systemctlProgram, args...); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
	}

	return nil
}

// isActive reports whether unit is running.
func (m *Manager) isActive(ctx context.Context, unit string) (bool, error) {
	_, err := m.cfg.Run(ctx, systemctlProgram, "is-active", "--quiet", unit)
	if err == nil {
		return true, nil
	}

	// is-active exits with a non-zero code for every state but active.
	if runner.ExitCode(err) > 0 {
		return false, nil
	}

	return false, fmt.Errorf("check whether %s is running: %w", unit, err)
}

func (m *Manager) logger() *slog.Logger {
	if m.cfg.Logger != nil {
		return m.cfg.Logger
	}

	return slog.Default()
}

func checkNames(user, domain string) error {
	if err := validate.Username(user); err != nil {
		return err
	}

	return validate.Domain(domain)
}

func checkPool(user, version string) error {
	if err := validate.Username(user); err != nil {
		return err
	}

	return validate.PHPVersion(version)
}

// rootNamePattern is one folder name of a site's Root: no dot first, so no
// hidden folder (.trash, a .git) can become a website.
var rootNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$`)

// CheckRoot reports whether root may be a site's Root (see checkRoot), for
// other services that run from a website's folder, such as a Node.js app.
func CheckRoot(root string) error {
	_, err := checkRoot(root)

	return err
}

// checkRoot splits a site's Root into folder names. It must lie inside
// domains/ with at least one folder below it (tmp/ holds PHP sessions and
// .trash/ deleted files, neither of which may be served), at most 200
// characters and 16 folders deep. An empty Root is the default.
func checkRoot(root string) ([]string, error) {
	if root == "" {
		return nil, nil
	}

	names := strings.Split(root, "/")

	if len(root) > 200 || len(names) > 16 || len(names) < 2 || names[0] != "domains" {
		return nil, fmt.Errorf("document root %q must be a folder inside domains/, at most 200 characters and 16 folders deep", root)
	}

	for _, name := range names {
		if !rootNamePattern.MatchString(name) {
			return nil, fmt.Errorf("document root %q may only hold folder names of letters, digits, dots, dashes and underscores, not starting with a dot", root)
		}
	}

	return names, nil
}
