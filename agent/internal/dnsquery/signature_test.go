package dnsquery

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"
)

// Answers PowerDNS 4.8.3 gave for a zone signed with zoneKey, good from 17
// December 2026 to 7 January 2027.
const (
	zoneKey = "eDLky/tclxUZLiGuc2aV8C43SxVAn8yRQOE04f7fSUtT8Webh8DVzFXIrIchNJ08T23A6D/JURgAQg7kNVXKqg=="

	dnskeyAnswer = `
sign.example 48 0101030D7832E4CBFB5C9715192E21AE736695F02E374B15409FCC9140E134E1FEDF494B53F1679B87C0D5CC55C8AC8721349D3C4F6DC0E83FC9511800420EE43555CAAA
sign.example 46 00300D0200000E106B3ED5806B2326000656047369676E076578616D706C6500A3F97362F0E9CC316C73F04D75063F7D50B90C462BC2EC717BFEAD8FA571DE95FF4153E28CA41FAC3DC71BF9AA2D00496911C8E481DA2B097F3B8BBD4B400D57`

	noSuchName = `
nnasfeiid5rg7ctf02upvv9k9lo7qj1q.sign.example 50 010000000014DC7E1C45ACC50BA987DD238FE1C698E215EB7D89000762000000000290
nnasfeiid5rg7ctf02upvv9k9lo7qj1q.sign.example 46 00320D0300000E106B3ED5806B2326000656047369676E076578616D706C650010CF00AF8711591438FC276A817F6EB13D38A35F9BFA6A03ACE62BDCC5ED07D433B180A2354D13ECFCBBDA5541A1727678DE10A98B77A14BB3C871784EBDFF28
rhv1ohdcok5qj1ut4e7u3hkos8aumvc9.sign.example 50 010000000014E6D9BC7BA42AF4C21F8394AB2F5DC91B011806020006400000000002
rhv1ohdcok5qj1ut4e7u3hkos8aumvc9.sign.example 46 00320D0300000E106B3ED5806B2326000656047369676E076578616D706C65005193D3E7B7598065A901EFD9F4BD8B44E140FB4C858B6532BEA77F1D304C96140B2C764D0E6BD6ADD588945D84E830B6199FB74EACB986BC32CBC148F960D5B3`
)

// records reads "name type value" lines, the value in hexadecimal.
func records(t *testing.T, text string) []Record {
	t.Helper()

	types := map[string]uint16{"46": TypeRRSIG, "48": TypeDNSKEY, "50": TypeNSEC3}

	var out []Record

	for line := range strings.Lines(strings.TrimSpace(text)) {
		fields := strings.Fields(line)

		data, err := hex.DecodeString(fields[2])
		if err != nil {
			t.Fatal(err)
		}

		out = append(out, Record{Name: fields[0], Type: types[fields[1]], Data: data})
	}

	return out
}

func publicKey(t *testing.T, text string) *ecdsa.PublicKey {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}

	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append([]byte{4}, raw...))
	if err != nil {
		t.Fatal(err)
	}

	return key
}

var whileSigned = time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

func TestTheSignaturesOfPowerDNSHold(t *testing.T) {
	key := publicKey(t, zoneKey)

	if err := Verify(records(t, dnskeyAnswer), TypeDNSKEY, "sign.example", key, whileSigned); err != nil {
		t.Error(err)
	}

	if err := Verify(records(t, noSuchName), TypeNSEC3, "sign.example", key, whileSigned); err != nil {
		t.Error(err)
	}
}

func TestSignaturesThatDoNotHoldAreRefused(t *testing.T) {
	// The same answer from a server that copied the zone before it knew
	// DNSSEC: the proof names another neighbour than the one that was signed.
	brokenProof := strings.Replace(noSuchName, "E6D9BC7BA42AF4C21F8394AB2F5DC91B01180602", "06CD9E6BA0F158B1E60A019A75D3DEB2AFDFF292", 1)
	otherKey := "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

	generated, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), mustDecode(t, otherKey))
	if err != nil {
		t.Fatal(err)
	}

	unsigned := slices.DeleteFunc(records(t, noSuchName), func(record Record) bool { return record.Type == TypeRRSIG })
	key := publicKey(t, zoneKey)

	for name, test := range map[string]struct {
		records []Record
		zone    string
		key     *ecdsa.PublicKey
		now     time.Time
	}{
		"another value":      {records(t, brokenProof), "sign.example", key, whileSigned},
		"another key":        {records(t, noSuchName), "sign.example", &generated.PublicKey, whileSigned},
		"another zone":       {records(t, noSuchName), "example", key, whileSigned},
		"expired":            {records(t, noSuchName), "sign.example", key, whileSigned.AddDate(0, 1, 0)},
		"not yet good":       {records(t, noSuchName), "sign.example", key, whileSigned.AddDate(0, -1, 0)},
		"no signatures":      {unsigned, "sign.example", key, whileSigned},
		"no record":          {nil, "sign.example", key, whileSigned},
		"only the other one": {records(t, dnskeyAnswer), "sign.example", key, whileSigned},
	} {
		if err := Verify(test.records, TypeNSEC3, test.zone, test.key, test.now); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCutOffSignaturesAreRefusedWithoutAPanic(t *testing.T) {
	key := publicKey(t, zoneKey)
	whole := records(t, dnskeyAnswer)

	for size := range len(whole[1].Data) {
		cut := []Record{whole[0], {Name: whole[1].Name, Type: TypeRRSIG, Data: whole[1].Data[:size]}}

		if err := Verify(cut, TypeDNSKEY, "sign.example", key, whileSigned); err == nil {
			t.Fatalf("a signature of %d bytes holds", size)
		}
	}
}

func mustDecode(t *testing.T, text string) []byte {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}

	return raw
}
