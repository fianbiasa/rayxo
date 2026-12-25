package crowdsec

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type server struct {
	*Manager
	base string
	// commands are the programs run, and answers what cscli says, by the
	// start of its arguments.
	commands  []string
	answers   map[string]string
	enabled   bool
	whitelist []string
	// installed is what the package brings.
	installed func()
}

func newServer(t *testing.T) *server {
	t.Helper()

	base := t.TempDir()
	s := &server{base: base, answers: map[string]string{
		"bouncers add": "0123456789abcdef0123456789abcdef\n",
		"decisions list --origin CAPI --limit 0 -o raw": "id,source,ip\n1,CAPI,Ip:192.0.2.1\n2,CAPI,Ip:192.0.2.2\n",
		"decisions list --limit 200 -o json":            "null",
	}}

	program := filepath.Join(base, "cscli")
	s.installed = func() {
		s.write(t, "cscli", "")
		s.write(t, "etc/local_api_credentials.yaml", "url: x\nlogin: y\npassword: z\n")
		s.write(t, "etc/online_api_credentials.yaml", "url: x\nlogin: y\npassword: z\n")
		s.write(t, "share/path_traversal.txt", "../\n")
	}

	s.Manager = New(Config{
		Dir: filepath.Join(base, "etc"), DataDir: filepath.Join(base, "data"), SharedDir: filepath.Join(base, "share"),
		UnitDir: filepath.Join(base, "systemd"), Program: program,
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			line := strings.Join(args, " ")
			s.commands = append(s.commands, filepath.Base(name)+" "+line)

			switch {
			case strings.HasPrefix(line, "is-enabled"):
				if !s.enabled {
					return nil, errors.New("disabled")
				}
			case strings.HasPrefix(line, "enable "):
				s.enabled = true
			case strings.HasPrefix(line, "disable "):
				s.enabled = false
			}

			for start, answer := range s.answers {
				if name == program && strings.HasPrefix(line, start) {
					return []byte(answer), nil
				}
			}

			return nil, nil
		},
		Install: func(_ context.Context, _ io.Writer, packages ...string) error {
			s.commands = append(s.commands, "install "+strings.Join(packages, " "))
			s.installed()

			return nil
		},
		Whitelist:    func() ([]string, error) { return s.whitelist, nil },
		OwnAddresses: func() ([]string, error) { return []string{"203.0.113.5", "2001:db8::5"}, nil },
		Pause:        func(context.Context, time.Duration) {},
		Now:          func() time.Time { return time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC) },
	})

	return s
}

func (s *server) write(t *testing.T, name, content string) {
	t.Helper()

	path := filepath.Join(s.base, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
		t.Fatal(err)
	}
}

func (s *server) read(t *testing.T, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(s.base, name))
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}

func (s *server) enable(t *testing.T) {
	t.Helper()

	if err := s.Enable(t.Context(), io.Discard); err != nil {
		t.Fatalf("Enable: %v", err)
	}
}

func TestEnableSetsEverythingUpBeforeItStarts(t *testing.T) {
	s := newServer(t)

	// The package's scripts register with the address they find.
	arrive := s.installed
	s.installed = func() {
		if !strings.Contains(s.read(t, "etc/config.yaml.local"), "listen_uri: 127.0.0.1:983\n") {
			t.Error("the package came before its settings")
		}
		if info, err := os.Stat(s.cfg.Dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("accounts can read the keys the package writes: %v, %v", info.Mode(), err)
		}
		if !strings.Contains(s.read(t, "etc/bouncers/crowdsec-firewall-bouncer.yaml.local"), "api_key: pending\n") {
			t.Error("the package would write a file of its own for the firewall")
		}
		for _, name := range []string{"acquis.yaml", "profiles.yaml"} {
			if _, err := os.Stat(filepath.Join(s.cfg.Dir, "rayxo", name)); err != nil {
				t.Errorf("the settings name a file that is not there yet: %v", err)
			}
		}
		arrive()
	}

	s.enable(t)

	bouncer := s.read(t, "etc/bouncers/crowdsec-firewall-bouncer.yaml.local")
	if !strings.Contains(bouncer, "api_key: 0123456789abcdef0123456789abcdef\n") || !strings.Contains(bouncer, "api_url: http://127.0.0.1:983/\n") {
		t.Errorf("bouncer settings:\n%s", bouncer)
	}
	if info, err := os.Stat(s.bouncerPath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key can be read by others: %v, %v", info, err)
	}
	if s.read(t, "data/http_path_traversal.txt") != "../\n" {
		t.Error("the list the package names wrongly is missing")
	}

	engine := slices.Index(s.commands, "systemctl restart crowdsec.service")
	firewall := slices.Index(s.commands, "systemctl restart crowdsec-firewall-bouncer.service")
	if engine < 0 || firewall < engine {
		t.Errorf("commands %q", s.commands)
	}

	status, err := s.Status(t.Context())
	if err != nil || !status.Enabled || !status.Running || status.Shared != 2 || len(status.Blocked) != 0 {
		t.Errorf("status %+v, %v", status, err)
	}
}

