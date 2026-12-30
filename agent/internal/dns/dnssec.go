package dns

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"

	"rayxo/agent/internal/dnsquery"
	"rayxo/agent/internal/validate"
)

// A zone with DNSSEC has one key, which signs everything in it (a combined
// signing key, ECDSA P-256 with SHA-256). The panel makes it and keeps it: the
// domain's registrar publishes the key's digest (the DS record), so a zone
// that is made again must have the same key, or no resolver that checks
// DNSSEC accepts its answers. PowerDNS signs each answer when it is asked, and
// hands copies of the zone to the DNS servers signed.
const (
	// dnskeyHeader is the part of a DNSKEY before the key: that of a zone,
	// whose digest is at the registrar; DNSSEC; ECDSA P-256 with SHA-256.
	dnskeyHeader = "257 3 13 "
	// nsec3Param has PowerDNS prove that a name does not exist without giving
	// away the names around it. No salt and no extra rounds, as RFC 9276 asks.
	nsec3Param = "1 0 0 -"

	// maxQueryServers is how many servers one call asks.
	maxQueryServers = 24
)

// What a nameserver answers for a zone with DNSSEC.
const (
	// SignaturesGood means that it answers with the zone's key and that its
	// signatures hold, also for a name that does not exist.
	SignaturesGood = "signed"
	// SignaturesNone means that it answers without signatures.
	SignaturesNone = "unsigned"
	// SignaturesOther means that it answers with another key.
	SignaturesOther = "other_key"
	// SignaturesBroken means that signatures are missing or do not hold.
	SignaturesBroken = "broken"
	// SignaturesMissing means that it does not answer for the zone.
	SignaturesMissing = "missing"
	// SignaturesSilent means that it does not answer at all.
	SignaturesSilent = "silent"
)

// queryTypes are the record types Query asks for, by name.
var queryTypes = map[string]uint16{
	"A": dnsquery.TypeA, "AAAA": dnsquery.TypeAAAA, "CNAME": dnsquery.TypeCNAME, "MX": dnsquery.TypeMX,
	"TXT": dnsquery.TypeTXT, "SRV": dnsquery.TypeSRV, "CAA": dnsquery.TypeCAA, "NS": dnsquery.TypeNS,
}

type queryFunc func(ctx context.Context, server netip.AddrPort, name string, kind uint16, options dnsquery.Options) (dnsquery.Answer, error)

// apiCryptoKey is PowerDNS's API object for a zone's key.
type apiCryptoKey struct {
	ID         int    `json:"id,omitempty"`
	KeyType    string `json:"keytype,omitempty"`
	Active     bool   `json:"active"`
	Published  bool   `json:"published"`
	DNSKey     string `json:"dnskey,omitempty"`
	PrivateKey string `json:"privatekey,omitempty"`
}

// signingKey is a zone's key pair, from the private half as the panel keeps
// it: the number itself, 32 bytes in base64.
type signingKey struct {
	private string
	public  string
}

func parseSigningKey(text string) (signingKey, error) {
	number, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return signingKey{}, errors.New("the DNSSEC key is not valid")
	}

	key, err := ecdh.P256().NewPrivateKey(number)
	if err != nil {
		return signingKey{}, errors.New("the DNSSEC key is not valid")
	}

	// The public half without its first byte, which says that it is whole.
	return signingKey{private: text, public: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()[1:])}, nil
}

// file is the key in the form PowerDNS (and BIND) keep keys in.
func (k signingKey) file() string {
	return "Private-key-format: v1.2\nAlgorithm: 13 (ECDSAP256SHA256)\nPrivateKey: " + k.private + "\n"
}

// applySigning has PowerDNS sign the zone with exactly the key the panel
// keeps for it, or not at all without one, and reports whether that took a
// change. Every change also moves the zone's serial, so the DNS servers copy
// the zone again.
func (m *Manager) applySigning(ctx context.Context, zone Zone, current apiZone) (bool, error) {
	if zone.SigningKey == "" {
		// Without keys but with the settings: it was not finished.
		if !current.DNSSEC && current.NSEC3Param == "" {
			return false, nil
		}

		return true, m.stopSigning(ctx, zone.Name)
	}

	key, err := parseSigningKey(zone.SigningKey)
	if err != nil {
		return false, err
	}

	keys, err := m.zoneKeys(ctx, zone.Name)
	if err != nil {
		return false, err
	}

	others, found := otherKeys(keys, key)
	if found && len(others) == 0 && current.NSEC3Param == nsec3Param {
		return false, nil
	}

	path := zonePath(zone.Name) + "/cryptokeys"

	if !found {
		if err := m.send(ctx, http.MethodPost, path, apiCryptoKey{
			KeyType: "csk", Active: true, Published: true, PrivateKey: key.file(),
		}, nil); err != nil {
			return false, err
		}
	}

	for _, other := range others {
		if err := m.send(ctx, http.MethodDelete, path+"/"+strconv.Itoa(other.ID), nil, nil); err != nil {
			return false, err
		}
	}

	// This also has PowerDNS work out the order of the names in the zone,
	// which the proofs that a name does not exist are made from.
	return true, m.send(ctx, http.MethodPut, zonePath(zone.Name), map[string]string{"nsec3param": nsec3Param}, nil)
}

