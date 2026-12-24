// Package certrestore puts the certificates of a backup of the panel back on
// a new server, before setup.sh --restore-system has every website made
// again: the agent refuses to serve HTTPS without the certificate, and Let's
// Encrypt issues no new one until the domain's DNS points to the server.
//
// The backup holds certbot's folder (Let's Encrypt certificates of websites,
// mail and login domains) and the certificates customers brought. What the
// new server already has stays as it is. Only what certbot needs is taken
// over, checked and written anew: a certificate must be valid now and belong
// to its key, or Nginx would refuse its whole configuration.
package certrestore

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"rayxo/agent/internal/validate"
)

// Why a certificate of the backup was not put back.
const (
	// ReasonExpired: it is no longer valid.
	ReasonExpired = "expired"
	// ReasonBroken: a file is missing or damaged, or the key is another's.
	ReasonBroken = "broken"
	// ReasonOldHostname: it is for the old server's own name, which this
	// server does not have.
	ReasonOldHostname = "old-hostname"
	// ReasonInTheWay: the server has parts of a certificate with this name.
	ReasonInTheWay = "in-the-way"
	// ReasonNotWritten: it could not be written.
	ReasonNotWritten = "not-written"
)

// maxFileSize is far above any certificate, key or certbot configuration.
const maxFileSize = 1 << 20

// Config says where the certificates go.
type Config struct {
	// LetsEncryptDir is certbot's folder.
	LetsEncryptDir string
	// CustomDir holds the certificates customers brought, one folder each.
	CustomDir string
	// AcmeDNSHook is the command certbot's hooks of a wildcard certificate
	// run, followed by "auth" or "cleanup".
	AcmeDNSHook string
	// Now is the time; nil means time.Now.
	Now func() time.Time
}

// DefaultConfig is the configuration on a server.
func DefaultConfig() Config {
	return Config{
		LetsEncryptDir: "/etc/letsencrypt",
		CustomDir:      "/etc/rayxo/ssl/domains",
		AcmeDNSHook:    "/usr/local/rayxo/bin/rayxo acme-dns-hook",
	}
}

// Skipped is a certificate that was not put back.
type Skipped struct {
	Name   string
	Reason string
	Err    error
}

// Report says what happened to the certificates of a backup.
type Report struct {
	// LetsEncrypt says whether the backup holds certbot's folder. Those
	// made before RAYXO 1.12.2 do not.
	LetsEncrypt bool
	Restored    []string
	// Kept are those this server already had.
	Kept    []string
	Skipped []Skipped
}

// restorer puts the certificates of one backup back.
type restorer struct {
	cfg    Config
	backup *os.Root
	now    time.Time
	report Report
	// accounts are the ACME accounts certbot uses here, by the folder of
	// their server.
	accounts map[string]string
}

// Restore puts the certificates of the unpacked backup in folder dir back.
// hostname is this server's own name. A certificate that cannot be put back
// does not stop the others: the report names it.
func Restore(cfg Config, dir, hostname string) (Report, error) {
	backup, err := os.OpenRoot(dir)
	if err != nil {
		return Report{}, fmt.Errorf("open the backup: %w", err)
	}
	defer backup.Close()

	r := &restorer{cfg: cfg, backup: backup, now: time.Now(), accounts: map[string]string{}}
	if cfg.Now != nil {
		r.now = cfg.Now()
	}

	if err := r.letsEncrypt(hostname); err != nil {
		return r.report, err
	}

	return r.report, r.custom()
}

func (r *restorer) skip(name, reason string, err error) {
	r.report.Skipped = append(r.report.Skipped, Skipped{Name: name, Reason: reason, Err: err})
}

// letsEncrypt puts the certificates certbot kept back.
func (r *restorer) letsEncrypt(hostname string) error {
	entries, err := fs.ReadDir(r.backup.FS(), "letsencrypt/renewal")
	if errors.Is(err, fs.ErrNotExist) {
		_, err := r.backup.Stat("letsencrypt")
		r.report.LetsEncrypt = err == nil

		return nil
	}

	if err != nil {
		return fmt.Errorf("list the certificates of the backup: %w", err)
	}

	r.report.LetsEncrypt = true
	oldHostname := r.oldHostname()

	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".conf")
		if !ok || !validLineage(name) {
			continue
		}

		if name == oldHostname && name != hostname {
			r.skip(name, ReasonOldHostname, nil)

			continue
		}

		r.lineage(name)
	}

	return nil
}

