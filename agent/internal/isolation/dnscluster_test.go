//go:build integration && linux

package isolation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rayxo/agent/internal/dns"
	"rayxo/agent/internal/dnsquery"
)

// TestADNSServerAnswersForTheDomainsOfHostingServers runs on a DNS server
// (setup.sh --mode dns-server) and starts two more PowerDNS next to its own,
// each with its own address and database, set up by the agent's code as the
// hosting servers of a cluster are. It proves that the DNS server copies their
// domains with their keys and follows new, changed and deleted ones; that a
// domain with DNSSEC is copied with signatures that hold; that a
// domain both servers have stays with the first until the administrator
// chooses; that it keeps its copies when a server leaves the cluster; and that
// it forgets them when the server is removed.
func TestADNSServerAnswersForTheDomainsOfHostingServers(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	if mode, _ := os.ReadFile("/etc/rayxo/mode"); strings.TrimSpace(string(mode)) != "dns-server" {
		t.Skip("runs on a DNS server (setup.sh --mode dns-server)")
	}

	var before dns.SourcesStatus
	mustDecode(t, mustCallAgent(t, "dns.sources_status", map[string]any{}), &before)

	if len(before.Sources) > 0 {
		t.Skip("this DNS server answers for hosting servers already; the test would remove them")
	}

	node := dnsServerAddress(t)
	first := newHostingDNS(t, "web1", "10.199.0.1")
	second := newHostingDNS(t, "web2", "10.199.0.2")

	t.Cleanup(func() {
		if _, err := callAgent("dns.sources_apply", map[string]any{"sources": []dns.Source{}}); err != nil {
			t.Errorf("remove the hosting servers from the DNS server: %v", err)
		}
	})

	first.sync(t, "shop.example", "192.0.2.10")
	mustCallAgent(t, "dns.sources_apply", map[string]any{"sources": []dns.Source{first.source(), second.source()}})
	first.join(t, node)
	second.join(t, node)

	if !t.Run("a domain from before the cluster is copied with the server's key", func(t *testing.T) {
		waitForAddress(t, node, "shop.example", "192.0.2.10")
		first.refusesCopies(t, "shop.example")
	}) {
		t.Fatal("the checks below build on this copy")
	}

	t.Run("a change, a new domain and a deleted one arrive", func(t *testing.T) {
		first.sync(t, "shop.example", "192.0.2.11")
		waitForAddress(t, node, "shop.example", "192.0.2.11")

		first.sync(t, "blog.example", "192.0.2.12")
		waitForAddress(t, node, "blog.example", "192.0.2.12")

		if err := first.manager.Delete(t.Context(), "blog.example"); err != nil {
			t.Fatalf("delete blog.example: %v", err)
		}

		waitForAddress(t, node, "blog.example", "")
	})

	t.Run("a domain with DNSSEC is copied with its signatures", func(t *testing.T) {
		zone := dns.Zone{
			Name:        "signed.example",
			Nameservers: []string{"ns1.rayxo-vm.test", "ns2.rayxo-vm.test"},
			Records: []dns.Record{
				{Name: "signed.example", Type: "A", Content: "192.0.2.13", TTL: 60},
				{Name: "a.deep.name.signed.example", Type: "TXT", Content: "there", TTL: 60},
			},
		}

		servers := []dns.LookupServer{{Name: first.name, Address: first.address}, {Name: "ns1.rayxo-vm.test", Address: node.String()}}

		// Copied unsigned first, as a domain that gets DNSSEC later is.
		if err := first.manager.Sync(t.Context(), zone); err != nil {
			t.Fatal(err)
		}

		waitForAddress(t, node, "signed.example", "192.0.2.13")
		waitForSignatures(t, first.manager, "signed.example", dns.SignaturesNone, servers)

		zone.SigningKey = testSigningKey
		if err := first.manager.Sync(t.Context(), zone); err != nil {
			t.Fatal(err)
		}

		waitForSignatures(t, first.manager, "signed.example", dns.SignaturesGood, servers)

		// A change keeps them in order.
		zone.Records[1].Name = "another.name.signed.example"
		if err := first.manager.Sync(t.Context(), zone); err != nil {
			t.Fatal(err)
		}

		waitForSignatures(t, first.manager, "signed.example", dns.SignaturesGood, servers)

		zone.SigningKey = ""
		if err := first.manager.Sync(t.Context(), zone); err != nil {
			t.Fatal(err)
		}

		waitForSignatures(t, first.manager, "signed.example", dns.SignaturesNone, servers)
	})

	t.Run("a domain on two servers stays with the first until one is chosen", func(t *testing.T) {
		second.sync(t, "shop.example", "198.51.100.20")
		second.sync(t, "news.example", "198.51.100.21")
		// The second server's list has arrived once its other domain has.
		waitForAddress(t, node, "news.example", "198.51.100.21")
		waitForAddress(t, node, "shop.example", "192.0.2.11")

		var status dns.SourcesStatus
		mustDecode(t, mustCallAgent(t, "dns.sources_status", map[string]any{}), &status)

		if !slices.ContainsFunc(status.Clashes, func(clash dns.Clash) bool {
			return clash.Zone == "shop.example" && clash.Owner == first.name && clash.Source == second.name
		}) {
			t.Fatalf("the clash over shop.example is not reported: %+v", status.Clashes)
		}

		mustCallAgent(t, "dns.claim_zone", map[string]any{"zone": "shop.example", "source": second.name})
		waitForAddress(t, node, "shop.example", "198.51.100.20")
	})

	t.Run("the copies outlive a server that leaves, until it is removed", func(t *testing.T) {
		if err := second.manager.ApplyCluster(t.Context(), dns.Cluster{Server: second.name}); err != nil {
			t.Fatalf("leave the cluster: %v", err)
		}

		// Long enough for the DNS server to have looked for changes.
		time.Sleep(25 * time.Second)
		waitForAddress(t, node, "news.example", "198.51.100.21")

		mustCallAgent(t, "dns.sources_apply", map[string]any{"sources": []dns.Source{first.source()}})
		waitForAddress(t, node, "news.example", "")
	})
}

