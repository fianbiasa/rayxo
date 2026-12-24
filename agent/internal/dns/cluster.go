package dns

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rayxo/agent/internal/dnsquery"
	"rayxo/agent/internal/validate"
)

// A server can share its zones with DNS servers, which then answer for them
// too: it stays the one place its zones are changed, and PowerDNS hands every
// change on. The zones are members of the server's catalog zone (RFC 9432), a
// list the DNS servers follow, so that a new zone appears on them and a
// deleted one goes. Each DNS server copies the list and the zones with a key
// of its own (TSIG), and nobody without one can.
//
// A server without a cluster keeps its zones to itself, exactly as if none of
// this existed.

const (
	// MaxNodes is the most DNS servers one server can share its zones with.
	MaxNodes = 8
	// MaxProblems is the most zones one DNS server's status names.
	MaxProblems = 200

	// catalogSuffix ends the name of a server's catalog zone. Nothing under
	// .invalid can exist on the internet.
	catalogSuffix = ".catalog.invalid"
	// catalogSOA is a new catalog zone's SOA. PowerDNS moves its serial to the
	// time of the last change itself, so it has to start lower than that.
	catalogSOA = "invalid. hostmaster.invalid. 1 3600 600 604800 3600"

	// tsigAlgorithm signs what the DNS servers copy.
	tsigAlgorithm = "hmac-sha256"

	// questions is how many zones are asked about at the same time.
	questions = 16
	// maxSilence is how many unanswered questions end a DNS server's check.
	maxSilence = 8

	// startTimeout bounds the wait for PowerDNS after a restart.
	startTimeout = 15 * time.Second

	dnsPort = 53
)

// keyNamePattern is the name of a TSIG key, as the panel makes them.
var keyNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Node is a DNS server this server shares its zones with.
type Node struct {
	// Name is its host name, like ns1.example.com, and Address where it is
	// reached.
	Name    string `json:"name"`
	Address string `json:"address"`
	// KeyName and Secret are the key it copies the zones with. Only PowerDNS
	// keeps the secret.
	KeyName string `json:"key_name"`
	Secret  string `json:"secret,omitempty"`
}

// Cluster is the DNS servers a server shares its zones with.
type Cluster struct {
	// Server is the name the DNS servers know this server by, its host name
	// when it joined.
	Server string `json:"server"`
	// Nodes are the DNS servers; without any, there is no cluster.
	Nodes []Node `json:"nodes"`
}

// Validate returns an error unless c can be applied as it is.
func (c Cluster) Validate() error {
	if len(c.Nodes) == 0 {
		return nil
	}

	if err := validateServer(c.Server); err != nil {
		return err
	}

	if len(c.Nodes) > MaxNodes {
		return fmt.Errorf("a server can share its zones with at most %d DNS servers", MaxNodes)
	}

	for i, node := range c.Nodes {
		if err := validate.Domain(node.Name); err != nil {
			return err
		}

		if err := validatePeer(node.Address, node.KeyName, node.Secret); err != nil {
			return err
		}

		for _, other := range c.Nodes[:i] {
			if other.Name == node.Name || other.Address == node.Address || other.KeyName == node.KeyName {
				return fmt.Errorf("DNS server %s is given twice", node.Name)
			}
		}
	}

	return nil
}

// validateServer checks the name of a server that shares its zones.
func validateServer(name string) error {
	if err := validate.Domain(name); err != nil {
		return err
	}

	// The names PowerDNS makes in the list for each zone need room.
	if len(name) > 150 {
		return fmt.Errorf("server name %q is too long", name)
	}

	return nil
}

// validatePeer checks how the other side of a copy is reached and trusted.
func validatePeer(address, keyName, secret string) error {
	ip, err := validate.IPAddress(address)
	if err != nil {
		return err
	}

	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("%s is not the address of another server", address)
	}

	if !keyNamePattern.MatchString(keyName) {
		return errors.New("the key's name is not valid")
	}

	if key, err := base64.StdEncoding.DecodeString(secret); err != nil || len(key) < 32 || len(key) > 64 {
		return errors.New("the key is not valid")
	}

	return nil
}

