<?php

namespace App\Models;

use App\Enums\AccountStatus;
use App\Enums\Role;
use App\Services\ServerSettingsService;
use Database\Factories\UserFactory;
use Illuminate\Contracts\Auth\MustVerifyEmail;
use Illuminate\Contracts\Translation\HasLocalePreference;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\HasOne;
use Illuminate\Foundation\Auth\User as Authenticatable;
use Illuminate\Notifications\Notifiable;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Laravel\Fortify\Contracts\PasskeyUser;
use Laravel\Fortify\PasskeyAuthenticatable;
use Laravel\Fortify\TwoFactorAuthenticatable;

/**
 * A panel account. Admins, resellers and users all live in this table;
 * only hosting accounts (users) are also Linux users on the server.
 * A user's owner is the admin or reseller that manages it.
 *
 * `role`, `status`, `owner_id`, `package_id` and `reseller_package_id` are deliberately not mass
 * assignable so that profile forms can never escalate privileges.
 *
 * @property int $id
 * @property string $username
 * @property int|null $uid Linux user id, set once the agent has created the account.
 * @property int|null $gid Linux group id of the account's own group, set by the agent like the uid.
 * @property string $name
 * @property string $email
 * @property Carbon|null $email_verified_at
 * @property string $password
 * @property Role $role
 * @property int|null $owner_id
 * @property int|null $package_id Null for accounts without limits.
 * @property int|null $reseller_package_id A reseller's allowance; null for other accounts and unlimited resellers.
 * @property AccountStatus $status
 * @property string|null $suspend_reason
 * @property Carbon|null $bandwidth_suspended_at When the panel suspended it for going over its package's bandwidth; lifted when a new month starts.
 * @property Carbon|null $phpmyadmin_expires_at When the open phpMyAdmin session ends; null while none is open.
 * @property Carbon|null $sftp_password_set_at When the SFTP password was last set; null while the account has none.
 * @property bool $ssh_enabled Whether the account turned SSH on; it only works while its package allows SSH.
 * @property int|null $ipv4_address_id The IPv4 address of its own a hosting account's websites are served on; null is the server's.
 * @property int|null $ipv6_address_id The same for IPv6.
 * @property string|null $cron_email Where cron mails the output of the account's jobs; null mails nothing.
 * @property string|null $locale The language the account picked for the panel ("id", "en"); null follows the server's default.
 * @property Carbon|null $last_login_at
 * @property string|null $two_factor_secret
 * @property string|null $two_factor_recovery_codes
 * @property Carbon|null $two_factor_confirmed_at
 * @property string|null $remember_token
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['username', 'name', 'email', 'password'])]
#[Hidden(['password', 'two_factor_secret', 'two_factor_recovery_codes', 'remember_token'])]
class User extends Authenticatable implements HasLocalePreference, MustVerifyEmail, PasskeyUser
{
    /** @use HasFactory<UserFactory> */
    use HasFactory, Notifiable, PasskeyAuthenticatable, TwoFactorAuthenticatable;

    /**
     * The defaults of new accounts, as the database has them.
     *
     * @var array<string, mixed>
     */
    protected $attributes = [
        'ssh_enabled' => false,
    ];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'uid' => 'integer',
            'gid' => 'integer',
            'package_id' => 'integer',
            'reseller_package_id' => 'integer',
            'email_verified_at' => 'datetime',
            'password' => 'hashed',
            'role' => Role::class,
            'status' => AccountStatus::class,
            'last_login_at' => 'datetime',
            'bandwidth_suspended_at' => 'datetime',
            'phpmyadmin_expires_at' => 'datetime',
            'sftp_password_set_at' => 'datetime',
            'ssh_enabled' => 'boolean',
            'two_factor_confirmed_at' => 'datetime',
        ];
    }

    /**
     * A Gravatar URL for the account's email, for the UI avatar.
     *
     * @return Attribute<string, never>
     */
    protected function avatar(): Attribute
    {
        return Attribute::get(fn (): string => $this->gravatarUrl());
    }

    /**
     * Build the Gravatar URL from the account's email. `d=404` makes Gravatar
     * answer with a 404 when the email has no Gravatar, so the UI falls back to
     * the branded initials instead of a generic placeholder image.
     */
    private function gravatarUrl(): string
    {
        $hash = md5(Str::lower(trim($this->email)));

        return "https://www.gravatar.com/avatar/{$hash}?d=404&s=160";
    }

    /**
     * The language of the panel for this account, which its email (such as
     * a password reset) and alerts are written in: the one it picked, else
     * the server's default.
     */
    public function preferredLocale(): string
    {
        return $this->locale ?? app(ServerSettingsService::class)->defaultLocale();
    }

    /**
     * What a password reset token belongs to: the username, since hosting
     * accounts may share an email address. A reset link carries it.
     */
    public function getEmailForPasswordReset(): string
    {
        return $this->username;
    }

    /**
     * The admin or reseller that created this account.
     *
     * @return BelongsTo<User, $this>
     */
    public function owner(): BelongsTo
    {
        return $this->belongsTo(User::class, 'owner_id');
    }

    /**
     * Accounts created and managed by this admin or reseller.
     *
     * @return HasMany<User, $this>
     */
    public function ownedAccounts(): HasMany
    {
        return $this->hasMany(User::class, 'owner_id');
    }

    /**
     * The hosting package that limits this account, if any.
     *
     * @return BelongsTo<Package, $this>
     */
    public function package(): BelongsTo
    {
        return $this->belongsTo(Package::class);
    }

    /**
     * A reseller's branding and nameservers, once it set any.
     *
     * @return HasOne<ResellerSetting, $this>
     */
    public function resellerSetting(): HasOne
    {
        return $this->hasOne(ResellerSetting::class);
    }

    /**
     * The IPv4 address of its own a hosting account's websites are served
     * on; null for the server's main address.
     *
     * @return BelongsTo<IpAddress, $this>
     */
    public function ipv4Address(): BelongsTo
    {
        return $this->belongsTo(IpAddress::class, 'ipv4_address_id');
    }

    /**
     * The IPv6 address of its own a hosting account's websites are served
     * on; null for every IPv6 address of the server.
     *
     * @return BelongsTo<IpAddress, $this>
     */
    public function ipv6Address(): BelongsTo
    {
        return $this->belongsTo(IpAddress::class, 'ipv6_address_id');
    }

    /**
     * What this reseller may give out to its accounts, if it is limited.
     *
     * @return BelongsTo<ResellerPackage, $this>
     */
    public function resellerPackage(): BelongsTo
    {
        return $this->belongsTo(ResellerPackage::class);
    }

    /**
     * The websites of this hosting account.
     *
     * @return HasMany<Domain, $this>
     */
    public function domains(): HasMany
    {
        return $this->hasMany(Domain::class);
    }

    /**
     * The per-account Redis cache of this hosting account, if it has one.
     *
     * @return HasOne<RedisInstance, $this>
     */
    public function redisInstance(): HasOne
    {
        return $this->hasOne(RedisInstance::class);
    }

    /**
     * The WordPress sites of this hosting account.
     *
     * @return HasMany<WordpressSite, $this>
     */
    public function wordpressSites(): HasMany
    {
        return $this->hasMany(WordpressSite::class);
    }

    /**
     * The apps (Laravel and the like) RAYXO made for this hosting account.
     *
     * @return HasMany<AppInstallation, $this>
     */
    public function appInstallations(): HasMany
    {
        return $this->hasMany(AppInstallation::class);
    }

    /**
     * The DNS zones of this hosting account.
     *
     * @return HasMany<DnsZone, $this>
     */
    public function dnsZones(): HasMany
    {
        return $this->hasMany(DnsZone::class);
    }

    /**
     * The MariaDB databases of this hosting account.
     *
     * @return HasMany<Database, $this>
     */
    public function databases(): HasMany
    {
        return $this->hasMany(Database::class);
    }

    /**
     * The MariaDB users of this hosting account.
     *
     * @return HasMany<DatabaseUser, $this>
     */
    public function databaseUsers(): HasMany
    {
        return $this->hasMany(DatabaseUser::class);
    }

    /**
     * The hosts besides the server this account's database users may
     * connect from.
     *
     * @return HasMany<DatabaseRemoteHost, $this>
     */
    public function databaseRemoteHosts(): HasMany
    {
        return $this->hasMany(DatabaseRemoteHost::class);
    }

    /**
     * The PostgreSQL databases of this hosting account.
     *
     * @return HasMany<PostgresDatabase, $this>
     */
    public function postgresDatabases(): HasMany
    {
        return $this->hasMany(PostgresDatabase::class);
    }

    /**
     * The PostgreSQL roles of this hosting account.
     *
     * @return HasMany<PostgresUser, $this>
     */
    public function postgresUsers(): HasMany
    {
        return $this->hasMany(PostgresUser::class);
    }

    /**
     * Where this account gets its alerts.
     *
     * @return HasMany<NotificationChannel, $this>
     */
    public function notificationChannels(): HasMany
    {
        return $this->hasMany(NotificationChannel::class);
    }

    /**
     * The keys this account uses the API with.
     *
     * @return HasMany<LoginKey, $this>
     */
    public function loginKeys(): HasMany
    {
        return $this->hasMany(LoginKey::class);
    }

    /**
     * The public keys this account added in the panel.
     *
     * @return HasMany<SshKey, $this>
     */
    public function sshKeys(): HasMany
    {
        return $this->hasMany(SshKey::class);
    }

    /**
     * The FTP logins of this hosting account.
     *
     * @return HasMany<FtpAccount, $this>
     */
    public function ftpAccounts(): HasMany
    {
        return $this->hasMany(FtpAccount::class);
    }

    /**
     * The cron jobs of this hosting account.
     *
     * @return HasMany<CronJob, $this>
     */
    public function cronJobs(): HasMany
    {
        return $this->hasMany(CronJob::class);
    }

    /**
     * The background processes of this hosting account.
     *
     * @return HasMany<Worker, $this>
     */
    public function workers(): HasMany
    {
        return $this->hasMany(Worker::class);
    }

    /**
     * The Git repositories this hosting account deploys from.
     *
     * @return HasMany<GitRepository, $this>
     */
    public function gitRepositories(): HasMany
    {
        return $this->hasMany(GitRepository::class);
    }

    /**
     * The hosting account's disk usage as last measured, if it ever was.
     *
     * @return HasOne<AccountUsage, $this>
     */
    public function diskUsage(): HasOne
    {
        return $this->hasOne(AccountUsage::class);
    }

    /**
     * The domain the account was created with, if any.
     *
     * @return HasOne<Domain, $this>
     */
    public function primaryDomain(): HasOne
    {
        return $this->hasOne(Domain::class)->where('is_primary', true);
    }

    /**
     * Sign the account out everywhere but the session except: its other
     * sessions end and a "remember me" cookie stops working, so whoever
     * signed in with an old password or a stolen cookie is out.
     */
    public function endSessions(?string $except = null): void
    {
        DB::table('sessions')
            ->where('user_id', $this->id)
            ->when($except !== null, fn ($query) => $query->where('id', '!=', $except))
            ->delete();

        $this->forceFill(['remember_token' => Str::random(60)])->save();
    }

    public function hasRole(Role ...$roles): bool
    {
        return in_array($this->role, $roles, true);
    }

    public function isAdmin(): bool
    {
        return $this->role === Role::Admin;
    }

    public function isReseller(): bool
    {
        return $this->role === Role::Reseller;
    }

    /**
     * Whether the account lives only in the panel: administrators and
     * resellers have no Linux user, home or websites on the server.
     */
    public function isPanelOnly(): bool
    {
        return $this->role !== Role::User;
    }
}
