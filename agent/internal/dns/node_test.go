package dns

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/dnsquery"
)

func exampleSources() []Source {
	return []Source{
		{Name: "web1.example.net", Address: "198.51.100.1", KeyName: "rayxo-one", Secret: testSecret(1)},
		{Name: "web2.example.net", Address: "198.51.100.2", KeyName: "rayxo-two", Secret: testSecret(2)},
	}
}

// follow makes the fake copy lists like PowerDNS: every member of the
// catalog's list becomes a zone, unless another catalog has it.
func follow(lists map[string][]string) func(*fakePowerDNS, string) {
	return func(f *fakePowerDNS, catalog string) {
		rrsets := map[string]apiRRset{catalog + " SOA": {Name: catalog, Type: "SOA", Records: []apiRecord{{Content: "invalid. hostmaster.invalid. 5 1 1 1 1"}}}}

		for _, zone := range lists[catalog] {
			name := strings.ReplaceAll(zone, ".", "-") + ".zones." + catalog
			rrsets[name+" PTR"] = apiRRset{Name: name, Type: "PTR", Records: []apiRecord{{Content: zone}}}

			if _, exists := f.zones[zone]; !exists {
				f.zones[zone] = map[string]apiRRset{
					zone + " SOA":       {Name: zone, Type: "SOA", TTL: 3600, Records: []apiRecord{{Content: "ns1. host. 3 1 1 1 1"}}},
					"www." + zone + "A": {Name: "www." + zone, Type: "A", TTL: 300, Records: []apiRecord{{Content: "192.0.2.9"}}},
				}
				f.settings[zone] = apiZone{
					Kind: "Slave", Catalog: catalog, Masters: f.settings[catalog].Masters, Serial: 3, LastCheck: 1700000000,
				}
			}
		}

		f.zones[catalog] = rrsets

		settings := f.settings[catalog]
		settings.LastCheck = 1700000000
		f.settings[catalog] = settings
	}
}

func TestADNSServerFollowsEveryServerWithItsOwnKey(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	if err := manager.ApplySources(context.Background(), exampleSources()); err != nil {
		t.Fatal(err)
	}

	catalog := fake.settings["web2.example.net.catalog.invalid."]
	if catalog.Kind != "Consumer" || !slices.Equal(catalog.Masters, []string{"198.51.100.2"}) || !slices.Equal(catalog.SlaveTSIGKeys, []string{"rayxo-two."}) {
		t.Fatalf("catalog = %+v", catalog)
	}

	if len(fake.keys) != 2 || fake.keys["rayxo-one."].Key != testSecret(1) {
		t.Fatalf("keys = %+v", fake.keys)
	}

	requests := len(fake.requests)
	if err := manager.ApplySources(context.Background(), exampleSources()); err != nil {
		t.Fatal(err)
	}

	for _, request := range fake.requests[requests:] {
		if !strings.HasPrefix(request, "GET ") {
			t.Fatalf("applying the same servers again sent %s", request)
		}
	}
}

func TestANewJoinCodeReplacesTheOldKey(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	sources := exampleSources()[:1]

	if err := manager.ApplySources(context.Background(), sources); err != nil {
		t.Fatal(err)
	}

	sources[0].KeyName, sources[0].Secret = "rayxo-new", testSecret(9)

	if err := manager.ApplySources(context.Background(), sources); err != nil {
		t.Fatal(err)
	}

	if _, old := fake.keys["rayxo-one."]; old || fake.keys["rayxo-new."].Key != testSecret(9) {
		t.Fatalf("keys = %+v", fake.keys)
	}
}

func TestRemovingAServerDeletesItsZonesOnly(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	fake.retrieve = follow(map[string][]string{
		"web1.example.net.catalog.invalid.": {"one.example."},
		"web2.example.net.catalog.invalid.": {"two.example."},
	})

	if err := errors.Join(
		manager.ApplySources(context.Background(), exampleSources()),
		manager.ApplySources(context.Background(), exampleSources()[1:]),
	); err != nil {
		t.Fatal(err)
	}

	if _, exists := fake.zones["one.example."]; exists {
		t.Fatal("the removed server's zone is still answered")
	}

	if _, exists := fake.zones["two.example."]; !exists {
		t.Fatal("the other server's zone is gone")
	}

	if _, exists := fake.keys["rayxo-one."]; exists || len(fake.zones) != 2 {
		t.Fatalf("zones = %v, keys = %v", fake.zones, fake.keys)
	}
}

func TestRemovingAServerThatStoppedHalfwayIsFinishedNextTime(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	one, two := "web1.example.net.catalog.invalid.", "web2.example.net.catalog.invalid."
	fake.retrieve = follow(map[string][]string{one: {"both.example.", "one.example."}, two: {"both.example.", "two.example."}})

	if err := manager.ApplySources(context.Background(), exampleSources()); err != nil {
		t.Fatal(err)
	}

	// The first server's list is gone, but its zones are still there.
	delete(fake.zones, one)
	delete(fake.settings, one)

	if err := manager.ApplySources(context.Background(), exampleSources()[1:]); err != nil {
		t.Fatal(err)
	}

	for _, zone := range []string{"one.example.", "both.example."} {
		if _, exists := fake.zones[zone]; exists {
			t.Fatalf("%s of the removed server is still answered", zone)
		}
	}

	if _, exists := fake.zones["two.example."]; !exists {
		t.Fatal("the other server's zone is gone")
	}
}

