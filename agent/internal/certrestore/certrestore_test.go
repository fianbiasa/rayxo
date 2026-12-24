package certrestore

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	oldAccount = "0123456789abcdef0123456789abcdef"
	newAccount = "fedcba9876543210fedcba9876543210"
	directory  = "accounts/acme-v02.api.letsencrypt.org/directory"
	hook       = "/usr/local/rayxo/bin/rayxo acme-dns-hook"
)

var now = time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)

// server is a new server and the unpacked backup of an old one.
type server struct {
	t      *testing.T
	cfg    Config
	backup string
}

func newServer(t *testing.T) *server {
	t.Helper()

	base := t.TempDir()
	s := &server{t: t, backup: filepath.Join(base, "rayxo-system"), cfg: Config{
		LetsEncryptDir: filepath.Join(base, "letsencrypt"),
		CustomDir:      filepath.Join(base, "ssl/domains"),
		AcmeDNSHook:    hook,
		Now:            func() time.Time { return now },
	}}

	s.write(filepath.Join(s.backup, "manifest.json"), `{"format":1,"hostname":"old.example.net"}`)

	return s
}

func (s *server) write(name, content string) {
	s.t.Helper()

	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		s.t.Fatal(err)
	}

	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *server) read(name string) string {
	s.t.Helper()

	content, err := os.ReadFile(name)
	if err != nil {
		s.t.Fatal(err)
	}

	return string(content)
}