// membership is what makes a zone part of the server's cluster, or not.
type membership struct {
	Kind             string   `json:"kind"`
	Catalog          string   `json:"catalog"`
	MasterTSIGKeyIDs []string `json:"master_tsig_key_ids"`
}

// membership is what every zone of this server has to have.
func (c Cluster) membership() membership {
	if len(c.Nodes) == 0 {
		return membership{Kind: "Native", MasterTSIGKeyIDs: []string{}}
	}

	keys := make([]string, 0, len(c.Nodes))
	for _, node := range c.Nodes {
		keys = append(keys, absolute(node.KeyName))
	}

	slices.Sort(keys)

	return membership{Kind: "Master", Catalog: absolute(catalogOf(c.Server)), MasterTSIGKeyIDs: keys}
}

// holds reports whether zone, as PowerDNS gives it, is part of the cluster
// the way it should be.
func (m membership) holds(zone apiZone) bool {
	keys := slices.Sorted(slices.Values(zone.MasterTSIGKeyIDs))

	return strings.EqualFold(zone.Kind, m.Kind) && zone.Catalog == m.Catalog && slices.Equal(keys, m.MasterTSIGKeyIDs)
}

// catalogOf is the name of the catalog zone of the server named name.
func catalogOf(name string) string {
	return name + catalogSuffix
}

// loadCluster returns the cluster this server is in; without one it has no
// nodes.
func (m *Manager) loadCluster() (Cluster, error) {
	var cluster Cluster

	content, err := os.ReadFile(m.config.ClusterFile)
	if errors.Is(err, fs.ErrNotExist) {
		return cluster, nil
	}

	if err != nil {
		return cluster, err
	}

	if err := json.Unmarshal(content, &cluster); err != nil {
		return cluster, fmt.Errorf("%s: %w", m.config.ClusterFile, err)
	}

	return cluster, nil
}

// saveCluster writes the cluster down without its secrets, or forgets it when
// it has no nodes.
func (m *Manager) saveCluster(cluster Cluster) error {
	if len(cluster.Nodes) == 0 {
		return removeFile(m.config.ClusterFile)
	}

	kept := Cluster{Server: cluster.Server}
	for _, node := range cluster.Nodes {
		node.Secret = ""
		kept.Nodes = append(kept.Nodes, node)
	}

	content, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return err
	}

	return replaceFile(m.config.ClusterFile, append(content, '\n'), 0o600, "")
}

// ApplyCluster makes this server share all its zones with exactly the DNS
// servers of cluster. Without nodes it stops sharing them; the DNS servers
// then keep the last copy they have until this server is removed there, so
// that domains which still name them keep working.
//
// Applying the same cluster again repairs whatever is missing.
func (m *Manager) ApplyCluster(ctx context.Context, cluster Cluster) error {
	if err := cluster.Validate(); err != nil {
		return err
	}

	m.cluster.Lock()
	defer m.cluster.Unlock()

	previous, err := m.loadCluster()
	if err != nil {
		return err
	}

	if len(cluster.Nodes) == 0 {
		return m.leaveCluster(ctx, previous)
	}

	for _, node := range cluster.Nodes {
		if err := m.putKey(ctx, node.KeyName, node.Secret); err != nil {
			return err
		}
	}

	if err := m.putCatalog(ctx, cluster); err != nil {
		return err
	}

	// From here on every sync makes its zone a member, also when the rest of
	// this fails; applying the cluster again then finishes it.
	if err := m.saveCluster(cluster); err != nil {
		return err
	}

	if err := m.writeClusterConf(ctx, cluster); err != nil {
		return err
	}

	if err := m.shareZones(ctx, cluster.membership()); err != nil {
		return err
	}

	return m.forgetCluster(ctx, previous, cluster)
}

// leaveCluster makes every zone this server's own again.
func (m *Manager) leaveCluster(ctx context.Context, previous Cluster) error {
	if err := m.shareZones(ctx, Cluster{}.membership()); err != nil {
		return err
	}

	if err := m.forgetCluster(ctx, previous, Cluster{}); err != nil {
		return err
	}

	if err := m.writeClusterConf(ctx, Cluster{}); err != nil {
		return err
	}

	return m.saveCluster(Cluster{})
}

