<?php

namespace App\Support;

use App\Enums\Role;

/**
 * The alerts the panel sends, with the roles that may get them. A hosting
 * account and its reseller hear about their own accounts; administrators
 * about the whole server.
 */
final class NotificationEvents
{
    /** A service stopped and the watchdog restarted it, or could not. */
    public const SERVICE_FAILED = 'service_failed';

    /** The server's disk is almost full. */
    public const DISK_FULL = 'disk_full';

    /** An account or website reached its disk or bandwidth limit. */
    public const QUOTA_EXCEEDED = 'quota_exceeded';

    /** A certificate could not be issued, or ends within days. */
    public const SSL_FAILED = 'ssl_failed';

    /** A ticket was opened or answered. */
    public const TICKET = 'ticket';

    /** Automatic backups were skipped for lack of space, or some failed. */
    public const BACKUP = 'backup';

    /** A newer RAYXO release is available to update to. */
    public const UPDATE_AVAILABLE = 'update_available';

    /** Server config drifted from what RAYXO would write. */
    public const CONFIG_DRIFTED = 'config_drifted';

    /**
     * ClamAV found and quarantined an infected file, or the scheduled scan
     * stopped with an error on its retry too (both are the admin's antivirus
     * alerts, so one choice in the notification settings covers them).
     */
    public const VIRUS_FOUND = 'virus_found';

    /** The nightly automatic update of a WordPress site failed. */
    public const WORDPRESS = 'wordpress';

    /**
     * A DNS server and a server it answers for do not agree, or one of them
     * does not answer.
     */
    public const DNS_CLUSTER = 'dns_cluster';

    /** Resolvers that check DNSSEC refuse a domain. */
    public const DNSSEC = 'dnssec';

    /**
     * The alerts a server that only answers DNS has a reason to send.
     */
    private const DNS_SERVER = [
        self::SERVICE_FAILED,
        self::DISK_FULL,
        self::UPDATE_AVAILABLE,
        self::DNS_CLUSTER,
    ];

    /**
     * @var array<string, list<Role>>
     */
    public const ALL = [
        self::SERVICE_FAILED => [Role::Admin],
        self::DISK_FULL => [Role::Admin],
        self::QUOTA_EXCEEDED => [Role::Admin, Role::Reseller, Role::User],
        self::SSL_FAILED => [Role::Admin, Role::Reseller, Role::User],
        self::TICKET => [Role::Admin, Role::Reseller, Role::User],
        self::BACKUP => [Role::Admin],
        self::UPDATE_AVAILABLE => [Role::Admin],
        self::CONFIG_DRIFTED => [Role::Admin],
        self::VIRUS_FOUND => [Role::Admin],
        self::WORDPRESS => [Role::Admin, Role::Reseller, Role::User],
        self::DNS_CLUSTER => [Role::Admin],
        self::DNSSEC => [Role::Admin, Role::Reseller, Role::User],
    ];

    /**
     * The alerts an account with role may get on this kind of server.
     *
     * @return list<string>
     */
    public static function for(Role $role): array
    {
        $events = array_keys(array_filter(self::ALL, fn (array $roles): bool => in_array($role, $roles, true)));

        return ServerMode::isDnsServer() ? array_values(array_intersect($events, self::DNS_SERVER)) : $events;
    }
}
