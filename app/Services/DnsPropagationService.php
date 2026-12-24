<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\DnsRecord;
use App\Models\DnsZone;

/**
 * Whether the world has a record as the panel has it: asks the domain's
 * nameservers here and a list of public resolvers, which keep an old answer
 * until its TTL ends. Without a record it asks for the domain's nameservers,
 * what changes when a domain moves to this server.
 */
class DnsPropagationService
{
    /**
     * Public resolvers of different operators, as each remembers answers for
     * itself. The nearest place of each operator answers.
     *
     * @var array<string, string>
     */
    public const RESOLVERS = [
        '1.1.1.1' => 'Cloudflare',
        '8.8.8.8' => 'Google',
        '9.9.9.9' => 'Quad9',
        '208.67.222.222' => 'OpenDNS',
        '94.140.14.140' => 'AdGuard',
        '76.76.2.0' => 'Control D',
        '185.222.222.222' => 'DNS.SB',
        '185.228.168.9' => 'CleanBrowsing',
        '77.88.8.8' => 'Yandex',
        '4.2.2.1' => 'Level3',
    ];

    public function __construct(private AgentClient $agent, private DnsService $dns, private PublicDns $publicDns) {}

    /**
     * What every server answers: "same" as the panel has it, "different",
     * "missing" (no such record there) or "silent" (no answer), with the
     * seconds it still keeps that answer. A nameserver without an address is
     * silent too.
     *
     * @return array{name: string, type: string, expected: list<string>, servers: list<array{name: string, address: string|null, own: bool, state: string, values: list<string>, ttl: int}>}
     *
     * @throws AgentException
     */
    public function check(DnsZone $zone, ?DnsRecord $record): array
    {
        $nameservers = $this->dns->nameserversFor($zone->account);
        $name = $record->name ?? $zone->name;
        $type = $record->type ?? 'NS';

        /** @var list<string> $expected */
        $expected = $record === null ? $nameservers : $zone->records()
            ->where('name', $name)
            ->where('type', $type)
            ->orderBy('id')
            ->get()
            ->map(fn (DnsRecord $record): string => in_array($type, ['MX', 'SRV'], true) ? "{$record->priority} {$record->content}" : $record->content)
            ->all();

        $servers = [];
        $unreachable = [];

        foreach ($nameservers as $nameserver) {
            $addresses = $this->publicDns->lookup($nameserver, 'A') ?? [];

            foreach ($addresses as $address) {
                $servers[] = ['name' => $nameserver, 'address' => $address, 'own' => true];
            }

            if ($addresses === []) {
                $unreachable[] = ['name' => $nameserver, 'address' => null, 'own' => true, 'state' => 'silent', 'values' => [], 'ttl' => 0];
            }
        }

        foreach (self::RESOLVERS as $address => $operator) {
            $servers[] = ['name' => $operator, 'address' => (string) $address, 'own' => false];
        }

        $report = $this->agent->call('dns.query', [
            'name' => $name,
            'type' => $type,
            'servers' => array_map(fn (array $server): array => ['address' => $server['address'], 'recurse' => ! $server['own']], $servers),
        ]);

        // In the order they were asked in.
        $answers = array_values((array) ($report['answers'] ?? []));
        $wanted = $this->comparable($expected, $type);

        return [
            'name' => $name,
            'type' => $type,
            'expected' => $expected,
            'servers' => [...array_map(function (array $server, int $index) use ($answers, $wanted, $type): array {
                $answer = is_array($answers[$index] ?? null) ? $answers[$index] : [];
                $values = array_values(array_filter((array) ($answer['values'] ?? []), is_string(...)));

                return [
                    ...$server,
                    'state' => match (true) {
                        ($answer['answered'] ?? false) !== true => 'silent',
                        $values === [] => 'missing',
                        $this->comparable($values, $type) === $wanted => 'same',
                        default => 'different',
                    },
                    'values' => $values,
                    'ttl' => (int) ($answer['ttl'] ?? 0),
                ];
            }, $servers, array_keys($servers)), ...$unreachable],
        ];
    }

    /**
     * The values in one order and one way of writing.
     *
     * @param  list<string>  $values
     * @return list<string>
     */
    private function comparable(array $values, string $type): array
    {
        $values = array_map(fn (string $value): string => match ($type) {
            'AAAA' => bin2hex((string) @inet_pton($value)),
            // Only the text of these is as it was written.
            'TXT', 'CAA' => $value,
            default => strtolower(rtrim($value, '.')),
        }, $values);

        $values = array_unique($values);
        sort($values);

        return $values;
    }
}
