package dns

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/dnsquery"
)

func testSecret(fill byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32))
}

func exampleCluster() Cluster {
	return Cluster{Server: "web1.example.net", Nodes: []Node{
		{Name: "ns1.example.net", Address: "192.0.2.1", KeyName: "rayxo-b", Secret: testSecret(1)},
		{Name: "ns2.example.net", Address: "192.0.2.2", KeyName: "rayxo-a", Secret: testSecret(2)},
	}}
}

const exampleCatalog = "web1.example.net.catalog.invalid."

// soaAnswer is an authoritative answer with the zone's serial.
func soaAnswer(name string, serial uint32) dnsquery.Answer {
	return dnsquery.Answer{Authoritative: true, Records: []dnsquery.Record{{Name: name, Type: dnsquery.TypeSOA, Serial: serial}}}
}

func addressAnswer(name string, addresses ...string) dnsquery.Answer {
	answer := dnsquery.Answer{Authoritative: true}

	for _, address := range addresses {
		answer.Records = append(answer.Records, dnsquery.Record{Name: name, Type: dnsquery.TypeA, Text: address})
	}

	return answer
}

func TestAServerWithoutAClusterKeepsItsZonesToItself(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	if err := manager.Sync(context.Background(), exampleZone()); err != nil {
		t.Fatal(err)
	}

	changed := exampleZone()
	changed.Records[0].Content = "203.0.113.99"

	if err := manager.Sync(context.Background(), changed); err != nil {
		t.Fatal(err)
	}

	if settings := fake.settings["example.com."]; settings.Kind != "Native" || settings.Catalog != "" || len(settings.MasterTSIGKeyIDs) != 0 {
		t.Fatalf("settings = %+v", settings)
	}

	// Only what every release before the cluster sent as well.
	want := []string{"GET /zones/example.com.", "POST /zones", "GET /zones/example.com.", "PATCH /zones/example.com."}
	if !slices.Equal(fake.requests, want) || fake.restarts != 0 {
		t.Fatalf("requests = %v, restarts = %d", fake.requests, fake.restarts)
	}
}

func TestJoiningAClusterSharesEveryZone(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := manager.Sync(ctx, exampleZone()); err != nil {
		t.Fatal(err)
	}

	before := fake.records("example.com.")

	if err := manager.ApplyCluster(ctx, exampleCluster()); err != nil {
		t.Fatal(err)
	}

	catalog := fake.settings[exampleCatalog]
	if catalog.Kind != "Producer" || catalog.SOAEditAPI != "" {
		t.Fatalf("catalog = %+v", catalog)
	}

	if soa := fake.zones[exampleCatalog][exampleCatalog+" SOA"]; !strings.Contains(soa.Records[0].Content, " 1 ") {
		t.Fatalf("the list must start below PowerDNS's own serials: %+v", soa)
	}

	settings := fake.settings["example.com."]
	if settings.Kind != "Master" || settings.Catalog != exampleCatalog || !slices.Equal(settings.MasterTSIGKeyIDs, []string{"rayxo-a.", "rayxo-b."}) {
		t.Fatalf("settings = %+v", settings)
	}

	if !slices.Equal(fake.records("example.com."), before) {
		t.Fatal("joining changed the zone's records")
	}

	if fake.keys["rayxo-b."].Key != testSecret(1) || fake.keys["rayxo-a."].Algorithm != "hmac-sha256" {
		t.Fatalf("keys = %+v", fake.keys)
	}

	conf, err := os.ReadFile(manager.config.ClusterConf)
	if err != nil || !strings.Contains(string(conf), "\nalso-notify=192.0.2.1,192.0.2.2\n") {
		t.Fatalf("conf = %s, %v", conf, err)
	}

	state, err := os.ReadFile(manager.config.ClusterFile)
	if err != nil || strings.Contains(string(state), testSecret(1)) || !strings.Contains(string(state), "ns2.example.net") {
		t.Fatalf("state = %s, %v", state, err)
	}

	// A zone added later is shared from the start.
	added := exampleZone()
	added.Name = "example.org"
	added.Records = nil

	if err := manager.Sync(ctx, added); err != nil {
		t.Fatal(err)
	}

	if settings := fake.settings["example.org."]; settings.Kind != "Master" || settings.Catalog != exampleCatalog {
		t.Fatalf("settings = %+v", settings)
	}
}

