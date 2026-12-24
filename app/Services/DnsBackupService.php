<?php

namespace App\Services;

use App\Models\DnsRecord;
use App\Models\DnsZone;
use App\Models\User;
use App\Support\DnsRecordInput;

/**
 * The DNS records in the backup of an account, and those of an account made
 * again from one, on this server or on another. A zone comes back as its
 * owner had it, with one difference: what pointed at the server the backup
 * was made on (its address, the account's own addresses, its hostname)
 * points at this one. Records that point anywhere else stay as they were.
 *
 * The DKIM key the panel publishes is left out: this server signs the
 * domain's mail with a key of its own, and adds its record once the domain's
 * mail is set up again ({@see MailService::bringBackDomains()}).
 *
 * A restore into an account that still exists leaves its records alone.
 */
class DnsBackupService
{
    /**
     * The most a backup keeps of the records of all zones together, as JSON.
     * The agent takes at most 8 MiB for everything the panel tells it about
     * an account, and refuses the whole backup above that.
     */
    public const MAX_BYTES = 4 * 1024 * 1024;

    /**
     * The most records left out that a restore names one by one.
     */
    public const MAX_NOTES = 20;

    public function __construct(private DnsService $dns) {}

    /**
     * What the backup of an account holds of its DNS: the records of each
     * zone, and the addresses and hostname that stand for this server in
     * them. The records of a zone that does not fit are null.
     *
     * @return array{address: string|null, ipv4: string|null, ipv6: string|null, hostname: string|null, zones: list<array{name: string, records: list<array<string, mixed>>|null}>}
     */
    public function backupSettings(User $account): array
    {
        $zones = [];
        $size = 0;

        foreach ($account->dnsZones()->with(['records', 'domain.mailDomain'])->orderBy('id')->get() as $zone) {
            $mailDomain = $zone->domain?->mailDomain;
            $dkim = $mailDomain === null ? null : "{$mailDomain->dkim_selector}._domainkey.{$zone->name}";

            $records = array_values($zone->records
                ->reject(fn (DnsRecord $record): bool => $record->type === 'TXT' && $record->name === $dkim)
                ->sortBy('id')
                ->map(fn (DnsRecord $record): array => $record->only(['name', 'type', 'content', 'ttl', 'priority']))
                ->all());

            $bytes = strlen((string) json_encode($records));
            $fits = $size + $bytes <= self::MAX_BYTES;
            $size += $fits ? $bytes : 0;

            $zones[] = ['name' => $zone->name, 'records' => $fits ? $records : null];
        }

        return [
            'address' => $this->dns->publicIp(),
            'ipv4' => $account->ipv4Address?->address,
            'ipv6' => $account->ipv6Address?->address,
            'hostname' => $this->dns->hostname(),
            'zones' => $zones,
        ];
    }

    /**
     * Give the zones of an account made again the records of its backup, in
     * place of those new zones start with. Every record is checked like one
     * typed on the DNS page. Returns what was left out.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        $zones = $account->dnsZones()->orderBy('id')->get();

        if ($zones->isEmpty()) {
            return [];
        }

        if (! array_key_exists('dns', $settings)) {
            return [__('DNS records: the backup was made before backups held them, so the domains have the default ones. Add your own records again.')];
        }

        // Backups of other panels say so (null), and why in their own notes.
        if (! is_array($settings['dns'])) {
            return [];
        }

        $saved = [];

        foreach ((array) ($settings['dns']['zones'] ?? []) as $zone) {
            if (is_array($zone) && is_string($zone['name'] ?? null)) {
                $saved[$zone['name']] ??= $zone['records'] ?? null;
            }
        }

        $from = $this->serverOf($settings['dns']);
        $notes = [];

        foreach ($zones as $zone) {
            if (! array_key_exists($zone->name, $saved)) {
                continue;
            }

            $notes = [...$notes, ...is_array($saved[$zone->name])
                ? $this->replace($zone, $account, array_values($saved[$zone->name]), $from)
                : [__('DNS records of :domain: there were too many to keep in the backup, so it has the default ones.', ['domain' => $zone->name])],
            ];
        }

        if (count($notes) <= self::MAX_NOTES) {
            return $notes;
        }

        return [
            ...array_slice($notes, 0, self::MAX_NOTES),
            __('More DNS records left out: :count.', ['count' => count($notes) - self::MAX_NOTES]),
        ];
    }

    /**
     * Replace the records of a zone by those of the backup that may be in
     * it. A zone none of whose records may be keeps the ones it has.
     *
     * @param  list<mixed>  $saved
     * @param  array{addresses: list<string>, ipv6: string|null, hostname: string|null}  $from
     * @return list<string>
     */
    private function replace(DnsZone $zone, User $account, array $saved, array $from): array
    {
        $records = [];
        $byName = [];
        $notes = [];

        foreach (array_slice($saved, 0, DnsRecordInput::MAX_RECORDS) as $entry) {
            $record = $this->read($entry);

            if ($record === null) {
                $notes[] = __('A DNS record of :domain', ['domain' => $zone->name]).': '.__('It is not a record this panel can read.');

                continue;
            }

            $errors = DnsRecordInput::errors($zone->name, $record['name'], $record['type'], $record['content'], $record['priority']);

            if ($errors !== []) {
                $notes[] = $this->note($zone, $record, $errors);

                continue;
            }

            $record = $this->here($record, $from);

            if ($record === null) {
                continue;
            }

            $others = $byName[$record['name']] ?? [];
            $conflict = $this->dns->conflict($zone->name, $record, $others);

            if ($conflict !== null) {
                // Two addresses of the other server may be one here, which is
                // no loss.
                if (! isset($conflict['content'])) {
                    $notes[] = $this->note($zone, $record, $conflict);
                }

                continue;
            }

            $records[] = $record;
            $byName[$record['name']] = [...$others, $record];
        }

        if (count($saved) > DnsRecordInput::MAX_RECORDS) {
            $notes[] = __('DNS records of :domain: only the first :max came back.', ['domain' => $zone->name, 'max' => DnsRecordInput::MAX_RECORDS]);
        }

        if ($records !== [] || $saved === []) {
            $zone->records()->delete();
            $zone->records()->createMany($this->dns->withAccountAddresses($records, $account));
        }

        return $notes;
    }

