package dns

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/dnsquery"
)

const (
	firstKey  = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	secondKey = "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="
)

func signedZone(key string) Zone {
	zone := exampleZone()
	zone.SigningKey = key

	return zone
}

// publicOf is the public half of key.
func publicOf(t *testing.T, key string) string {
	t.Helper()

	pair, err := parseSigningKey(key)
	if err != nil {
		t.Fatal(err)
	}

	return pair.public
}

// signs fails unless PowerDNS signs the zone with key only, the way RAYXO has
// it; without a key it must not sign at all.
func (f *fakePowerDNS) signs(t *testing.T, zone, key string) {
	t.Helper()

	f.mu.Lock()
	defer f.mu.Unlock()

	if key == "" {
		if len(f.zoneKeys[zone]) > 0 || f.settings[zone].NSEC3Param != "" {
			t.Fatalf("%s is signed: %+v", zone, f.zoneKeys[zone])
		}

		return
	}

	keys := f.zoneKeys[zone]
	if len(keys) != 1 || !keys[0].Active || !keys[0].Published || keys[0].KeyType != "csk" || keys[0].DNSKey != dnskeyHeader+publicOf(t, key) {
		t.Fatalf("%s has the keys %+v", zone, keys)
	}

	if f.settings[zone].NSEC3Param != "1 0 0 -" {
		t.Fatalf("%s has NSEC3 %q", zone, f.settings[zone].NSEC3Param)
	}
}

func (f *fakePowerDNS) serial(zone string) string {
	for _, line := range f.records(zone) {
		if fields := strings.Fields(line); fields[1] == "SOA" {
			return fields[5]
		}
	}

	return ""
}