// oldHostname is the name of the server the backup was made on.
func (r *restorer) oldHostname() string {
	content, err := r.read("manifest.json")
	if err != nil {
		return ""
	}

	var manifest struct {
		Hostname string `json:"hostname"`
	}

	if json.Unmarshal(content, &manifest) != nil {
		return ""
	}

	return manifest.Hostname
}

// validLineage reports whether name is one RAYXO gives a certificate: a
// domain, or one with the prefix of the certificates of mail.<domain> and of
// the resellers' login domains.
func validLineage(name string) bool {
	for _, prefix := range []string{"rayxo-mail_", "rayxo-login_"} {
		if domain, ok := strings.CutPrefix(name, prefix); ok {
			return validate.Domain(domain) == nil
		}
	}

	return validate.Domain(name) == nil
}

// lineageFiles are the four files certbot keeps of a certificate.
var lineageFiles = []string{"cert", "chain", "fullchain", "privkey"}

// lineage puts certbot's certificate name back.
func (r *restorer) lineage(name string) {
	var (
		live    = filepath.Join(r.cfg.LetsEncryptDir, "live", name)
		archive = filepath.Join(r.cfg.LetsEncryptDir, "archive", name)
		renewal = filepath.Join(r.cfg.LetsEncryptDir, "renewal", name+".conf")
	)

	if exists(live) && exists(renewal) {
		r.report.Kept = append(r.report.Kept, name)

		return
	}

	if exists(live) || exists(renewal) || exists(archive) {
		r.skip(name, ReasonInTheWay, nil)

		return
	}

	files, err := r.current(name)
	if err != nil {
		r.skip(name, ReasonBroken, err)

		return
	}

	if reason, err := r.check(files["fullchain"], files["privkey"]); reason != "" {
		r.skip(name, reason, err)

		return
	}

	conf, err := r.read("letsencrypt/renewal/" + name + ".conf")
	if err != nil {
		r.skip(name, ReasonBroken, err)

		return
	}

	account, err := r.account(conf)
	if err == nil {
		err = writeLineage(live, archive, name, files)
	}

	// The configuration comes last: certbot only sees complete certificates.
	if err == nil {
		err = writeFile(renewal, r.renewalConf(name, conf, account), 0o644)
	}

	if err != nil {
		_ = errors.Join(os.Remove(renewal), os.RemoveAll(live), os.RemoveAll(archive))

		r.skip(name, ReasonNotWritten, err)

		return
	}

	r.report.Restored = append(r.report.Restored, name)
}

// current reads the files of certbot's certificate name the links in live/
// point to: certbot numbers the files of each renewal.
func (r *restorer) current(name string) (map[string][]byte, error) {
	files := make(map[string][]byte, len(lineageFiles))

	for _, kind := range lineageFiles {
		link, err := r.backup.Readlink("letsencrypt/live/" + name + "/" + kind + ".pem")
		if err != nil {
			return nil, err
		}

		if path.Dir(link) != "../../archive/"+name {
			return nil, fmt.Errorf("%s.pem links to %s", kind, link)
		}

		if files[kind], err = r.read("letsencrypt/archive/" + name + "/" + path.Base(link)); err != nil {
			return nil, err
		}
	}

	return files, nil
}

// check reports why the certificate cannot be used, if so.
func (r *restorer) check(chain, key []byte) (string, error) {
	pair, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return ReasonBroken, err
	}

	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return ReasonBroken, err
	}

	if !r.now.Before(leaf.NotAfter) {
		return ReasonExpired, nil
	}

	return "", nil
}

