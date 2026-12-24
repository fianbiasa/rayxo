package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"rayxo/agent/internal/dns"
	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/infopage"
	"rayxo/agent/internal/rpc"
)

// fakeDNSServer records the zones synced and deleted.
type fakeDNSServer struct {
	synced      []dns.Zone
	checked     []dns.Zone
	checkReport drift.Report
	deleted     []string
	cluster     dns.Cluster
	sources     []dns.Source
	claimed     []string
	fail        error
	since       map[string]int64
}

func (f *fakeDNSServer) ApplyCluster(_ context.Context, cluster dns.Cluster) error {
	f.cluster = cluster

	return f.fail
}

func (f *fakeDNSServer) ClusterStatus(context.Context) (dns.ClusterStatus, error) {
	return dns.ClusterStatus{Server: f.cluster.Server}, f.fail
}

func (f *fakeDNSServer) ApplySources(_ context.Context, sources []dns.Source) error {
	f.sources = sources

	return f.fail
}

func (f *fakeDNSServer) SourcesStatus(context.Context) (dns.SourcesStatus, error) {
	return dns.SourcesStatus{}, f.fail
}

func (f *fakeDNSServer) RefreshSources(_ context.Context, since map[string]int64) ([]string, error) {
	f.since = since

	return []string{"freed.example"}, f.fail
}

func (f *fakeDNSServer) ClaimZone(_ context.Context, zone, source string) error {
	f.claimed = append(f.claimed, zone+" "+source)

	return f.fail
}

func (f *fakeDNSServer) ZoneRecords(_ context.Context, name string) ([]dns.ZoneRecord, bool, error) {
	if name == "missing.example" {
		return nil, false, f.fail
	}

	return []dns.ZoneRecord{{Name: name, Type: "A", TTL: 300, Content: "192.0.2.1"}}, true, f.fail
}

func (f *fakeDNSServer) CheckSignatures(_ context.Context, _, _ string, servers []dns.LookupServer) ([]dns.SignatureAnswer, error) {
	answers := []dns.SignatureAnswer{}
	for _, server := range servers {
		answers = append(answers, dns.SignatureAnswer{Name: server.Name, Address: server.Address, State: dns.SignaturesGood})
	}

	return answers, f.fail
}

func (f *fakeDNSServer) Query(_ context.Context, name, _ string, servers []dns.QueryServer) ([]dns.QueryAnswer, error) {
	answers := []dns.QueryAnswer{}
	for _, server := range servers {
		answers = append(answers, dns.QueryAnswer{Address: server.Address, Answered: true, Values: []string{name}, TTL: 60})
	}

	return answers, f.fail
}

func (f *fakeDNSServer) LookupDomain(_ context.Context, _ string, servers []dns.LookupServer) (dns.Lookup, error) {
	return dns.Lookup{Servers: make([]dns.LookupAnswer, len(servers))}, f.fail
}

func (f *fakeDNSServer) Sync(_ context.Context, zone dns.Zone) error {
	f.synced = append(f.synced, zone)

	return f.fail
}

func (f *fakeDNSServer) CheckZone(_ context.Context, zone dns.Zone) (drift.Report, error) {
	f.checked = append(f.checked, zone)

	return f.checkReport, f.fail
}

func (f *fakeDNSServer) Delete(_ context.Context, name string) error {
	f.deleted = append(f.deleted, name)

	return f.fail
}

func callDNS(t *testing.T, server *fakeDNSServer, method string, params any) error {
	t.Helper()

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	handler := dnsMethods(server, &fakeInfoPage{})[method]

	key, err := handler.LockKey(raw)
	if err != nil {
		return err
	}

	if key != "account:budi" {
		t.Fatalf("%s locks %q", method, key)
	}

	_, err = handler.Handler(context.Background(), raw)

	return err
}

func TestDNSMethodsAreRegistered(t *testing.T) {
	registry := rpc.NewRegistry()
	Register(registry, Config{})

	for _, name := range []string{
		"dns.sync_zone", "dns.delete_zone", "dns.cluster_apply", "dns.cluster_status", "dns.sources_apply",
		"dns.sources_status", "dns.sources_refresh", "dns.claim_zone", "dns.zone_records", "dns.lookup",
		"dns.info_page", "dns.check_signatures", "dns.query",
	} {
		if !slices.Contains(registry.Names(), name) {
			t.Fatalf("%s is not registered", name)
		}
	}
}

