<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\DnsSource;
use App\Models\Setting;
use App\Models\User;
use App\Support\DnsJoinCode;
use App\Support\NotificationEvents;
use Closure;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Support\Facades\Cache;

/**
 * The hosting servers a DNS server answers for. Each gets a join code, with
 * a key of its own; the agent copies the zones of those that used it.
 * Nothing in a zone is changed here: the panel of the server it comes from
 * does that.
 */
class DnsSourceService
{
    /**
     * What was wrong at the last check, so that only what is still wrong at
     * the next one raises an alert.
     */
    public const TROUBLE = 'dns.source_trouble';

    /** How many of a domain's nameservers are looked up; more is rare. */
    private const MAX_NAMESERVERS = 6;

    public function __construct(
        private AgentClient $agent,
        private AuditLogger $audit,
        private NotificationService $notifications,
        private PublicDns $dns,
    ) {}

    /**
     * @return Collection<int, DnsSource>
     */
    public function all(): Collection
    {
        return DnsSource::query()->orderBy('name')->get();
    }

    /**
     * Answer for one more server, which gets a join code.
     *
     * @throws AgentException
     */
    public function add(string $name, string $address, User $actor): DnsSource
    {
        $source = new DnsSource([
            'name' => $name,
            'address' => $address,
            'key_name' => DnsJoinCode::newKeyName(),
            'secret' => DnsJoinCode::newSecret(),
        ]);

        $this->apply($this->all()->push($source));
        $source->save();

        $this->audit->record('dns.source_added', null, ['server' => $name, 'address' => $address], $actor);

        return $source;
    }

    /**
     * Copy a server's zones from another address, after it moved.
     *
     * @throws AgentException
     */
    public function move(DnsSource $source, string $address, User $actor): void
    {
        $previous = $source->address;

        $this->change($source, ['address' => $address]);
        $this->audit->record('dns.source_moved', null, ['server' => $source->name, 'from' => $previous, 'to' => $address], $actor);
    }

    /**
     * Give a server a new join code. The old one, and the key in it, stop
     * working at once; the zones already here stay.
     *
     * @throws AgentException
     */
    public function renewCode(DnsSource $source, User $actor): void
    {
        $this->change($source, ['key_name' => DnsJoinCode::newKeyName(), 'secret' => DnsJoinCode::newSecret()]);
        $this->audit->record('dns.source_code_renewed', null, ['server' => $source->name], $actor);
    }

    /**
     * Stop answering for a server: its zones go from this one.
     *
     * @throws AgentException
     */
    public function remove(DnsSource $source, User $actor): void
    {
        $this->apply($this->all()->reject(fn (DnsSource $other): bool => $other->is($source)));
        $source->delete();

        $this->audit->record('dns.source_removed', null, ['server' => $source->name, 'address' => $source->address], $actor);
    }

