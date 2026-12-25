// Package crowdsec runs CrowdSec next to fail2ban. It blocks the addresses on
// the blocklist its users share, before they try anything here, and those it
// sees attacking SSH or a website of this server.
//
// The two packages come from the distribution and are installed when an
// administrator turns CrowdSec on, as that registers the server with
// CrowdSec's Central API. crowdsec reads the logs and holds the decisions;
// crowdsec-firewall-bouncer copies them into a set of an nftables table of
// this package's own, apart from RAYXO's firewall and fail2ban's.
//
// Four things differ from the packages' defaults, as they would harm a
// hosting server:
//
//   - The local API listens on port 983 instead of 8080, where Apache is. An
//     account cannot take a port below 1024 while CrowdSec is down and hand
//     the firewall a blocklist of its own.
//   - Rules a normal visitor can trip, such as a website with many missing
//     pages, block nobody. Behind the shared address of a mobile network, one
//     such visitor would block thousands.
//   - Cloudflare's proxy, the server itself and the whitelist of the
//     brute-force protection are never blocked: websites behind Cloudflare
//     are all visited from Cloudflare's addresses.
//   - Only root can open /etc/crowdsec. The packages leave the keys in it
//     readable, with which an account could have any address blocked.
package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"rayxo/agent/internal/runner"
)

const (
	systemctlProgram = "/usr/bin/systemctl"
	cscliProgram     = "/usr/bin/cscli"
	nftProgram       = "/usr/sbin/nft"

	engineService  = "crowdsec.service"
	bouncerService = "crowdsec-firewall-bouncer.service"

	// bouncerName is how the firewall bouncer is known to the local API.
	bouncerName = "rayxo-firewall"

	apiAddress = "127.0.0.1:983"

	// maxBlocked is how many of its own blocks Status returns.
	maxBlocked = 200

	marker = "# Written by rayxod; changes are overwritten.\n"
)

// Packages are the distribution's packages CrowdSec consists of.
var Packages = []string{"crowdsec", "crowdsec-firewall-bouncer"}

// cloudflareRanges are the addresses Cloudflare's proxy reaches websites from
// (https://www.cloudflare.com/ips/), as in setup.sh.
var cloudflareRanges = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

// harmless are the scenarios that see an attack in what a normal visitor, a
// search engine or a website with a mistake in it can do as well. They may
// tell, but not block. CrowdSec's own way for that, its simulation mode, does
// not do: of all decisions about one address the firewall only gets the one
// that lasts longest, and when that is a simulated one, the address stays
// open whatever else it did.
var harmless = []string{
	"crowdsecurity/http-probing",
	"crowdsecurity/http-crawl-non_statics",
	"crowdsecurity/http-bad-user-agent",
	"crowdsecurity/http-generic-bf",
	"LePresidente/http-generic-401-bf",
	"crowdsecurity/nginx-req-limit-exceeded",
}

const engineConfig = marker + `# The local API moves away from port 8080, where Apache listens.
db_config:
  use_wal: true
crowdsec_service:
  acquisition_path: /etc/crowdsec/rayxo/acquis.yaml
  acquisition_dir: /etc/crowdsec/rayxo/acquis.d
api:
  server:
    listen_uri: ` + apiAddress + `
    profiles_path: /etc/crowdsec/rayxo/profiles.yaml
prometheus:
  enabled: false
`

// acquisition is what CrowdSec reads: failed SSH sign-ins and the visits of
// every website. An account must not be able to write an attack by someone
// else into them, as that would block whoever it likes. The logs of the
// websites are root's. To the journal every user can write under any name
// (logger -t sshd), and from a program of any name, so the lines of SSH are
// told by its unit and user, which the journal fills in itself. fail2ban
// looks after mail, FTP and the panel.
const acquisition = marker + `source: journalctl
journalctl_filter:
  - "_SYSTEMD_UNIT=ssh.service"
  - "_UID=0"
labels:
  type: syslog
---
source: file
filenames:
  - /var/log/rayxo/domains/*.access.log
force_inotify: true
labels:
  type: nginx
`

const engineDropIn = marker + `[Service]
Restart=on-failure
RestartSec=30
`

// bouncerDropIn has the table loaded before the bouncer fills its sets, and
// gone once it stops, so nothing stays blocked without it.
const bouncerDropIn = marker + `[Service]
ExecStartPre=` + nftProgram + ` -f /etc/crowdsec/rayxo/firewall.nft
ExecStopPost=-` + nftProgram + ` delete table ip rayxo_crowdsec
ExecStopPost=-` + nftProgram + ` delete table ip6 rayxo_crowdsec6
Restart=on-failure
RestartSec=30
`