// writeLineage writes the files of certbot's certificate name and the links
// to them, the way certbot does for a first certificate.
func writeLineage(live, archive, name string, files map[string][]byte) error {
	for _, dir := range []string{filepath.Dir(live), filepath.Dir(archive)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}

	for _, dir := range []string{archive, live} {
		if err := makeDir(dir, 0o755); err != nil {
			return err
		}
	}

	for _, kind := range lineageFiles {
		mode := fs.FileMode(0o644)
		if kind == "privkey" {
			mode = 0o600
		}

		if err := writeFile(filepath.Join(archive, kind+"1.pem"), files[kind], mode); err != nil {
			return err
		}

		if err := os.Symlink("../../archive/"+name+"/"+kind+"1.pem", filepath.Join(live, kind+".pem")); err != nil {
			return err
		}
	}

	return nil
}

// account returns the ACME account the certificate of conf is renewed with
// here: the one this server has, or else the backup's, which is then put
// back. certbot asks which one to use when there are more, so it could not
// issue a certificate anymore; there must never be a second. It is empty
// when there is none: certbot then uses the first one it registers.
func (r *restorer) account(conf []byte) (string, error) {
	dir, ok := accountsDir(setting(conf, "server"))
	if !ok {
		return "", nil
	}

	if account, ok := r.accounts[dir]; ok {
		return account, nil
	}

	target := filepath.Join(r.cfg.LetsEncryptDir, dir)

	if accounts := Accounts(target); len(accounts) > 0 {
		r.accounts[dir] = accounts[0]

		return accounts[0], nil
	}

	account := setting(conf, "account")
	if !accountPattern.MatchString(account) {
		return "", nil
	}

	files := make(map[string][]byte, len(accountFiles))

	for _, name := range accountFiles {
		content, err := r.read("letsencrypt/" + dir + "/" + account + "/" + name)
		if err != nil {
			// Another certificate may name an account that is complete.
			return "", nil
		}

		files[name] = content
	}

	if err := os.MkdirAll(filepath.Join(target, account), 0o700); err != nil {
		return "", err
	}

	for _, name := range accountFiles {
		mode := fs.FileMode(0o644)
		if name == "private_key.json" {
			mode = 0o400
		}

		if err := writeFile(filepath.Join(target, account, name), files[name], mode); err != nil {
			return "", err
		}
	}

	r.accounts[dir] = account

	return account, nil
}

// accountFiles are the files certbot keeps of an ACME account.
var accountFiles = []string{"private_key.json", "regr.json", "meta.json"}

// accountPattern matches the names certbot gives accounts: an MD5 sum.
var accountPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Accounts returns the ACME accounts certbot keeps in dir, the folder of
// their server, sorted.
func Accounts(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var accounts []string

	for _, entry := range entries {
		if accountPattern.MatchString(entry.Name()) && !slices.ContainsFunc(accountFiles, func(name string) bool {
			return !exists(filepath.Join(dir, entry.Name(), name))
		}) {
			accounts = append(accounts, entry.Name())
		}
	}

	return accounts
}

// accountsDir is where certbot keeps the accounts of an ACME server, in its
// folder; ok is false when server is no address of one.
func accountsDir(server string) (dir string, ok bool) {
	parsed, err := url.Parse(server)
	if err != nil || parsed.Host == "" {
		return "", false
	}

	dir = parsed.Host + parsed.Path

	return "accounts/" + dir, filepath.IsLocal(dir) && path.Clean(dir) == dir
}

// renewalSettings are the settings of [renewalparams] that are taken over.
// The others could run a command of the old server (pre_hook), or name a
// plugin or file this server does not have.
var renewalSettings = []string{
	"authenticator", "server", "key_type", "rsa_key_size", "elliptic_curve", "reuse_key",
	"webroot_path", "pref_challs", "preferred_chain", "must_staple",
}

