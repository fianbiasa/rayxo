package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"rayxo/agent/internal/dnsquery"
	"rayxo/agent/internal/validate"
)

// A DNS server (setup.sh --mode dns-server) answers for the zones of any
// number of RAYXO servers. For each it follows the server's catalog zone with
// that server's own key; PowerDNS creates, updates and deletes the zones on
// it. A domain belongs to the server that listed it first: another server
// that lists it too is a clash, which changes nothing until the first lets go
// of it or an administrator chooses the other.

const (
	// MaxSources is the most servers one DNS server answers for.
	MaxSources = 500
	// MaxLookupServers is the most servers one domain is asked about at.
	MaxLookupServers = 10

	// lookupTimeout bounds asking the internet for a domain's nameservers.
	lookupTimeout = 5 * time.Second

	// maxAsked is the most zones Answers asks about before it gives up.
	maxAsked = 100
)

// Source is a server whose zones this DNS server answers for.
type Source struct {
	// Name is the server's host name, and Address where its zones are copied
	// from.
	Name    string `json:"name"`
	Address string `json:"address"`
	KeyName string `json:"key_name"`
	Secret  string `json:"secret"`
}

// ValidateSources returns an error unless sources can be applied as they are.
func ValidateSources(sources []Source) error {
	if len(sources) > MaxSources {
		return fmt.Errorf("a DNS server can answer for at most %d servers", MaxSources)
	}

	names, keys := map[string]bool{}, map[string]bool{}

	for _, source := range sources {
		if err := validateServer(source.Name); err != nil {
			return err
		}

		if err := validatePeer(source.Address, source.KeyName, source.Secret); err != nil {
			return err
		}

		if names[source.Name] || keys[source.KeyName] {
			return fmt.Errorf("server %s is given twice", source.Name)
		}

		names[source.Name], keys[source.KeyName] = true, true
	}

	return nil
}

// ApplySources makes this DNS server answer for exactly the servers given.
// The zones of a server that is no longer among them are deleted.
func (m *Manager) ApplySources(ctx context.Context, sources []Source) error {
	if err := ValidateSources(sources); err != nil {
		return err
	}

	m.cluster.Lock()
	defer m.cluster.Unlock()

	zones, err := m.listZones(ctx)
	if err != nil {
		return err
	}

	_, owners, err := m.ownership(ctx, zones)
	if err != nil {
		return err
	}

	wanted := map[string]bool{}
	for _, source := range sources {
		wanted[absolute(catalogOf(source.Name))] = true
	}

	for _, zone := range zones {
		if isCatalog(zone) && !wanted[zone.Name] {
			if err := m.dropCatalog(ctx, zone.Name); err != nil {
				return err
			}
		}
	}

	// Only once its list is gone, or PowerDNS could bring a zone back.
	for zone, catalog := range owners {
		if !wanted[catalog] {
			if err := m.deleteZone(ctx, strings.TrimSuffix(zone, ".")); err != nil {
				return err
			}
		}
	}

	for _, source := range sources {
		if err := m.putSource(ctx, source); err != nil {
			return err
		}
	}

	return nil
}

// isCatalog reports whether zone is the list of a server's zones.
func isCatalog(zone apiZone) bool {
	return strings.EqualFold(zone.Kind, "Consumer")
}

// dropCatalog deletes a server's list and its key.
func (m *Manager) dropCatalog(ctx context.Context, name string) error {
	catalog, _, err := m.getZone(ctx, strings.TrimSuffix(name, "."))
	if err != nil {
		return err
	}

	if err := m.deleteZone(ctx, strings.TrimSuffix(name, ".")); err != nil {
		return err
	}

	for _, key := range catalog.SlaveTSIGKeys {
		if err := m.deleteKey(ctx, strings.TrimSuffix(key, ".")); err != nil {
			return err
		}
	}

	return nil
}

// list is a server's list of zones, as it was last copied.
type list struct {
	members []string
	// copied is whether it ever was.
	copied bool
}