// ErrForeign means CrowdSec was set up on this server by someone else.
var ErrForeign = errors.New("CrowdSec is already set up on this server, not by RAYXO; remove its packages first or keep managing it yourself")

// Config sets where the manager keeps files and how it runs programs.
type Config struct {
	Dir     string // /etc/crowdsec
	DataDir string // /var/lib/crowdsec/data
	// SharedDir holds the data files of the package.
	SharedDir string // /usr/share/crowdsec/data
	UnitDir   string // /etc/systemd/system
	Program   string // /usr/bin/cscli
	// Run runs a program and returns its standard output.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Install installs packages that are missing, without starting them.
	Install func(ctx context.Context, out io.Writer, packages ...string) error
	// Whitelist returns the addresses the brute-force protection never
	// blocks, and OwnAddresses those of the server.
	Whitelist    func() ([]string, error)
	OwnAddresses func() ([]string, error)
	// Pause waits between two looks at a service that starts.
	Pause func(ctx context.Context, wait time.Duration)
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// DefaultConfig is the configuration for the real server.
func DefaultConfig(
	install func(ctx context.Context, out io.Writer, packages ...string) error,
	whitelist func() ([]string, error),
) Config {
	return Config{
		Dir:       "/etc/crowdsec",
		DataDir:   "/var/lib/crowdsec/data",
		SharedDir: "/usr/share/crowdsec/data",
		UnitDir:   "/etc/systemd/system",
		Program:   cscliProgram,
		Run: func(ctx context.Context, program string, args ...string) ([]byte, error) {
			// cscli tells what it does on standard error.
			return runner.RunInput(ctx, nil, program, args...)
		},
		Install:      install,
		Whitelist:    whitelist,
		OwnAddresses: ownAddresses,
		Pause: func(ctx context.Context, wait time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		},
	}
}

// Manager turns CrowdSec on and off and shows what it blocks.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &Manager{cfg: cfg}
}

// Block is an address CrowdSec blocked because of what it did here.
type Block struct {
	Address string `json:"address"`
	// Scenario names what it did, such as crowdsecurity/ssh-bf.
	Scenario string    `json:"scenario"`
	Until    time.Time `json:"until"`
}

// Status is what the panel shows.
type Status struct {
	Enabled bool `json:"enabled"`
	// Running tells whether both services run.
	Running bool `json:"running"`
	// Shared counts the blocked addresses of the shared blocklist; -1 when
	// not known.
	Shared  int     `json:"shared"`
	Blocked []Block `json:"blocked"`
}

// Enabled reports whether CrowdSec is on.
func (m *Manager) Enabled(ctx context.Context) bool {
	if _, err := os.Stat(m.cfg.Program); err != nil {
		return false
	}

	_, err := m.cfg.Run(ctx, systemctlProgram, "is-enabled", "--quiet", engineService)

	return err == nil && m.ours()
}

// Status reports whether CrowdSec is on and what it blocks.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	status := Status{Shared: -1, Blocked: []Block{}}

	if !m.Enabled(ctx) {
		return status, nil
	}

	status.Enabled = true
	status.Running = m.active(ctx, engineService) && m.active(ctx, bouncerService)

	if !status.Running {
		return status, nil
	}

	status.Shared = m.shared(ctx)

	out, err := m.cscli(ctx, "decisions", "list", "--limit", fmt.Sprint(maxBlocked), "-o", "json")
	if err != nil {
		return Status{}, err
	}

	if status.Blocked, err = m.parseBlocks(out); err != nil {
		return Status{}, err
	}

	return status, nil
}