// stopSigning takes the zone's keys away one by one, and then its NSEC3
// settings. Asked to do both itself ("dnssec": false), PowerDNS looks whether
// the keys are gone before others can see the change, through a cache that any
// question about the zone fills again with them, and refuses. That is nearly
// every time for a zone that is asked for all the time.
func (m *Manager) stopSigning(ctx context.Context, zone string) error {
	keys, err := m.zoneKeys(ctx, zone)
	if err != nil {
		return err
	}

	for _, key := range keys {
		if err := m.send(ctx, http.MethodDelete, zonePath(zone)+"/cryptokeys/"+strconv.Itoa(key.ID), nil, nil); err != nil {
			return err
		}
	}

	return m.send(ctx, http.MethodPut, zonePath(zone), map[string]string{"nsec3param": ""}, nil)
}

// signingDiffers says what is wrong with how PowerDNS signs the zone, or
// nothing when it is as applySigning would leave it.
func (m *Manager) signingDiffers(ctx context.Context, zone Zone, current apiZone) (string, error) {
	if zone.SigningKey == "" {
		if current.DNSSEC || current.NSEC3Param != "" {
			return "zone is signed (DNSSEC) but should not be", nil
		}

		return "", nil
	}

	if !current.DNSSEC {
		return "zone is not signed (DNSSEC)", nil
	}

	key, err := parseSigningKey(zone.SigningKey)
	if err != nil {
		return "", err
	}

	keys, err := m.zoneKeys(ctx, zone.Name)
	if err != nil {
		return "", err
	}

	if others, found := otherKeys(keys, key); !found || len(others) > 0 {
		return "zone is signed with another key (DNSSEC)", nil
	}

	if current.NSEC3Param != nsec3Param {
		return "zone has other DNSSEC settings (NSEC3)", nil
	}

	return "", nil
}

// zoneKeys returns the keys PowerDNS has for a zone, without their private
// halves.
func (m *Manager) zoneKeys(ctx context.Context, zone string) ([]apiCryptoKey, error) {
	var keys []apiCryptoKey

	return keys, m.send(ctx, http.MethodGet, zonePath(zone)+"/cryptokeys", nil, &keys)
}

// otherKeys returns the keys that are not key, or that are but do not sign,
// and whether key is there and signs.
func otherKeys(keys []apiCryptoKey, key signingKey) ([]apiCryptoKey, bool) {
	var others []apiCryptoKey

	found := false

	for _, candidate := range keys {
		if !found && candidate.Active && candidate.Published && candidate.DNSKey == dnskeyHeader+key.public {
			found = true

			continue
		}

		others = append(others, candidate)
	}

	return others, found
}

// isSigningType reports whether records of the type only serve DNSSEC, and
// are made by PowerDNS itself.
func isSigningType(kind string) bool {
	switch kind {
	case "RRSIG", "DNSKEY", "NSEC", "NSEC3", "NSEC3PARAM", "CDS", "CDNSKEY":
		return true
	}

	return false
}

// SignatureAnswer is how one nameserver answers for a zone with DNSSEC.
type SignatureAnswer struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	State   string `json:"state"`
}

// CheckSignatures asks every server for the zone and reports whether its
// answers hold for a resolver that trusts publicKey, the public half of the
// zone's key (64 bytes in base64).
func (m *Manager) CheckSignatures(ctx context.Context, zone, publicKey string, servers []LookupServer) ([]SignatureAnswer, error) {
	if err := validate.Domain(zone); err != nil {
		return nil, err
	}

	raw, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil {
		return nil, errors.New("the DNSSEC key is not valid")
	}

	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append([]byte{4}, raw...))
	if err != nil {
		return nil, errors.New("the DNSSEC key is not valid")
	}

	addresses, err := serverAddresses(servers)
	if err != nil {
		return nil, err
	}

	answers := make([]SignatureAnswer, len(servers))

	var wait sync.WaitGroup

	for i, server := range servers {
		wait.Go(func() {
			answers[i] = SignatureAnswer{
				Name: server.Name, Address: server.Address, State: m.signatureState(ctx, addresses[i], zone, raw, key),
			}
		})
	}

	wait.Wait()

	return answers, ctx.Err()
}