// shareZones gives every zone this server is the source of the membership.
func (m *Manager) shareZones(ctx context.Context, member membership) error {
	zones, err := m.listZones(ctx)
	if err != nil {
		return err
	}

	for _, zone := range zones {
		if !ownZone(zone) {
			continue
		}

		// The list leaves out the keys, so a zone that looks right is sent
		// too; sending what it already has changes nothing.
		err := m.send(ctx, http.MethodPut, "/zones/"+zone.Name, member, nil)
		if err != nil && !errors.Is(err, errNotFound) {
			return err
		}
	}

	return nil
}

// ownZone reports whether this server is the source of zone, rather than
// holding another server's copy or a list of zones.
func ownZone(zone apiZone) bool {
	return strings.EqualFold(zone.Kind, "Native") || strings.EqualFold(zone.Kind, "Master")
}

// forgetCluster removes the list and the keys of previous that cluster no
// longer has.
func (m *Manager) forgetCluster(ctx context.Context, previous, cluster Cluster) error {
	if previous.Server != "" && (len(cluster.Nodes) == 0 || previous.Server != cluster.Server) {
		if err := m.deleteZone(ctx, catalogOf(previous.Server)); err != nil {
			return err
		}
	}

	for _, node := range previous.Nodes {
		if slices.ContainsFunc(cluster.Nodes, func(kept Node) bool { return kept.KeyName == node.KeyName }) {
			continue
		}

		if err := m.deleteKey(ctx, node.KeyName); err != nil {
			return err
		}
	}

	return nil
}

// putCatalog makes the server's catalog zone, the list of its zones.
func (m *Manager) putCatalog(ctx context.Context, cluster Cluster) error {
	name := catalogOf(cluster.Server)
	keys := cluster.membership().MasterTSIGKeyIDs

	_, found, err := m.getZone(ctx, name)
	if err != nil {
		return err
	}

	if found {
		return m.send(ctx, http.MethodPut, zonePath(name), map[string]any{
			"kind": "Producer", "soa_edit_api": "", "master_tsig_key_ids": keys,
		}, nil)
	}

	// Without soa_edit_api the API would start the serial at today's date,
	// which is higher than the time PowerDNS wants to move it to: the list
	// would never change again.
	return m.send(ctx, http.MethodPost, "/zones", map[string]any{
		"name":                absolute(name),
		"kind":                "Producer",
		"soa_edit_api":        "",
		"master_tsig_key_ids": keys,
		"nameservers":         []string{},
		"rrsets": []apiRRset{
			{Name: absolute(name), Type: "SOA", TTL: zoneTTL, Records: []apiRecord{{Content: catalogSOA}}},
			{Name: absolute(name), Type: "NS", TTL: zoneTTL, Records: []apiRecord{{Content: "invalid."}}},
		},
	}, nil)
}

// clusterConf is the PowerDNS configuration of a server in cluster.
func clusterConf(cluster Cluster) string {
	addresses := make([]string, 0, len(cluster.Nodes))
	for _, node := range cluster.Nodes {
		addresses = append(addresses, node.Address)
	}

	// Only the DNS servers are told about changes, not whatever other
	// nameservers a zone names. The notice is not signed: it would be signed
	// with one server's key for all of them, and it only makes a server look,
	// at an address it already knows, with its own key.
	return "# Written by RAYXO while this server shares its zones with DNS servers;\n" +
		"# changes made here are lost.\n" +
		"primary=yes\n" +
		"also-notify=" + strings.Join(addresses, ",") + "\n" +
		"only-notify=\n" +
		"send-signed-notify=no\n" +
		"xfr-cycle-interval=10\n"
}

// writeClusterConf writes or removes PowerDNS's configuration for the
// cluster, and restarts PowerDNS when that changed anything. When PowerDNS
// does not come back with it, the configuration is put back as it was: domains
// are answered again, and applying the cluster again tries again.
func (m *Manager) writeClusterConf(ctx context.Context, cluster Cluster) error {
	current, err := os.ReadFile(m.config.ClusterConf)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	want := ""
	if len(cluster.Nodes) > 0 {
		want = clusterConf(cluster)
	}

	if string(current) == want {
		return nil
	}

	if err := m.putClusterConf(want); err != nil {
		return err
	}

	if err := m.restart(ctx); err != nil {
		ctx = context.WithoutCancel(ctx)

		return errors.Join(err, m.putClusterConf(string(current)), m.config.Restart(ctx))
	}

	return nil
}