// Enable installs CrowdSec when it is missing, sets it up and starts it. It
// takes minutes, so it runs in a job of its own; out is its log.
func (m *Manager) Enable(ctx context.Context, out io.Writer) error {
	if _, err := os.Stat(m.cfg.Program); err == nil && !m.ours() {
		return ErrForeign
	}

	if err := m.keepPrivate(); err != nil {
		return err
	}

	// Before the packages come: their scripts register the programs with
	// the address given here, which reads the files the settings name, and
	// would write a file of their own for the bouncer.
	if err := m.writeFile(filepath.Join(m.cfg.Dir, "config.yaml.local"), engineConfig, 0o644); err != nil {
		return err
	}

	if _, err := m.writeRules(); err != nil {
		return err
	}

	if key, _ := m.bouncerKey(); key == "" {
		if err := m.writeFile(m.bouncerPath(), bouncerConfig("pending"), 0o600); err != nil {
			return err
		}
	}

	step(out, "Installing CrowdSec")

	if err := m.cfg.Install(ctx, out, Packages...); err != nil {
		return err
	}

	step(out, "Setting CrowdSec up")

	// Again, for what the package itself brings.
	if _, err := m.writeRules(); err != nil {
		return err
	}

	if err := m.registerLocal(ctx); err != nil {
		return err
	}

	if err := m.registerCentral(ctx, out); err != nil {
		return err
	}

	if err := m.registerBouncer(ctx); err != nil {
		return err
	}

	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}

	step(out, "Starting CrowdSec")

	if err := m.systemctl(ctx, "enable", engineService, bouncerService); err != nil {
		return err
	}

	// A restart, as it may still run with the settings of before.
	if err := m.systemctl(ctx, "restart", engineService); err != nil {
		return err
	}

	m.awaitBlocklist(ctx, out)

	if err := m.systemctl(ctx, "restart", bouncerService); err != nil {
		return err
	}

	step(out, "CrowdSec is on")

	return nil
}

// Disable stops CrowdSec and lifts everything it blocks. The packages and the
// registration stay, for when it is turned on again.
func (m *Manager) Disable(ctx context.Context) error {
	if !m.Enabled(ctx) {
		return nil
	}

	return m.systemctl(ctx, "disable", "--now", bouncerService, engineService)
}

// Unblock lifts the blocks of one address, whoever reported it. An address on
// the shared blocklist can come back with its next update; the whitelist
// keeps it out for good.
func (m *Manager) Unblock(ctx context.Context, address string) error {
	parsed, err := netip.ParseAddr(address)
	if err != nil || parsed.String() != address || parsed.Zone() != "" {
		return fmt.Errorf("%q is not an IP address", address)
	}

	if !m.Enabled(ctx) || !m.active(ctx, engineService) {
		return nil
	}

	_, err = m.cscli(ctx, "decisions", "delete", "--ip", address)

	return err
}

// Refresh brings the files up to what this agent writes and to the whitelist
// and the server's addresses of now, while CrowdSec is on. What changed takes
// effect at once.
func (m *Manager) Refresh(ctx context.Context) error {
	if !m.Enabled(ctx) {
		return nil
	}

	if err := m.keepPrivate(); err != nil {
		return err
	}

	changed, err := m.writeRules()
	if err != nil {
		return err
	}

	path := filepath.Join(m.cfg.Dir, "config.yaml.local")
	if !sameContent(path, engineConfig) {
		if err := m.writeFile(path, engineConfig, 0o644); err != nil {
			return err
		}

		changed.engine = true
	}

	if key, err := m.bouncerKey(); err == nil && key != "" && !sameContent(m.bouncerPath(), bouncerConfig(key)) {
		if err := m.writeFile(m.bouncerPath(), bouncerConfig(key), 0o600); err != nil {
			return err
		}

		changed.bouncer = true
	}

	if changed.units {
		if err := m.systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}

	if changed.firewall && !changed.bouncer && m.active(ctx, bouncerService) {
		if _, err := m.cfg.Run(ctx, nftProgram, "-f", m.firewallPath()); err != nil {
			return fmt.Errorf("load the addresses CrowdSec never blocks: %w", err)
		}
	}

	if changed.engine {
		if err := m.systemctl(ctx, "try-restart", engineService); err != nil {
			return err
		}
	}

	if changed.bouncer {
		return m.systemctl(ctx, "try-restart", bouncerService)
	}

	return nil
}

// ours reports whether RAYXO set CrowdSec up here.
func (m *Manager) ours() bool {
	content, err := os.ReadFile(filepath.Join(m.cfg.Dir, "config.yaml.local"))

	return err == nil && strings.HasPrefix(string(content), marker)
}

// changes tells which part of CrowdSec has to notice a changed file.
type changes struct{ engine, bouncer, firewall, units bool }