func TestAZoneWithAKeyIsSigned(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	// A new zone, and one that is there already.
	other := signedZone(firstKey)
	other.Name, other.Records = "example.org", nil

	if err := errors.Join(manager.Sync(ctx, other), manager.Sync(ctx, exampleZone())); err != nil {
		t.Fatal(err)
	}

	fake.signs(t, "example.org.", firstKey)
	fake.signs(t, "example.com.", "")

	before := fake.serial("example.com.")

	if err := manager.Sync(ctx, signedZone(firstKey)); err != nil {
		t.Fatal(err)
	}

	fake.signs(t, "example.com.", firstKey)

	if fake.serial("example.com.") == before {
		t.Fatal("the DNS servers would not copy the zone again: its serial is the same")
	}

	// Again changes nothing.
	fake.requests = nil

	if err := manager.Sync(ctx, signedZone(firstKey)); err != nil {
		t.Fatal(err)
	}

	if fake.count(http.MethodGet) != len(fake.requests) {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestSigningStopsForGood(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := manager.Sync(ctx, signedZone(firstKey)); err != nil {
		t.Fatal(err)
	}

	before := fake.serial("example.com.")

	if err := manager.Sync(ctx, exampleZone()); err != nil {
		t.Fatal(err)
	}

	fake.signs(t, "example.com.", "")

	if fake.serial("example.com.") == before {
		t.Fatal("the DNS servers would keep their signed copy: its serial is the same")
	}

	// The keys were gone already, but the rest never was.
	settings := fake.settings["example.com."]
	settings.NSEC3Param = nsec3Param
	fake.settings["example.com."] = settings

	if err := manager.Sync(ctx, exampleZone()); err != nil {
		t.Fatal(err)
	}

	fake.signs(t, "example.com.", "")
}

func TestTheZoneAlwaysHasTheKeyOfThePanel(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	for _, key := range []string{firstKey, secondKey, "", secondKey} {
		if err := manager.Sync(ctx, signedZone(key)); err != nil {
			t.Fatal(err)
		}

		fake.signs(t, "example.com.", key)
	}

	// A key that no longer signs, or settings that were never finished.
	fake.zoneKeys["example.com."][0].Active = false

	if err := manager.Sync(ctx, signedZone(secondKey)); err != nil {
		t.Fatal(err)
	}

	fake.signs(t, "example.com.", secondKey)

	settings := fake.settings["example.com."]
	settings.NSEC3Param = ""
	fake.settings["example.com."] = settings

	if err := manager.Sync(ctx, signedZone(secondKey)); err != nil {
		t.Fatal(err)
	}

	fake.signs(t, "example.com.", secondKey)
}

func TestTheDNSServersHearOfNewSignatures(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := errors.Join(manager.Sync(ctx, exampleZone()), manager.ApplyCluster(ctx, exampleCluster())); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{firstKey, ""} {
		fake.requests = nil

		if err := manager.Sync(ctx, signedZone(key)); err != nil {
			t.Fatal(err)
		}

		if !slices.Contains(fake.requests, "PUT /zones/example.com./notify") {
			t.Fatalf("requests = %v", fake.requests)
		}
	}
}

func TestAKeyThatIsNoKeyNeverReachesPowerDNS(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	for _, key := range []string{"no key", "AQE=", strings.Repeat("A", 43) + "=", firstKey + "\nActive: no"} {
		if err := manager.Sync(context.Background(), signedZone(key)); err == nil {
			t.Errorf("%q was accepted", key)
		} else if strings.Contains(err.Error(), key) {
			t.Errorf("the error gives the key away: %v", err)
		}
	}

	if len(fake.requests) > 0 {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestAnotherKeyOrNoneIsDrift(t *testing.T) {
	_, manager := newFakePowerDNS(t)
	ctx := context.Background()

	for _, test := range []struct{ has, wants, diff string }{
		{firstKey, firstKey, ""},
		{firstKey, secondKey, "another key"},
		{firstKey, "", "should not be"},
		{"", "", ""},
		{"", firstKey, "not signed"},
	} {
		if err := manager.Sync(ctx, signedZone(test.has)); err != nil {
			t.Fatal(err)
		}

		report, err := manager.CheckZone(ctx, signedZone(test.wants))
		if err != nil || len(report.Targets) != 1 {
			t.Fatalf("report = %+v, %v", report, err)
		}

		if target := report.Targets[0]; target.Drifted != (test.diff != "") || !strings.Contains(target.Diff, test.diff) {
			t.Errorf("signed with %q, wanted %q: %+v", test.has, test.wants, target)
		}
	}
}

func TestSignaturesAreNotShownAsRecords(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	ctx := context.Background()

	if err := manager.Sync(ctx, exampleZone()); err != nil {
		t.Fatal(err)
	}

	for _, kind := range []string{"RRSIG", "DNSKEY", "NSEC3PARAM"} {
		fake.zones["example.com."]["example.com. "+kind] = apiRRset{Name: "example.com.", Type: kind, TTL: 3600, Records: []apiRecord{{Content: "x"}}}
	}

	records, _, err := manager.ZoneRecords(ctx, "example.com")
	if err != nil || len(records) != 11 || slices.ContainsFunc(records, func(record ZoneRecord) bool { return isSigningType(record.Type) }) {
		t.Fatalf("records = %+v, %v", records, err)
	}

	fake.requests = nil

	if err := manager.Sync(ctx, exampleZone()); err != nil || fake.count(http.MethodPatch) != 0 {
		t.Fatalf("a sync touches what PowerDNS makes itself: %v, %v", fake.requests, err)
	}
}

// Answers PowerDNS gave for sign.example, good until 7 January 2027 (see
// dnsquery's tests for the rest of them).
const (
	signKey       = "eDLky/tclxUZLiGuc2aV8C43SxVAn8yRQOE04f7fSUtT8Webh8DVzFXIrIchNJ08T23A6D/JURgAQg7kNVXKqg=="
	signDNSKEY    = "0101030D7832E4CBFB5C9715192E21AE736695F02E374B15409FCC9140E134E1FEDF494B53F1679B87C0D5CC55C8AC8721349D3C4F6DC0E83FC9511800420EE43555CAAA"
	signDNSKEYSig = "00300D0200000E106B3ED5806B2326000656047369676E076578616D706C6500A3F97362F0E9CC316C73F04D75063F7D50B90C462BC2EC717BFEAD8FA571DE95FF4153E28CA41FAC3DC71BF9AA2D00496911C8E481DA2B097F3B8BBD4B400D57"
	proofName     = "rhv1ohdcok5qj1ut4e7u3hkos8aumvc9.sign.example"
	proof         = "010000000014E6D9BC7BA42AF4C21F8394AB2F5DC91B011806020006400000000002"
	brokenProof   = "01000000001406CD9E6BA0F158B1E60A019A75D3DEB2AFDFF2920006400000000002"
	proofSig      = "00320D0300000E106B3ED5806B2326000656047369676E076578616D706C65005193D3E7B7598065A901EFD9F4BD8B44E140FB4C858B6532BEA77F1D304C96140B2C764D0E6BD6ADD588945D84E830B6199FB74EACB986BC32CBC148F960D5B3"
)

func dataRecord(name string, kind uint16, value string) dnsquery.Record {
	data, err := hex.DecodeString(value)
	if err != nil {
		panic(err)
	}

	return dnsquery.Record{Name: name, Type: kind, Data: data}
}

func TestTheSignaturesOfEveryNameserverAreChecked(t *testing.T) {
	fake, manager := newFakePowerDNS(t)
	manager.config.Now = func() time.Time { return time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC) }

	key := []dnsquery.Record{
		dataRecord("sign.example", dnsquery.TypeDNSKEY, signDNSKEY), dataRecord("sign.example", dnsquery.TypeRRSIG, signDNSKEYSig),
	}
	signature := dataRecord(proofName, dnsquery.TypeRRSIG, proofSig)

	// What each server answers for the key, and for a name that is not there.
	servers := map[string]struct {
		keys, missing dnsquery.Answer
		err           error
		want          string
	}{
		"192.0.2.1": {
			keys:    dnsquery.Answer{Authoritative: true, Records: key},
			missing: dnsquery.Answer{Code: dnsquery.NXDomain, Authority: []dnsquery.Record{dataRecord(proofName, dnsquery.TypeNSEC3, proof), signature}},
			want:    SignaturesGood,
		},
		"192.0.2.2": {
			keys:    dnsquery.Answer{Authoritative: true, Records: key},
			missing: dnsquery.Answer{Code: dnsquery.NXDomain, Authority: []dnsquery.Record{dataRecord(proofName, dnsquery.TypeNSEC3, brokenProof), signature}},
			want:    SignaturesBroken,
		},
		"192.0.2.3": {
			keys:    dnsquery.Answer{Authoritative: true, Records: key},
			missing: dnsquery.Answer{Code: dnsquery.NXDomain},
			want:    SignaturesBroken,
		},
		"192.0.2.4": {keys: dnsquery.Answer{Authoritative: true, Records: key[:1]}, want: SignaturesBroken},
		"192.0.2.5": {keys: dnsquery.Answer{Authoritative: true}, want: SignaturesNone},
		"192.0.2.6": {keys: dnsquery.Answer{Code: dnsquery.Refused}, want: SignaturesMissing},
		"192.0.2.7": {err: errors.New("timeout"), want: SignaturesSilent},
	}

	fake.query = func(_ context.Context, server netip.AddrPort, name string, kind uint16, options dnsquery.Options) (dnsquery.Answer, error) {
		if !options.Signatures || options.Recurse {
			t.Errorf("options = %+v", options)
		}

		answers := servers[server.Addr().String()]
		if kind == dnsquery.TypeDNSKEY && name == "sign.example" {
			return answers.keys, answers.err
		}

		if !strings.HasSuffix(name, ".sign.example") {
			t.Errorf("asked for %s", name)
		}

		return answers.missing, answers.err
	}

	var asked []LookupServer
	for address := range servers {
		asked = append(asked, LookupServer{Name: "ns.example.net", Address: address})
	}

	answers, err := manager.CheckSignatures(context.Background(), "sign.example", signKey, asked)
	if err != nil || len(answers) != len(servers) {
		t.Fatalf("answers = %+v, %v", answers, err)
	}

	for _, answer := range answers {
		if want := servers[answer.Address].want; answer.State != want {
			t.Errorf("%s: %s, want %s", answer.Address, answer.State, want)
		}
	}

	// The zone has a key, but not this one.
	answers, err = manager.CheckSignatures(context.Background(), "sign.example", publicOf(t, firstKey), []LookupServer{{Name: "ns.example.net", Address: "192.0.2.1"}})
	if err != nil || answers[0].State != SignaturesOther {
		t.Fatalf("answers = %+v, %v", answers, err)
	}

	for _, test := range []struct{ zone, key, address string }{
		{"a b", signKey, "192.0.2.1"}, {"sign.example", "", "192.0.2.1"}, {"sign.example", firstKey, "192.0.2.1"}, {"sign.example", signKey, "ns1"},
	} {
		if _, err := manager.CheckSignatures(context.Background(), test.zone, test.key, []LookupServer{{Name: "ns.example.net", Address: test.address}}); err == nil {
			t.Errorf("%+v was accepted", test)
		}
	}
}

func TestARecordIsAskedForEverywhere(t *testing.T) {
	fake, manager := newFakePowerDNS(t)

	fake.query = func(_ context.Context, server netip.AddrPort, name string, kind uint16, options dnsquery.Options) (dnsquery.Answer, error) {
		if name != "*.example.com" || kind != dnsquery.TypeMX || options.Signatures {
			t.Errorf("asked for %s %d %+v", name, kind, options)
		}

		switch server.Addr().String() {
		case "192.0.2.1":
			return dnsquery.Answer{Authoritative: true, Records: []dnsquery.Record{
				{Type: dnsquery.TypeMX, Text: "10 a.example.net", TTL: 300}, {Type: dnsquery.TypeMX, Text: "20 b.example.net", TTL: 60}, {Type: dnsquery.TypeCNAME, Text: "c.example.net"},
			}}, nil
		case "192.0.2.2":
			return dnsquery.Answer{Code: dnsquery.NXDomain}, nil
		case "192.0.2.3":
			return dnsquery.Answer{Code: 2}, nil
		default:
			return dnsquery.Answer{}, errors.New("timeout")
		}
	}

	answers, err := manager.Query(context.Background(), "*.example.com", "MX", []QueryServer{
		{Address: "192.0.2.1"}, {Address: "192.0.2.2", Recurse: true}, {Address: "192.0.2.2"}, {Address: "192.0.2.3", Recurse: true}, {Address: "192.0.2.4", Recurse: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []QueryAnswer{
		{Address: "192.0.2.1", Answered: true, Values: []string{"10 a.example.net", "20 b.example.net"}, TTL: 60},
		{Address: "192.0.2.2", Answered: true, Values: []string{}},
		// A nameserver that does not answer for the zone itself.
		{Address: "192.0.2.2", Values: []string{}},
		{Address: "192.0.2.3", Values: []string{}},
		{Address: "192.0.2.4", Values: []string{}},
	}

	if !slices.EqualFunc(answers, want, func(a, b QueryAnswer) bool {
		return a.Address == b.Address && a.Answered == b.Answered && a.TTL == b.TTL && a.Values != nil && slices.Equal(a.Values, b.Values)
	}) {
		t.Fatalf("answers = %+v", answers)
	}

	for _, test := range []struct{ name, kind, address string }{
		{"example.com", "ANY", "192.0.2.1"}, {"com", "A", "192.0.2.1"}, {"", "A", "192.0.2.1"}, {"a b.com", "A", "192.0.2.1"},
		{"a b.example.com", "A", "192.0.2.1"}, {"example.com", "A", "resolver"},
	} {
		if _, err := manager.Query(context.Background(), test.name, test.kind, []QueryServer{{Address: test.address}}); err == nil {
			t.Errorf("%+v was accepted", test)
		}
	}
}