func TestSomeoneElsesCrowdSecIsLeftAlone(t *testing.T) {
	s := newServer(t)
	s.write(t, "cscli", "")
	s.write(t, "etc/config.yaml.local", "api: {}\n")
	s.enabled = true

	if err := s.Enable(t.Context(), io.Discard); !errors.Is(err, ErrForeign) {
		t.Errorf("got %v, want ErrForeign", err)
	}
	if s.read(t, "etc/config.yaml.local") != "api: {}\n" {
		t.Error("the settings of someone else were changed")
	}
	if status, err := s.Status(t.Context()); err != nil || status.Enabled {
		t.Errorf("status %+v, %v", status, err)
	}
}

func TestAServerThatDoesNotTakePartIsNotRegistered(t *testing.T) {
	s := newServer(t)
	arrive := s.installed
	s.installed = func() {
		arrive()
		s.write(t, "etc/online_api_credentials.yaml", "# no thanks\n")
	}
	s.enable(t)

	if slices.Contains(s.commands, "cscli capi register") {
		t.Error("registered against the administrator's will")
	}
}

func TestAnInstallationThatStoppedHalfWayIsFinished(t *testing.T) {
	s := newServer(t)
	s.enable(t)

	for _, command := range s.commands {
		if strings.Contains(command, "machines add") || strings.Contains(command, "capi register") {
			t.Errorf("registered twice: %s", command)
		}
	}

	arrive := s.installed
	s.installed = func() {
		arrive()
		s.write(t, "etc/local_api_credentials.yaml", "")
		s.write(t, "etc/online_api_credentials.yaml", "")
	}
	s.enable(t)

	for _, want := range []string{"cscli machines add --auto --file " + filepath.Join(s.cfg.Dir, "local_api_credentials.yaml"), "cscli capi register"} {
		if !slices.Contains(s.commands, want) {
			t.Errorf("no %q in %q", want, s.commands)
		}
	}
}

func TestTrustedAddressesAreNeverBlocked(t *testing.T) {
	s := newServer(t)
	s.whitelist = []string{"198.51.100.0/24", "192.0.2.9", "2001:db8:1::/48"}
	s.enable(t)

	firewall, rule := s.read(t, "etc/rayxo/firewall.nft"), s.read(t, "etc/parsers/s02-enrich/rayxo-whitelist.yaml")

	for _, address := range []string{"127.0.0.0/8", "::1/128", "203.0.113.5/32", "2001:db8::5/128", "198.51.100.0/24", "192.0.2.9/32", "2001:db8:1::/48", "162.158.0.0/15", "2606:4700::/32"} {
		if !strings.Contains(firewall, address) || !strings.Contains(rule, "    - \""+address+"\"\n") {
			t.Errorf("%s can be blocked", address)
		}
	}

	for line := range strings.Lines(firewall) {
		if v4 := strings.HasPrefix(line, "add element ip "); v4 && strings.Contains(line, "::") {
			t.Errorf("an IPv6 address among those of IPv4: %s", line)
		}
	}

	trusted := strings.Index(firewall, "ip saddr @trusted accept")
	if drop := strings.Index(firewall, "@crowdsec-blacklists counter drop"); trusted < 0 || drop < trusted {
		t.Error("blocked addresses are looked at before trusted ones")
	}
}