func TestADomainOnTwoServersIsAClashUntilItIsClaimed(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()
	one, two := "web1.example.net.catalog.invalid.", "web2.example.net.catalog.invalid."
	lists := map[string][]string{one: {"both.example.", "one.example."}, two: {"both.example."}}
	fake.retrieve = follow(lists)
	fake.ask = func(_ context.Context, server netip.AddrPort, _ string, _ uint16) (dnsquery.Answer, error) {
		if server.Addr().String() == "198.51.100.2" {
			return dnsquery.Answer{}, errors.New("timeout")
		}

		return dnsquery.Answer{Code: dnsquery.Refused}, nil
	}

	if err := manager.ApplySources(ctx, exampleSources()); err != nil {
		t.Fatal(err)
	}

	status, err := manager.SourcesStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if want := []Clash{{Zone: "both.example", Owner: "web1.example.net", Source: "web2.example.net"}}; !slices.Equal(status.Clashes, want) {
		t.Fatalf("clashes = %+v", status.Clashes)
	}

	if want := []SourceStatus{
		{Name: "web1.example.net", Reachable: true, Joined: true, CopiedAt: 1700000000, Zones: 2},
		{Name: "web2.example.net", Joined: true, CopiedAt: 1700000000},
	}; !slices.Equal(status.Sources, want) {
		t.Fatalf("sources = %+v", status.Sources)
	}

	if want := (CopiedZone{Name: "both.example", Source: "web1.example.net", Serial: 3, CheckedAt: 1700000000}); len(status.Zones) != 2 || status.Zones[0] != want {
		t.Fatalf("zones = %+v", status.Zones)
	}

	if err := manager.ClaimZone(ctx, "one.example", "web2.example.net"); !errors.Is(err, ErrNotListed) {
		t.Fatalf("a server got a zone it does not have: %v", err)
	}

	if err := manager.ClaimZone(ctx, "both.example", "web2.example.net"); err != nil {
		t.Fatal(err)
	}

	if owner := fake.settings["both.example."].Catalog; owner != two {
		t.Fatalf("owner = %s", owner)
	}
}

func TestAZoneItsOwnerLetGoOfIsTakenFromTheNextServer(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()
	one, two := "web1.example.net.catalog.invalid.", "web2.example.net.catalog.invalid."
	lists := map[string][]string{one: {"both.example."}, two: {"both.example."}}
	fake.retrieve = follow(lists)

	if err := manager.ApplySources(ctx, exampleSources()); err != nil {
		t.Fatal(err)
	}

	if freed, err := manager.RefreshSources(ctx, nil); err != nil || len(freed) != 0 {
		t.Fatalf("freed = %v, %v", freed, err)
	}

	// PowerDNS saw the first server delete the zone.
	delete(fake.zones, "both.example.")
	delete(fake.settings, "both.example.")
	lists[one] = nil
	fake.retrieve(fake, one)

	freed, err := manager.RefreshSources(ctx, nil)
	if err != nil || !slices.Equal(freed, []string{"both.example"}) || fake.settings["both.example."].Catalog != two {
		t.Fatalf("freed = %v, settings = %+v, %v", freed, fake.settings["both.example."], err)
	}
}

func TestAServerWithANewKeyIsTriedUntilItsListIsCopied(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := manager.ApplySources(ctx, exampleSources()); err != nil {
		t.Fatal(err)
	}

	var tried []string

	copyList := follow(nil)
	fake.retrieve = func(_ *fakePowerDNS, zone string) { tried = append(tried, zone) }
	since := map[string]int64{"web1.example.net": 1700000000, "web2.example.net": 0}

	// The server does not accept the key yet.
	for range 2 {
		if _, err := manager.RefreshSources(ctx, since); err != nil {
			t.Fatal(err)
		}
	}

	copyList(fake, "web1.example.net.catalog.invalid.")

	if _, err := manager.RefreshSources(ctx, since); err != nil {
		t.Fatal(err)
	}

	if want := []string{"web1.example.net.catalog.invalid.", "web1.example.net.catalog.invalid."}; !slices.Equal(tried, want) {
		t.Fatalf("tried = %v", tried)
	}
}

