<?php

namespace App\Services;

use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;

/**
 * DNS as the world sees it, asked through DNS over HTTPS (Cloudflare, then
 * Google), as setup.sh does, so neither a stale local cache nor this
 * server's own zones answer.
 */
class PublicDns
{
    /**
     * DNS over HTTPS resolvers, asked in this order.
     *
     * @var list<string>
     */
    private const RESOLVERS = ['https://cloudflare-dns.com/dns-query', 'https://dns.google/resolve'];

    /**
     * DNS record type numbers in DNS over HTTPS answers.
     *
     * @var array<string, int>
     */
    private const TYPES = ['A' => 1, 'NS' => 2, 'MX' => 15, 'TXT' => 16, 'DS' => 43];

    /**
     * The records of name and type (TXT strings joined), [] when there are
     * none, or null when no resolver answered. The resolvers check DNSSEC and
     * give no answer for a domain whose signatures do not hold; without
     * $verified they pass on what they found all the same.
     *
     * @param  key-of<self::TYPES>  $type
     * @return list<string>|null
     */
    public function lookup(string $name, string $type, bool $verified = true): ?array
    {
        foreach (self::RESOLVERS as $resolver) {
            try {
                $response = Http::timeout(5)
                    ->withHeaders(['Accept' => 'application/dns-json'])
                    ->get($resolver, ['name' => $name, 'type' => $type, ...($verified ? [] : ['cd' => 1])]);
            } catch (ConnectionException) {
                continue;
            }

            if (! $response->successful() || ! is_array($response->json())) {
                continue;
            }

            // NXDOMAIN (3) is an answer too: there are no records.
            $status = (int) $response->json('Status', -1);
            if ($status !== 0 && $status !== 3) {
                continue;
            }

            $records = [];

            foreach ((array) $response->json('Answer', []) as $answer) {
                if (is_array($answer) && (int) ($answer['type'] ?? 0) === self::TYPES[$type] && is_string($answer['data'] ?? null)) {
                    $records[] = $type === 'TXT' ? $this->joinTxt($answer['data']) : $answer['data'];
                }
            }

            return $records;
        }

        return null;
    }

    /**
     * A TXT record's text, its quoted strings joined.
     */
    private function joinTxt(string $data): string
    {
        if (preg_match_all('/"((?:[^"\\\\]|\\\\.)*)"/', $data, $matches) > 0) {
            return implode('', array_map(fn (string $part): string => stripcslashes($part), $matches[1]));
        }

        return $data;
    }
}