// TestAZoneIsSigned runs on a hosting server: PowerDNS as setup.sh set it up
// signs a zone with the key it is given, the same one after the zone was lost,
// and stops when the key is taken away.
func TestAZoneIsSigned(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	if mode, _ := os.ReadFile("/etc/rayxo/mode"); strings.TrimSpace(string(mode)) == "dns-server" {
		t.Skip("runs on a hosting server")
	}

	const zone = "rayxo-dnssec-vm.test"

	manager := dns.New(dns.DefaultConfig())
	servers := []dns.LookupServer{{Name: "ns1.rayxo-vm.test", Address: dnsServerAddress(t).String()}}

	remove := func() {
		mustCallAgent(t, "dns.delete_zone", map[string]any{"username": "rayxodns", "zone": zone})
	}

	sync := func(key string) {
		mustCallAgent(t, "dns.sync_zone", map[string]any{
			"username": "rayxodns", "zone": zone, "nameservers": []string{"ns1.rayxo-vm.test"},
			"records":    []dns.Record{{Name: "www." + zone, Type: "A", Content: "192.0.2.1", TTL: 60}},
			"dnssec_key": key,
		})
	}

	t.Cleanup(remove)

	sync(testSigningKey)
	waitForSignatures(t, manager, zone, dns.SignaturesGood, servers)

	remove()
	sync(testSigningKey)
	waitForSignatures(t, manager, zone, dns.SignaturesGood, servers)

	sync("")
	waitForSignatures(t, manager, zone, dns.SignaturesNone, servers)
}

// TestSigningStopsWhileTheZoneIsAskedFor runs on a hosting server: PowerDNS
// fills its cache of keys from any question about a zone, also while the keys
// are being taken away.
func TestSigningStopsWhileTheZoneIsAskedFor(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	if mode, _ := os.ReadFile("/etc/rayxo/mode"); strings.TrimSpace(string(mode)) == "dns-server" {
		t.Skip("runs on a hosting server")
	}

	const name = "rayxo-dnssec-busy-vm.test"

	manager := dns.New(dns.DefaultConfig())
	server := netip.AddrPortFrom(dnsServerAddress(t), 53)
	zone := dns.Zone{
		Name: name, Nameservers: []string{"ns1.rayxo-vm.test"},
		Records: []dns.Record{{Name: "www." + name, Type: "A", Content: "192.0.2.1", TTL: 60}},
	}

	ctx, stop := context.WithCancel(t.Context())

	var askers sync.WaitGroup

	t.Cleanup(func() {
		stop()
		askers.Wait()

		if err := manager.Delete(context.Background(), name); err != nil {
			t.Error(err)
		}
	})

	var asked atomic.Int64

	for asker := range 8 {
		askers.Go(func() {
			// Another name every time: PowerDNS answers the same question
			// from a cache of answers.
			for i := 0; ctx.Err() == nil; i++ {
				_, _ = dnsquery.Query(ctx, server, fmt.Sprintf("x%d-%d.%s", asker, i, name), dnsquery.TypeA, dnsquery.Options{Signatures: true})
				asked.Add(1)
			}
		})
	}

	for range 25 {
		for _, key := range []string{testSigningKey, ""} {
			zone.SigningKey = key
			if err := manager.Sync(ctx, zone); err != nil {
				t.Fatalf("with key %q: %v", key, err)
			}
		}
	}

	if asked.Load() < 100 {
		t.Fatalf("only %d questions came in between", asked.Load())
	}

	waitForSignatures(t, manager, name, dns.SignaturesNone, []dns.LookupServer{{Name: "ns1.rayxo-vm.test", Address: server.Addr().String()}})
}

