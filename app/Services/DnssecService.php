<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Enums\DnssecState;
use App\Models\DnsZone;
use App\Models\User;
use App\Support\DnssecKey;
use App\Support\NotificationEvents;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\ValidationException;

/**
 * DNSSEC of the zones: PowerDNS signs them with a key the panel keeps, and the
 * owner of the domain gives the digest of that key (the DS record) to the
 * registrar. This service turns it on and off, and looks from the internet
 * whether the signatures and the DS record fit: when they do not, resolvers
 * that check DNSSEC refuse the whole domain.
 */
class DnssecService
{
    public const CACHE_SECONDS = 300;

    /** While something is on its way, a check is only good for this long. */
    private const UNSETTLED_SECONDS = 30;

    /** A new check is not asked for sooner than this after the last. */
    private const FRESH_AFTER_SECONDS = 5;

    /**
     * Resolvers may remember a DS record this long after the registrar took
     * it away.
     */
    private const DS_REMEMBERED_HOURS = 24;

    /** The most nameserver addresses the agent asks in one call. */
    private const MAX_SERVERS = 10;

    public function __construct(
        private DnsService $dns,
        private PublicDns $publicDns,
        private NameserverCheckService $nameservers,
        private AgentClient $agent,
        private AuditLogger $audit,
        private NotificationService $notifications,
    ) {}

    /**
     * Sign the zone, with the key it had before if there is one: a DS record
     * that is still at the registrar then fits again.
     *
     * @throws ValidationException
     */
    public function enable(DnsZone $zone, User $actor): void
    {
        $this->dns->ensureAccountIsActive($zone->account, $actor);

        $above = $this->dns->zoneAbove($zone->name);

        if ($above !== null) {
            throw ValidationException::withMessages(['dnssec' => __(':domain is under :above, which is on this server too. DNSSEC can only be turned on for :above.', [
                'domain' => $zone->name,
                'above' => $above->name,
            ])]);
        }

        DB::transaction(function () use ($zone, $actor): void {
            $zone = DnsZone::query()->lockForUpdate()->findOrFail($zone->id);

            if ($zone->dnssec_enabled) {
                return;
            }

            $zone->forceFill([
                'dnssec_enabled' => true,
                'dnssec_key' => $zone->dnssec_key ?? DnssecKey::generate()->private(),
                'dnssec_state' => null,
                'dnssec_checked_at' => null,
                'dnssec_settled_at' => null,
            ])->save();

            $this->audit->record('dns.dnssec_enabled', $zone, ['zone' => $zone->name], $actor);
            $this->dns->syncZone($zone, $actor);
        });

        $this->forget($zone);
    }

    /**
     * Stop signing the zone. Refused while resolvers may still expect the
     * signatures, unless $anyway: they would refuse the domain.
     *
     * @throws ValidationException
     */
    public function disable(DnsZone $zone, bool $anyway, User $actor): void
    {
        $this->dns->ensureAccountIsActive($zone->account, $actor);

        if (! $zone->dnssec_enabled) {
            return;
        }

        if (! $anyway) {
            $this->refuseWhileExpected($zone);
        }

        DB::transaction(function () use ($zone, $anyway, $actor): void {
            $zone->forceFill(['dnssec_enabled' => false, 'dnssec_state' => null, 'dnssec_checked_at' => null, 'dnssec_settled_at' => null])->save();

            $this->audit->record('dns.dnssec_disabled', $zone, ['zone' => $zone->name, ...($anyway ? ['anyway' => true] : [])], $actor);
            $this->dns->syncZone($zone, $actor);
        });

        $this->forget($zone);
    }

    /**
     * What the owner needs to know without asking the internet: whether the
     * zone is signed, and the DS record for the registrar with the parts some
     * registrars ask for one by one.
     *
     * @return array{enabled: bool, above: string|null, ds: array{key_tag: int, algorithm: int, digest_type: int, digest: string, record: string, flags: int, protocol: int, public_key: string}|null}
     */
    public function describe(DnsZone $zone): array
    {
        $key = $zone->dnssec_enabled ? $this->key($zone) : null;

        return [
            'enabled' => $zone->dnssec_enabled,
            'above' => $zone->dnssec_enabled ? null : $this->dns->zoneAbove($zone->name)?->name,
            'ds' => $key === null ? null : [
                'key_tag' => $key->tag(),
                'algorithm' => DnssecKey::ALGORITHM,
                'digest_type' => DnssecKey::DIGEST_TYPE,
                'digest' => $key->digest($zone->name),
                'record' => implode(' ', [$key->tag(), DnssecKey::ALGORITHM, DnssecKey::DIGEST_TYPE, $key->digest($zone->name)]),
                'flags' => DnssecKey::FLAGS,
                'protocol' => DnssecKey::PROTOCOL,
                'public_key' => $key->public(),
            ],
        ];
    }