func TestApplyingTheSameClusterAgainDoesNotRestartPowerDNS(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	for range 2 {
		if err := manager.ApplyCluster(context.Background(), exampleCluster()); err != nil {
			t.Fatal(err)
		}
	}

	if fake.restarts != 1 {
		t.Fatalf("restarts = %d", fake.restarts)
	}
}

func TestAClusterPowerDNSDoesNotStartWithIsTriedAgain(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	fake.failRestart = errors.New("the unit failed")

	if err := manager.ApplyCluster(context.Background(), exampleCluster()); !errors.Is(err, fake.failRestart) {
		t.Fatalf("err = %v", err)
	}

	if _, err := os.Stat(manager.config.ClusterConf); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("PowerDNS keeps a configuration it does not start with: %v", err)
	}

	fake.failRestart, fake.restarts = nil, 0

	if err := manager.ApplyCluster(context.Background(), exampleCluster()); err != nil {
		t.Fatal(err)
	}

	if content, err := os.ReadFile(manager.config.ClusterConf); err != nil || string(content) != clusterConf(exampleCluster()) || fake.restarts != 1 {
		t.Fatalf("conf = %q, %v, restarts = %d", content, err, fake.restarts)
	}
}

func TestAChangeIsAnnouncedAndAMissedMembershipIsRepaired(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := errors.Join(manager.Sync(ctx, exampleZone()), manager.ApplyCluster(ctx, exampleCluster())); err != nil {
		t.Fatal(err)
	}

	settings := fake.settings["example.com."]
	settings.Kind, settings.Catalog = "Native", ""
	fake.settings["example.com."] = settings

	report, err := manager.CheckZone(ctx, exampleZone())
	if err != nil || !report.Targets[0].Drifted {
		t.Fatalf("report = %+v, %v", report, err)
	}

	changed := exampleZone()
	changed.Records[0].Content = "203.0.113.99"

	if err := manager.Sync(ctx, changed); err != nil {
		t.Fatal(err)
	}

	if fake.settings["example.com."].Catalog != exampleCatalog || !slices.Contains(fake.requests, "PUT /zones/example.com./notify") {
		t.Fatalf("settings = %+v, requests = %v", fake.settings["example.com."], fake.requests)
	}

	if report, err := manager.CheckZone(ctx, changed); err != nil || report.Targets[0].Drifted {
		t.Fatalf("report = %+v, %v", report, err)
	}
}

func TestLeavingAServerOutTakesItsKeyAway(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	smaller := exampleCluster()
	smaller.Nodes = smaller.Nodes[:1]

	if err := errors.Join(
		manager.Sync(ctx, exampleZone()),
		manager.ApplyCluster(ctx, exampleCluster()),
		manager.ApplyCluster(ctx, smaller),
	); err != nil {
		t.Fatal(err)
	}

	if _, exists := fake.keys["rayxo-a."]; exists || len(fake.keys) != 1 {
		t.Fatalf("keys = %+v", fake.keys)
	}

	if keys := fake.settings["example.com."].MasterTSIGKeyIDs; !slices.Equal(keys, []string{"rayxo-b."}) {
		t.Fatalf("keys = %v", keys)
	}
}

func TestLeavingTheClusterRestoresTheServerAsItWas(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := errors.Join(
		manager.Sync(ctx, exampleZone()),
		manager.ApplyCluster(ctx, exampleCluster()),
		manager.ApplyCluster(ctx, Cluster{}),
	); err != nil {
		t.Fatal(err)
	}

	settings := fake.settings["example.com."]
	if settings.Kind != "Native" || settings.Catalog != "" || len(settings.MasterTSIGKeyIDs) != 0 {
		t.Fatalf("settings = %+v", settings)
	}

	if _, exists := fake.zones[exampleCatalog]; exists || len(fake.keys) != 0 {
		t.Fatalf("zones = %v, keys = %v", fake.zones, fake.keys)
	}

	for _, path := range []string{manager.config.ClusterConf, manager.config.ClusterFile} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s is still there", path)
		}
	}

	if fake.restarts != 2 {
		t.Fatalf("restarts = %d", fake.restarts)
	}
}