// ownership returns every server's list, by the name of its catalog zone, and
// the catalog zone each copied zone belongs to.
//
// PowerDNS says the latter only when asked for one zone, not when it lists
// them all. So a zone is taken to belong to the only server that lists it, if
// it is copied from that server's address, and asked for by itself otherwise:
// those are the few that several servers have.
func (m *Manager) ownership(ctx context.Context, zones []apiZone) (map[string]list, map[string]string, error) {
	lists, listedBy := map[string]list{}, map[string][]apiZone{}

	for _, zone := range zones {
		if !isCatalog(zone) {
			continue
		}

		members, copied, err := m.members(ctx, zone.Name)
		if err != nil {
			return nil, nil, err
		}

		lists[zone.Name] = list{members: members, copied: copied}

		for _, member := range members {
			listedBy[absolute(member)] = append(listedBy[absolute(member)], zone)
		}
	}

	owners := map[string]string{}

	for _, zone := range zones {
		if isCatalog(zone) || ownZone(zone) {
			continue
		}

		if by := listedBy[zone.Name]; len(by) == 1 && slices.Equal(by[0].Masters, zone.Masters) {
			owners[zone.Name] = by[0].Name

			continue
		}

		full, found, err := m.getZone(ctx, strings.TrimSuffix(zone.Name, "."))
		if err != nil {
			return nil, nil, err
		}

		if found && full.Catalog != "" {
			owners[zone.Name] = full.Catalog
		}
	}

	return lists, owners, nil
}

// putSource makes this DNS server follow source.
func (m *Manager) putSource(ctx context.Context, source Source) error {
	if err := m.putKey(ctx, source.KeyName, source.Secret); err != nil {
		return err
	}

	name := catalogOf(source.Name)
	keys := []string{absolute(source.KeyName)}
	masters := []string{source.Address}

	current, found, err := m.getZone(ctx, name)
	if err != nil {
		return err
	}

	switch {
	case !found:
		if err := m.send(ctx, http.MethodPost, "/zones", map[string]any{
			"name":               absolute(name),
			"kind":               "Consumer",
			"soa_edit_api":       "",
			"masters":            masters,
			"slave_tsig_key_ids": keys,
			"nameservers":        []string{},
		}, nil); err != nil {
			return err
		}
	case slices.Equal(current.Masters, masters) && slices.Equal(current.SlaveTSIGKeys, keys):
		return nil
	default:
		if err := m.send(ctx, http.MethodPut, zonePath(name), map[string]any{
			"kind": "Consumer", "masters": masters, "slave_tsig_key_ids": keys,
		}, nil); err != nil {
			return err
		}

		// The key before a new join code no longer opens anything.
		for _, key := range current.SlaveTSIGKeys {
			if !slices.Contains(keys, key) {
				if err := m.deleteKey(ctx, strings.TrimSuffix(key, ".")); err != nil {
					return err
				}
			}
		}
	}

	return m.retrieve(ctx, name)
}

// retrieve has PowerDNS copy the zone again now, in the background.
func (m *Manager) retrieve(ctx context.Context, name string) error {
	return m.send(ctx, http.MethodPut, zonePath(name)+"/axfr-retrieve", nil, nil)
}

// SourceStatus is how a server's zones arrive on this DNS server.
type SourceStatus struct {
	Name string `json:"name"`
	// Reachable is whether its DNS server answers this one.
	Reachable bool `json:"reachable"`
	// Joined is whether its list of zones was ever copied: the server has
	// used the join code, and its key works.
	Joined bool `json:"joined"`
	// CopiedAt is when that was last done, in Unix time.
	CopiedAt int64 `json:"copied_at"`
	// Zones counts the zones it is the source of here.
	Zones int `json:"zones"`
}