// putClusterConf writes PowerDNS's configuration for the cluster, or removes
// it when it is empty.
func (m *Manager) putClusterConf(content string) error {
	if content == "" {
		return removeFile(m.config.ClusterConf)
	}

	return replaceFile(m.config.ClusterConf, []byte(content), 0o640, m.config.PowerDNSGroup)
}

// restart restarts PowerDNS and waits until it answers.
func (m *Manager) restart(ctx context.Context) error {
	if err := m.config.Restart(ctx); err != nil {
		return fmt.Errorf("restarting PowerDNS: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	for {
		err := m.send(ctx, http.MethodGet, "", nil, nil)
		if err == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("PowerDNS does not answer after its restart: %w", err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// notify has PowerDNS tell the DNS servers about a change of zone now. They
// also hear of it within seconds without this, so a failure is not an error.
func (m *Manager) notify(ctx context.Context, cluster Cluster, zone string) {
	if len(cluster.Nodes) > 0 {
		_ = m.send(ctx, http.MethodPut, zonePath(zone)+"/notify", nil, nil)
	}
}

// WaitForChallenge waits until every DNS server of the cluster answers with
// the ACME challenge that AddChallenge put in, since Let's Encrypt asks
// whichever it likes. It returns the names of those that do not by the time
// ctx ends; a server without a cluster has nothing to wait for.
func (m *Manager) WaitForChallenge(ctx context.Context, domain, value string) ([]string, error) {
	cluster, err := m.loadCluster()
	if err != nil {
		return nil, err
	}

	late := make([]bool, len(cluster.Nodes))

	var wait sync.WaitGroup

	for i, node := range cluster.Nodes {
		wait.Go(func() {
			late[i] = !m.answersChallenge(ctx, node, challengePrefix+domain, value)
		})
	}

	wait.Wait()

	var names []string

	for i, node := range cluster.Nodes {
		if late[i] {
			names = append(names, node.Name)
		}
	}

	return names, nil
}

// answersChallenge asks node for the challenge until it is there. A node that
// is down is given up on early: Let's Encrypt asks another one then.
func (m *Manager) answersChallenge(ctx context.Context, node Node, name, value string) bool {
	server, err := serverAddress(node.Address)
	if err != nil {
		return false
	}

	for silent := 0; silent < 5; {
		answer, err := m.config.Ask(ctx, server, name, dnsquery.TypeTXT)
		if err != nil {
			silent++
		} else {
			silent = 0
		}

		if slices.ContainsFunc(answer.Records, func(record dnsquery.Record) bool {
			return record.Type == dnsquery.TypeTXT && record.Text == value
		}) {
			return true
		}

		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}

	return false
}

// The ways a DNS server's copy of a zone can be wrong.
const (
	// ZoneMissing: it does not answer for the zone.
	ZoneMissing = "missing"
	// ZoneBehind: it has an older version than the source.
	ZoneBehind = "behind"
	// ZoneDifferent: it has a newer version than the source, or points the
	// domain elsewhere, so its copy comes from another server.
	ZoneDifferent = "different"
	// ZoneSilent: it did not answer the question at all.
	ZoneSilent = "silent"
	// ZoneSynced: nothing is wrong.
	ZoneSynced = "synced"
)

// ZoneProblem is a zone that a DNS server does not answer like its source.
type ZoneProblem struct {
	Zone  string `json:"zone"`
	State string `json:"state"`
	// Serial is the source's version, and NodeSerial the DNS server's.
	Serial     uint32 `json:"serial"`
	NodeSerial uint32 `json:"node_serial"`
}

// NodeStatus is how well a DNS server follows this server.
type NodeStatus struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	Reachable bool   `json:"reachable"`
	// Synced counts the zones it answers like this server.
	Synced int `json:"synced"`
	// Problems are the zones it does not, at most MaxProblems of the
	// ProblemCount there are.
	Problems     []ZoneProblem `json:"problems"`
	ProblemCount int           `json:"problem_count"`
}

// ClusterStatus is a server's zones compared with every DNS server's answers.
type ClusterStatus struct {
	Server string       `json:"server"`
	Zones  int          `json:"zones"`
	Nodes  []NodeStatus `json:"nodes"`
}

// ClusterStatus asks every DNS server of the cluster for every zone of this
// server, the way a visitor's resolver would.
func (m *Manager) ClusterStatus(ctx context.Context) (ClusterStatus, error) {
	cluster, err := m.loadCluster()
	if err != nil {
		return ClusterStatus{}, err
	}

	status := ClusterStatus{Server: cluster.Server, Nodes: make([]NodeStatus, len(cluster.Nodes))}
	if len(cluster.Nodes) == 0 {
		return status, nil
	}

	all, err := m.listZones(ctx)
	if err != nil {
		return ClusterStatus{}, err
	}

	zones := slices.DeleteFunc(all, func(zone apiZone) bool { return !ownZone(zone) })
	status.Zones = len(zones)

	var wait sync.WaitGroup

	for i, node := range cluster.Nodes {
		wait.Go(func() {
			status.Nodes[i] = m.nodeStatus(ctx, cluster, node, zones)
		})
	}

	wait.Wait()

	return status, ctx.Err()
}

// nodeStatus compares node's answers with zones.
func (m *Manager) nodeStatus(ctx context.Context, cluster Cluster, node Node, zones []apiZone) NodeStatus {
	status := NodeStatus{Name: node.Name, Address: node.Address, Problems: []ZoneProblem{}}

	server, err := serverAddress(node.Address)
	if err != nil {
		return status
	}

	// Any answer shows that it is there, also one that it knows nothing.
	if _, err := m.config.Ask(ctx, server, catalogOf(cluster.Server), dnsquery.TypeSOA); err != nil {
		return status
	}

	status.Reachable = true

	var (
		silent  atomic.Int32
		wait    sync.WaitGroup
		results = make([]ZoneProblem, len(zones))
		next    atomic.Int64
	)

	for range min(questions, len(zones)) {
		wait.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(zones) || silent.Load() >= maxSilence || ctx.Err() != nil {
					return
				}

				name := strings.TrimSuffix(zones[i].Name, ".")

				state, serial := m.compare(ctx, server, name, zones[i].Serial)
				if state == ZoneSilent {
					silent.Add(1)
				}

				results[i] = ZoneProblem{Zone: name, State: state, Serial: zones[i].Serial, NodeSerial: serial}
			}
		})
	}

	wait.Wait()

	// It stopped answering halfway: what is left unasked says nothing.
	if silent.Load() >= maxSilence {
		status.Reachable = false
	}

	for _, result := range results {
		switch result.State {
		case "":
		case ZoneSynced:
			status.Synced++
		default:
			status.ProblemCount++

			if len(status.Problems) < MaxProblems {
				status.Problems = append(status.Problems, result)
			}
		}
	}

	return status
}

