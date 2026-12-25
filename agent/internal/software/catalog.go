package software

import (
	"errors"
	"fmt"
	"slices"

	"rayxo/agent/internal/services"
	"rayxo/agent/internal/validate"
)

// PanelPHP is the PHP version the panel itself runs on, which stays.
const PanelPHP = services.PanelPHPVersion

// basePackages are the packages php<version>-<name> every PHP version gets:
// SITE_PHP_PACKAGES of installer/setup.sh, which a test compares. One a
// version does not have (8.5 has opcache built in) is skipped.
var basePackages = []string{
	"fpm", "cli", "common", "mysql", "pgsql", "sqlite3", "mbstring", "xml", "curl", "intl",
	"zip", "bcmath", "opcache", "readline", "gd", "imagick", "soap", "redis",
}

// extension is a PHP extension the administrator may add to a version: its
// package is php<version>-<name>.
type extension struct {
	name string
	// module is what PHP calls it in "php -m".
	module string
}

// extensions is every extension on offer. igbinary and msgpack are not in
// it: the redis and memcached packages bring them along. Nor are the ones a
// shared server is better off without, such as debuggers (xdebug), and those
// that get around the limits of a website (uopz, dio).
var extensions = []extension{
	{"amqp", "amqp"},
	{"apcu", "apcu"},
	{"bz2", "bz2"},
	{"gmp", "gmp"},
	{"imap", "imap"},
	{"ldap", "ldap"},
	{"mailparse", "mailparse"},
	{"maxminddb", "maxminddb"},
	{"mcrypt", "mcrypt"},
	{"memcache", "memcache"},
	{"memcached", "memcached"},
	{"mongodb", "mongodb"},
	{"oauth", "OAuth"},
	{"odbc", "odbc"},
	{"pspell", "pspell"},
	{"snmp", "snmp"},
	{"ssh2", "ssh2"},
	{"sybase", "pdo_dblib"},
	{"tidy", "tidy"},
	{"uploadprogress", "uploadprogress"},
	{"uuid", "uuid"},
	{"xmlrpc", "xmlrpc"},
	{"yaml", "yaml"},
}

func extensionNamed(name string) (extension, bool) {
	index := slices.IndexFunc(extensions, func(e extension) bool { return e.name == name })
	if index < 0 {
		return extension{}, false
	}

	return extensions[index], true
}

// The operations a Change may ask for. There is no other, and none takes a
// package name.
const (
	InstallPHP    = "php_install"
	RemovePHP     = "php_remove"
	SetExtensions = "php_extensions"
	// UpdatePHP brings the packages of a PHP version up to the newest in the
	// repository; without a version, those of every installed one.
	UpdatePHP = "php_update"
	// CheckPHP asks the repository what is new and installs nothing.
	CheckPHP = "php_check"
)

// ErrPanelPHP is a refusal to remove the PHP version the panel runs on.
var ErrPanelPHP = errors.New("PHP " + PanelPHP + " runs the panel itself and cannot be removed")

// Change is one change of the server's software.
type Change struct {
	Operation string `json:"operation"`
	// PHPVersion is empty for CheckPHP, and may be for UpdatePHP.
	PHPVersion string `json:"php_version"`
	// Extensions are, for SetExtensions, all the extensions on offer that
	// the version has afterwards; the others are removed from it.
	Extensions []string `json:"extensions"`
}

// Validate returns an error unless the change is one of the operations, on
// a PHP version that looks like one, with extensions that are on offer.
func (c Change) Validate() error {
	if !slices.Contains([]string{InstallPHP, RemovePHP, SetExtensions, UpdatePHP, CheckPHP}, c.Operation) {
		return fmt.Errorf("unknown operation %q", c.Operation)
	}

	switch {
	case c.PHPVersion == "" && (c.Operation == UpdatePHP || c.Operation == CheckPHP):
	case c.Operation == CheckPHP:
		return fmt.Errorf("%s takes no PHP version", c.Operation)
	default:
		if err := validate.PHPVersion(c.PHPVersion); err != nil {
			return err
		}
	}

	if c.Operation == RemovePHP && c.PHPVersion == PanelPHP {
		return ErrPanelPHP
	}

	if c.Operation != SetExtensions && len(c.Extensions) > 0 {
		return fmt.Errorf("%s takes no extensions", c.Operation)
	}

	for index, name := range c.Extensions {
		if _, ok := extensionNamed(name); !ok {
			return fmt.Errorf("extension %q is not on offer", name)
		}

		if slices.Contains(c.Extensions[:index], name) {
			return fmt.Errorf("extension %q is there twice", name)
		}
	}

	return nil
}