// CopiedZone is a zone this DNS server answers for.
type CopiedZone struct {
	Name string `json:"name"`
	// Source is the server it comes from.
	Source string `json:"source"`
	// Serial is its version; 0 while it was never copied.
	Serial uint32 `json:"serial"`
	// CheckedAt is when the source was last asked for a newer version.
	CheckedAt int64 `json:"checked_at"`
}

// Clash is a zone that more than one server has.
type Clash struct {
	Zone string `json:"zone"`
	// Owner is the server whose copy is answered, and Source the one whose is
	// not.
	Owner  string `json:"owner"`
	Source string `json:"source"`
}

// SourcesStatus is everything this DNS server answers for.
type SourcesStatus struct {
	Sources []SourceStatus `json:"sources"`
	Zones   []CopiedZone   `json:"zones"`
	Clashes []Clash        `json:"clashes"`
}

// SourcesStatus reports every server this DNS server answers for with its
// zones, and the zones more than one of them has.
func (m *Manager) SourcesStatus(ctx context.Context) (SourcesStatus, error) {
	status := SourcesStatus{Sources: []SourceStatus{}, Zones: []CopiedZone{}, Clashes: []Clash{}}

	zones, err := m.listZones(ctx)
	if err != nil {
		return status, err
	}

	lists, owners, err := m.ownership(ctx, zones)
	if err != nil {
		return status, err
	}

	copied := map[string]int{}

	for _, zone := range zones {
		if catalog, exists := owners[zone.Name]; exists {
			copied[catalog]++
			status.Zones = append(status.Zones, CopiedZone{
				Name: strings.TrimSuffix(zone.Name, "."), Source: serverOf(catalog), Serial: zone.Serial, CheckedAt: zone.LastCheck,
			})
		}
	}

	var wait sync.WaitGroup

	for _, zone := range zones {
		if !isCatalog(zone) {
			continue
		}

		source := SourceStatus{
			Name: serverOf(zone.Name), Joined: lists[zone.Name].copied, CopiedAt: zone.LastCheck, Zones: copied[zone.Name],
		}

		for _, member := range lists[zone.Name].members {
			if owner, exists := owners[absolute(member)]; exists && owner != zone.Name {
				status.Clashes = append(status.Clashes, Clash{Zone: member, Owner: serverOf(owner), Source: source.Name})
			}
		}

		status.Sources = append(status.Sources, source)
	}

	limit := make(chan struct{}, questions)

	for i, zone := range slices.DeleteFunc(slices.Clone(zones), func(zone apiZone) bool { return !isCatalog(zone) }) {
		wait.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()

			status.Sources[i].Reachable = m.answersAtAll(ctx, zone)
		})
	}

	wait.Wait()

	return status, ctx.Err()
}

// answersAtAll reports whether the server catalog comes from gives any DNS
// answer to this one.
func (m *Manager) answersAtAll(ctx context.Context, catalog apiZone) bool {
	if len(catalog.Masters) == 0 {
		return false
	}

	server, err := serverAddress(catalog.Masters[0])
	if err != nil {
		return false
	}

	_, err = m.config.Ask(ctx, server, strings.TrimSuffix(catalog.Name, "."), dnsquery.TypeSOA)

	return err == nil
}

// serverOf is the server whose catalog zone is named catalog.
func serverOf(catalog string) string {
	return strings.TrimSuffix(strings.TrimSuffix(catalog, "."), catalogSuffix)
}

// members returns the zones on the list of a server, whose catalog zone is
// named catalog, and whether the list was ever copied. PowerDNS keeps the
// list's records: <id>.zones.<catalog> points at each zone.
func (m *Manager) members(ctx context.Context, catalog string) ([]string, bool, error) {
	full, found, err := m.getZone(ctx, strings.TrimSuffix(catalog, "."))
	if err != nil || !found {
		return nil, false, err
	}

	var (
		members []string
		copied  bool
	)

	for _, rrset := range full.RRsets {
		switch rrset.Type {
		case "SOA":
			copied = true
		case "PTR":
			for _, record := range rrset.Records {
				members = append(members, strings.TrimSuffix(record.Content, "."))
			}
		}
	}

	slices.Sort(members)

	return members, copied, nil
}

