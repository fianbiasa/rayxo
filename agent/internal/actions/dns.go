package actions

import (
	"context"
	"encoding/json"

	"rayxo/agent/internal/dns"
	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/infopage"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/validate"
)

// dnsServer is what the dns.* actions need from the DNS server.
// dns.Manager implements it.
type dnsServer interface {
	Sync(ctx context.Context, zone dns.Zone) error
	CheckZone(ctx context.Context, zone dns.Zone) (drift.Report, error)
	Delete(ctx context.Context, name string) error

	ApplyCluster(ctx context.Context, cluster dns.Cluster) error
	ClusterStatus(ctx context.Context) (dns.ClusterStatus, error)

	ApplySources(ctx context.Context, sources []dns.Source) error
	SourcesStatus(ctx context.Context) (dns.SourcesStatus, error)
	RefreshSources(ctx context.Context, since map[string]int64) ([]string, error)
	ClaimZone(ctx context.Context, zone, source string) error
	ZoneRecords(ctx context.Context, name string) ([]dns.ZoneRecord, bool, error)

	LookupDomain(ctx context.Context, domain string, servers []dns.LookupServer) (dns.Lookup, error)
	CheckSignatures(ctx context.Context, zone, publicKey string, servers []dns.LookupServer) ([]dns.SignatureAnswer, error)
	Query(ctx context.Context, name, kind string, servers []dns.QueryServer) ([]dns.QueryAnswer, error)
}

// infoPage is the page at a DNS server's host name. infopage.Manager
// implements it.
type infoPage interface {
	Apply(ctx context.Context, settings infopage.Settings) error
}

// syncZoneParams are the params of dns.sync_zone: a zone of the account
// with its complete content.
type syncZoneParams struct {
	Username    string       `json:"username"`
	Zone        string       `json:"zone"`
	Nameservers []string     `json:"nameservers"`
	Records     []dns.Record `json:"records"`
	// DNSSECKey is the key the zone is signed with; without one it has no
	// signatures.
	DNSSECKey string `json:"dnssec_key"`
}

func (p syncZoneParams) account() string { return p.Username }

func (p syncZoneParams) validate() error {
	return firstError(validate.Username(p.Username), dns.Validate(p.zone()))
}

func (p syncZoneParams) zone() dns.Zone {
	return dns.Zone{Name: p.Zone, Nameservers: p.Nameservers, Records: p.Records, SigningKey: p.DNSSECKey}
}

// deleteZoneParams are the params of dns.delete_zone.
type deleteZoneParams struct {
	Username string `json:"username"`
	Zone     string `json:"zone"`
}

func (p deleteZoneParams) account() string { return p.Username }

func (p deleteZoneParams) validate() error {
	return firstError(validate.Username(p.Username), validate.Domain(p.Zone))
}

// dnsActions implements the dns.* methods.
type dnsActions struct {
	server dnsServer
	page   infoPage
}

// dnsMethods returns the dns.* methods by name. They lock the account like
// the web.* methods. Zones live in PowerDNS only, so they need no Linux
// account: the zones of an account that is already gone can be deleted.
func dnsMethods(server dnsServer, page infoPage) map[string]rpc.Method {
	actions := dnsActions{server: server, page: page}

	return map[string]rpc.Method{
		"dns.sync_zone":   {Handler: actions.syncZone, LockKey: webLockKey[syncZoneParams]},
		"dns.check_zone":  {Handler: actions.checkZone, LockKey: webLockKey[syncZoneParams]},
		"dns.delete_zone": {Handler: actions.deleteZone, LockKey: webLockKey[deleteZoneParams]},

		// A server that shares its zones with DNS servers.
		"dns.cluster_apply":  {Handler: actions.applyCluster},
		"dns.cluster_status": {Handler: actions.clusterStatus},

		// A DNS server that answers for the zones of other servers.
		"dns.sources_apply":   {Handler: actions.applySources},
		"dns.sources_status":  {Handler: actions.sourcesStatus},
		"dns.sources_refresh": {Handler: actions.refreshSources},
		"dns.claim_zone":      {Handler: actions.claimZone},
		"dns.zone_records":    {Handler: actions.zoneRecords},
		"dns.info_page":       {Handler: actions.applyInfoPage},

		"dns.lookup":           {Handler: actions.lookup},
		"dns.check_signatures": {Handler: actions.checkSignatures},
		"dns.query":            {Handler: actions.query},
	}
}

// checkZone implements dns.check_zone: report whether PowerDNS differs from the
// given zone, without changing it.
func (d dnsActions) checkZone(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[syncZoneParams](raw)
	if err != nil {
		return nil, err
	}

	report, err := d.server.CheckZone(ctx, params.zone())
	if err != nil {
		return nil, rpc.Errorf(rpc.CodeActionFailed, "%v", err)
	}

	return report, nil
}

// syncZone implements dns.sync_zone: PowerDNS ends up holding exactly the
// zone given, created when it is missing.
func (d dnsActions) syncZone(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[syncZoneParams](raw)
	if err != nil {
		return nil, err
	}

	if err := d.server.Sync(ctx, params.zone()); err != nil {
		return nil, rpc.Errorf(rpc.CodeActionFailed, "%v", err)
	}

	return struct{}{}, nil
}