func TestInvalidClustersAreRefused(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	for name, change := range map[string]func(*Cluster){
		"no server name":   func(c *Cluster) { c.Server = "" },
		"a line break":     func(c *Cluster) { c.Nodes[0].Address = "192.0.2.1\nlaunch=pipe" },
		"itself":           func(c *Cluster) { c.Nodes[0].Address = "127.0.0.1" },
		"a short key":      func(c *Cluster) { c.Nodes[0].Secret = "YWJj" },
		"a path as a key":  func(c *Cluster) { c.Nodes[0].KeyName = "../zones" },
		"the same address": func(c *Cluster) { c.Nodes[1].Address = c.Nodes[0].Address },
	} {
		cluster := exampleCluster()
		change(&cluster)

		if err := manager.ApplyCluster(context.Background(), cluster); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	if len(fake.requests) != 0 {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestClusterStatusComparesEveryServersAnswers(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := manager.ApplyCluster(ctx, exampleCluster()); err != nil {
		t.Fatal(err)
	}

	for name, serial := range map[string]uint32{"same.example.": 7, "old.example.": 7, "other.example.": 7, "twin.example.": 7, "gone.example.": 7} {
		fake.zones[name] = map[string]apiRRset{}
		fake.settings[name] = apiZone{Kind: "Master", Serial: serial}
	}

	fake.ask = func(_ context.Context, server netip.AddrPort, name string, kind uint16) (dnsquery.Answer, error) {
		if server.Addr().String() == "192.0.2.2" {
			return dnsquery.Answer{}, errors.New("timeout")
		}

		if kind == dnsquery.TypeA {
			addresses := []string{"198.51.100.1", "198.51.100.2"}

			if !server.Addr().IsLoopback() {
				slices.Reverse(addresses)

				if name == "twin.example" {
					addresses = []string{"203.0.113.9"}
				}
			}

			return addressAnswer(name, addresses...), nil
		}

		switch name {
		case "same.example", "twin.example":
			return soaAnswer(name, 7), nil
		case "old.example":
			return soaAnswer(name, 6), nil
		case "other.example":
			return soaAnswer(name, 9), nil
		default:
			return dnsquery.Answer{Code: dnsquery.Refused}, nil
		}
	}

	status, err := manager.ClusterStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}

	first, second := status.Nodes[0], status.Nodes[1]

	want := []ZoneProblem{
		{Zone: "gone.example", State: ZoneMissing, Serial: 7},
		{Zone: "old.example", State: ZoneBehind, Serial: 7, NodeSerial: 6},
		{Zone: "other.example", State: ZoneDifferent, Serial: 7, NodeSerial: 9},
		{Zone: "twin.example", State: ZoneDifferent, Serial: 7, NodeSerial: 7},
	}

	if status.Zones != 5 || !first.Reachable || first.Synced != 1 || !slices.Equal(first.Problems, want) || first.ProblemCount != 4 {
		t.Fatalf("status = %+v", status)
	}

	if second.Reachable || second.ProblemCount != 0 {
		t.Fatalf("a server that is down has no zones to complain about: %+v", second)
	}
}

func TestTheChallengeIsWaitedForOnEveryServer(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := errors.Join(manager.Sync(ctx, exampleZone()), manager.ApplyCluster(ctx, exampleCluster())); err != nil {
		t.Fatal(err)
	}

	asked := 0
	fake.ask = func(_ context.Context, server netip.AddrPort, name string, _ uint16) (dnsquery.Answer, error) {
		if server.Addr().String() == "192.0.2.2" {
			return dnsquery.Answer{}, errors.New("timeout")
		}

		asked++
		if asked < 2 || name != "_acme-challenge.example.com" {
			return dnsquery.Answer{Code: dnsquery.NXDomain}, nil
		}

		return dnsquery.Answer{Records: []dnsquery.Record{{Name: name, Type: dnsquery.TypeTXT, Text: "proof"}}}, nil
	}

	if err := manager.AddChallenge(ctx, "example.com", "proof"); err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(fake.requests, "PUT /zones/example.com./notify") {
		t.Fatalf("requests = %v", fake.requests)
	}

	late, err := manager.WaitForChallenge(ctx, "example.com", "proof")
	if err != nil || !slices.Equal(late, []string{"ns2.example.net"}) || asked != 2 {
		t.Fatalf("late = %v, asked = %d, %v", late, asked, err)
	}
}

func TestWithoutAClusterThereIsNoChallengeToWaitFor(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	fake.ask = func(context.Context, netip.AddrPort, string, uint16) (dnsquery.Answer, error) {
		t.Error("a DNS server was asked")

		return dnsquery.Answer{}, nil
	}

	if late, err := manager.WaitForChallenge(context.Background(), "example.com", "proof"); err != nil || len(late) != 0 {
		t.Fatalf("late = %v, %v", late, err)
	}

	if fake.count(http.MethodPut) != 0 {
		t.Fatalf("requests = %v", fake.requests)
	}
}