// RefreshSources copies the list again of every server that lists a zone
// nobody answers for: it clashed until its owner let go of it just now. It
// returns those zones. It also tries every server named in since whose list
// was not copied after that Unix time, when its key or address changed:
// PowerDNS would only find out whether the new one works at the next change.
func (m *Manager) RefreshSources(ctx context.Context, since map[string]int64) ([]string, error) {
	m.cluster.RLock()
	defer m.cluster.RUnlock()

	zones, err := m.listZones(ctx)
	if err != nil {
		return nil, err
	}

	exists := map[string]bool{}
	for _, zone := range zones {
		exists[strings.TrimSuffix(zone.Name, ".")] = true
	}

	freed := []string{}

	for _, zone := range zones {
		if !isCatalog(zone) {
			continue
		}

		members, _, err := m.members(ctx, zone.Name)
		if err != nil {
			return nil, err
		}

		missing := slices.DeleteFunc(members, func(name string) bool { return exists[name] })
		if len(missing) == 0 && zone.LastCheck >= since[serverOf(zone.Name)] {
			continue
		}

		if err := m.retrieve(ctx, strings.TrimSuffix(zone.Name, ".")); err != nil {
			return nil, err
		}

		freed = append(freed, missing...)
	}

	return freed, nil
}

// ErrNotListed means the server chosen for a zone does not have it.
var ErrNotListed = errors.New("that server does not have this domain")