// writeRules writes everything that says what is read and what is blocked.
func (m *Manager) writeRules() (changes, error) {
	var changed changes

	trusted, err := m.trusted()
	if err != nil {
		return changed, err
	}

	if err := os.MkdirAll(filepath.Join(m.cfg.Dir, "rayxo", "acquis.d"), 0o755); err != nil {
		return changed, err
	}

	for _, file := range []struct {
		path, content string
		changed       *bool
	}{
		{filepath.Join(m.cfg.Dir, "rayxo", "acquis.yaml"), acquisition, &changed.engine},
		{filepath.Join(m.cfg.Dir, "rayxo", "profiles.yaml"), profiles(), &changed.engine},
		{filepath.Join(m.cfg.Dir, "parsers", "s02-enrich", "rayxo-whitelist.yaml"), whitelistRule(trusted), &changed.engine},
		{m.firewallPath(), firewallRules(trusted), &changed.firewall},
		{filepath.Join(m.cfg.UnitDir, engineService+".d", "rayxo.conf"), engineDropIn, &changed.units},
		{filepath.Join(m.cfg.UnitDir, bouncerService+".d", "rayxo.conf"), bouncerDropIn, &changed.units},
	} {
		if sameContent(file.path, file.content) {
			continue
		}

		if err := m.writeFile(file.path, file.content, 0o644); err != nil {
			return changed, err
		}

		*file.changed = true
	}

	// The package calls this list by another name than the rule that reads
	// it, which then finds nothing and fills the log with errors.
	list, err := os.ReadFile(filepath.Join(m.cfg.SharedDir, "path_traversal.txt"))
	if err != nil {
		return changed, nil
	}

	if path := filepath.Join(m.cfg.DataDir, "http_path_traversal.txt"); !sameContent(path, string(list)) {
		if err := m.writeFile(path, string(list), 0o644); err != nil {
			return changed, err
		}

		changed.engine = true
	}

	return changed, nil
}

// trusted lists the addresses and ranges that are never blocked.
func (m *Manager) trusted() ([]netip.Prefix, error) {
	whitelist, err := m.cfg.Whitelist()
	if err != nil {
		return nil, fmt.Errorf("read the whitelist: %w", err)
	}

	own, err := m.cfg.OwnAddresses()
	if err != nil {
		return nil, fmt.Errorf("read the server's addresses: %w", err)
	}

	trusted := []netip.Prefix{}
	seen := map[netip.Prefix]bool{}

	for _, list := range [][]string{{"127.0.0.0/8", "::1"}, own, whitelist, cloudflareRanges} {
		for _, entry := range list {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				address, err := netip.ParseAddr(entry)
				if err != nil {
					return nil, fmt.Errorf("%q is not an IP address or range", entry)
				}

				prefix = netip.PrefixFrom(address, address.BitLen())
			}

			if prefix = prefix.Masked(); !seen[prefix] {
				seen[prefix] = true
				trusted = append(trusted, prefix)
			}
		}
	}

	return trusted, nil
}

// ownAddresses lists the addresses of the server's network interfaces. A
// website that calls itself, as WordPress does, visits from one of them.
func ownAddresses() ([]string, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}

	own := []string{}

	for _, address := range addresses {
		network, ok := address.(*net.IPNet)
		if ok && network.IP.IsGlobalUnicast() {
			own = append(own, network.IP.String())
		}
	}

	return own, nil
}

// profiles is what follows when CrowdSec sees an attack: four hours without
// access, as in the package's own profile.
func profiles() string {
	return marker + `name: rayxo
filters:
  - Alert.Remediation == true && Alert.GetScope() == "Ip" && !(Alert.GetScenario() in ["` + strings.Join(harmless, `", "`) + `"])
decisions:
  - type: ban
    duration: 4h
on_success: break
`
}

// whitelistRule has CrowdSec overlook what trusted addresses do.
func whitelistRule(trusted []netip.Prefix) string {
	rule := marker + `name: rayxo/whitelist
description: "The server itself, the whitelist of the panel and Cloudflare's proxy"
whitelist:
  reason: "trusted by RAYXO"
  cidr:
`
	for _, prefix := range trusted {
		rule += "    - \"" + prefix.String() + "\"\n"
	}

	return rule
}