// Two lists of the same addresses: the installer keeps them from fail2ban.
func TestCloudflareRangesAreThoseOfTheInstaller(t *testing.T) {
	setup, err := os.ReadFile("../../../installer/setup.sh")
	if err != nil {
		t.Fatal(err)
	}

	match := regexp.MustCompile(`(?s)CLOUDFLARE_RANGES=\((.*?)\)`).FindSubmatch(setup)
	if match == nil {
		t.Fatal("setup.sh has no CLOUDFLARE_RANGES")
	}

	if installer := strings.Fields(string(match[1])); !slices.Equal(installer, cloudflareRanges) {
		t.Errorf("setup.sh has %v, this package %v", installer, cloudflareRanges)
	}
}

func TestAScenarioAVisitorCanTripBlocksNobody(t *testing.T) {
	rules := profiles()

	if !strings.Contains(rules, `!(Alert.GetScenario() in ["crowdsecurity/http-probing", `) || strings.Contains(rules, "ssh-bf") {
		t.Errorf("profiles:\n%s", rules)
	}
	// In CrowdSec's simulation mode their decisions hide real ones.
	if strings.Contains(engineConfig, "simulation") {
		t.Error("the simulation mode is used")
	}
}

func TestAChangedWhitelistTakesEffectAtOnce(t *testing.T) {
	s := newServer(t)

	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.cfg.Dir); !os.IsNotExist(err) {
		t.Error("files were written on a server without CrowdSec")
	}

	s.enable(t)
	s.commands = nil

	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, command := range s.commands {
		if strings.Contains(command, "restart") || strings.HasPrefix(command, "nft") {
			t.Errorf("nothing changed, yet: %s", command)
		}
	}

	if err := os.Chmod(s.cfg.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s.whitelist = []string{"192.0.2.9"}
	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(s.cfg.Dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the keys were left readable: %v, %v", info.Mode(), err)
	}
	for _, want := range []string{"nft -f " + s.firewallPath(), "systemctl try-restart crowdsec.service"} {
		if !slices.Contains(s.commands, want) {
			t.Errorf("no %q in %q", want, s.commands)
		}
	}
	if slices.Contains(s.commands, "systemctl try-restart crowdsec-firewall-bouncer.service") {
		t.Error("the firewall was emptied for a new whitelist")
	}
}

func TestBlocksAreListedOncePerAddress(t *testing.T) {
	s := newServer(t)
	s.enable(t)
	s.answers["decisions list --limit 200 -o json"] = `[
		{"decisions": [{"duration": "1h0m0.5s", "origin": "crowdsec", "scenario": "crowdsecurity/ssh-bf", "type": "ban", "value": "192.0.2.7"}]},
		{"decisions": [{"duration": "3h0m0s", "origin": "crowdsec", "scenario": "crowdsecurity/ssh-slow-bf", "type": "ban", "value": "192.0.2.7"}]},
		{"decisions": [{"duration": "-5s", "origin": "crowdsec", "scenario": "crowdsecurity/ssh-bf", "type": "ban", "value": "192.0.2.8"}]},
		{"decisions": [{"duration": "9h", "origin": "CAPI", "scenario": "ssh:bruteforce", "type": "ban", "value": "192.0.2.9"}]},
		{"decisions": null}
	]`

	status, err := s.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := Block{Address: "192.0.2.7", Scenario: "crowdsecurity/ssh-slow-bf", Until: time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)}
	if !slices.Equal(status.Blocked, []Block{want}) {
		t.Errorf("blocked %+v, want %+v", status.Blocked, want)
	}
}

func TestUnblock(t *testing.T) {
	s := newServer(t)

	if err := s.Unblock(t.Context(), "192.0.2.7"); err != nil || len(s.commands) != 0 {
		t.Errorf("without CrowdSec: %v, %q", err, s.commands)
	}

	s.enable(t)

	if err := s.Unblock(t.Context(), "192.0.2.7"); err != nil || !slices.Contains(s.commands, "cscli decisions delete --ip 192.0.2.7") {
		t.Errorf("%v, %q", err, s.commands)
	}
	for _, address := range []string{"", "--all", "192.0.2.0/24", "192.0.2.007"} {
		if err := s.Unblock(t.Context(), address); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
}