// ClaimZone makes source the server the zone comes from, when another server
// that also has it came first.
func (m *Manager) ClaimZone(ctx context.Context, zone, source string) error {
	if err := errors.Join(validate.Domain(zone), validateServer(source)); err != nil {
		return err
	}

	m.cluster.Lock()
	defer m.cluster.Unlock()

	catalog := catalogOf(source)

	members, _, err := m.members(ctx, catalog)
	if err != nil {
		return err
	}

	if !slices.Contains(members, zone) {
		return ErrNotListed
	}

	current, found, err := m.getZone(ctx, zone)
	if err != nil {
		return err
	}

	if found && current.Catalog == absolute(catalog) {
		return nil
	}

	if found {
		if err := m.deleteZone(ctx, zone); err != nil {
			return err
		}
	}

	if err := m.retrieve(ctx, catalog); err != nil {
		return err
	}

	// PowerDNS copies in the background. Nothing else may look at the lists
	// before the zone is back, or its old owner could be the faster one.
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	for {
		current, found, err := m.getZone(ctx, zone)
		if err != nil {
			return err
		}

		if found && current.Catalog == absolute(catalog) {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("%s could not be copied from %s yet; this server tries again by itself", zone, source)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// ZoneRecord is one record of a copied zone, as PowerDNS answers it.
type ZoneRecord struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	TTL     int    `json:"ttl"`
	Content string `json:"content"`
}

// ZoneRecords returns the records this server answers for the zone, and
// whether it has the zone at all.
func (m *Manager) ZoneRecords(ctx context.Context, name string) ([]ZoneRecord, bool, error) {
	if err := validate.Domain(name); err != nil {
		return nil, false, err
	}

	zone, found, err := m.getZone(ctx, name)
	if err != nil || !found || strings.HasSuffix(name, catalogSuffix) {
		return nil, false, err
	}

	records := []ZoneRecord{}

	for _, rrset := range zone.RRsets {
		for _, record := range rrset.Records {
			if !record.Disabled {
				records = append(records, ZoneRecord{
					Name: strings.TrimSuffix(rrset.Name, "."), Type: rrset.Type, TTL: rrset.TTL, Content: record.Content,
				})
			}
		}
	}

	slices.SortFunc(records, func(a, b ZoneRecord) int {
		return strings.Compare(a.Name+" "+a.Type+" "+a.Content, b.Name+" "+b.Type+" "+b.Content)
	})

	return records, true, nil
}

// LookupServer is a DNS server to ask about a domain.
type LookupServer struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// LookupAnswer is what one DNS server answers for a domain.
type LookupAnswer struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// State is ZoneSynced when it answers for the domain, else ZoneMissing or
	// ZoneSilent.
	State  string `json:"state"`
	Serial uint32 `json:"serial"`
}

// Lookup is a domain as the servers asked and the internet see it.
type Lookup struct {
	Servers []LookupAnswer `json:"servers"`
	// Nameservers are the domain's nameservers on the internet; empty when it
	// has none there (yet).
	Nameservers []string `json:"nameservers"`
}

// LookupDomain asks every server for the domain and the internet for its
// nameservers.
func (m *Manager) LookupDomain(ctx context.Context, domain string, servers []LookupServer) (Lookup, error) {
	if err := validate.Domain(domain); err != nil {
		return Lookup{}, err
	}

	if len(servers) > MaxLookupServers {
		return Lookup{}, fmt.Errorf("at most %d servers can be asked", MaxLookupServers)
	}

	addresses := make([]netip.AddrPort, len(servers))

	for i, server := range servers {
		if err := validate.Domain(server.Name); err != nil {
			return Lookup{}, err
		}

		address, err := serverAddress(server.Address)
		if err != nil {
			return Lookup{}, err
		}

		addresses[i] = address
	}

	lookup := Lookup{Servers: make([]LookupAnswer, len(servers)), Nameservers: []string{}}

	var wait sync.WaitGroup

	for i, server := range servers {
		wait.Go(func() {
			answer := LookupAnswer{Name: server.Name, Address: server.Address, State: ZoneMissing}

			reply, err := m.config.Ask(ctx, addresses[i], domain, dnsquery.TypeSOA)
			if err != nil {
				answer.State = ZoneSilent
			} else if serial, ok := soaSerial(reply, domain); ok && reply.Authoritative {
				answer.State, answer.Serial = ZoneSynced, serial
			}

			lookup.Servers[i] = answer
		})
	}

	wait.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
		defer cancel()

		// Asked with the final dot, so no search domain is tried.
		found, err := net.DefaultResolver.LookupNS(ctx, absolute(domain))
		if err != nil {
			return
		}

		for _, nameserver := range found {
			lookup.Nameservers = append(lookup.Nameservers, strings.ToLower(strings.TrimSuffix(nameserver.Host, ".")))
		}

		slices.Sort(lookup.Nameservers)
	})

	wait.Wait()

	return lookup, ctx.Err()
}

// Answers returns an error unless PowerDNS on this server answers as it
// should: for one of its zones or, as long as it has none, at all. A zone
// that is not answered is no reason to say so of the server: its hosting
// server may be gone for longer than a copy lasts.
func (m *Manager) Answers(ctx context.Context) error {
	// From PowerDNS's database, so this fails when that is down.
	zones, err := m.listZones(ctx)
	if err != nil {
		return err
	}

	server := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), dnsPort)
	asked := 0

	for _, zone := range zones {
		// Without a serial, nothing was copied yet.
		if isCatalog(zone) || zone.Serial == 0 {
			continue
		}

		if asked == maxAsked {
			break
		}

		asked++

		name := strings.TrimSuffix(zone.Name, ".")

		answer, err := m.config.Ask(ctx, server, name, dnsquery.TypeSOA)
		if err != nil {
			return fmt.Errorf("ask about %s: %w", name, err)
		}

		if _, found := soaSerial(answer, name); found && answer.Code == dnsquery.Success && answer.Authoritative {
			return nil
		}
	}

	if asked > 0 {
		return fmt.Errorf("%w: it answers for none of its zones (%d asked)", ErrServer, asked)
	}

	if _, err := m.config.Ask(ctx, server, "rayxo.invalid", dnsquery.TypeSOA); err != nil {
		return fmt.Errorf("ask for any answer: %w", err)
	}

	return nil
}
