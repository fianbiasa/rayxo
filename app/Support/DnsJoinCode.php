<?php

namespace App\Support;

use App\Rules\ValidDomain;
use Illuminate\Support\Str;

/**
 * What connects a hosting server to a DNS server: made on the DNS server
 * for one hosting server, and pasted there. It says where the DNS server
 * is and holds the key that server's zones are copied with, so it is as
 * secret as a password.
 */
final readonly class DnsJoinCode
{
    private const PREFIX = 'rayxo-dns-';

    /** What the code looks like inside; a later release may add another. */
    private const VERSION = 1;

    /**
     * @param  string  $server  The hosting server the code is for.
     * @param  string  $node  The DNS server that made it.
     */
    public function __construct(
        public string $server,
        public string $node,
        public string $address,
        public string $keyName,
        public string $secret,
    ) {}

    public function encode(): string
    {
        $content = rtrim(strtr(base64_encode((string) json_encode([
            'v' => self::VERSION,
            'server' => $this->server,
            'node' => $this->node,
            'address' => $this->address,
            'key' => $this->keyName,
            'secret' => $this->secret,
        ])), '+/', '-_'), '=');

        return self::PREFIX.$content.'.'.self::checksum($content);
    }

    /**
     * The code in $text, or null when it is not a whole one. Spaces and
     * line breaks that came along while copying do not matter.
     */
    public static function decode(string $text): ?self
    {
        $text = (string) preg_replace('/\s+/', '', $text);

        if (! Str::startsWith($text, self::PREFIX) || substr_count($text, '.') !== 1) {
            return null;
        }

        [$content, $checksum] = explode('.', Str::after($text, self::PREFIX));

        if (! hash_equals(self::checksum($content), $checksum)) {
            return null;
        }

        $data = json_decode((string) base64_decode(strtr($content, '-_', '+/'), true), true);

        if (! is_array($data) || ($data['v'] ?? null) !== self::VERSION) {
            return null;
        }

        foreach (['server', 'node', 'address', 'key', 'secret'] as $field) {
            if (! is_string($data[$field] ?? null)) {
                return null;
            }
        }

        $valid = ValidDomain::isWellFormed($data['server'])
            && ValidDomain::isWellFormed($data['node'])
            && filter_var($data['address'], FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) !== false
            && preg_match('/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/D', $data['key']) === 1
            && strlen((string) base64_decode($data['secret'], true)) >= 32;

        return $valid ? new self($data['server'], $data['node'], $data['address'], $data['key'], $data['secret']) : null;
    }

    /**
     * A name for a new key that no other server's key has, on either side.
     */
    public static function newKeyName(): string
    {
        return 'rayxo-'.bin2hex(random_bytes(8));
    }

    public static function newSecret(): string
    {
        return base64_encode(random_bytes(32));
    }

    /**
     * Tells a code that lost its end while copying from a whole one.
     */
    private static function checksum(string $content): string
    {
        return substr(hash('sha256', $content), 0, 8);
    }
}
