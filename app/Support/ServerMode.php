<?php

namespace App\Support;

/**
 * What this server was installed as (setup.sh --mode). A hosting server
 * runs websites, email and databases; a DNS server only answers for the
 * zones of the servers that joined it, and its panel shows just that.
 */
final class ServerMode
{
    public const HOSTING = 'hosting';

    public const DNS_SERVER = 'dns-server';

    public static function current(): string
    {
        return config('hosting.mode') === self::DNS_SERVER ? self::DNS_SERVER : self::HOSTING;
    }

    public static function isDnsServer(): bool
    {
        return self::current() === self::DNS_SERVER;
    }
}