// compare asks server for zone's version and says how it compares to serial.
func (m *Manager) compare(ctx context.Context, server netip.AddrPort, zone string, serial uint32) (string, uint32) {
	answer, err := m.config.Ask(ctx, server, zone, dnsquery.TypeSOA)
	if err != nil {
		return ZoneSilent, 0
	}

	found, ok := soaSerial(answer, zone)

	switch {
	case !ok || !answer.Authoritative:
		return ZoneMissing, 0
	case found == serial && m.pointsElsewhere(ctx, server, zone):
		return ZoneDifferent, found
	case found == serial:
		return ZoneSynced, found
	// Serials wrap around, so the difference decides (RFC 1982).
	case int32(serial-found) > 0:
		return ZoneBehind, found
	default:
		return ZoneDifferent, found
	}
}

// pointsElsewhere reports whether server gives zone other addresses than this
// server does. Versions are numbered by date, so the copies of a domain that
// is on two hosting servers often have the same number. Only two answers that
// differ count: a missing one says nothing about the copy.
func (m *Manager) pointsElsewhere(ctx context.Context, server netip.AddrPort, zone string) bool {
	here, err := m.addresses(ctx, netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), dnsPort), zone)
	if err != nil {
		return false
	}

	there, err := m.addresses(ctx, server, zone)

	return err == nil && !slices.Equal(here, there)
}