func TestZoneRecordsAreShownAsAnswered(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()
	fake.retrieve = follow(map[string][]string{"web1.example.net.catalog.invalid.": {"one.example."}})

	if err := manager.ApplySources(ctx, exampleSources()[:1]); err != nil {
		t.Fatal(err)
	}

	records, found, err := manager.ZoneRecords(ctx, "one.example")
	if err != nil || !found || !slices.Contains(records, ZoneRecord{Name: "www.one.example", Type: "A", TTL: 300, Content: "192.0.2.9"}) {
		t.Fatalf("records = %+v, %v", records, err)
	}

	if _, found, err := manager.ZoneRecords(ctx, "web1.example.net.catalog.invalid"); err != nil || found {
		t.Fatalf("a server's list is shown as a zone: %v", err)
	}

	if records, found, err := manager.ZoneRecords(ctx, "missing.example"); err != nil || found || records != nil {
		t.Fatalf("records = %+v, %v", records, err)
	}
}

func TestLookupAsksEveryServer(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	fake.ask = func(_ context.Context, server netip.AddrPort, name string, _ uint16) (dnsquery.Answer, error) {
		switch server.String() {
		case "192.0.2.1:53":
			return soaAnswer(name, 5), nil
		case "192.0.2.2:53":
			return dnsquery.Answer{Code: dnsquery.Refused}, nil
		default:
			return dnsquery.Answer{}, errors.New("timeout")
		}
	}

	// .invalid never has nameservers on the internet.
	lookup, err := manager.LookupDomain(context.Background(), "example.invalid", []LookupServer{
		{"ns1.example.net", "192.0.2.1"}, {"ns2.example.net", "192.0.2.2"}, {"web1.example.net", "192.0.2.3"},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []LookupAnswer{
		{Name: "ns1.example.net", Address: "192.0.2.1", State: ZoneSynced, Serial: 5},
		{Name: "ns2.example.net", Address: "192.0.2.2", State: ZoneMissing},
		{Name: "web1.example.net", Address: "192.0.2.3", State: ZoneSilent},
	}

	if !slices.Equal(lookup.Servers, want) || len(lookup.Nameservers) != 0 {
		t.Fatalf("lookup = %+v", lookup)
	}
}

func TestInvalidSourcesAreRefused(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	for name, change := range map[string]func([]Source){
		"a path as a name":  func(s []Source) { s[0].Name = "../tsigkeys" },
		"no address":        func(s []Source) { s[0].Address = "" },
		"no key":            func(s []Source) { s[0].Secret = "" },
		"the same key name": func(s []Source) { s[1].KeyName = s[0].KeyName },
	} {
		sources := exampleSources()
		change(sources)

		if err := manager.ApplySources(context.Background(), sources); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	if len(fake.requests) != 0 {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestADNSServerAnswersWhenOneOfItsZonesIs(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	fake.zones["gone.example."], fake.settings["gone.example."] = map[string]apiRRset{}, apiZone{Kind: "Slave", Serial: 3}
	fake.zones["new.example."], fake.settings["new.example."] = map[string]apiRRset{}, apiZone{Kind: "Slave"}
	fake.zones["shop.example."], fake.settings["shop.example."] = map[string]apiRRset{}, apiZone{Kind: "Slave", Serial: 3}

	var asked []string

	answered := map[string]bool{"shop.example": true}
	fake.ask = func(_ context.Context, server netip.AddrPort, name string, kind uint16) (dnsquery.Answer, error) {
		if server.String() != "127.0.0.1:53" || kind != dnsquery.TypeSOA {
			t.Errorf("asked %s for type %d", server, kind)
		}

		asked = append(asked, name)

		if answered[name] {
			return soaAnswer(name, 3), nil
		}

		return dnsquery.Answer{Code: 2}, nil
	}

	if err := manager.Answers(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Nothing was copied for new.example yet, which is no trouble.
	if !slices.Equal(asked, []string{"gone.example", "shop.example"}) {
		t.Fatalf("asked = %v", asked)
	}

	answered["shop.example"] = false
	if err := manager.Answers(context.Background()); !errors.Is(err, ErrServer) {
		t.Fatalf("answering for no zone at all: %v", err)
	}
}

func TestADNSServerThatIsSilentDoesNotAnswer(t *testing.T) {
	for _, zones := range []map[string]apiZone{{}, {"shop.example.": {Kind: "Slave", Serial: 3}}} {
		fake, manager := newFakePowerDNS(t)
		for name, settings := range zones {
			fake.zones[name], fake.settings[name] = map[string]apiRRset{}, settings
		}

		silent := errors.New("timeout")
		fake.ask = func(context.Context, netip.AddrPort, string, uint16) (dnsquery.Answer, error) {
			return dnsquery.Answer{}, silent
		}

		if err := manager.Answers(context.Background()); !errors.Is(err, silent) {
			t.Errorf("%d zones: %v", len(zones), err)
		}

		// Without zones, any answer will do.
		fake.ask = func(context.Context, netip.AddrPort, string, uint16) (dnsquery.Answer, error) {
			return dnsquery.Answer{Code: dnsquery.Refused}, nil
		}

		if err := manager.Answers(context.Background()); (err == nil) != (len(zones) == 0) {
			t.Errorf("%d zones, refused: %v", len(zones), err)
		}

		fake.failWith = "Could not connect to the database"
		if err := manager.Answers(context.Background()); err == nil {
			t.Errorf("%d zones: answers without its database", len(zones))
		}
	}
}