    /**
     * The code to paste in the panel of the server.
     */
    public function joinCode(DnsSource $source, User $actor): string
    {
        $this->audit->record('dns.source_code_shown', null, ['server' => $source->name], $actor);

        return (new DnsJoinCode(
            server: $source->name,
            node: strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST)),
            address: (string) config('hosting.public_ip'),
            keyName: $source->key_name,
            secret: $source->secret,
        ))->encode();
    }

    /**
     * Have the agent answer for exactly the servers of the panel, for
     * example after the DNS server was installed again.
     *
     * @param  Collection<int, DnsSource>|null  $sources
     *
     * @throws AgentException
     */
    public function apply(?Collection $sources = null): void
    {
        $this->agent->call('dns.sources_apply', [
            'sources' => ($sources ?? $this->all())->map(fn (DnsSource $source): array => [
                'name' => $source->name,
                'address' => $source->address,
                'key_name' => $source->key_name,
                'secret' => $source->secret,
            ])->values()->all(),
        ], 120);
    }

    /**
     * Every server's state, every zone, and the domains more than one
     * server has. A server is only joined once its zones were copied with
     * the join code and the address it has now.
     *
     * @return array{sources: list<array{name: string, reachable: bool, joined: bool, zones: int}>, zones: list<array{name: string, source: string, serial: int, checked_at: int}>, clashes: list<array{zone: string, owner: string, source: string}>}
     *
     * @throws AgentException
     */
    public function status(): array
    {
        $status = $this->agent->call('dns.sources_status', [], 60);
        $changed = $this->all()->mapWithKeys(fn (DnsSource $source): array => [$source->name => (int) $source->updated_at?->getTimestamp()]);

        /** @var array{sources: list<array{name: string, reachable: bool, joined: bool, zones: int}>, zones: list<array{name: string, source: string, serial: int, checked_at: int}>, clashes: list<array{zone: string, owner: string, source: string}>} */
        return [
            'sources' => array_values(array_map(fn (array $source): array => [
                'name' => (string) ($source['name'] ?? ''),
                'reachable' => ($source['reachable'] ?? false) === true,
                'joined' => ($source['joined'] ?? false) === true
                    && (int) ($source['copied_at'] ?? 0) >= $changed->get((string) ($source['name'] ?? ''), 0),
                'zones' => (int) ($source['zones'] ?? 0),
            ], array_filter((array) ($status['sources'] ?? []), is_array(...)))),
            'zones' => array_values((array) ($status['zones'] ?? [])),
            'clashes' => array_values((array) ($status['clashes'] ?? [])),
        ];
    }

    /**
     * The records this server answers for a zone; null when it does not
     * have it.
     *
     * @return list<array{name: string, type: string, ttl: int, content: string}>|null
     *
     * @throws AgentException
     */
    public function records(string $zone): ?array
    {
        $records = $this->agent->call('dns.zone_records', ['zone' => $zone])['records'] ?? null;

        /** @var list<array{name: string, type: string, ttl: int, content: string}>|null */
        return is_array($records) ? array_values($records) : null;
    }

    /**
     * Take a domain that more than one server has from this one.
     *
     * @throws AgentException
     */
    public function claim(string $zone, DnsSource $source, User $actor): void
    {
        $this->agent->call('dns.claim_zone', ['zone' => $zone, 'source' => $source->name], 60);
        $this->audit->record('dns.zone_claimed', null, ['domain' => $zone, 'server' => $source->name], $actor);
    }

    /**
     * What this server, the server a domain comes from and the internet
     * say about it; `asked` tells whether the domain's nameservers lead
     * here, by whatever name, and is null when that could not be looked up.
     *
     * @return array{servers: list<array{name: string, address: string, state: string, serial: int}>, nameservers: list<string>, source: string|null, asked: bool|null}
     *
     * @throws AgentException
     */
    public function lookup(string $domain): array
    {
        $owner = collect($this->status()['zones'])->firstWhere('name', $domain)['source'] ?? null;
        $source = $owner === null ? null : DnsSource::query()->firstWhere('name', $owner);

        $servers = [[
            'name' => strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST)),
            'address' => (string) config('hosting.public_ip'),
        ]];

        if ($source !== null) {
            $servers[] = ['name' => $source->name, 'address' => $source->address];
        }

        $lookup = $this->agent->call('dns.lookup', ['domain' => $domain, 'servers' => $servers], 60);

        $nameservers = array_values(array_filter((array) ($lookup['nameservers'] ?? []), is_string(...)));

        /** @var array{servers: list<array{name: string, address: string, state: string, serial: int}>, nameservers: list<string>, source: string|null, asked: bool|null} */
        return [
            'servers' => array_values((array) ($lookup['servers'] ?? [])),
            'nameservers' => $nameservers,
            'source' => $owner,
            'asked' => $this->isAsked($nameservers),
        ];
    }

    /**
     * Whether one of a domain's nameservers is this server: under its own
     * name, or under one of the hosting company's that points here.
     *
     * @param  list<string>  $nameservers
     */
    private function isAsked(array $nameservers): ?bool
    {
        if (in_array(strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST)), $nameservers, true)) {
            return true;
        }

        $unknown = false;

        foreach (array_slice($nameservers, 0, self::MAX_NAMESERVERS) as $nameserver) {
            $addresses = $this->dns->lookup($nameserver, 'A');

            if (in_array(config('hosting.public_ip'), $addresses ?? [], true)) {
                return true;
            }

            $unknown = $unknown || $addresses === null;
        }

        return $unknown ? null : false;
    }

    /**
     * Take zones whose owner let go of them from the next server that has
     * them, and try a server with a new join code or address until that works.
     *
     * @throws AgentException
     */
    public function refresh(): void
    {
        $this->agent->call('dns.sources_refresh', [
            'sources' => $this->all()->map(fn (DnsSource $source): array => [
                'name' => $source->name,
                'since' => (int) $source->updated_at?->getTimestamp(),
            ])->all(),
        ], 60);
    }

    /**
     * Tell the administrators about a server that does not answer, and
     * about a domain that a second server has too.
     */
    public function check(): void
    {
        try {
            $status = $this->status();
        } catch (AgentException) {
            // The agent is busy or restarting; the next check tells more.
            return;
        }

        $before = Setting::query()->firstWhere('key', self::TROUBLE)?->value;
        $before = is_array($before) ? $before : [];
        $silent = [];

        foreach ($status['sources'] as $source) {
            // One without domains here has nothing that could go stale.
            if ($source['reachable'] || $source['zones'] === 0) {
                Cache::forget('alert:dns-source:'.$source['name']);

                continue;
            }

            $silent[] = $source['name'];

            if (in_array($source['name'], (array) ($before['silent'] ?? []), true)) {
                $this->alert(fn (): array => [
                    __('Server :name does not answer', ['name' => $source['name']]),
                    __('This DNS server cannot reach :name for new DNS changes. It keeps answering for its :count domain(s) with the last copy, for up to 7 days.', ['name' => $source['name'], 'count' => $source['zones']]),
                ], 'dns-source:'.$source['name']);
            }
        }

        foreach ($status['clashes'] as $clash) {
            $this->alert(fn (): array => [
                __('Domain :domain is on two servers', ['domain' => $clash['zone']]),
                __('Both :owner and :other have the domain :domain. The copy of :owner is answered; choose the other one on the Domain names page if that is wrong.', ['owner' => $clash['owner'], 'other' => $clash['source'], 'domain' => $clash['zone']]),
            ], 'dns-clash:'.$clash['zone'].':'.$clash['source'], 24 * 30);
        }

        Setting::query()->updateOrCreate(['key' => self::TROUBLE], ['value' => ['silent' => $silent]]);
    }

    /**
     * Change a server, on the DNS server first: the panel keeps what the
     * agent could not do as it was.
     *
     * @param  array<string, string>  $changes
     *
     * @throws AgentException
     */
    private function change(DnsSource $source, array $changes): void
    {
        $source->fill($changes);
        // Not later than the first copy made with the change: see status().
        $source->setUpdatedAt(now());

        $this->apply($this->all()->map(fn (DnsSource $other): DnsSource => $other->is($source) ? $source : $other));
        $source->save();
    }

    /**
     * @param  Closure(): array{0: string, 1: string}  $message
     */
    private function alert(Closure $message, string $key, int $hours = NotificationService::DEDUPE_HOURS): void
    {
        $this->notifications->toAdmins(NotificationEvents::DNS_CLUSTER, $message, $key, $hours);
    }
}