// firewallRules is the table whose sets the bouncer fills. Loading it again
// replaces the trusted addresses and leaves the blocked ones alone. The names
// of the two tables differ because the bouncer mixes up tables of one name.
// Replies are let through, or the server could not reach a blocked address
// itself, such as a mail server.
func firewallRules(trusted []netip.Prefix) string {
	var v4, v6 []string

	for _, prefix := range trusted {
		if prefix.Addr().Is4() {
			v4 = append(v4, prefix.String())
		} else {
			v6 = append(v6, prefix.String())
		}
	}

	rules := marker

	for _, family := range []struct{ name, table, kind, set, match, trusted string }{
		{"ip", "rayxo_crowdsec", "ipv4_addr", "crowdsec-blacklists", "ip saddr", strings.Join(v4, ", ")},
		{"ip6", "rayxo_crowdsec6", "ipv6_addr", "crowdsec6-blacklists", "ip6 saddr", strings.Join(v6, ", ")},
	} {
		table := family.name + " " + family.table

		rules += `
table ` + table + ` {
	set trusted { type ` + family.kind + `; flags interval; auto-merge; }
	set ` + family.set + ` { type ` + family.kind + `; flags timeout; }
	chain input { type filter hook input priority filter - 10; policy accept; }
}
flush set ` + table + ` trusted
flush chain ` + table + ` input
add element ` + table + ` trusted { ` + family.trusted + ` }
add rule ` + table + ` input ` + family.match + ` @trusted accept
add rule ` + table + ` input ct direction reply accept
add rule ` + table + ` input ` + family.match + ` @` + family.set + ` counter drop
`
	}

	return rules
}

func bouncerConfig(key string) string {
	return marker + `mode: nftables
api_url: http://` + apiAddress + `/
api_key: ` + key + `
prometheus:
  enabled: false
nftables:
  ipv4:
    enabled: true
    set-only: true
    table: rayxo_crowdsec
    chain: input
  ipv6:
    enabled: true
    set-only: true
    table: rayxo_crowdsec6
    chain: input
`
}

func (m *Manager) bouncerPath() string {
	return filepath.Join(m.cfg.Dir, "bouncers", "crowdsec-firewall-bouncer.yaml.local")
}

func (m *Manager) firewallPath() string { return filepath.Join(m.cfg.Dir, "rayxo", "firewall.nft") }

var keyPattern = regexp.MustCompile(`(?m)^api_key: ([0-9A-Za-z+/=]{16,128})$`)

// bouncerKey is the key the bouncer signs in to the local API with, or "".
func (m *Manager) bouncerKey() (string, error) {
	content, err := os.ReadFile(m.bouncerPath())
	if err != nil {
		return "", err
	}

	if match := keyPattern.FindSubmatch(content); match != nil {
		return string(match[1]), nil
	}

	return "", nil
}

// registerBouncer gives the bouncer a new key. The local API only keeps a
// hash of keys, so it cannot tell whether one from before still fits.
func (m *Manager) registerBouncer(ctx context.Context) error {
	// Fails when there is none yet.
	_, _ = m.cscli(ctx, "bouncers", "delete", bouncerName)

	out, err := m.cscli(ctx, "bouncers", "add", bouncerName, "-o", "raw")
	if err != nil {
		return fmt.Errorf("register the firewall with CrowdSec: %w", err)
	}

	config := bouncerConfig(strings.TrimSpace(string(out)))
	if !keyPattern.MatchString(config) {
		return errors.New("CrowdSec gave no key for the firewall")
	}

	return m.writeFile(m.bouncerPath(), config, 0o600)
}

// keepPrivate keeps the accounts out of the folder with the settings and the
// keys. It goes by the folder, as the packages write files of their own there.
func (m *Manager) keepPrivate() error {
	if err := os.MkdirAll(m.cfg.Dir, 0o700); err != nil {
		return err
	}

	return os.Chmod(m.cfg.Dir, 0o700)
}

// registerLocal signs crowdsec in to its own local API, if the package has
// not done so. The package leaves an empty file behind when its installation
// stops half way, and takes that for a registration the next time.
func (m *Manager) registerLocal(ctx context.Context) error {
	path := filepath.Join(m.cfg.Dir, "local_api_credentials.yaml")

	if content, err := os.ReadFile(path); err == nil && bytes.Contains(content, []byte("login:")) {
		return nil
	}

	if _, err := m.cscli(ctx, "machines", "add", "--auto", "--file", path); err != nil {
		return fmt.Errorf("register CrowdSec with itself: %w", err)
	}

	return nil
}