func (m *Manager) signatureState(ctx context.Context, server netip.AddrPort, zone string, raw []byte, key *ecdsa.PublicKey) string {
	options := dnsquery.Options{Signatures: true}

	answer, err := m.config.Query(ctx, server, zone, dnsquery.TypeDNSKEY, options)
	if err != nil {
		return SignaturesSilent
	}

	if !answer.Authoritative || answer.Code != dnsquery.Success {
		return SignaturesMissing
	}

	keys, ours := 0, false

	for _, record := range answer.Records {
		if record.Type == dnsquery.TypeDNSKEY {
			keys++
			// Behind the two bytes of flags, the protocol and the algorithm.
			ours = ours || (len(record.Data) == 4+len(raw) && string(record.Data[4:]) == string(raw))
		}
	}

	switch {
	case keys == 0:
		return SignaturesNone
	case !ours:
		return SignaturesOther
	case dnsquery.Verify(answer.Records, dnsquery.TypeDNSKEY, zone, key, m.config.Now()) != nil:
		return SignaturesBroken
	}

	// A server can have good signatures for the records there are and still
	// fail to prove that others are not there, such as one that copied the
	// zone before it knew DNSSEC. No one has this name.
	random := make([]byte, 8)
	_, _ = rand.Read(random)

	answer, err = m.config.Query(ctx, server, "rayxo-"+hex.EncodeToString(random)+"."+zone, dnsquery.TypeTXT, options)
	if err != nil {
		return SignaturesSilent
	}

	if dnsquery.Verify(answer.Authority, dnsquery.TypeNSEC3, zone, key, m.config.Now()) != nil {
		return SignaturesBroken
	}

	return SignaturesGood
}

// QueryServer is a server to ask for a record: a nameserver, or a resolver
// that finds the answer elsewhere.
type QueryServer struct {
	Address string `json:"address"`
	Recurse bool   `json:"recurse"`
}

// QueryAnswer is what one server answers.
type QueryAnswer struct {
	Address string `json:"address"`
	// Answered is false when no answer came, or one that says the server
	// could not or would not find out.
	Answered bool `json:"answered"`
	// Values are the records' values, and TTL is how many seconds the server
	// may still give this answer.
	Values []string `json:"values"`
	TTL    uint32   `json:"ttl"`
}

// Query asks every server for the records of name with the type.
func (m *Manager) Query(ctx context.Context, name, kind string, servers []QueryServer) ([]QueryAnswer, error) {
	number, known := queryTypes[kind]
	if !known {
		return nil, fmt.Errorf("records of type %q cannot be asked for", kind)
	}

	// Every name a zone may hold, a wildcard too, is a name of two labels or
	// under one.
	labels := strings.Split(name, ".")
	domain := strings.Join(labels[max(0, len(labels)-2):], ".")

	if err := validate.Domain(domain); err != nil {
		return nil, err
	}

	if err := checkName(domain, name); err != nil {
		return nil, err
	}

	if len(servers) > maxQueryServers {
		return nil, fmt.Errorf("at most %d servers can be asked", maxQueryServers)
	}

	answers := make([]QueryAnswer, len(servers))
	addresses := make([]netip.AddrPort, len(servers))

	for i, server := range servers {
		address, err := serverAddress(server.Address)
		if err != nil {
			return nil, err
		}

		addresses[i] = address
	}

	var wait sync.WaitGroup

	for i, server := range servers {
		wait.Go(func() {
			answers[i] = QueryAnswer{Address: server.Address, Values: []string{}}

			answer, err := m.config.Query(ctx, addresses[i], name, number, dnsquery.Options{Recurse: server.Recurse})
			if err != nil || (answer.Code != dnsquery.Success && answer.Code != dnsquery.NXDomain) || (!server.Recurse && !answer.Authoritative) {
				return
			}

			answers[i].Answered = true

			for _, record := range answer.Records {
				if record.Type != number {
					continue
				}

				answers[i].Values = append(answers[i].Values, record.Text)

				if answers[i].TTL == 0 || record.TTL < answers[i].TTL {
					answers[i].TTL = record.TTL
				}
			}
		})
	}

	wait.Wait()

	return answers, ctx.Err()
}

// serverAddresses is where the servers answer, once they are checked.
func serverAddresses(servers []LookupServer) ([]netip.AddrPort, error) {
	if len(servers) > MaxLookupServers {
		return nil, fmt.Errorf("at most %d servers can be asked", MaxLookupServers)
	}

	addresses := make([]netip.AddrPort, len(servers))

	for i, server := range servers {
		if err := validate.Domain(server.Name); err != nil {
			return nil, err
		}

		address, err := serverAddress(server.Address)
		if err != nil {
			return nil, err
		}

		addresses[i] = address
	}

	return addresses, nil
}
