<?php

namespace App\Support;

use App\Enums\DatabaseStatus;
use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Models\Mailbox;
use App\Models\MailForwarder;
use App\Models\Package;
use App\Models\User;
use App\Services\BandwidthService;
use App\Services\QuotaService;
use Illuminate\Contracts\Support\Arrayable;
use Illuminate\Validation\ValidationException;

/**
 * What a hosting account's package allows, and how much of it the account
 * uses. Both enforcement and the pages read limits from here.
 *
 * Accounts without a package (admins, resellers and accounts created before
 * packages existed) have no limits and may use SSL. The panel counts what
 * the account has itself; disk space and inodes are measured by the server
 * ({@see QuotaService}), which also enforces their limits, so the panel
 * never blocks anything on them. Bandwidth is measured from the logs
 * ({@see BandwidthService}).
 *
 * @implements Arrayable<string, mixed>
 */
final class AccountLimits implements Arrayable
{
    /**
     * The number of websites of each type, once counted.
     *
     * @var array<string, int>|null
     */
    private ?array $websiteCounts = null;

    private function __construct(private readonly User $account) {}

    public static function for(User $account): self
    {
        return new self($account);
    }

    /**
     * The limit of the given quantity, or null when it is unlimited.
     */
    public function limit(string $key): ?int
    {
        return $this->account->package?->limit($key);
    }

    /**
     * How much of the quantity the account uses, or null while the panel
     * cannot measure it (yet). Websites that are being removed do not count;
     * disk space is in whole megabytes, rounded up, as last measured.
     */
    public function usage(string $key): ?int
    {
        return match ($key) {
            'domains' => $this->websiteCount(DomainType::Domain),
            'subdomains' => $this->websiteCount(DomainType::Subdomain),
            'pointers' => $this->websiteCount(DomainType::Pointer),
            // MariaDB and PostgreSQL databases count together.
            'databases' => $this->account->databases()
                ->where('status', '!=', DatabaseStatus::Deleting)
                ->count()
                + $this->account->postgresDatabases()
                    ->where('status', '!=', DatabaseStatus::Deleting)
                    ->count(),
            'ftp_accounts' => $this->account->ftpAccounts()->count(),
            'email_accounts' => Mailbox::query()
                ->whereHas('mailDomain.domain', fn ($query) => $query->where('user_id', $this->account->id))
                ->count(),
            'email_forwarders' => MailForwarder::query()
                ->whereHas('mailDomain.domain', fn ($query) => $query->where('user_id', $this->account->id))
                ->count(),
            'cron_jobs' => $this->account->cronJobs()->count(),
            'workers' => (int) $this->account->workers()->sum('copies'),
            'disk_mb' => $this->account->diskUsage?->diskMegabytes(),
            'bandwidth_mb' => BandwidthService::megabytes(BandwidthService::monthBytes($this->account)),
            'inodes' => $this->account->diskUsage?->inodes,
            default => null,
        };
    }

    /**
     * The number of websites of the type the account has, not counting
     * those being removed. All types are counted in one query.
     */
    private function websiteCount(DomainType $type): int
    {
        $this->websiteCounts ??= $this->account->domains()
            ->where('status', '!=', DomainStatus::Deleting)
            ->toBase()
            ->selectRaw('type, count(*) as aggregate')
            ->groupBy('type')
            ->pluck('aggregate', 'type')
            ->map(fn (mixed $count): int => (int) $count)
            ->all();

        return $this->websiteCounts[$type->value] ?? 0;
    }

    /**
     * Whether the account may not add any more of the quantity. Accounts
     * moved to a smaller package can be over their limit.
     */
    public function isReached(string $key): bool
    {
        $limit = $this->limit($key);

        return $limit !== null && ($this->usage($key) ?? 0) >= $limit;
    }

    /**
     * Refuse a database, MariaDB or PostgreSQL, that the account's package
     * has no room for. To call in the transaction that saves the database:
     * the account's row stays locked until then, so two requests cannot both
     * take the last free place.
     *
     * Only what the account adds itself is refused. Someone else adds a
     * database by restoring a backup, which must not fail, or come back
     * without some of its data, because the account is over its limit.
     *
     * @throws ValidationException
     */
    public static function ensureRoomForDatabase(User $account, User $actor): void
    {
        $limits = self::for(User::query()->with('package')->lockForUpdate()->findOrFail($account->id));

        if (! $actor->is($account) || ! $limits->isReached('databases')) {
            return;
        }

        throw ValidationException::withMessages([
            'name' => __('Your package allows :limit databases, MariaDB and PostgreSQL together. Remove a database or ask your provider for a bigger package.', ['limit' => $limits->limit('databases')]),
        ]);
    }

    /**
     * Whether the account may request SSL certificates: its package must
     * include SSL, and so must its reseller's package, if a reseller owns it.
     */
    public function allowsSsl(): bool
    {
        $owner = $this->account->owner;

        if ($owner !== null && $owner->isReseller() && ! ResellerLimits::for($owner)->allowsSsl()) {
            return false;
        }

        return $this->account->package === null || $this->account->package->ssl;
    }

    /**
     * Whether the account may run CGI scripts: its package must include
     * CGI, and so must its reseller's package, if a reseller owns it.
     */
    public function allowsCgi(): bool
    {
        $owner = $this->account->owner;

        if ($owner !== null && $owner->isReseller() && ! ResellerLimits::for($owner)->allowsCgi()) {
            return false;
        }

        return $this->account->package === null || $this->account->package->cgi;
    }

    /**
     * Whether the account's websites may let PHP start programs with
     * proc_open: its package must include proc_open, and so must its
     * reseller's package, if a reseller owns it.
     */
    public function allowsProcOpen(): bool
    {
        $owner = $this->account->owner;

        if ($owner !== null && $owner->isReseller() && ! ResellerLimits::for($owner)->allowsProcOpen()) {
            return false;
        }

        return $this->account->package === null || $this->account->package->proc_open;
    }

    /**
     * Whether the account may turn on SSH: its package must include SSH,
     * and so must its reseller's package, if a reseller owns it.
     */
    public function allowsSsh(): bool
    {
        $owner = $this->account->owner;

        if ($owner !== null && $owner->isReseller() && ! ResellerLimits::for($owner)->allowsSsh()) {
            return false;
        }

        return $this->account->package === null || $this->account->package->ssh;
    }

    /**
     * The limits and usage for the pages: when disk usage was last measured,
     * and whether the server enforces disk quotas (null until it reported).
     *
     * @return array{package: string|null, ssl: bool, cgi: bool, proc_open: bool, ssh: bool, quotas: array<string, array{limit: int|null, used: int|null}>, measured_at: string|null, quota_enabled: bool|null}
     */
    public function toArray(): array
    {
        $quotas = [];

        foreach (Package::LIMITS as $key) {
            $quotas[$key] = ['limit' => $this->limit($key), 'used' => $this->usage($key)];
        }

        return [
            'package' => $this->account->package?->name,
            'ssl' => $this->allowsSsl(),
            'cgi' => $this->allowsCgi(),
            'proc_open' => $this->allowsProcOpen(),
            'ssh' => $this->allowsSsh(),
            'quotas' => $quotas,
            'measured_at' => $this->account->diskUsage?->measured_at->toIso8601String(),
            'quota_enabled' => QuotaService::isEnabled(),
        ];
    }
}
