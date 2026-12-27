<?php

namespace App\Models;

use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\ModSecurityMode;
use App\Enums\PointerMode;
use App\Enums\SslSource;
use App\Enums\SslStatus;
use App\Enums\WwwMode;
use App\Services\DomainLimitService;
use App\Support\NginxRules;
use App\Support\PhpSettings;
use App\Support\WebSettings;
use Database\Factories\DomainFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\HasManyThrough;
use Illuminate\Database\Eloquent\Relations\HasOne;
use Illuminate\Support\Carbon;

/**
 * A website of a hosting account. Domains and subdomains are served from
 * /home/<username>/domains/<name>/public_html; a pointer shows the website
 * of its parent domain or redirects to it ({@see PointerMode}). Subdomains
 * and pointers belong to a domain of the same account, their parent, and
 * are removed together with it.
 *
 * `name` is always stored in its ASCII (punycode) form; `display_name`
 * gives the Unicode form of internationalized names. `user_id`, `status`
 * and the SSL columns are deliberately not mass assignable.
 *
 * `ssl_status` is null while the domain has no Let's Encrypt certificate;
 * `force_https` is only ever true while the certificate is active.
 *
 * @property int $id
 * @property int $user_id
 * @property int|null $parent_id
 * @property string $name
 * @property DomainType $type
 * @property PointerMode|null $pointer_mode Only set for pointers.
 * @property-read string $display_name
 * @property string $php_version
 * @property array<string, string>|null $php_settings The php.ini settings that differ from the defaults ({@see PhpSettings}).
 * @property bool $is_primary
 * @property DomainStatus $status
 * @property SslStatus|null $ssl_status
 * @property SslSource|null $ssl_source Where the active certificate came from.
 * @property list<string>|null $ssl_names
 * @property Carbon|null $ssl_expires_at
 * @property string|null $ssl_issuer Who signed a custom certificate.
 * @property bool|null $ssl_trusted Whether browsers trust a custom certificate.
 * @property string|null $ssl_error
 * @property bool $force_https
 * @property bool $php_enabled Whether the website runs PHP; a pointer follows its domain.
 * @property string|null $document_root The folder a domain or subdomain is served from, relative to the home; null is domains/<name>/public_html.
 * @property WwwMode $www_mode Which of its two names visitors end up on; a redirecting pointer ignores it.
 * @property list<int>|null $error_pages The statuses the website shows its own page for ({@see WebSettings}); a pointer shows its domain's.
 * @property array{extensions: list<string>, domains: list<string>, allow_direct: bool, redirect_to: string|null}|null $hotlink Hotlink protection; null is off.
 * @property list<array{extension: string, type: string}>|null $mime_types Content types the website sets itself.
 * @property list<string>|null $php_extensions Extensions that also run as PHP.
 * @property bool $cgi_enabled Whether the scripts in cgi-bin run, while the package allows CGI.
 * @property bool $proc_open_enabled Whether the website's PHP may start programs with proc_open, while the package allows it.
 * @property ModSecurityMode $modsecurity_mode The website's ModSecurity (WAF) override; a pointer follows its domain.
 * @property array{headers?: list<array{path: string, name: string, value: string}>, static_folders?: list<array{path: string, folder: string, cache_seconds: int}>, max_body_mb?: int, timeout?: int, streaming?: bool}|null $nginx_rules How Nginx answers for the website ({@see NginxRules}); a pointer shows its domain's.
 * @property int|null $bandwidth_limit_mb The bandwidth the website may use in a calendar month.
 * @property int|null $disk_limit_mb The disk its folder may take.
 * @property int|null $disk_used_mb What its folder took when last measured, for a website with a disk limit.
 * @property Carbon|null $disk_measured_at
 * @property string|null $limit_reached Which of its limits stopped the website: bandwidth or disk ({@see DomainLimitService}).
 * @property Carbon|null $limit_reached_at
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['name', 'type', 'pointer_mode', 'php_version', 'is_primary'])]
class Domain extends Model
{
    /** @use HasFactory<DomainFactory> */
    use HasFactory;

    /**
     * The folder the website is served from, relative to the home: its own
     * choice, or domains/<name>/public_html. A pointer serves its domain's
     * folder; a redirecting one serves none.
     */
    public function documentRoot(): ?string
    {
        if ($this->type === DomainType::Pointer) {
            return $this->pointer_mode === PointerMode::Redirect ? null : $this->parent?->documentRoot();
        }

        return $this->document_root ?? "domains/{$this->name}/public_html";
    }

    /**
     * @var array<string, mixed>
     */
    protected $attributes = [
        'type' => 'domain',
        'force_https' => false,
        'www_mode' => 'both',
        'php_enabled' => true,
        'cgi_enabled' => false,
        'proc_open_enabled' => false,
        'modsecurity_mode' => 'inherit',
    ];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'is_primary' => 'boolean',
            'php_settings' => 'array',
            'type' => DomainType::class,
            'pointer_mode' => PointerMode::class,
            'status' => DomainStatus::class,
            'ssl_status' => SslStatus::class,
            'ssl_source' => SslSource::class,
            'ssl_trusted' => 'boolean',
            'ssl_names' => 'array',
            'ssl_expires_at' => 'datetime',
            'force_https' => 'boolean',
            'www_mode' => WwwMode::class,
            'php_enabled' => 'boolean',
            'error_pages' => 'array',
            'hotlink' => 'array',
            'mime_types' => 'array',
            'php_extensions' => 'array',
            'cgi_enabled' => 'boolean',
            'proc_open_enabled' => 'boolean',
            'modsecurity_mode' => ModSecurityMode::class,
            'nginx_rules' => 'array',
            'bandwidth_limit_mb' => 'integer',
            'disk_limit_mb' => 'integer',
            'disk_used_mb' => 'integer',
            'disk_measured_at' => 'datetime',
            'limit_reached_at' => 'datetime',
        ];
    }

    /**
     * The domain an agent task changed: the task's account's domain named
     * in its payload.
     */
    public static function findForTask(Task $task): ?self
    {
        $name = $task->payload['domain'] ?? null;

        if ($task->user_id === null || ! is_string($name)) {
            return null;
        }

        return static::query()
            ->where('user_id', $task->user_id)
            ->where('name', $name)
            ->first();
    }

    /**
     * Whether the website is served over HTTPS with its own certificate,
     * also while a new custom certificate replaces it.
     */
    public function hasActiveSsl(): bool
    {
        return in_array($this->ssl_status, [SslStatus::Active, SslStatus::Replacing], true);
    }

    /**
     * Whether the website's Let's Encrypt certificate also covers its
     * subdomains (*.<name>), so they can serve HTTPS with it.
     */
    public function hasWildcardCertificate(): bool
    {
        return $this->ssl_status === SslStatus::Active
            && $this->ssl_source === SslSource::LetsEncrypt
            && in_array('*.'.$this->name, $this->ssl_names ?? [], true);
    }

    /**
     * Whether the website serves a folder of its own: domains and
     * subdomains do, pointers never.
     */
    public function hasOwnFolder(): bool
    {
        return $this->type !== DomainType::Pointer;
    }

    /**
     * Whether the website may have URL redirects: every website except a
     * pointer that redirects everything to its parent anyway.
     */
    public function canHaveRedirects(): bool
    {
        return $this->pointer_mode !== PointerMode::Redirect;
    }

    /**
     * The certificate signing request the website waits on a certificate
     * authority for, if any.
     *
     * @return HasOne<CertificateRequest, $this>
     */
    public function certificateRequest(): HasOne
    {
        return $this->hasOne(CertificateRequest::class);
    }

    /**
     * The folders of the website that ask for a login.
     *
     * @return HasMany<ProtectedDirectory, $this>
     */
    public function protectedDirectories(): HasMany
    {
        return $this->hasMany(ProtectedDirectory::class);
    }

    /**
     * The paths of the website that another website of the account answers.
     *
     * @return HasMany<DomainRoute, $this>
     */
    public function routes(): HasMany
    {
        return $this->hasMany(DomainRoute::class);
    }

    /**
     * The paths of other websites that this one answers.
     *
     * @return HasMany<DomainRoute, $this>
     */
    public function answeredRoutes(): HasMany
    {
        return $this->hasMany(DomainRoute::class, 'target_id');
    }

    /**
     * What the administrator added to the website's configuration: the
     * newest version, which is the one in use.
     *
     * @return HasOne<WebsiteConfig, $this>
     */
    public function config(): HasOne
    {
        return $this->hasOne(WebsiteConfig::class)->latestOfMany();
    }

    /**
     * Every version of it that is kept.
     *
     * @return HasMany<WebsiteConfig, $this>
     */
    public function configs(): HasMany
    {
        return $this->hasMany(WebsiteConfig::class);
    }

    /**
     * The domain a subdomain or pointer belongs to.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function parent(): BelongsTo
    {
        return $this->belongsTo(self::class, 'parent_id');
    }

    /**
     * The subdomains and pointers of a domain.
     *
     * @return HasMany<Domain, $this>
     */
    public function children(): HasMany
    {
        return $this->hasMany(self::class, 'parent_id');
    }

    /**
     * The DNS zone of a domain or pointer; subdomains have their records in
     * the zone of their domain.
     *
     * @return HasOne<DnsZone, $this>
     */
    public function dnsZone(): HasOne
    {
        return $this->hasOne(DnsZone::class);
    }

    /**
     * The mail settings of a domain that takes email on this server.
     *
     * @return HasOne<MailDomain, $this>
     */
    public function mailDomain(): HasOne
    {
        return $this->hasOne(MailDomain::class);
    }

    /**
     * The domain's email accounts, through its mail settings.
     *
     * @return HasManyThrough<Mailbox, MailDomain, $this>
     */
    public function mailboxes(): HasManyThrough
    {
        return $this->hasManyThrough(Mailbox::class, MailDomain::class);
    }

    /**
     * The domain's email forwarders, through its mail settings.
     *
     * @return HasManyThrough<MailForwarder, MailDomain, $this>
     */
    public function mailForwarders(): HasManyThrough
    {
        return $this->hasManyThrough(MailForwarder::class, MailDomain::class);
    }

    /**
     * The FTP accounts whose login ends in @<domain>.
     *
     * @return HasMany<FtpAccount, $this>
     */
    public function ftpAccounts(): HasMany
    {
        return $this->hasMany(FtpAccount::class);
    }

    /**
     * The Node.js app this domain runs instead of PHP, if any.
     *
     * @return HasOne<NodeApp, $this>
     */
    public function nodeApp(): HasOne
    {
        return $this->hasOne(NodeApp::class);
    }

    /**
     * The background processes that belong to this website.
     *
     * @return HasMany<Worker, $this>
     */
    public function workers(): HasMany
    {
        return $this->hasMany(Worker::class);
    }

    /**
     * The Python app this domain runs instead of PHP, if any.
     *
     * @return HasOne<PythonApp, $this>
     */
    public function pythonApp(): HasOne
    {
        return $this->hasOne(PythonApp::class);
    }

    /**
     * The app (Laravel and the like) RAYXO made in this domain's folder, if
     * any; the domain is served from its public folder.
     *
     * @return HasOne<AppInstallation, $this>
     */
    public function appInstallation(): HasOne
    {
        return $this->hasOne(AppInstallation::class);
    }

    /**
     * The WordPress sites in the website's folder.
     *
     * @return HasMany<WordpressSite, $this>
     */
    public function wordpressSites(): HasMany
    {
        return $this->hasMany(WordpressSite::class);
    }

    /**
     * The website's URL redirects.
     *
     * @return HasMany<UrlRedirect, $this>
     */
    public function urlRedirects(): HasMany
    {
        return $this->hasMany(UrlRedirect::class);
    }

    /**
     * The hosting account the domain belongs to.
     *
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * The name as people type it, e.g. "bücher.de" for "xn--bcher-kva.de".
     *
     * @return Attribute<string, never>
     */
    protected function displayName(): Attribute
    {
        return Attribute::get(function (): string {
            $unicode = idn_to_utf8($this->name, IDNA_NONTRANSITIONAL_TO_UNICODE);

            return $unicode === false ? $this->name : $unicode;
        });
    }
}