    /**
     * Where the zone stands as the internet sees it, kept for a few minutes.
     *
     * @return array{state: string, checked_at: string, ready_at: string|null, nameservers: list<array{name: string, address: string|null, state: string}>, ds: list<string>|null}
     */
    public function status(DnsZone $zone, bool $fresh = false): array
    {
        /** @var array{at: int, result: array{state: string, checked_at: string, ready_at: string|null, nameservers: list<array{name: string, address: string|null, state: string}>, ds: list<string>|null}}|null $kept */
        $kept = Cache::get($this->cacheKey($zone));

        if ($kept !== null && (! $fresh || $kept['at'] > now()->getTimestamp() - self::FRESH_AFTER_SECONDS)) {
            return $kept['result'];
        }

        $result = $this->check($zone);
        $seconds = match (DnssecState::from($result['state'])) {
            DnssecState::Signing, DnssecState::Unknown => self::UNSETTLED_SECONDS,
            // Until the wait is over at the latest.
            DnssecState::Settling => max(1, min(self::CACHE_SECONDS, (int) now()->diffInSeconds($result['ready_at']))),
            default => self::CACHE_SECONDS,
        };

        Cache::put($this->cacheKey($zone), ['at' => now()->getTimestamp(), 'result' => $result], $seconds);

        return $result;
    }