// renewalConf is certbot's renewal configuration conf of the certificate
// name for this server: its own paths and account, and only the settings
// RAYXO's certificates have.
func (r *restorer) renewalConf(name string, conf []byte, account string) []byte {
	var out strings.Builder

	section := ""

	for line := range strings.Lines(string(conf)) {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "[") {
			section = line
			fmt.Fprintf(&out, "%s\n", line)

			if section == "[renewalparams]" && account != "" {
				fmt.Fprintf(&out, "account = %s\n", account)
			}

			continue
		}

		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)

		if !ok || strings.HasPrefix(line, "#") {
			continue
		}

		switch section {
		case "":
			switch kind, found := strings.CutSuffix(value, ".pem"); {
			case key == "version":
			case key == "archive_dir":
				value = filepath.Join(r.cfg.LetsEncryptDir, "archive", name)
			case found && path.Base(kind) == key && slices.Contains(lineageFiles, key):
				value = filepath.Join(r.cfg.LetsEncryptDir, "live", name, key+".pem")
			default:
				continue
			}
		case "[renewalparams]":
			ours := (key == "manual_auth_hook" && value == r.cfg.AcmeDNSHook+" auth") ||
				(key == "manual_cleanup_hook" && value == r.cfg.AcmeDNSHook+" cleanup")

			if !ours && !slices.Contains(renewalSettings, key) {
				continue
			}
		case "[[webroot_map]]":
			if validate.Domain(strings.TrimPrefix(key, "*.")) != nil {
				continue
			}
		default:
			continue
		}

		fmt.Fprintf(&out, "%s = %s\n", key, value)
	}

	return []byte(out.String())
}

// setting is the value of key in certbot's configuration conf.
func setting(conf []byte, key string) string {
	for line := range strings.Lines(string(conf)) {
		if name, value, ok := strings.Cut(line, "="); ok && strings.TrimSpace(name) == key {
			return strings.TrimSpace(value)
		}
	}

	return ""
}

// custom puts the certificates customers brought back.
func (r *restorer) custom() error {
	const folder = "etc-rayxo/ssl/domains"

	entries, err := fs.ReadDir(r.backup.FS(), folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("list the customers' certificates of the backup: %w", err)
	}

	for _, entry := range entries {
		if domain := entry.Name(); validate.Domain(domain) == nil {
			r.customCertificate(domain, folder+"/"+domain)
		}
	}

	return nil
}

func (r *restorer) customCertificate(domain, folder string) {
	target := filepath.Join(r.cfg.CustomDir, domain)
	chainFile, keyFile := filepath.Join(target, "fullchain.pem"), filepath.Join(target, "privkey.pem")

	if exists(chainFile) && exists(keyFile) {
		r.report.Kept = append(r.report.Kept, domain)

		return
	}

	chain, chainErr := r.read(folder + "/fullchain.pem")
	key, keyErr := r.read(folder + "/privkey.pem")

	if err := errors.Join(chainErr, keyErr); err != nil {
		r.skip(domain, ReasonBroken, err)

		return
	}

	if reason, err := r.check(chain, key); reason != "" {
		r.skip(domain, reason, err)

		return
	}

	err := os.MkdirAll(r.cfg.CustomDir, 0o700)
	if err == nil {
		err = os.MkdirAll(target, 0o700)
	}

	// The key first: a certificate without its key is never in place.
	if err == nil {
		err = writeFile(keyFile, key, 0o600)
	}

	if err == nil {
		err = writeFile(chainFile, chain, 0o644)
	}

	if err != nil {
		r.skip(domain, ReasonNotWritten, err)

		return
	}

	r.report.Restored = append(r.report.Restored, domain)
}

// read reads the file name of the backup. Links are only followed inside it.
func (r *restorer) read(name string) ([]byte, error) {
	info, err := r.backup.Lstat(name)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return nil, fmt.Errorf("%s is not a file of at most %d bytes", name, maxFileSize)
	}

	return r.backup.ReadFile(name)
}

func exists(name string) bool {
	_, err := os.Lstat(name)

	return err == nil
}

// makeDir makes the folder dir with mode, whatever the umask is.
func makeDir(dir string, mode fs.FileMode) error {
	if err := os.Mkdir(dir, mode); err != nil {
		return err
	}

	return os.Chmod(dir, mode)
}

// writeFile writes a new file next to name and moves it there, so a reader
// never sees half of it.
func writeFile(name string, content []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(name), ".rayxo-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())

	_, err = temp.Write(content)
	if err := errors.Join(err, temp.Chmod(mode), temp.Sync(), temp.Close()); err != nil {
		return err
	}

	return os.Rename(temp.Name(), name)
}