// registerCentral signs the server up for the shared blocklist, if the
// package has not done so. A file that only holds a comment is the
// distribution's way of saying that this server does not take part.
func (m *Manager) registerCentral(ctx context.Context, out io.Writer) error {
	content, err := os.ReadFile(filepath.Join(m.cfg.Dir, "online_api_credentials.yaml"))
	if err == nil && len(bytes.TrimSpace(content)) > 0 {
		if !bytes.Contains(content, []byte("login:")) {
			note(out, "This server does not take part in the shared blocklist")
		}

		return nil
	}

	if _, err := m.cscli(ctx, "capi", "register"); err != nil {
		return fmt.Errorf("register with CrowdSec: %w", err)
	}

	return nil
}

// awaitBlocklist waits until the shared blocklist is in. The first request
// right after the registration often brings an empty one, and the next would
// only follow two hours later; a restart asks again.
func (m *Manager) awaitBlocklist(ctx context.Context, out io.Writer) {
	content, _ := os.ReadFile(filepath.Join(m.cfg.Dir, "online_api_credentials.yaml"))
	if !bytes.Contains(content, []byte("login:")) {
		return
	}

	for attempt := range 24 {
		if count := m.shared(ctx); count > 0 {
			note(out, "%d addresses of the shared blocklist are blocked", count)

			return
		}

		if attempt == 7 || attempt == 15 {
			_ = m.systemctl(ctx, "restart", engineService)
		}

		m.cfg.Pause(ctx, 3*time.Second)
	}

	note(out, "The shared blocklist has not arrived yet; CrowdSec asks for it again every two hours")
}

// shared counts the addresses of the shared blocklist; -1 when that fails.
func (m *Manager) shared(ctx context.Context) int {
	out, err := m.cscli(ctx, "decisions", "list", "--origin", "CAPI", "--limit", "0", "-o", "raw")
	if err != nil {
		return -1
	}

	// The first line names the columns.
	return max(bytes.Count(out, []byte("\n"))-1, 0)
}

// parseBlocks reads the decisions in the alerts cscli lists as JSON; null
// when there are none.
func (m *Manager) parseBlocks(out []byte) ([]Block, error) {
	var alerts []struct {
		Decisions []struct {
			Duration string `json:"duration"`
			Origin   string `json:"origin"`
			Scenario string `json:"scenario"`
			Type     string `json:"type"`
			Value    string `json:"value"`
		} `json:"decisions"`
	}

	if err := json.Unmarshal(out, &alerts); err != nil {
		return nil, fmt.Errorf("read CrowdSec's decisions: %w", err)
	}

	blocks := []Block{}
	index := map[string]int{}

	for _, alert := range alerts {
		for _, decision := range alert.Decisions {
			left, err := time.ParseDuration(decision.Duration)
			if err != nil || left <= 0 || decision.Type != "ban" || decision.Origin == "CAPI" {
				continue
			}

			block := Block{Address: decision.Value, Scenario: decision.Scenario, Until: m.cfg.Now().Add(left).UTC().Truncate(time.Second)}

			// One address may be blocked for several things: the longest
			// block is the one that counts.
			if at, known := index[block.Address]; known {
				if block.Until.After(blocks[at].Until) {
					blocks[at] = block
				}

				continue
			}

			index[block.Address] = len(blocks)
			blocks = append(blocks, block)
		}
	}

	return blocks, nil
}

func (m *Manager) cscli(ctx context.Context, args ...string) ([]byte, error) {
	return m.cfg.Run(ctx, m.cfg.Program, args...)
}

func (m *Manager) active(ctx context.Context, unit string) bool {
	_, err := m.cfg.Run(ctx, systemctlProgram, "is-active", "--quiet", unit)

	return err == nil
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	if _, err := m.cfg.Run(ctx, systemctlProgram, args...); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
	}

	return nil
}

func sameContent(path, content string) bool {
	current, err := os.ReadFile(path)

	return err == nil && string(current) == content
}

// writeFile replaces path with content at once, making its folder first.
func (m *Manager) writeFile(path, content string, mode os.FileMode) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	defer func() {
		if err != nil {
			_ = os.Remove(temp.Name())
		}
	}()

	if _, err = temp.WriteString(content); err == nil {
		err = temp.Chmod(mode)
	}

	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return os.Rename(temp.Name(), path)
}

// step and note tell the log what happens.
func step(out io.Writer, format string, args ...any) {
	fmt.Fprintf(out, "==> "+format+"\n", args...)
}

func note(out io.Writer, format string, args ...any) {
	fmt.Fprintf(out, "    "+format+"\n", args...)
}