// The key of the zones signed here, and its public half.
const (
	testSigningKey = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	testPublicKey  = "b/A7lJJBzh2t1DUZ5pYOCoW0GmmgXDKBA6orzhWUyhY8T3U6Vb8B3FP2wLDH7ueLQMb/fSWpbiKCuYnO9xwUSg=="
)

// waitForSignatures waits until every server answers for the zone with
// signatures in this state.
func waitForSignatures(t *testing.T, manager *dns.Manager, zone, state string, servers []dns.LookupServer) {
	t.Helper()

	// PowerDNS remembers for a minute whether a zone is signed.
	deadline := time.Now().Add(90 * time.Second)

	for {
		answers, err := manager.CheckSignatures(t.Context(), zone, testPublicKey, servers)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.ContainsFunc(answers, func(answer dns.SignatureAnswer) bool { return answer.State != state }) {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("the answers for %s are %+v, want %s", zone, answers, state)
		}

		time.Sleep(500 * time.Millisecond)
	}
}

// hostingDNS is a PowerDNS set up as setup.sh does on a hosting server.
type hostingDNS struct {
	name, address string
	keyName       string
	secret        string
	manager       *dns.Manager
}

func (h *hostingDNS) source() dns.Source {
	return dns.Source{Name: h.name, Address: h.address, KeyName: h.keyName, Secret: h.secret}
}

// join shares the server's domains with the DNS server at node.
func (h *hostingDNS) join(t *testing.T, node netip.Addr) {
	t.Helper()

	err := h.manager.ApplyCluster(t.Context(), dns.Cluster{Server: h.name, Nodes: []dns.Node{
		{Name: "ns1.rayxo-vm.test", Address: node.String(), KeyName: h.keyName, Secret: h.secret},
	}})
	if err != nil {
		t.Fatalf("share the domains of %s: %v", h.name, err)
	}
}

func (h *hostingDNS) sync(t *testing.T, zone, address string) {
	t.Helper()

	err := h.manager.Sync(t.Context(), dns.Zone{
		Name:        zone,
		Nameservers: []string{"ns1.rayxo-vm.test", "ns2.rayxo-vm.test"},
		Records:     []dns.Record{{Name: zone, Type: "A", Content: address, TTL: 60}},
	})
	if err != nil {
		t.Fatalf("sync %s on %s: %v", zone, h.name, err)
	}
}

// refusesCopies fails when the server hands a zone to someone without a key.
func (h *hostingDNS) refusesCopies(t *testing.T, zone string) {
	t.Helper()

	dig, err := exec.LookPath("dig")
	if err != nil {
		t.Skip("dig is not installed")
	}

	output, _ := exec.Command(dig, "@"+h.address, zone, "AXFR", "+time=5", "+tries=1").CombinedOutput()
	if !strings.Contains(string(output), "Transfer failed") {
		t.Fatalf("%s gives %s away without a key:\n%s", h.name, zone, output)
	}
}