    /**
     * A record of the backup in its stored form, or null when it is not one.
     *
     * @return array{name: string, type: string, content: string, ttl: int, priority: int|null}|null
     */
    private function read(mixed $entry): ?array
    {
        if (! is_array($entry) || ! is_string($entry['name'] ?? null) || ! is_string($entry['content'] ?? null)) {
            return null;
        }

        $type = $entry['type'] ?? null;
        $ttl = $entry['ttl'] ?? null;
        $priority = $entry['priority'] ?? null;

        if (! is_string($type) || ! in_array($type, DnsRecordInput::TYPES, true)
            || ! is_int($ttl) || $ttl < DnsRecordInput::MIN_TTL || $ttl > DnsRecordInput::MAX_TTL
            || ($priority !== null && ! is_int($priority))) {
            return null;
        }

        return [
            'name' => strtolower($entry['name']),
            'type' => $type,
            'content' => DnsRecordInput::normalizeContent($type, $entry['content']),
            'ttl' => $ttl,
            'priority' => in_array($type, DnsRecordInput::WITH_PRIORITY, true) ? $priority : null,
        ];
    }

    /**
     * What stood for the server of the backup in its records: its address
     * and the account's own, and its hostname.
     *
     * @param  array<mixed>  $dns
     * @return array{addresses: list<string>, ipv6: string|null, hostname: string|null}
     */
    private function serverOf(array $dns): array
    {
        $address = fn (string $key, int $family): ?string => is_string($dns[$key] ?? null) && filter_var($dns[$key], FILTER_VALIDATE_IP, $family) !== false ? $dns[$key] : null;
        $hostname = $dns['hostname'] ?? null;

        return [
            'addresses' => array_values(array_filter([$address('address', FILTER_FLAG_IPV4), $address('ipv4', FILTER_FLAG_IPV4)])),
            'ipv6' => $address('ipv6', FILTER_FLAG_IPV6),
            'hostname' => is_string($hostname) && $hostname !== '' ? strtolower($hostname) : null,
        ];
    }

    /**
     * A record that pointed at the server of the backup, pointing at this
     * one. Null when there is nothing here for it to point at: this server
     * does not know its address, or the account had an IPv6 address of its
     * own, which it does not have again.
     *
     * @param  array{name: string, type: string, content: string, ttl: int, priority: int|null}  $record
     * @param  array{addresses: list<string>, ipv6: string|null, hostname: string|null}  $from
     * @return array{name: string, type: string, content: string, ttl: int, priority: int|null}|null
     */
    private function here(array $record, array $from): ?array
    {
        $content = $record['content'];

        $moved = match ($record['type']) {
            'A' => in_array($content, $from['addresses'], true) ? $this->dns->publicIp() : $content,
            'AAAA' => $from['ipv6'] !== null && inet_pton($content) === inet_pton($from['ipv6']) ? null : $content,
            'CNAME', 'MX' => $this->hostHere($content, $from['hostname']),
            'SRV' => $this->srvHere($content, $from['hostname']),
            'TXT' => $this->spfHere($content, $from),
            default => $content,
        };

        return $moved === null ? null : [...$record, 'content' => $moved];
    }

    private function hostHere(string $host, ?string $from): string
    {
        return strtolower($host) === $from ? $this->dns->hostname() ?? $host : $host;
    }

    private function srvHere(string $content, ?string $from): string
    {
        [$weight, $port, $host] = explode(' ', $content);

        return "{$weight} {$port} {$this->hostHere($host, $from)}";
    }

    /**
     * An SPF record that let the server of the backup send mail, letting
     * this one: its ip4: terms with the address, and its a: terms with the
     * hostname. Any other text stays as it is.
     *
     * @param  array{addresses: list<string>, ipv6: string|null, hostname: string|null}  $from
     */
    private function spfHere(string $text, array $from): string
    {
        if (preg_match('/^v=spf1(\s|$)/i', $text) !== 1) {
            return $text;
        }

        $terms = preg_split('/\s+/', trim($text)) ?: [];
        $moved = [];

        foreach ($terms as $term) {
            if (preg_match('/^([+?~-]?ip4:)([0-9.]+)(\/32)?$/iD', $term, $match) === 1 && in_array($match[2], $from['addresses'], true)) {
                $address = $this->dns->publicIp();
                $term = $address === null ? null : $match[1].$address;
            } elseif (preg_match('/^([+?~-]?a:)(\S+)$/iD', $term, $match) === 1) {
                $term = $match[1].$this->hostHere($match[2], $from['hostname']);
            }

            if ($term !== null) {
                $moved[] = $term;
            }
        }

        // Two addresses of the other server may be one here.
        return $moved === $terms ? $text : implode(' ', array_unique($moved));
    }

    /**
     * A record left out, and why, as the restore reports it.
     *
     * @param  array{name: string, type: string, content: string, ttl: int, priority: int|null}  $record
     * @param  array<string, string>  $errors
     */
    private function note(DnsZone $zone, array $record, array $errors): string
    {
        return __('DNS record :name (:type) of :domain', [
            'name' => mb_strimwidth($record['name'], 0, 80, '…'),
            'type' => $record['type'],
            'domain' => $zone->name,
        ]).': '.collect($errors)->first();
    }
}