func TestSyncZoneSendsTheWholeZone(t *testing.T) {
	server := &fakeDNSServer{}

	err := callDNS(t, server, "dns.sync_zone", map[string]any{
		"username":    "budi",
		"zone":        "example.com",
		"nameservers": []string{"ns1.example.net", "ns2.example.net"},
		"records": []map[string]any{
			{"name": "example.com", "type": "A", "content": "203.0.113.10", "ttl": 3600},
			{"name": "example.com", "type": "MX", "content": "mail.example.com", "ttl": 3600, "priority": 10},
		},
		"dnssec_key": testDNSKey,
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(server.synced) != 1 {
		t.Fatalf("synced = %+v", server.synced)
	}

	zone := server.synced[0]
	if zone.Name != "example.com" || len(zone.Nameservers) != 2 || len(zone.Records) != 2 || zone.Records[1].Priority != 10 || zone.SigningKey != testDNSKey {
		t.Fatalf("zone = %+v", zone)
	}
}

func TestDeleteZone(t *testing.T) {
	server := &fakeDNSServer{}

	if err := callDNS(t, server, "dns.delete_zone", map[string]any{"username": "budi", "zone": "example.com"}); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(server.deleted, []string{"example.com"}) {
		t.Fatalf("deleted = %v", server.deleted)
	}
}

func TestInvalidZonesAreRefusedBeforeTheDNSServer(t *testing.T) {
	invalid := []map[string]any{
		{"username": "budi", "zone": "example.com", "nameservers": []string{}},
		{"username": "budi", "zone": "../etc", "nameservers": []string{"ns1.example.net"}},
		{"username": "budi", "zone": "example.com", "nameservers": []string{"ns1.example.net"}, "records": []map[string]any{
			{"name": "other.org", "type": "A", "content": "203.0.113.10", "ttl": 3600},
		}},
		{"username": "budi", "zone": "example.com", "nameservers": []string{"ns1.example.net"}, "extra": true},
	}

	for _, params := range invalid {
		server := &fakeDNSServer{}

		err := callDNS(t, server, "dns.sync_zone", params)
		assertCode(t, err, rpc.CodeInvalidParams)

		if len(server.synced) != 0 {
			t.Fatalf("%v reached the DNS server", params)
		}
	}
}

func TestDNSServerErrorsFailTheAction(t *testing.T) {
	server := &fakeDNSServer{fail: errors.New("the DNS server could not do it: Backend error")}

	err := callDNS(t, server, "dns.delete_zone", map[string]any{"username": "budi", "zone": "example.com"})
	if agentErr := assertCode(t, err, rpc.CodeActionFailed); agentErr.Message != "the DNS server could not do it: Backend error" {
		t.Fatalf("message = %q", agentErr.Message)
	}
}

// clusterCall calls a method that needs no account and returns its answer as
// JSON.
func clusterCall(server *fakeDNSServer, method, params string) (string, error) {
	return infoPageCall(server, &fakeInfoPage{}, method, params)
}

func infoPageCall(server *fakeDNSServer, page infoPage, method, params string) (string, error) {
	result, err := dnsMethods(server, page)[method].Handler(context.Background(), json.RawMessage(params))
	if err != nil {
		return "", err
	}

	answer, err := json.Marshal(result)

	return string(answer), err
}

const testDNSKey = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func TestDNSClusterMethodsPassOnWhatThePanelSends(t *testing.T) {
	server := &fakeDNSServer{}

	if _, err := clusterCall(server, "dns.cluster_apply", `{"server": "web1.example.net", "nodes": [{"name": "ns1.example.net", "address": "192.0.2.1", "key_name": "rayxo-a", "secret": "`+testDNSKey+`"}]}`); err != nil {
		t.Fatal(err)
	}

	if server.cluster.Server != "web1.example.net" || len(server.cluster.Nodes) != 1 || server.cluster.Nodes[0].Secret != testDNSKey {
		t.Fatalf("cluster = %+v", server.cluster)
	}

	if _, err := clusterCall(server, "dns.sources_apply", `{"sources": [{"name": "web1.example.net", "address": "198.51.100.1", "key_name": "rayxo-a", "secret": "`+testDNSKey+`"}]}`); err != nil {
		t.Fatal(err)
	}

	if len(server.sources) != 1 || server.sources[0].Address != "198.51.100.1" {
		t.Fatalf("sources = %+v", server.sources)
	}

	if _, err := clusterCall(server, "dns.claim_zone", `{"zone": "both.example", "source": "web1.example.net"}`); err != nil || !slices.Equal(server.claimed, []string{"both.example web1.example.net"}) {
		t.Fatalf("claimed = %v, %v", server.claimed, err)
	}

	if _, err := clusterCall(server, "dns.sources_refresh", `{"sources": [{"name": "web1.example.net", "since": 5}]}`); err != nil || server.since["web1.example.net"] != 5 {
		t.Fatalf("since = %v, %v", server.since, err)
	}
}

func TestDNSClusterAnswers(t *testing.T) {
	for _, test := range []struct{ method, params, want string }{
		{"dns.sources_refresh", `{"sources": []}`, `{"zones":["freed.example"]}`},
		{"dns.zone_records", `{"zone": "missing.example"}`, `{"records":null}`},
		{"dns.zone_records", `{"zone": "one.example"}`, `{"records":[{"name":"one.example","type":"A","ttl":300,"content":"192.0.2.1"}]}`},
		{
			"dns.check_signatures", `{"zone": "one.example", "public_key": "a", "servers": [{"name": "ns1.example.net", "address": "192.0.2.1"}]}`,
			`{"servers":[{"name":"ns1.example.net","address":"192.0.2.1","state":"signed"}]}`,
		},
		{
			"dns.query", `{"name": "one.example", "type": "A", "servers": [{"address": "192.0.2.1", "recurse": true}]}`,
			`{"answers":[{"address":"192.0.2.1","answered":true,"values":["one.example"],"ttl":60}]}`,
		},
	} {
		if answer, err := clusterCall(&fakeDNSServer{}, test.method, test.params); err != nil || answer != test.want {
			t.Errorf("%s %s = %s, %v", test.method, test.params, answer, err)
		}
	}
}

func TestDNSClusterMethodsRefuseInvalidParams(t *testing.T) {
	server := &fakeDNSServer{}

	for _, test := range []struct{ method, params string }{
		{"dns.cluster_apply", `{"server": "web1.example.net", "nodes": [{"name": "ns1.example.net", "address": "192.0.2.1", "key_name": "rayxo-a", "secret": "short"}]}`},
		{"dns.sources_apply", `{"sources": [{"name": "../zones", "address": "192.0.2.1", "key_name": "rayxo-a", "secret": "` + testDNSKey + `"}]}`},
		{"dns.claim_zone", `{"zone": "../both", "source": "web1.example.net"}`},
		{"dns.zone_records", `{"zone": ""}`},
		{"dns.lookup", `{"domain": "a b", "servers": []}`},
		{"dns.check_signatures", `{"zone": "a b", "public_key": "", "servers": []}`},
	} {
		_, err := clusterCall(server, test.method, test.params)

		var failure *rpc.Error
		if !errors.As(err, &failure) || failure.Code != rpc.CodeInvalidParams {
			t.Errorf("%s: %v", test.method, err)
		}
	}

	if server.cluster.Server != "" || server.sources != nil || server.claimed != nil {
		t.Fatalf("server = %+v", server)
	}
}

func TestAFailedDNSClusterChangeSaysWhy(t *testing.T) {
	_, err := clusterCall(&fakeDNSServer{fail: errors.New("PowerDNS is down")}, "dns.cluster_apply", `{"server": "", "nodes": []}`)

	var failure *rpc.Error
	if !errors.As(err, &failure) || failure.Code != rpc.CodeActionFailed || failure.Message != "PowerDNS is down" {
		t.Fatalf("err = %v", err)
	}
}

// fakeInfoPage keeps the settings it is given.
type fakeInfoPage struct {
	applied []infopage.Settings
}

func (f *fakeInfoPage) Apply(_ context.Context, settings infopage.Settings) error {
	f.applied = append(f.applied, settings)

	return nil
}

func TestTheInfoPageGetsOnlySettingsItCanShow(t *testing.T) {
	page := &fakeInfoPage{}

	if _, err := infoPageCall(&fakeDNSServer{}, page, "dns.info_page", `{"hostname": "ns1.example.net", "address": "192.0.2.1", "name": "Contoh Hosting", "website": "https://example.net", "locale": "id"}`); err != nil {
		t.Fatal(err)
	}

	for _, params := range []string{
		`{"hostname": "ns1.example.net", "website": "javascript:alert(1)", "locale": "id"}`,
		`{"hostname": "../etc", "locale": "id"}`,
		`{"hostname": "ns1.example.net", "locale": "id", "page": "/etc/passwd"}`,
	} {
		_, err := infoPageCall(&fakeDNSServer{}, page, "dns.info_page", params)

		var failure *rpc.Error
		if !errors.As(err, &failure) || failure.Code != rpc.CodeInvalidParams {
			t.Errorf("%s: %v", params, err)
		}
	}

	want := infopage.Settings{Hostname: "ns1.example.net", Address: "192.0.2.1", Name: "Contoh Hosting", Website: "https://example.net", Locale: "id"}
	if !slices.Equal(page.applied, []infopage.Settings{want}) {
		t.Fatalf("applied = %+v", page.applied)
	}
}