// addresses are the IPv4 addresses server gives the domain itself, sorted.
func (m *Manager) addresses(ctx context.Context, server netip.AddrPort, domain string) ([]string, error) {
	answer, err := m.config.Ask(ctx, server, domain, dnsquery.TypeA)
	if err != nil {
		return nil, err
	}

	found := []string{}

	for _, record := range answer.Records {
		if record.Type == dnsquery.TypeA && record.Name == domain {
			found = append(found, record.Text)
		}
	}

	slices.Sort(found)

	return found, nil
}

// soaSerial is the serial of zone's SOA in answer.
func soaSerial(answer dnsquery.Answer, zone string) (uint32, bool) {
	for _, record := range answer.Records {
		if record.Type == dnsquery.TypeSOA && record.Name == zone {
			return record.Serial, true
		}
	}

	return 0, false
}

// serverAddress is where the DNS server at address answers.
func serverAddress(address string) (netip.AddrPort, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return netip.AddrPort{}, err
	}

	return netip.AddrPortFrom(ip, dnsPort), nil
}

// apiKey is PowerDNS's API object for a TSIG key.
type apiKey struct {
	Name      string `json:"name"`
	Algorithm string `json:"algorithm"`
	Key       string `json:"key"`
}

// putKey makes PowerDNS hold the key named name with secret.
func (m *Manager) putKey(ctx context.Context, name, secret string) error {
	var current apiKey

	want := apiKey{Name: absolute(name), Algorithm: tsigAlgorithm, Key: secret}
	path := "/tsigkeys/" + absolute(name)

	err := m.send(ctx, http.MethodGet, path, nil, &current)

	switch {
	case errors.Is(err, errNotFound):
		return m.send(ctx, http.MethodPost, "/tsigkeys", want, nil)
	case err != nil:
		return err
	case current.Key == secret && strings.TrimSuffix(current.Algorithm, ".") == tsigAlgorithm:
		return nil
	default:
		return m.send(ctx, http.MethodPut, path, want, nil)
	}
}

// deleteKey removes the key named name; one that is not there is fine.
func (m *Manager) deleteKey(ctx context.Context, name string) error {
	err := m.send(ctx, http.MethodDelete, "/tsigkeys/"+absolute(name), nil, nil)
	if errors.Is(err, errNotFound) {
		return nil
	}

	return err
}

// deleteZone removes the zone named name; one that is not there is fine.
func (m *Manager) deleteZone(ctx context.Context, name string) error {
	err := m.send(ctx, http.MethodDelete, zonePath(name), nil, nil)
	if errors.Is(err, errNotFound) {
		return nil
	}

	return err
}

// listZones returns every zone PowerDNS has, without records or keys, sorted
// by name.
func (m *Manager) listZones(ctx context.Context) ([]apiZone, error) {
	var zones []apiZone
	if err := m.send(ctx, http.MethodGet, "/zones?dnssec=false", nil, &zones); err != nil {
		return nil, err
	}

	slices.SortFunc(zones, func(a, b apiZone) int { return strings.Compare(a.Name, b.Name) })

	return zones, nil
}

// replaceFile puts content in the file at path in one step, owned by root
// and, when group is given, readable by it.
func replaceFile(path string, content []byte, mode fs.FileMode, group string) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}

	defer os.Remove(file.Name())
	defer file.Close()

	if group != "" {
		entry, err := user.LookupGroup(group)
		if err != nil {
			return err
		}

		gid, err := strconv.Atoi(entry.Gid)
		if err != nil {
			return err
		}

		if err := file.Chown(0, gid); err != nil {
			return err
		}
	}

	if err := file.Chmod(mode); err != nil {
		return err
	}

	if _, err := file.Write(content); err != nil {
		return err
	}

	if err := file.Sync(); err != nil {
		return err
	}

	return os.Rename(file.Name(), path)
}

// removeFile removes the file at path; one that is not there is fine.
func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}