    /**
     * Look again at every signed zone and alert the owner, their reseller and
     * the administrators about one that was refused at the last check too.
     *
     * @param  bool  $waiting  Only the zones that wait for their signatures or
     *                         for the end of the answers from before, and those
     *                         the last check could not tell anything of.
     * @return int How many zones were looked at.
     */
    public function checkAll(bool $waiting = false): int
    {
        $checked = 0;

        DnsZone::query()
            ->with('account.owner.resellerSetting')
            ->where('dnssec_enabled', true)
            ->when($waiting, fn ($query) => $query->where(fn ($query) => $query
                ->whereNull('dnssec_state')
                ->orWhereIn('dnssec_state', [DnssecState::Signing, DnssecState::Settling, DnssecState::Unknown])))
            ->whereHas('account', fn ($query) => $query->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended]))
            ->lazyById(100)
            ->each(function (DnsZone $zone) use (&$checked): void {
                $before = $zone->dnssec_state;
                $this->status($zone, true);
                $checked++;

                $now = $zone->dnssec_state;

                if ($now === null || ! $now->isBroken()) {
                    // Not being able to look says nothing about the trouble.
                    if ($now !== DnssecState::Unknown) {
                        Cache::forget("alert:dnssec:{$zone->id}");
                    }

                    return;
                }

                if ($before?->isBroken()) {
                    $this->alert($zone, $now);
                }
            });

        return $checked;
    }

    /**
     * The keys of the account's zones for its backup, so that the zones of an
     * account made again from it, here or on another server, still fit the DS
     * records at the registrars.
     *
     * @return list<array{name: string, key: string, enabled: bool}>
     */
    public function backupSettings(User $account): array
    {
        $zones = [];

        foreach ($account->dnsZones()->whereNotNull('dnssec_key')->orderBy('id')->get() as $zone) {
            $zones[] = ['name' => $zone->name, 'key' => (string) $zone->dnssec_key, 'enabled' => $zone->dnssec_enabled];
        }

        return $zones;
    }

    /**
     * Give the zones of an account that is made again the keys of its backup.
     * The zones go to the server once the account is there. Nothing in a
     * backup is trusted, and a zone that has a key keeps it.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string> What was left out.
     */
    public function bringBack(User $account, array $settings): array
    {
        $skipped = [];

        foreach ((array) ($settings['dnssec'] ?? []) as $saved) {
            if (! is_array($saved) || ! is_string($saved['name'] ?? null) || ! is_string($saved['key'] ?? null)) {
                continue;
            }

            $zone = $account->dnsZones()->where('name', $saved['name'])->whereNull('dnssec_key')->first();

            // Its domain did not come back, which is reported already.
            if ($zone === null) {
                continue;
            }

            if (DnssecKey::fromPrivate($saved['key']) === null) {
                $skipped[] = __('DNSSEC of :domain', ['domain' => $zone->name]).': '.__('The key in the backup is not valid.');

                continue;
            }

            $zone->forceFill(['dnssec_key' => $saved['key'], 'dnssec_enabled' => ($saved['enabled'] ?? false) === true])->save();
        }

        return $skipped;
    }

    /**
     * Refuse to stop signing while a resolver may have the DS record: it is at
     * the registrar, was there less than a day ago, or could not be asked for.
     *
     * @throws ValidationException
     */
    private function refuseWhileExpected(DnsZone $zone): void
    {
        $ds = $this->publicDns->lookup($zone->name, 'DS', false);

        $reason = match (true) {
            $ds === null => __('Public DNS gave no answer, so it is not known whether the DS record is still at the registrar.'),
            $this->hasOwn($zone, $ds) => __('The DS record of :domain is still at the registrar.', ['domain' => $zone->name]),
            $zone->dnssec_ds_seen_at?->isAfter(now()->subHours(self::DS_REMEMBERED_HOURS)) === true => __('The DS record of :domain was at the registrar until less than a day ago, and resolvers may still remember it.', ['domain' => $zone->name]),
            default => null,
        };

        if ($reason === null) {
            return;
        }

        if ($ds !== null && $this->hasOwn($zone, $ds)) {
            $zone->forceFill(['dnssec_ds_seen_at' => now()])->save();
        }

        throw ValidationException::withMessages([
            'dnssec' => $reason,
        ]);
    }

    /**
     * Ask the internet about the zone, and keep what a signed zone's check
     * found.
     *
     * @return array{state: string, checked_at: string, ready_at: string|null, nameservers: list<array{name: string, address: string|null, state: string}>, ds: list<string>|null}
     */
    private function check(DnsZone $zone): array
    {
        $ds = $this->publicDns->lookup($zone->name, 'DS', false);
        $nameservers = [];

        if ($zone->dnssec_enabled) {
            [$state, $nameservers] = $this->stateOfSigned($zone, $ds);

            $zone->forceFill([
                'dnssec_state' => $state,
                'dnssec_checked_at' => now(),
                ...($ds !== null && $this->hasOwn($zone, $ds) ? ['dnssec_ds_seen_at' => now()] : []),
            ])->save();
        } else {
            // A DS record without signatures is trouble only where this server
            // answers for the domain.
            $delegated = ($ds ?? []) === [] ? [] : $this->delegation($zone);
            $state = $delegated !== null && $this->leadsHere($zone, $delegated) ? DnssecState::Stray : DnssecState::Off;
        }

        return [
            'state' => $state->value,
            'checked_at' => now()->toIso8601ZuluString(),
            'ready_at' => $state === DnssecState::Settling ? $zone->dnssec_settled_at?->toIso8601ZuluString() : null,
            'nameservers' => $nameservers,
            'ds' => $ds,
        ];
    }

    /**
     * @param  list<string>|null  $ds  The DS records public DNS has.
     * @return array{DnssecState, list<array{name: string, address: string|null, state: string}>}
     */
    private function stateOfSigned(DnsZone $zone, ?array $ds): array
    {
        $delegated = $this->delegation($zone);
        $key = $this->key($zone);

        if ($delegated === null || $key === null) {
            return [DnssecState::Unknown, []];
        }

        if ($delegated === []) {
            return [DnssecState::Unregistered, []];
        }

        if (! $this->leadsHere($zone, $delegated)) {
            $zone->forceFill(['dnssec_settled_at' => null]);

            return [DnssecState::Elsewhere, []];
        }

        $answers = $this->signatures($zone, $key, $delegated);

        if ($answers === null) {
            return [DnssecState::Unknown, []];
        }

        $states = array_column($answers, 'state');
        $signed = array_diff($states, ['signed']) === [];
        // A resolver that gets no answer from one nameserver asks the next; a
        // wrong answer is what makes it refuse the domain.
        $wrong = array_intersect($states, ['unsigned', 'other_key', 'broken']) !== [];

        if ($wrong) {
            $zone->forceFill(['dnssec_settled_at' => null]);
        } elseif ($signed && $zone->dnssec_settled_at === null) {
            $zone->forceFill(['dnssec_settled_at' => $this->settlesAt($zone)]);
        }

        return [match (true) {
            $ds === null => $wrong ? DnssecState::Signing : DnssecState::Unknown,
            $this->hasOwn($zone, $ds) => match (true) {
                $wrong => DnssecState::Broken,
                in_array('signed', $states, true) => DnssecState::Active,
                default => DnssecState::Unknown,
            },
            $ds !== [] => DnssecState::Mismatch,
            $signed => $zone->dnssec_settled_at?->isFuture() ? DnssecState::Settling : DnssecState::Ready,
            default => DnssecState::Signing,
        }, $answers];
    }

    /**
     * From when no resolver has an answer from before the signatures any more,
     * for a zone that every nameserver signs from now on: after the longest TTL
     * of the zone, or later when it had a longer one not long ago. With a DS
     * record, a resolver that still has such an answer refuses the domain.
     */
    private function settlesAt(DnsZone $zone): CarbonInterface
    {
        $settles = now()->addSeconds($zone->longestTtl());

        return $zone->old_answers_until?->isAfter($settles) ? $zone->old_answers_until : $settles;
    }

    /**
     * The nameservers the domain has on the internet with their addresses, []
     * when it has none, or null when public DNS gave no answer.
     *
     * @return array<string, list<string>>|null
     */
    private function delegation(DnsZone $zone): ?array
    {
        $names = $this->publicDns->lookup($zone->name, 'NS', false);

        if ($names === null) {
            return null;
        }

        $delegated = [];

        foreach ($names as $name) {
            $name = strtolower(rtrim($name, '.'));
            $delegated[$name] = $this->publicDns->lookup($name, 'A', false) ?? [];
        }

        ksort($delegated);

        return $delegated;
    }

    /**
     * Whether one of the nameservers is one of this server's domains, by its
     * name or by where it leads.
     *
     * @param  array<string, list<string>>  $delegated
     */
    private function leadsHere(DnsZone $zone, array $delegated): bool
    {
        return array_intersect(array_keys($delegated), $this->dns->nameserversFor($zone->account)) !== []
            || array_intersect(array_merge(...array_values($delegated)), $this->nameservers->addresses()) !== [];
    }

    /**
     * What each nameserver answers, or null when the agent could not ask.
     *
     * @param  array<string, list<string>>  $delegated
     * @return list<array{name: string, address: string|null, state: string}>|null
     */
    private function signatures(DnsZone $zone, DnssecKey $key, array $delegated): ?array
    {
        $servers = [];
        $answers = [];

        foreach ($delegated as $name => $addresses) {
            if ($addresses === []) {
                $answers[] = ['name' => $name, 'address' => null, 'state' => 'silent'];
            }

            foreach ($addresses as $address) {
                $servers[] = ['name' => $name, 'address' => $address];
            }
        }

        if ($servers === []) {
            return $answers;
        }

        try {
            $report = $this->agent->call('dns.check_signatures', [
                'zone' => $zone->name,
                'public_key' => $key->public(),
                'servers' => array_slice($servers, 0, self::MAX_SERVERS),
            ]);
        } catch (AgentException) {
            return null;
        }

        foreach ((array) ($report['servers'] ?? []) as $server) {
            if (is_array($server)) {
                $answers[] = ['name' => (string) ($server['name'] ?? ''), 'address' => (string) ($server['address'] ?? ''), 'state' => (string) ($server['state'] ?? 'silent')];
            }
        }

        return $answers;
    }

    /**
     * Whether one of the DS records is of the zone's key.
     *
     * @param  list<string>  $ds
     */
    private function hasOwn(DnsZone $zone, array $ds): bool
    {
        $key = $this->key($zone);

        return $key !== null && array_filter($ds, fn (string $record): bool => $key->matches($zone->name, $record)) !== [];
    }

    private function key(DnsZone $zone): ?DnssecKey
    {
        return $zone->dnssec_key === null ? null : DnssecKey::fromPrivate($zone->dnssec_key);
    }

    private function alert(DnsZone $zone, DnssecState $state): void
    {
        $this->notifications->aboutAccount(
            $zone->account,
            NotificationEvents::DNSSEC,
            fn (): array => [
                __('DNSSEC of :domain is broken', ['domain' => $zone->name]),
                ($state === DnssecState::Mismatch
                    ? __('The DS record at the registrar of :domain is not of the key the domain is signed with now.', ['domain' => $zone->name])
                    : __('The DS record of :domain is at the registrar, but not every nameserver answers with signatures that fit it.', ['domain' => $zone->name]))
                .' '.__('Resolvers that check DNSSEC refuse the domain, so its website and email do not work for many visitors. The DNS page of the domain shows what to do.'),
            ],
            "dnssec:{$zone->id}",
            72,
        );
    }

    private function cacheKey(DnsZone $zone): string
    {
        return "dnssec:{$zone->id}";
    }

    private function forget(DnsZone $zone): void
    {
        Cache::forget($this->cacheKey($zone));
    }
}
