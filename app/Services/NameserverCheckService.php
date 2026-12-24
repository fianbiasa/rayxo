<?php

namespace App\Services;

use App\Models\DnsNode;
use Illuminate\Validation\ValidationException;

/**
 * Whether nameservers lead to the servers that answer for the domains: the
 * DNS servers of the cluster, or this server without one. The addresses
 * count, not the names, as a hosting company may keep its own names and
 * point them to the DNS servers.
 */
class NameserverCheckService
{
    /** Every address is one of the servers that should answer. */
    public const OK = 'ok';

    /** It leads to this server, while the DNS servers should answer. */
    public const SELF = 'self';

    /** It leads to a server that does not have the domains. */
    public const WRONG = 'wrong';

    /** It has no A record. */
    public const MISSING = 'missing';

    /** Public DNS gave no answer. */
    public const UNKNOWN = 'unknown';

    public function __construct(private PublicDns $dns, private IpAddressService $addresses) {}

    /**
     * The servers the nameservers should lead to, as name by address.
     *
     * @return array<string, string>
     */
    public function servers(): array
    {
        $nodes = $this->dnsServers();
        $ip = config('hosting.public_ip');

        return $nodes !== [] || ! is_string($ip) || $ip === '' ? $nodes : [$ip => $this->serverName()];
    }

    /**
     * Every address the domains of this server are answered at: its own, and
     * those of the DNS servers of the cluster.
     *
     * @return list<string>
     */
    public function addresses(): array
    {
        return array_map(strval(...), array_keys($this->dnsServers() + $this->ownAddresses()));
    }

    /**
     * Where each nameserver leads on the internet.
     *
     * @param  list<string>  $nameservers
     * @return list<array{name: string, status: string, addresses: list<string>, servers: list<string>}>
     */
    public function check(array $nameservers): array
    {
        $here = $this->ownAddresses();
        $nodes = $this->dnsServers();
        $wanted = $nodes !== [] ? $nodes : $here;
        $known = $nodes + $here;

        return array_map(function (string $name) use ($wanted, $known): array {
            $addresses = $this->dns->lookup($name, 'A');

            return [
                'name' => $name,
                'status' => match (true) {
                    $addresses === null => self::UNKNOWN,
                    $addresses === [] => self::MISSING,
                    array_diff($addresses, array_keys($wanted)) === [] => self::OK,
                    array_diff($addresses, array_keys($known)) === [] => self::SELF,
                    default => self::WRONG,
                },
                'addresses' => $addresses ?? [],
                'servers' => array_values(array_unique(array_intersect_key($known, array_flip($addresses ?? [])))),
            ];
        }, $nameservers);
    }

    /**
     * Refuse nameservers that lead elsewhere or nowhere: every zone would
     * name them, and the domains would be gone from the internet. Names
     * that could not be looked up pass, as the fault may be this server's.
     *
     * @param  list<string>  $nameservers  At most ns1 and ns2.
     *
     * @throws ValidationException
     */
    public function refuseStray(array $nameservers): void
    {
        $servers = implode(', ', array_map(fn (string $name, string $address): string => "{$name} ({$address})", $this->servers(), array_keys($this->servers())));
        $errors = [];

        foreach ($this->check($nameservers) as $index => $nameserver) {
            $message = match ($nameserver['status']) {
                self::MISSING => __(':name has no A record. It must point to :servers.', ['name' => $nameserver['name'], 'servers' => $servers]),
                self::WRONG => __(':name points to :addresses. It must point to :servers.', ['name' => $nameserver['name'], 'addresses' => implode(', ', $nameserver['addresses']), 'servers' => $servers]),
                default => null,
            };

            if ($message !== null) {
                $errors['ns'.($index + 1)] = $message;
            }
        }

        if ($errors !== []) {
            throw ValidationException::withMessages([
                ...$errors,
                'save_anyway' => __('Nothing is saved yet: a nameserver that leads elsewhere cannot answer for the domains. Correct its A record first, or save anyway if you do that later.'),
            ]);
        }
    }

    /**
     * The DNS servers of the cluster, as name by address.
     *
     * @return array<string, string>
     */
    private function dnsServers(): array
    {
        /** @var array<string, string> */
        return DnsNode::query()->orderBy('id')->pluck('name', 'address')->all();
    }

    /**
     * Every address of this server, as PowerDNS answers on all of them.
     *
     * @return array<string, string>
     */
    private function ownAddresses(): array
    {
        $addresses = array_column($this->addresses->serverAddresses() ?? [], 'address');
        $ip = config('hosting.public_ip');

        // Behind NAT the public address is on no interface.
        if (is_string($ip) && $ip !== '') {
            $addresses[] = $ip;
        }

        return array_fill_keys($addresses, $this->serverName());
    }

    private function serverName(): string
    {
        return strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST));
    }
}