// pair is a certificate for name that ends at expires, and its key.
func (s *server) pair(name string, expires time.Time) (chain, key string) {
	s.t.Helper()

	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		s.t.Fatal(err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: expires.AddDate(0, -3, 0), NotAfter: expires,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		s.t.Fatal(err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		s.t.Fatal(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

// lineage writes certbot's certificate name to the certbot folder dir, as
// certbot has it after version-1 renewals, and returns its chain.
func (s *server) lineage(dir, name string, version int, expires time.Time, settings string) string {
	s.t.Helper()

	chain, key := s.pair(strings.TrimPrefix(name, "rayxo-mail_"), expires)

	if err := os.MkdirAll(filepath.Join(dir, "live", name), 0o755); err != nil {
		s.t.Fatal(err)
	}

	for kind, content := range map[string]string{"cert": chain, "chain": chain, "fullchain": chain, "privkey": key} {
		file := fmt.Sprintf("%s%d.pem", kind, version)
		s.write(filepath.Join(dir, "archive", name, file), content)

		if version > 1 {
			s.write(filepath.Join(dir, "archive", name, kind+"1.pem"), "an older one")
		}

		if err := os.Symlink("../../archive/"+name+"/"+file, filepath.Join(dir, "live", name, kind+".pem")); err != nil {
			s.t.Fatal(err)
		}
	}

	live := "/etc/letsencrypt/live/" + name
	s.write(filepath.Join(dir, "renewal", name+".conf"), `# renew_before_expiry = 30 days
version = 2.9.0
archive_dir = /etc/letsencrypt/archive/`+name+`
cert = `+live+`/cert.pem
privkey = `+live+`/privkey.pem
chain = `+live+`/chain.pem
fullchain = `+live+`/fullchain.pem

# Options used in the renewal process
[renewalparams]
account = `+oldAccount+`
server = https://acme-v02.api.letsencrypt.org/directory
key_type = ecdsa
`+settings)

	return chain
}

func (s *server) account(dir, name string) {
	for _, file := range accountFiles {
		s.write(filepath.Join(dir, directory, name, file), "{}")
	}
}

func (s *server) old() string { return filepath.Join(s.backup, "letsencrypt") }

func (s *server) restore() Report {
	s.t.Helper()

	report, err := Restore(s.cfg, s.backup, "new.example.net")
	if err != nil {
		s.t.Fatal(err)
	}

	return report
}

func reasons(report Report) map[string]string {
	skipped := map[string]string{}
	for _, one := range report.Skipped {
		skipped[one.Name] = one.Reason
	}

	return skipped
}

const webroot = "authenticator = webroot\nwebroot_path = /var/www/rayxo-acme,\n[[webroot_map]]\nexample.com = /var/www/rayxo-acme\n"

func TestCertificatesComeBackTheWayCertbotKeepsThem(t *testing.T) {
	s := newServer(t)
	s.account(s.old(), oldAccount)
	chain := s.lineage(s.old(), "example.com", 3, now.AddDate(0, 1, 0), webroot)
	s.lineage(s.old(), "rayxo-mail_example.com", 1, now.AddDate(0, 1, 0), webroot)

	report := s.restore()

	if !slices.Equal(report.Restored, []string{"example.com", "rayxo-mail_example.com"}) || len(report.Skipped) > 0 || !report.LetsEncrypt {
		t.Fatalf("report = %+v", report)
	}

	live := filepath.Join(s.cfg.LetsEncryptDir, "live/example.com")

	if link, err := os.Readlink(filepath.Join(live, "fullchain.pem")); err != nil || link != "../../archive/example.com/fullchain1.pem" {
		t.Errorf("link = %q, %v", link, err)
	}

	if got := s.read(filepath.Join(live, "fullchain.pem")); got != chain {
		t.Error("not the certificate of the last renewal")
	}

	for file, want := range map[string]os.FileMode{
		"archive": 0o700, "live": 0o700, "archive/example.com/privkey1.pem": 0o600, "archive/example.com/fullchain1.pem": 0o644,
		"renewal/example.com.conf": 0o644, directory + "/" + oldAccount + "/private_key.json": 0o400,
	} {
		if info, err := os.Stat(filepath.Join(s.cfg.LetsEncryptDir, file)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want mode %v", file, info, err, want)
		}
	}

	dir := s.cfg.LetsEncryptDir
	want := `version = 2.9.0
archive_dir = ` + dir + `/archive/example.com
cert = ` + dir + `/live/example.com/cert.pem
privkey = ` + dir + `/live/example.com/privkey.pem
chain = ` + dir + `/live/example.com/chain.pem
fullchain = ` + dir + `/live/example.com/fullchain.pem
[renewalparams]
account = ` + oldAccount + `
server = https://acme-v02.api.letsencrypt.org/directory
key_type = ecdsa
` + webroot

	if got := s.read(filepath.Join(dir, "renewal/example.com.conf")); got != want {
		t.Errorf("renewal configuration:\n%s\nwant:\n%s", got, want)
	}
}

func TestCertbotNeverGetsASecondAccount(t *testing.T) {
	s := newServer(t)
	s.account(s.old(), oldAccount)
	s.account(s.cfg.LetsEncryptDir, newAccount)
	s.lineage(s.old(), "example.com", 1, now.AddDate(0, 1, 0), webroot)

	s.restore()

	if accounts := Accounts(filepath.Join(s.cfg.LetsEncryptDir, directory)); !slices.Equal(accounts, []string{newAccount}) {
		t.Errorf("accounts = %v", accounts)
	}

	conf := s.read(filepath.Join(s.cfg.LetsEncryptDir, "renewal/example.com.conf"))
	if !strings.Contains(conf, "account = "+newAccount+"\n") || strings.Contains(conf, oldAccount) {
		t.Errorf("renewed with another account:\n%s", conf)
	}
}

func TestACertificateWithoutItsAccountIsRenewedWithTheOneThisServerGets(t *testing.T) {
	s := newServer(t)
	s.lineage(s.old(), "example.com", 1, now.AddDate(0, 1, 0), webroot)

	if report := s.restore(); !slices.Equal(report.Restored, []string{"example.com"}) {
		t.Fatalf("report = %+v", report)
	}

	if conf := s.read(filepath.Join(s.cfg.LetsEncryptDir, "renewal/example.com.conf")); strings.Contains(conf, "account =") {
		t.Errorf("names an account certbot does not have:\n%s", conf)
	}
}

func TestWhatTheServerAlreadyHasStays(t *testing.T) {
	s := newServer(t)
	s.lineage(s.old(), "example.com", 1, now.AddDate(0, 1, 0), webroot)
	mine := s.lineage(s.cfg.LetsEncryptDir, "example.com", 1, now.AddDate(0, 2, 0), webroot)

	s.lineage(s.old(), "half.example", 1, now.AddDate(0, 1, 0), webroot)
	s.write(filepath.Join(s.cfg.LetsEncryptDir, "archive/half.example/cert1.pem"), "left behind")

	report := s.restore()

	if !slices.Equal(report.Kept, []string{"example.com"}) || reasons(report)["half.example"] != ReasonInTheWay {
		t.Fatalf("report = %+v", report)
	}

	if s.read(filepath.Join(s.cfg.LetsEncryptDir, "live/example.com/fullchain.pem")) != mine {
		t.Error("the server's certificate was replaced")
	}

	if s.read(filepath.Join(s.cfg.LetsEncryptDir, "archive/half.example/cert1.pem")) != "left behind" {
		t.Error("files of the server were removed")
	}
}

func TestCertificatesNginxCouldNotServeAreLeftOut(t *testing.T) {
	s := newServer(t)
	later := now.AddDate(0, 1, 0)

	s.lineage(s.old(), "expired.example", 1, now, webroot)
	s.lineage(s.old(), "old.example.net", 1, later, webroot)

	s.lineage(s.old(), "otherkey.example", 1, later, webroot)
	_, key := s.pair("otherkey.example", later)
	s.write(filepath.Join(s.old(), "archive/otherkey.example/privkey1.pem"), key)

	s.lineage(s.old(), "missing.example", 1, later, webroot)
	if err := os.Remove(filepath.Join(s.old(), "archive/missing.example/chain1.pem")); err != nil {
		t.Fatal(err)
	}

	s.lineage(s.old(), "good.example", 1, later, webroot)

	report := s.restore()

	want := map[string]string{
		"expired.example": ReasonExpired, "old.example.net": ReasonOldHostname,
		"otherkey.example": ReasonBroken, "missing.example": ReasonBroken,
	}

	if got := reasons(report); fmt.Sprint(got) != fmt.Sprint(want) || !slices.Equal(report.Restored, []string{"good.example"}) {
		t.Fatalf("report = %+v", report)
	}

	for _, dir := range []string{"live", "archive", "renewal"} {
		if entries, _ := os.ReadDir(filepath.Join(s.cfg.LetsEncryptDir, dir)); len(entries) != 1 {
			t.Errorf("%s holds %v", dir, entries)
		}
	}
}

func TestTheServersOwnNameComesBackWhenItIsTheSame(t *testing.T) {
	s := newServer(t)
	s.write(filepath.Join(s.backup, "manifest.json"), `{"hostname":"new.example.net"}`)
	s.lineage(s.old(), "new.example.net", 1, now.AddDate(0, 1, 0), webroot)

	if report := s.restore(); !slices.Equal(report.Restored, []string{"new.example.net"}) {
		t.Fatalf("report = %+v", report)
	}
}

func TestABackupCannotMakeCertbotRunItsCommandsOrReadOtherFiles(t *testing.T) {
	s := newServer(t)
	later := now.AddDate(0, 1, 0)

	s.lineage(s.old(), "example.com", 1, later, "authenticator = manual\npref_challs = dns-01,\nmanual_auth_hook = "+hook+
		" auth\nmanual_cleanup_hook = "+hook+" cleanup; id\npre_hook = id\nrenew_hook = id\ninstaller = nginx\nnginx_ctl = id\n[other]\nserver = x\n")

	secret := filepath.Join(t.TempDir(), "secret")
	s.write(secret, "secret")

	for name, link := range map[string]string{"outside.example": secret, "above.example": "../../archive/../../../../" + secret} {
		s.lineage(s.old(), name, 1, later, webroot)

		file := filepath.Join(s.old(), "live", name, "chain.pem")
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(link, file); err != nil {
			t.Fatal(err)
		}
	}

	// A file of the archive that is a link itself.
	s.lineage(s.old(), "linked.example", 1, later, webroot)
	if err := os.Remove(filepath.Join(s.old(), "archive/linked.example/chain1.pem")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(secret, filepath.Join(s.old(), "archive/linked.example/chain1.pem")); err != nil {
		t.Fatal(err)
	}

	s.write(filepath.Join(s.old(), "renewal/not a domain.conf"), "server = x\n")

	report := s.restore()

	if !slices.Equal(report.Restored, []string{"example.com"}) || len(report.Skipped) != 3 {
		t.Fatalf("report = %+v", report)
	}

	conf := s.read(filepath.Join(s.cfg.LetsEncryptDir, "renewal/example.com.conf"))

	if !strings.Contains(conf, "manual_auth_hook = "+hook+" auth\n") {
		t.Errorf("RAYXO's own hook is gone:\n%s", conf)
	}

	if strings.Contains(conf, "id") || strings.Contains(conf, "nginx") || strings.Contains(conf, "server = x") {
		t.Errorf("took over settings of the backup:\n%s", conf)
	}
}

func TestCertificatesCustomersBroughtComeBack(t *testing.T) {
	s := newServer(t)
	folder := filepath.Join(s.backup, "etc-rayxo/ssl/domains")

	chain, key := s.pair("brought.example", now.AddDate(10, 0, 0))
	s.write(filepath.Join(folder, "brought.example/fullchain.pem"), chain)
	s.write(filepath.Join(folder, "brought.example/privkey.pem"), key)

	chain, key = s.pair("expired.example", now)
	s.write(filepath.Join(folder, "expired.example/fullchain.pem"), chain)
	s.write(filepath.Join(folder, "expired.example/privkey.pem"), key)

	s.write(filepath.Join(folder, "nokey.example/fullchain.pem"), chain)

	report := s.restore()

	// The backup was made before it held certbot's folder.
	if report.LetsEncrypt || !slices.Equal(report.Restored, []string{"brought.example"}) ||
		fmt.Sprint(reasons(report)) != "map[expired.example:expired nokey.example:broken]" {
		t.Fatalf("report = %+v", report)
	}

	for file, want := range map[string]os.FileMode{"": 0o700, "privkey.pem": 0o600, "fullchain.pem": 0o644} {
		if info, err := os.Stat(filepath.Join(s.cfg.CustomDir, "brought.example", file)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%q: %v, %v, want mode %v", file, info, err, want)
		}
	}

	if again := s.restore(); !slices.Equal(again.Kept, []string{"brought.example"}) || len(again.Restored) > 0 {
		t.Errorf("second run = %+v", again)
	}
}

func TestTheReportIsALinePerCertificateLeftOut(t *testing.T) {
	var out bytes.Buffer

	write(&out, Report{Restored: []string{"a.example", "b.example"}, Kept: []string{"c.example"}, Skipped: []Skipped{{Name: "d.example", Reason: ReasonExpired}}})

	if want := "restored 2\nkept 1\nno-letsencrypt\nskipped d.example expired\n"; out.String() != want {
		t.Errorf("wrote %q, want %q", out.String(), want)
	}
}