// deleteZone implements dns.delete_zone. A zone that is not there succeeds.
func (d dnsActions) deleteZone(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[deleteZoneParams](raw)
	if err != nil {
		return nil, err
	}

	if err := d.server.Delete(ctx, params.Zone); err != nil {
		return nil, rpc.Errorf(rpc.CodeActionFailed, "%v", err)
	}

	return struct{}{}, nil
}

// applyCluster implements dns.cluster_apply: this server shares its zones with
// exactly the DNS servers given, or with none.
func (d dnsActions) applyCluster(ctx context.Context, raw json.RawMessage) (any, error) {
	var cluster dns.Cluster
	if err := rpc.DecodeParams(raw, &cluster); err != nil {
		return nil, err
	}

	if err := cluster.Validate(); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	return dnsResult(struct{}{}, d.server.ApplyCluster(ctx, cluster))
}

// clusterStatus implements dns.cluster_status: whether every DNS server
// answers for every zone like this server.
func (d dnsActions) clusterStatus(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
		return nil, err
	}

	return dnsResult(d.server.ClusterStatus(ctx))
}

// applySources implements dns.sources_apply: this DNS server answers for
// exactly the servers given.
func (d dnsActions) applySources(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Sources []dns.Source `json:"sources"`
	}

	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	if err := dns.ValidateSources(params.Sources); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	return dnsResult(struct{}{}, d.server.ApplySources(ctx, params.Sources))
}

// sourcesStatus implements dns.sources_status: the servers this DNS server
// answers for, with their zones.
func (d dnsActions) sourcesStatus(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := rpc.DecodeParams(raw, &struct{}{}); err != nil {
		return nil, err
	}

	return dnsResult(d.server.SourcesStatus(ctx))
}

// applyInfoPage implements dns.info_page: what visitors of this DNS server's
// host name see.
func (d dnsActions) applyInfoPage(ctx context.Context, raw json.RawMessage) (any, error) {
	var settings infopage.Settings
	if err := rpc.DecodeParams(raw, &settings); err != nil {
		return nil, err
	}

	if err := settings.Validate(); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	return dnsResult(struct{}{}, d.page.Apply(ctx, settings))
}

// refreshSources implements dns.sources_refresh: zones whose first owner let
// go of them are taken from the next server that has them, and a server whose
// key or address changed since is tried until its list was copied again.
func (d dnsActions) refreshSources(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Sources []struct {
			Name  string `json:"name"`
			Since int64  `json:"since"`
		} `json:"sources"`
	}
	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	since := map[string]int64{}
	for _, source := range params.Sources {
		since[source.Name] = source.Since
	}

	freed, err := d.server.RefreshSources(ctx, since)

	return dnsResult(map[string][]string{"zones": freed}, err)
}

// claimZone implements dns.claim_zone: a zone more than one server has comes
// from the given one from now on.
func (d dnsActions) claimZone(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Zone   string `json:"zone"`
		Source string `json:"source"`
	}

	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	if err := firstError(validate.Domain(params.Zone), validate.Domain(params.Source)); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	return dnsResult(struct{}{}, d.server.ClaimZone(ctx, params.Zone, params.Source))
}

// zoneRecords implements dns.zone_records: what this server answers for a
// zone; records is null when it does not have the zone.
func (d dnsActions) zoneRecords(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Zone string `json:"zone"`
	}

	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	if err := validate.Domain(params.Zone); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	records, _, err := d.server.ZoneRecords(ctx, params.Zone)

	return dnsResult(map[string][]dns.ZoneRecord{"records": records}, err)
}

// lookup implements dns.lookup: a domain as the DNS servers given and the
// internet see it.
func (d dnsActions) lookup(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Domain  string             `json:"domain"`
		Servers []dns.LookupServer `json:"servers"`
	}

	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	if err := validate.Domain(params.Domain); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	return dnsResult(d.server.LookupDomain(ctx, params.Domain, params.Servers))
}

// checkSignatures implements dns.check_signatures: whether the nameservers
// given answer for a zone with DNSSEC the way a resolver accepts.
func (d dnsActions) checkSignatures(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Zone      string             `json:"zone"`
		PublicKey string             `json:"public_key"`
		Servers   []dns.LookupServer `json:"servers"`
	}

	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	if err := validate.Domain(params.Zone); err != nil {
		return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
	}

	servers, err := d.server.CheckSignatures(ctx, params.Zone, params.PublicKey, params.Servers)

	return dnsResult(map[string][]dns.SignatureAnswer{"servers": servers}, err)
}

// query implements dns.query: what the servers given answer for a record.
func (d dnsActions) query(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Name    string            `json:"name"`
		Type    string            `json:"type"`
		Servers []dns.QueryServer `json:"servers"`
	}

	if err := rpc.DecodeParams(raw, &params); err != nil {
		return nil, err
	}

	answers, err := d.server.Query(ctx, params.Name, params.Type, params.Servers)

	return dnsResult(map[string][]dns.QueryAnswer{"answers": answers}, err)
}

// dnsResult is result, unless the DNS server failed.
func dnsResult[T any](result T, err error) (any, error) {
	if err != nil {
		return nil, rpc.Errorf(rpc.CodeActionFailed, "%v", err)
	}

	return result, nil
}
