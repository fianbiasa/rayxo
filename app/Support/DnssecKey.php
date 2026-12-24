<?php

namespace App\Support;

use RuntimeException;

/**
 * The key a zone is signed with (DNSSEC): an ECDSA P-256 key pair that signs
 * everything in the zone, algorithm 13. The panel makes and keeps it, so a
 * zone that is made again, here or on another server, still fits the DS record
 * at the domain's registrar. Its private half is a number of 32 bytes, kept
 * and sent to the agent in base64.
 */
final class DnssecKey
{
    /** ECDSA P-256 with SHA-256. */
    public const ALGORITHM = 13;

    /** SHA-256, the digest every registrar takes. */
    public const DIGEST_TYPE = 2;

    /** The key of a zone whose digest is at the registrar. */
    public const FLAGS = 257;

    /** The only protocol a DNSKEY record may name. */
    public const PROTOCOL = 3;

    private const SIZE = 32;

    /** The digests a DS record may be made with. */
    private const DIGESTS = [1 => 'sha1', self::DIGEST_TYPE => 'sha256', 4 => 'sha384'];

    /** A private key is below the order of the curve. */
    private const ORDER = 'ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551';

    /**
     * @param  string  $private  The number itself, 32 bytes.
     * @param  string  $public  Both coordinates, 64 bytes.
     */
    private function __construct(private string $private, private string $public) {}

    public static function generate(): self
    {
        $key = openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_EC, 'curve_name' => 'prime256v1']);
        $details = $key === false ? false : openssl_pkey_get_details($key);

        if ($details === false) {
            throw new RuntimeException('OpenSSL cannot make a P-256 key.');
        }

        return new self(self::pad($details['ec']['d']), self::pad($details['ec']['x']).self::pad($details['ec']['y']));
    }

    /**
     * The key with this private half, or null when it is not one.
     */
    public static function fromPrivate(string $encoded): ?self
    {
        $private = base64_decode($encoded, true);

        if ($private === false || strlen($private) !== self::SIZE || base64_encode($private) !== $encoded
            || $private === str_repeat("\0", self::SIZE) || strcmp($private, (string) hex2bin(self::ORDER)) >= 0) {
            return null;
        }

        $key = openssl_pkey_new(['ec' => ['curve_name' => 'prime256v1', 'd' => $private]]);
        $details = $key === false ? false : openssl_pkey_get_details($key);

        return $details === false ? null : new self($private, self::pad($details['ec']['x']).self::pad($details['ec']['y']));
    }

    /**
     * The private half, as it is kept.
     */
    public function private(): string
    {
        return base64_encode($this->private);
    }

    /**
     * The public half, as a DNSKEY record holds it.
     */
    public function public(): string
    {
        return base64_encode($this->public);
    }

    /**
     * The number resolvers find the key by.
     */
    public function tag(): int
    {
        $sum = 0;

        foreach (str_split($this->dnskey()) as $index => $byte) {
            $sum += $index % 2 === 0 ? ord($byte) << 8 : ord($byte);
        }

        return ($sum + ($sum >> 16)) & 0xFFFF;
    }

    /**
     * The digest of the key for the registrar of $zone, in capitals.
     */
    public function digest(string $zone, int $type = self::DIGEST_TYPE): string
    {
        $name = implode('', array_map(fn (string $label): string => chr(strlen($label)).$label, explode('.', $zone)))."\0";

        return strtoupper(hash(self::DIGESTS[$type], $name.$this->dnskey()));
    }

    /**
     * Whether a DS record ("tag algorithm digest-type digest") is one of this
     * key for $zone.
     */
    public function matches(string $zone, string $ds): bool
    {
        if (preg_match('/^(\d+) (\d+) (\d+) ([0-9a-f ]+)$/iD', trim($ds), $parts) !== 1) {
            return false;
        }

        return (int) $parts[1] === $this->tag()
            && (int) $parts[2] === self::ALGORITHM
            && isset(self::DIGESTS[(int) $parts[3]])
            && hash_equals($this->digest($zone, (int) $parts[3]), strtoupper(str_replace(' ', '', $parts[4])));
    }

    /**
     * The value of the DNSKEY record as DNS messages hold it.
     */
    private function dnskey(): string
    {
        return pack('nCC', self::FLAGS, self::PROTOCOL, self::ALGORITHM).$this->public;
    }

    /**
     * OpenSSL leaves out leading zeros.
     */
    private static function pad(string $number): string
    {
        return str_pad($number, self::SIZE, "\0", STR_PAD_LEFT);
    }
}