// newHostingDNS starts a PowerDNS of its own on address, with the settings
// setup.sh writes on a hosting server.
func newHostingDNS(t *testing.T, label, address string) *hostingDNS {
	t.Helper()

	dir := t.TempDir()
	database := "rayxo_test_" + label
	api := fmt.Sprintf("127.0.0.1:%d", 18081+int(label[len(label)-1]-'0'))
	key := randomHex(t, 16)

	run(t, "ip", "address", "replace", address+"/32", "dev", "lo")
	t.Cleanup(func() { run(t, "ip", "address", "delete", address+"/32", "dev", "lo") })

	run(t, "mariadb", "-e", "DROP DATABASE IF EXISTS "+database+"; CREATE DATABASE "+database+" CHARACTER SET utf8mb4")
	t.Cleanup(func() { run(t, "mariadb", "-e", "DROP DATABASE "+database) })
	run(t, "bash", "-c", "mariadb "+database+" </usr/share/pdns-backend-mysql/schema/schema.mysql.sql")

	writeFile(t, filepath.Join(dir, "api-key"), key)

	if err := os.Mkdir(filepath.Join(dir, "pdns.d"), 0o700); err != nil {
		t.Fatal(err)
	}

	host, port, _ := strings.Cut(api, ":")
	writeFile(t, filepath.Join(dir, "pdns.conf"), strings.Join([]string{
		"launch=gmysql",
		"gmysql-socket=/run/mysqld/mysqld.sock",
		"gmysql-user=root",
		"gmysql-dbname=" + database,
		"gmysql-dnssec=yes",
		"local-address=" + address,
		"local-port=53",
		// Its messages come from the address the DNS server knows it by.
		"query-local-address=" + address,
		"api=yes",
		"api-key=" + key,
		"webserver=yes",
		"webserver-address=" + host,
		"webserver-port=" + port,
		"webserver-allow-from=127.0.0.1/32",
		"socket-dir=" + dir,
		"include-dir=" + filepath.Join(dir, "pdns.d"),
		"",
	}, "\n"))

	server := &powerDNS{dir: dir}
	t.Cleanup(server.stop)

	if err := server.restart(t.Context()); err != nil {
		t.Fatalf("start PowerDNS for %s: %v", label, err)
	}

	hosting := &hostingDNS{
		name:    label + ".rayxo-vm.test",
		address: address,
		keyName: label + "-" + randomHex(t, 4),
		secret:  base64.StdEncoding.EncodeToString([]byte(randomHex(t, 16))),
		manager: dns.New(dns.Config{
			ServerURL:     "http://" + api + "/api/v1/servers/localhost",
			APIKeyFile:    filepath.Join(dir, "api-key"),
			ClusterFile:   filepath.Join(dir, "dns-cluster.json"),
			ClusterConf:   filepath.Join(dir, "pdns.d", "rayxo-cluster.conf"),
			PowerDNSGroup: "root",
			Restart:       server.restart,
		}),
	}

	// Its API takes a moment to answer.
	deadline := time.Now().Add(20 * time.Second)

	for {
		err := hosting.manager.Delete(t.Context(), "missing.example")
		if err == nil {
			return hosting
		}

		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(dir, "pdns.log"))
			t.Fatalf("PowerDNS for %s does not answer: %v\n%s", label, err, log)
		}

		time.Sleep(200 * time.Millisecond)
	}
}

// powerDNS is a PowerDNS process with its configuration in dir.
type powerDNS struct {
	dir     string
	process *exec.Cmd
}

func (p *powerDNS) restart(context.Context) error {
	p.stop()

	log, err := os.OpenFile(filepath.Join(p.dir, "pdns.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()

	p.process = exec.Command("/usr/sbin/pdns_server", "--config-dir="+p.dir, "--guardian=no", "--daemon=no", "--disable-syslog", "--write-pid=no")
	p.process.Stdout, p.process.Stderr = log, log

	return p.process.Start()
}

func (p *powerDNS) stop() {
	if p.process != nil && p.process.Process != nil {
		_ = p.process.Process.Kill()
		_ = p.process.Wait()
		p.process = nil
	}
}

var listenPattern = regexp.MustCompile(`(?m)^local-address=(.+)$`)

// dnsServerAddress is where the installed PowerDNS answers.
func dnsServerAddress(t *testing.T) netip.Addr {
	t.Helper()

	config, err := os.ReadFile("/etc/powerdns/pdns.d/rayxo.conf")
	if err != nil {
		t.Fatal(err)
	}

	if match := listenPattern.FindSubmatch(config); match != nil {
		for text := range strings.SplitSeq(string(match[1]), ",") {
			if address, err := netip.ParseAddr(strings.TrimSpace(text)); err == nil && address.Is4() && !address.IsLoopback() {
				return address
			}
		}
	}

	t.Fatal("PowerDNS listens on no address other servers can reach")

	return netip.Addr{}
}

// waitForAddress waits until the DNS server at node answers for domain itself
// with address, or, without one, no longer answers for it.
func waitForAddress(t *testing.T, node netip.Addr, domain, address string) {
	t.Helper()

	deadline := time.Now().Add(45 * time.Second)

	for {
		answer, err := dnsquery.Ask(t.Context(), netip.AddrPortFrom(node, 53), domain, dnsquery.TypeA)
		if err == nil {
			got := ""
			if answer.Authoritative && len(answer.Records) == 1 {
				got = answer.Records[0].Text
			}

			if got == address {
				return
			}
		}

		if time.Now().After(deadline) {
			t.Fatalf("the DNS server answers %+v (%v) for %s, want %q", answer, err, domain, address)
		}

		time.Sleep(500 * time.Millisecond)
	}
}

func mustDecode(t *testing.T, raw json.RawMessage, into any) {
	t.Helper()

	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()

	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()

	if output, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, output)
	}
}
