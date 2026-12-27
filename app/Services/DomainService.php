<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\NodeAppStatus;
use App\Enums\PointerMode;
use App\Enums\PythonAppStatus;
use App\Enums\Role;
use App\Enums\SslSource;
use App\Enums\SslStatus;
use App\Enums\WorkerStatus;
use App\Enums\WwwMode;
use App\Listeners\ApplyDomainTaskResult;
use App\Listeners\ApplySslTaskResult;
use App\Models\Domain;
use App\Models\ResellerSetting;
use App\Models\UrlRedirect;
use App\Models\User;
use App\Models\Worker;
use App\Rules\DocumentRoot;
use App\Rules\ValidDomain;
use App\Support\AccountLimits;
use App\Support\CustomCertificate;
use App\Support\NginxRules;
use App\Support\PhpSettings;
use App\Support\WebSettings;
use Carbon\CarbonImmutable;
use Carbon\Exceptions\InvalidFormatException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\ValidationException;
use LogicException;

/**
 * Adds and removes the websites of hosting accounts (domains, their
 * subdomains and pointers) and their Let's Encrypt certificates. The panel
 * record is updated right away and the matching change on the server is
 * queued for the agent; {@see ApplyDomainTaskResult} and
 * {@see ApplySslTaskResult} apply the results.
 */
class DomainService
{
    /**
     * What the configuration of a website is made of, besides its own record.
     */
    private const AGENT_RELATIONS = [
        'urlRedirects', 'protectedDirectories.logins', 'routes.target', 'workers', 'config',
        'parent.protectedDirectories.logins', 'parent.routes.target', 'parent.workers', 'parent.config',
    ];

    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private ServerSettingsService $serverSettings,
        private DnsService $dns,
        private MailService $mail,
        private WorkerDispatcher $workers,
    ) {}

    /**
     * Add a domain to a hosting account, within its package's domain limit.
     * It is set up on the server right away for active accounts, and once
     * the account itself has been created for accounts that are still
     * pending.
     *
     * @param  string  $name  Lowercase ASCII (punycode) name that passed {@see ValidDomain}.
     *
     * @throws ValidationException
     */
    public function create(User $account, string $name, User $actor, bool $primary = false): Domain
    {
        return $this->addWebsite($account, $name, $actor, 'domain', [
            'type' => DomainType::Domain,
            'php_version' => (string) config('hosting.default_php_version'),
            'is_primary' => $primary,
        ]);
    }

    /**
     * Add a subdomain of one of the account's domains, within its package's
     * subdomain limit. It gets a folder of its own,
     * domains/<label>.<domain>/public_html.
     *
     * @param  string  $label  One lowercase DNS label, not "www".
     * @param  string|null  $phpVersion  An installed version to run on; null for the default.
     *
     * @throws ValidationException
     */
    public function createSubdomain(Domain $parent, string $label, User $actor, ?string $phpVersion = null): Domain
    {
        $this->ensureCanHaveChildren($parent);

        return $this->addWebsite($parent->account, $label.'.'.$parent->name, $actor, 'name', [
            'type' => DomainType::Subdomain,
            'php_version' => $phpVersion ?? (string) config('hosting.default_php_version'),
        ], $parent);
    }

    /**
     * Add a domain pointer to one of the account's domains, within its
     * package's pointer limit. It shows that domain's website (alias) or
     * redirects its visitors there; an alias uses the same PHP version.
     *
     * @param  string  $name  Lowercase ASCII (punycode) name that passed {@see ValidDomain}.
     *
     * @throws ValidationException
     */
    public function createPointer(Domain $parent, string $name, PointerMode $mode, User $actor): Domain
    {
        $this->ensureCanHaveChildren($parent);

        return $this->addWebsite($parent->account, $name, $actor, 'name', [
            'type' => DomainType::Pointer,
            'pointer_mode' => $mode,
            'php_version' => $parent->php_version,
        ], $parent);
    }

    /**
     * Save a new website and queue its set-up: right away for active
     * accounts, and once the account itself has been created for accounts
     * that are still pending.
     *
     * @param  string  $errorKey  The form field validation errors belong to.
     * @param  array{type: DomainType, php_version: string, is_primary?: bool, pointer_mode?: PointerMode}  $attributes
     *
     * @throws ValidationException
     */
    private function addWebsite(User $account, string $name, User $actor, string $errorKey, array $attributes, ?Domain $parent = null): Domain
    {
        if (! $account->hasRole(Role::User)) {
            throw ValidationException::withMessages([
                $errorKey => __('Domains can only be added to hosting accounts.'),
            ]);
        }

        if (! in_array($account->status, [AccountStatus::Active, AccountStatus::Pending], true)) {
            throw ValidationException::withMessages([
                $errorKey => __('Domains cannot be added while the account is suspended, failed or being deleted.'),
            ]);
        }

        $type = $attributes['type'];

        try {
            return DB::transaction(function () use ($account, $name, $actor, $errorKey, $attributes, $parent, $type): Domain {
                $this->ensureLimitIsNotReached($account, $actor, $type, $errorKey);

                $conflict = $this->findConflict($account, $name, lock: true);

                if ($conflict !== null) {
                    throw ValidationException::withMessages([$errorKey => $conflict]);
                }

                $domain = $account->domains()->make(['name' => $name, ...$attributes]);
                $domain->parent()->associate($parent);
                $domain->forceFill(['status' => DomainStatus::Pending])->save();

                if ($account->status === AccountStatus::Active) {
                    $this->dispatchApply($domain, $account, $actor);
                }

                $this->dns->addDomain($domain, $actor);

                $this->audit->record($type->value.'.created', $domain, array_filter([
                    'domain' => $domain->name,
                    'parent' => $parent?->name,
                    'mode' => $domain->pointer_mode?->value,
                    'username' => $account->username,
                ]), $actor);

                return $domain;
            }, 3);
        } catch (UniqueConstraintViolationException) {
            throw ValidationException::withMessages([
                $errorKey => $this->findConflict($account, $name) ?? __('This domain is already in use by another account.'),
            ]);
        }
    }

    /**
     * Refuse subdomains and pointers of anything but a domain that stays.
     *
     * @throws ValidationException
     */
    private function ensureCanHaveChildren(Domain $parent): void
    {
        if ($parent->type !== DomainType::Domain) {
            throw ValidationException::withMessages([
                'domain_id' => __('Subdomains and pointers can only be added to a domain.'),
            ]);
        }

        if ($parent->status === DomainStatus::Deleting) {
            throw ValidationException::withMessages([
                'domain_id' => __('This domain is being deleted.'),
            ]);
        }
    }

    /**
     * Mark the domain for deletion and queue its removal from the server.
     * The panel record is deleted once the agent reports success; the
     * website's files are kept.
     *
     * @throws ValidationException
     */
    public function delete(Domain $domain, User $actor): void
    {
        $this->ensureCanBeDeleted($domain, $domain);

        $account = $domain->account;

        DB::transaction(function () use ($domain, $account, $actor): void {
            $children = $domain->children()->lockForUpdate()->get();

            foreach ($children as $child) {
                if ($child->status !== DomainStatus::Deleting) {
                    $this->ensureCanBeDeleted($child, $domain);
                }
            }

            $domain->forceFill(['status' => DomainStatus::Deleting])->save();
            $this->recordDeletion($domain, $account, $actor);

            foreach ($children as $child) {
                if ($child->status === DomainStatus::Deleting) {
                    continue;
                }

                $child->forceFill(['status' => DomainStatus::Deleting])->save();
                $this->dispatchRemove($child, $account, $actor);
                $this->recordDeletion($child, $account, $actor);
            }

            // A domain is only removed from the server once its subdomains
            // and pointers are gone; completeRemoval() queues it then.
            if ($children->isEmpty()) {
                $this->dispatchRemove($domain, $account, $actor);
            }
        });
    }

    /**
     * Delete the panel record of a website the agent has removed, and
     * remove the account's PHP-FPM pool when no other website uses that
     * version. The parent of a subdomain or pointer that is being deleted
     * itself is removed from the server once its last child is gone.
     */
    public function completeRemoval(Domain $domain, ?User $actor): void
    {
        $account = $domain->account;

        DB::transaction(function () use ($domain, $account, $actor): void {
            $parent = $domain->parent;

            $this->dns->removeDomain($domain, $actor);
            $this->mail->removeDomain($domain, $actor);

            // Paths of other websites lead to this one: they go with it.
            $sources = Domain::query()
                ->whereHas('routes', fn (Builder $query) => $query->where('target_id', $domain->id))
                ->where('status', '!=', DomainStatus::Deleting)
                ->orderBy('id')
                ->get();

            $domain->delete();

            foreach ($sources as $source) {
                $this->reapplyWebsite($source, $actor);
            }

            if ($parent?->status === DomainStatus::Deleting && ! $parent->children()->exists()) {
                $this->dispatchRemove($parent, $account, $actor);
            }

            if ($account->domains()->where('php_version', $domain->php_version)->exists()) {
                return;
            }

            $this->tasks->dispatch('php.remove_pool', [
                'username' => $account->username,
                'php_version' => $domain->php_version,
            ], $account, $actor);
        });
    }

    /**
     * Mark a website the agent could not remove as failed, so it can be
     * deleted again; so is its parent, which was waiting for it.
     */
    public function failRemoval(Domain $domain): void
    {
        DB::transaction(function () use ($domain): void {
            $domain->forceFill(['status' => DomainStatus::Failed])->save();

            $parent = $domain->parent;

            if ($parent?->status === DomainStatus::Deleting) {
                $parent->forceFill(['status' => DomainStatus::Failed])->save();
            }
        });
    }

    /**
     * Queue the set-up of domains that were added while the account was
     * still being created, and send the account's DNS zones. Without
     * default pages, their new folders stay empty: those of an account made
     * again from a backup get their files from there, and a default page
     * would stay beside them.
     */
    public function dispatchPendingDomains(User $account, ?User $actor, bool $defaultPages = true): void
    {
        $account->domains()
            ->where('status', DomainStatus::Pending)
            ->orderBy('id')
            ->each(fn (Domain $domain) => $this->dispatchApply($domain, $account, $actor, defaultPage: $defaultPages));

        $this->dns->syncAccount($account, $actor);
    }

    /**
     * Fail domains that were waiting for an account that could not be created.
     */
    public function failPendingDomains(User $account): void
    {
        $account->domains()
            ->where('status', DomainStatus::Pending)
            ->update(['status' => DomainStatus::Failed]);
    }

    /**
     * Ask the agent for a Let's Encrypt certificate, also to retry a request
     * that failed. The agent first checks that the domain points to this
     * server; the website switches to HTTPS once the certificate is issued.
     *
     * @throws ValidationException
     */
    public function requestSsl(Domain $domain, ?User $actor, bool $wildcard = false): void
    {
        $this->ensureDomainIsActive($domain);

        if ($domain->ssl_status !== null && $domain->ssl_status !== SslStatus::Failed) {
            throw ValidationException::withMessages([
                'domain' => __('This domain already has an SSL certificate, or one is being processed.'),
            ]);
        }

        $account = $domain->account;

        if (! AccountLimits::for($account)->allowsSsl()) {
            throw ValidationException::withMessages([
                'domain' => __('SSL is not included in your package.'),
            ]);
        }

        if ($wildcard && $domain->type !== DomainType::Domain) {
            throw ValidationException::withMessages([
                'domain' => __('Only a domain can get a certificate for all its subdomains.'),
            ]);
        }

        // A subdomain whose domain has a wildcard certificate uses it right
        // away: nothing needs to be issued.
        if ($this->useWildcardCertificate($domain, $actor)) {
            return;
        }

        DB::transaction(function () use ($domain, $account, $actor, $wildcard): void {
            $domain->forceFill([
                'ssl_status' => SslStatus::Pending,
                'ssl_error' => null,
            ])->save();

            $this->tasks->dispatch('ssl.issue', [
                'username' => $account->username,
                'domain' => $domain->name,
                ...($wildcard ? ['wildcard' => true, 'nameservers' => $this->dns->nameserversFor($account)] : []),
            ], $account, $actor);

            $this->audit->record('domain.ssl_requested', $domain, array_filter([
                'domain' => $domain->name,
                'username' => $account->username,
                'wildcard' => $wildcard ?: null,
            ]), $actor);
        });
    }

    /**
     * Serve a subdomain over HTTPS with its domain's wildcard certificate
     * (*.<domain>), when the domain has one and the account's package
     * includes SSL: nothing needs to be issued. Returns whether it does.
     */
    public function useWildcardCertificate(Domain $domain, ?User $actor): bool
    {
        $parent = $domain->type === DomainType::Subdomain ? $domain->parent : null;
        $account = $domain->account;

        if ($parent === null || ! $parent->hasWildcardCertificate() || ! AccountLimits::for($account)->allowsSsl()) {
            return false;
        }

        DB::transaction(function () use ($domain, $parent, $account, $actor): void {
            $domain->forceFill([
                'ssl_status' => SslStatus::Active,
                'ssl_source' => SslSource::Parent,
                'ssl_names' => [$domain->name],
                'ssl_expires_at' => $parent->ssl_expires_at,
                'ssl_issuer' => "Let's Encrypt",
                'ssl_trusted' => true,
                'ssl_error' => null,
            ])->save();

            $this->dispatchApply($domain, $account, $actor);

            $this->audit->record('domain.ssl_requested', $domain, [
                'domain' => $domain->name,
                'username' => $account->username,
                'certificate' => '*.'.$parent->name,
            ], $actor);
        });

        return true;
    }

    /**
     * Serve the website over plain HTTP again, then delete its certificate:
     * the agent refuses to delete a certificate the website still uses, so
     * the certificate is only deleted once the website has been applied
     * without it.
     *
     * @throws ValidationException
     */
    public function removeSsl(Domain $domain, User $actor): void
    {
        $this->ensureSslIsActive($domain);

        $account = $domain->account;

        DB::transaction(function () use ($domain, $account, $actor): void {
            // Subdomains serving HTTPS with this domain's wildcard lose it
            // first: their vhosts must stop using the certificate before
            // it can be deleted.
            $borrowers = $domain->children()
                ->where('type', DomainType::Subdomain)
                ->where('ssl_source', SslSource::Parent)
                ->whereIn('ssl_status', [SslStatus::Active, SslStatus::Replacing])
                ->get();

            foreach ($borrowers as $child) {
                $child->forceFill(['ssl_status' => SslStatus::Removing, 'force_https' => false])->save();
                $this->dispatchApply($child, $account, $actor);
            }

            $domain->forceFill([
                'ssl_status' => SslStatus::Removing,
                'force_https' => false,
            ])->save();

            $this->dispatchApply($domain, $account, $actor);

            $this->audit->record('domain.ssl_removed', $domain, [
                'domain' => $domain->name,
                'username' => $account->username,
            ], $actor);
        });
    }

    /**
     * Forget a certificate request that failed. Nothing was installed on
     * the server, so the agent has nothing to undo.
     *
     * @throws ValidationException
     */
    public function cancelSsl(Domain $domain, User $actor): void
    {
        if ($domain->ssl_status !== SslStatus::Failed) {
            throw ValidationException::withMessages([
                'domain' => __('Only a failed SSL request can be cancelled.'),
            ]);
        }

        DB::transaction(function () use ($domain, $actor): void {
            $domain->forceFill([
                'ssl_status' => null,
                'ssl_error' => null,
            ])->save();

            $this->audit->record('domain.ssl_cancelled', $domain, [
                'domain' => $domain->name,
                'username' => $domain->account->username,
            ], $actor);
        });
    }

    /**
     * Redirect HTTP visitors to HTTPS, or stop doing so.
     *
     * @throws ValidationException
     */
    public function setForceHttps(Domain $domain, bool $forceHttps, User $actor): void
    {
        $this->ensureSslIsActive($domain);

        if ($domain->force_https === $forceHttps) {
            return;
        }

        $account = $domain->account;

        DB::transaction(function () use ($domain, $forceHttps, $account, $actor): void {
            $domain->forceFill(['force_https' => $forceHttps])->save();

            $this->dispatchApply($domain, $account, $actor);

            $this->audit->record($forceHttps ? 'domain.https_forced' : 'domain.https_unforced', $domain, [
                'domain' => $domain->name,
                'username' => $account->username,
            ], $actor);
        });
    }

    /**
     * Serve a domain or subdomain from another folder of the home, inside
     * domains/ ({@see DocumentRoot}), such as the public folder of an app;
     * null, or its own folder, goes back to domains/<name>/public_html. The
     * files of the old folder are kept. A pointer shows its domain's folder.
     *
     * @throws ValidationException
     */
    public function setDocumentRoot(Domain $domain, ?string $root, User $actor): void
    {
        if ($domain->type === DomainType::Pointer) {
            throw ValidationException::withMessages([
                'document_root' => __('A pointer shows the folder of its domain.'),
            ]);
        }

        if (! in_array($domain->status, [DomainStatus::Active, DomainStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'document_root' => __('This domain is still being set up or is already being deleted.'),
            ]);
        }

        if ($root === "domains/{$domain->name}/public_html") {
            $root = null;
        }

        if ($domain->document_root === $root) {
            return;
        }

        $account = $domain->account;
        $previous = $domain->documentRoot();

        DB::transaction(function () use ($domain, $root, $account, $actor, $previous): void {
            $domain->forceFill(['document_root' => $root, 'status' => DomainStatus::Pending])->save();
            $this->dispatchApply($domain, $account, $actor);

            // A Node.js app runs from the document root, so it starts again
            // from the new folder (the agent re-renders its unit), after the
            // website's set-up above has made that folder.
            $app = $domain->nodeApp;

            if ($app !== null && $app->enabled) {
                $app->setRelation('domain', $domain);
                $app->forceFill(['status' => NodeAppStatus::Pending])->save();
                $this->tasks->dispatch('nodeapp.provision', $app->toAgentParams(), $account, $actor);
            }

            // A Python app runs from the document root too, with its
            // virtualenv in it: the new folder gets one first, then the app
            // starts again from there (PythonAppService queues that once the
            // virtualenv is set up).
            $pythonApp = $domain->pythonApp;

            if ($pythonApp !== null && $pythonApp->enabled) {
                $pythonApp->setRelation('domain', $domain);
                $pythonApp->forceFill(['status' => PythonAppStatus::Preparing])->save();
                $this->tasks->dispatch('pyapp.venv', $pythonApp->toVenvParams(), $account, $actor);
            }

            $domain->children()
                ->where('type', DomainType::Pointer)
                ->where('status', '!=', DomainStatus::Deleting)
                ->orderBy('id')
                ->each(function (Domain $pointer) use ($account, $actor): void {
                    $pointer->forceFill(['status' => DomainStatus::Pending])->save();
                    $this->dispatchApply($pointer, $account, $actor);
                });

            $this->audit->record('domain.root_changed', $domain, [
                'domain' => $domain->name,
                'document_root' => ['from' => $previous, 'to' => $domain->documentRoot()],
            ], $actor);
        });
    }

    /**
     * Turn PHP on or off for a domain or subdomain; its alias pointers
     * follow. Without PHP, its scripts are refused rather than served.
     *
     * @throws ValidationException
     */
    public function setPhpEnabled(Domain $domain, bool $enabled, User $actor): void
    {
        if ($domain->type === DomainType::Pointer) {
            throw ValidationException::withMessages([
                'php_enabled' => __('A pointer runs PHP like its domain.'),
            ]);
        }

        if (! in_array($domain->status, [DomainStatus::Active, DomainStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'php_enabled' => __('This domain is still being set up or is already being deleted.'),
            ]);
        }

        if ($domain->ssl_status?->isBusy()) {
            throw ValidationException::withMessages([
                'php_enabled' => __('Wait until the SSL certificate has been installed or removed.'),
            ]);
        }

        if ($domain->php_enabled === $enabled) {
            return;
        }

        $account = $domain->account;

        DB::transaction(function () use ($domain, $enabled, $account, $actor): void {
            $domain->forceFill(['php_enabled' => $enabled, 'status' => DomainStatus::Pending])->save();
            $this->dispatchApply($domain, $account, $actor);

            $domain->children()
                ->where('type', DomainType::Pointer)
                ->where('status', '!=', DomainStatus::Deleting)
                ->orderBy('id')
                ->each(function (Domain $pointer) use ($account, $actor): void {
                    $pointer->forceFill(['status' => DomainStatus::Pending])->save();
                    $this->dispatchApply($pointer, $account, $actor);
                });

            $this->audit->record($enabled ? 'domain.php_enabled' : 'domain.php_disabled', $domain, [
                'domain' => $domain->name,
            ], $actor);
        });
    }

    /**
     * Choose which of the website's two names, with and without www., its
     * visitors end up on. A redirecting pointer sends everyone to its
     * domain anyway.
     *
     * @throws ValidationException
     */
    public function setWwwMode(Domain $domain, WwwMode $mode, User $actor): void
    {
        if ($domain->pointer_mode === PointerMode::Redirect) {
            throw ValidationException::withMessages([
                'www_mode' => __('A redirecting pointer sends every visitor to its domain already.'),
            ]);
        }

        if (! in_array($domain->status, [DomainStatus::Active, DomainStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'www_mode' => __('This domain is still being set up or is already being deleted.'),
            ]);
        }

        if ($domain->www_mode === $mode) {
            return;
        }

        $account = $domain->account;
        $previous = $domain->www_mode;

        DB::transaction(function () use ($domain, $mode, $account, $actor, $previous): void {
            $domain->forceFill(['www_mode' => $mode])->save();

            $this->dispatchApply($domain, $account, $actor);

            $this->audit->record('domain.www_changed', $domain, [
                'domain' => $domain->name,
                'www_mode' => ['from' => $previous->value, 'to' => $mode->value],
            ], $actor);
        });
    }

    /**
     * Run a domain or subdomain on another installed PHP version. Its
     * pointers follow: an alias runs in the same pool as the website it
     * shows. The agent removes the account's pool of the old version once
     * no website uses it anymore.
     *
     * @param  string  $version  An installed version ({@see PhpVersionService::available()}).
     *
     * @throws ValidationException
     */
    public function changePhpVersion(Domain $domain, string $version, User $actor): void
    {
        if ($domain->type === DomainType::Pointer) {
            throw ValidationException::withMessages([
                'php_version' => __('A pointer runs on the PHP version of its domain.'),
            ]);
        }

        if (! in_array($domain->status, [DomainStatus::Active, DomainStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'php_version' => __('This domain is still being set up or is already being deleted.'),
            ]);
        }

        if ($domain->ssl_status?->isBusy()) {
            throw ValidationException::withMessages([
                'php_version' => __('Wait until the SSL certificate has been installed or removed.'),
            ]);
        }

        if ($domain->php_version === $version) {
            return;
        }

        $account = $domain->account;
        $previous = $domain->php_version;

        // Pending until the agent has applied it, so the page shows the
        // switch and refreshes itself; a failed apply marks it failed.
        DB::transaction(function () use ($domain, $version, $account, $actor, $previous): void {
            $domain->forceFill(['php_version' => $version, 'status' => DomainStatus::Pending])->save();
            $this->dispatchApply($domain, $account, $actor);

            $domain->children()
                ->where('type', DomainType::Pointer)
                ->where('status', '!=', DomainStatus::Deleting)
                ->orderBy('id')
                ->each(function (Domain $pointer) use ($version, $account, $actor): void {
                    $pointer->forceFill(['php_version' => $version, 'status' => DomainStatus::Pending])->save();
                    $this->dispatchApply($pointer, $account, $actor);
                });

            // Its background processes run the same PHP.
            $domain->workers()
                ->where('enabled', true)
                ->where('status', '!=', WorkerStatus::Restoring)
                ->orderBy('id')
                ->each(fn (Worker $worker) => $this->workers->sync($worker, $actor));

            $this->audit->record('domain.php_changed', $domain, [
                'domain' => $domain->name,
                'php_version' => ['from' => $previous, 'to' => $version],
                'username' => $account->username,
            ], $actor);
        });
    }

    /**
     * Change the php.ini settings of a domain or subdomain's PHP-FPM pool.
     * Its alias pointers run with the same settings, so they are applied
     * again too.
     *
     * @param  array<string, string>  $settings  The settings that differ from the defaults, in php.ini form ({@see PhpSettings::fromFields()}).
     *
     * @throws ValidationException
     */
    public function updatePhpSettings(Domain $domain, array $settings, User $actor): void
    {
        if ($domain->type === DomainType::Pointer) {
            throw ValidationException::withMessages([
                'memory_limit' => __('A pointer runs with the PHP settings of its domain.'),
            ]);
        }

        if (! in_array($domain->status, [DomainStatus::Active, DomainStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'memory_limit' => __('This domain is still being set up or is already being deleted.'),
            ]);
        }

        if ($domain->ssl_status?->isBusy()) {
            throw ValidationException::withMessages([
                'memory_limit' => __('Wait until the SSL certificate has been installed or removed.'),
            ]);
        }

        $previous = $domain->php_settings ?? [];

        if ($previous == $settings) {
            return;
        }

        $account = $domain->account;

        DB::transaction(function () use ($domain, $settings, $previous, $account, $actor): void {
            $domain->forceFill([
                'php_settings' => $settings === [] ? null : $settings,
                'status' => DomainStatus::Pending,
            ])->save();

            $this->dispatchApply($domain, $account, $actor);

            $domain->children()
                ->where('type', DomainType::Pointer)
                ->where('pointer_mode', PointerMode::Alias)
                ->where('status', '!=', DomainStatus::Deleting)
                ->orderBy('id')
                ->each(function (Domain $pointer) use ($account, $actor): void {
                    $pointer->forceFill(['status' => DomainStatus::Pending])->save();
                    $this->dispatchApply($pointer, $account, $actor);
                });

            $this->audit->record('domain.php_settings_changed', $domain, [
                'domain' => $domain->name,
                'php_settings' => ['from' => $previous, 'to' => $settings],
                'username' => $account->username,
            ], $actor);
        });
    }

    /**
     * Record the certificate the agent issued and switch the website to
     * HTTPS. Nothing is queued for an account that is being deleted.
     *
     * @param  array<string, mixed>  $output  The agent's `ssl.issue` result: `names` and an RFC 3339 `expires_at`.
     */
    public function completeSslIssue(Domain $domain, array $output, ?User $actor): void
    {
        $account = $domain->account;

        DB::transaction(function () use ($domain, $output, $account, $actor): void {
            $domain->forceFill([
                'ssl_status' => SslStatus::Active,
                'ssl_source' => SslSource::LetsEncrypt,
                'ssl_names' => $this->certificateNames($output['names'] ?? null),
                'ssl_expires_at' => $this->certificateExpiry($output['expires_at'] ?? null),
                'ssl_issuer' => "Let's Encrypt",
                'ssl_trusted' => true,
                'ssl_error' => null,
            ])->save();

            // A wildcard was asked for but the domain's DNS is not on this
            // server, so a standard certificate was issued instead. Record it
            // so the administrator can see why the certificate is not wildcard.
            if (($output['wildcard_fallback'] ?? false) === true) {
                $this->audit->record('domain.ssl_fell_back', $domain, [
                    'domain' => $domain->name,
                    'username' => $account->username,
                ], $actor);
            }

            if ($account->status !== AccountStatus::Deleting) {
                $this->dispatchApply($domain, $account, $actor);
            }
        });
    }

    /**
     * Install a certificate the customer brought (already checked by
     * {@see CustomCertificate}), in place of no certificate, a failed
     * request, or the website's current certificate, which keeps serving
     * HTTPS until the new one is in place. The agent checks it again;
     * the private key only travels in the task's encrypted payload, which
     * {@see ApplySslTaskResult} empties once the task is done.
     *
     * @throws ValidationException
     */
    public function installCustomCertificate(Domain $domain, string $certificate, string $privateKey, User $actor): void
    {
        $this->ensureDomainIsActive($domain);

        if ($domain->ssl_status?->isBusy()) {
            throw ValidationException::withMessages([
                'certificate' => __('Wait until the SSL certificate has been installed or removed.'),
            ]);
        }

        $account = $domain->account;

        if (! AccountLimits::for($account)->allowsSsl()) {
            throw ValidationException::withMessages([
                'certificate' => __('SSL is not included in your package.'),
            ]);
        }

        DB::transaction(function () use ($domain, $certificate, $privateKey, $account, $actor): void {
            $domain->forceFill([
                'ssl_status' => $domain->hasActiveSsl() ? SslStatus::Replacing : SslStatus::Pending,
                'ssl_error' => null,
            ])->save();

            $this->tasks->dispatch('ssl.install', [
                'username' => $account->username,
                'domain' => $domain->name,
                'certificate' => $certificate,
                'private_key' => $privateKey,
            ], $account, $actor);

            $this->audit->record('domain.ssl_custom_installed', $domain, [
                'domain' => $domain->name,
                'username' => $account->username,
            ], $actor);
        });
    }

    /**
     * Record the custom certificate the agent installed and serve HTTPS
     * with it. Nothing is queued for an account that is being deleted.
     *
     * @param  array<string, mixed>  $output  The agent's `ssl.install` result: `names`, an RFC 3339 `expires_at`, `issuer` and `trusted`.
     */
    public function completeCustomInstall(Domain $domain, array $output, ?User $actor): void
    {
        $account = $domain->account;

        DB::transaction(function () use ($domain, $output, $account, $actor): void {
            $domain->forceFill([
                'ssl_status' => SslStatus::Active,
                'ssl_source' => SslSource::Custom,
                'ssl_names' => $this->certificateNames($output['names'] ?? null),
                'ssl_expires_at' => $this->certificateExpiry($output['expires_at'] ?? null),
                'ssl_issuer' => is_string($output['issuer'] ?? null) ? mb_substr($output['issuer'], 0, 255) : null,
                'ssl_trusted' => ($output['trusted'] ?? false) === true,
                'ssl_error' => null,
            ])->save();

            if ($account->status !== AccountStatus::Deleting) {
                $this->dispatchApply($domain, $account, $actor);
            }
        });
    }

    /**
     * Keep why the agent refused a custom certificate. A website that had
     * a certificate keeps serving HTTPS with it.
     */
    public function failCustomInstall(Domain $domain, ?string $error): void
    {
        $domain->forceFill([
            'ssl_status' => $domain->ssl_status === SslStatus::Replacing ? SslStatus::Active : SslStatus::Failed,
            'ssl_error' => $error,
        ])->save();
    }

    /**
     * Queue the deletion of a certificate the website no longer uses.
     * Deleting an account removes its certificates on the server anyway.
     */
    public function deleteCertificate(Domain $domain, ?User $actor): void
    {
        $account = $domain->account;

        if ($account->status === AccountStatus::Deleting) {
            return;
        }

        $this->tasks->dispatch('ssl.delete', [
            'username' => $account->username,
            'domain' => $domain->name,
        ], $account, $actor);
    }

    /**
     * Forget the domain's certificate.
     */
    public function clearSsl(Domain $domain): void
    {
        $domain->forceFill([
            'ssl_status' => null,
            'ssl_source' => null,
            'ssl_names' => null,
            'ssl_expires_at' => null,
            'ssl_issuer' => null,
            'ssl_trusted' => null,
            'ssl_error' => null,
            'force_https' => false,
        ])->save();
    }

    /**
     * The website is served over HTTP: its certificate is not on this server
     * (anymore), as after the panel was restored from a backup without the
     * certificates. The panel stops counting on it. A certificate of Let's
     * Encrypt is asked for again right away, which works when the domain
     * already points to this server; the customer's own must be installed
     * again. Forcing HTTPS is remembered until there is a certificate.
     */
    public function handleMissingCertificate(Domain $domain, ?User $actor): void
    {
        if (! $domain->hasActiveSsl()) {
            return;
        }

        // Another certificate is being installed: the outcome of that counts.
        if ($domain->ssl_status === SslStatus::Replacing) {
            $domain->forceFill(['ssl_status' => SslStatus::Pending])->save();

            return;
        }

        $custom = $domain->ssl_source === SslSource::Custom;
        $wildcard = $domain->hasWildcardCertificate();
        $account = $domain->account;

        DB::transaction(function () use ($domain, $custom, $account, $actor): void {
            $domain->forceFill([
                'ssl_status' => SslStatus::Failed,
                'ssl_source' => null,
                'ssl_names' => null,
                'ssl_expires_at' => null,
                'ssl_issuer' => null,
                'ssl_trusted' => null,
                'ssl_error' => $custom
                    ? __('The certificate is not on this server. Install it again.')
                    : __('The certificate is not on this server. Request a new one.'),
            ])->save();

            $this->audit->record('domain.ssl_missing', $domain, [
                'domain' => $domain->name,
                'username' => $account->username,
            ], $actor);
        });

        if ($custom || $account->status !== AccountStatus::Active) {
            return;
        }

        try {
            $this->requestSsl($domain, $actor, $wildcard);
        } catch (ValidationException) {
            // Not possible now, e.g. the package no longer includes SSL: the
            // domain's page says what is missing.
        }
    }

    /**
     * Queue the configuration of every website again, e.g. after an upgrade
     * changed the web server templates, also of those that failed before:
     * what stopped them may be gone. A website whose certificate is not on
     * this server is served over HTTP ({@see handleMissingCertificate()}).
     * Websites of accounts that are being created or deleted are left alone.
     * A folder made for a website of the accounts withoutDefaultPages (their
     * ids) stays empty: their files come back from a backup, and a default
     * page would stay beside them.
     *
     * @param  list<int>  $withoutDefaultPages
     * @return int The number of websites queued.
     */
    public function reapplyAll(?User $actor = null, array $withoutDefaultPages = []): int
    {
        $queued = 0;
        $without = array_flip($withoutDefaultPages);

        Domain::query()
            ->with(['account.ipv4Address', 'account.ipv6Address', ...self::AGENT_RELATIONS])
            ->whereIn('status', [DomainStatus::Active, DomainStatus::Failed])
            ->whereHas('account', fn (Builder $query) => $query->whereIn('status', [
                AccountStatus::Active,
                AccountStatus::Suspended,
            ]))
            ->orderBy('id')
            ->each(function (Domain $domain) use ($actor, $without, &$queued): void {
                $this->dispatchApply($domain, $domain->account, $actor, defaultPage: ! isset($without[$domain->user_id]), certificateOptional: true);
                $queued++;
            });

        return $queued;
    }

    /**
     * Queue a drift check (render + compare, no write) of every active
     * website, for the config-drift scan.
     */
    public function checkAll(?User $actor = null): int
    {
        $queued = 0;

        Domain::query()
            ->with(['account.ipv4Address', 'account.ipv6Address', ...self::AGENT_RELATIONS])
            ->where('status', DomainStatus::Active)
            ->whereHas('account', fn (Builder $query) => $query->whereIn('status', [
                AccountStatus::Active,
                AccountStatus::Suspended,
            ]))
            ->orderBy('id')
            ->each(function (Domain $domain) use ($actor, &$queued): void {
                $this->dispatchApply($domain, $domain->account, $actor, 'web.check_domain');
                $queued++;
            });

        return $queued;
    }

    /**
     * Queue the configuration of every website of the account again, e.g.
     * after its addresses changed. Each is pending until the agent applied
     * it; websites that are being deleted are left alone. Callers hold a
     * transaction.
     */
    public function reapplyAccountWebsites(User $account, ?User $actor): void
    {
        Domain::query()
            ->with([...self::AGENT_RELATIONS])
            ->where('user_id', $account->id)
            ->whereIn('status', [DomainStatus::Active, DomainStatus::Pending, DomainStatus::Failed])
            ->orderBy('id')
            ->each(function (Domain $domain) use ($account, $actor): void {
                $domain->forceFill(['status' => DomainStatus::Pending])->save();
                $domain->setRelation('account', $account);
                $this->dispatchApply($domain, $account, $actor);
            });
    }

    /**
     * Queue the configuration of a website again, e.g. after its URL
     * redirects changed.
     */
    public function reapply(Domain $domain, User $actor): void
    {
        $this->dispatchApply($domain, $domain->account, $actor);
    }

    /**
     * Queue the configuration of a domain or subdomain again together with
     * the alias pointers that show it, after a change of its web settings
     * ({@see WebSettings}). Each is pending until the agent applied it.
     * Callers hold a transaction.
     */
    public function reapplyWebsite(Domain $domain, ?User $actor): void
    {
        $account = $domain->account;

        $domain->forceFill(['status' => DomainStatus::Pending])->save();
        $this->dispatchApply($domain, $account, $actor);

        $domain->children()
            ->where('type', DomainType::Pointer)
            ->where('pointer_mode', PointerMode::Alias)
            ->where('status', '!=', DomainStatus::Deleting)
            ->orderBy('id')
            ->each(function (Domain $pointer) use ($account, $actor): void {
                $pointer->forceFill(['status' => DomainStatus::Pending])->save();
                $this->dispatchApply($pointer, $account, $actor);
            });
    }

    /**
     * Queue again the websites that turned CGI or proc_open on, of the
     * accounts the query selects, after whether they may use them could
     * have changed (their package, owner or reseller package): the agent's
     * configuration follows {@see AccountLimits::allowsCgi()} and
     * {@see AccountLimits::allowsProcOpen()}, so they stop, or start again,
     * everywhere at once. Callers hold a transaction.
     *
     * @param  Builder<User>  $accounts
     */
    public function reapplyGatedWebsites(Builder $accounts, ?User $actor): void
    {
        Domain::query()
            ->whereIn('user_id', $accounts->select('id'))
            ->where(fn (Builder $query) => $query->where('cgi_enabled', true)->orWhere('proc_open_enabled', true))
            ->whereIn('status', [DomainStatus::Active, DomainStatus::Pending, DomainStatus::Failed])
            ->orderBy('id')
            ->each(fn (Domain $domain) => $this->reapplyWebsite($domain, $actor));
    }

    /**
     * A website was put on the server outside the queue while it was being
     * deleted, which may have brought it back: take it off again. When the
     * account has added it anew meanwhile, that one is applied instead.
     * Callers hold a transaction.
     */
    public function removeLeftover(string $name, int $accountId, ?User $actor): void
    {
        $account = User::query()->find($accountId);

        if ($account === null || $account->status === AccountStatus::Deleting) {
            return;
        }

        $domain = Domain::query()->where('user_id', $account->id)->where('name', $name)->lockForUpdate()->first();

        if ($domain !== null && $domain->status !== DomainStatus::Deleting) {
            $this->reapplyWebsite($domain, $actor);

            return;
        }

        // While it still has subdomains or pointers, its own removal is yet
        // to come ({@see completeRemoval()}).
        if ($domain === null || ! $domain->children()->exists()) {
            $this->tasks->dispatch('web.remove_domain', ['username' => $account->username, 'domain' => $name], $account, $actor);
        }
    }

    /**
     * Queue the (re)configuration of the website ({@see agentParams()}).
     */
    private function dispatchApply(Domain $domain, User $account, ?User $actor, string $action = 'web.apply_domain', bool $defaultPage = true, bool $certificateOptional = false): void
    {
        $this->tasks->dispatch($action, $this->agentParams($domain, $account, $defaultPage, $certificateOptional), $account, $actor);
    }

    /**
     * The website as the agent's `web.apply_domain` expects it. It is served
     * over HTTPS only while its certificate is active. A pointer tells the agent what
     * it does and which domain it belongs to; redirects are only sent when
     * there are any, so the payload of a plain website stays as it was.
     * The agent writes a default page into a folder it makes for the
     * website, unless defaultPage is off, and refuses a website whose
     * certificate is not on the server, unless certificateOptional is on:
     * then it serves it over HTTP.
     *
     * @return array<string, mixed>
     */
    public function agentParams(Domain $domain, User $account, bool $defaultPage = true, bool $certificateOptional = false): array
    {
        $ssl = $domain->hasActiveSsl();

        $params = [
            'username' => $account->username,
            'domain' => $domain->name,
            'php_version' => $domain->php_version,
            'ssl' => $ssl,
            'force_https' => $ssl && $domain->force_https,
        ];

        if ($ssl && $domain->ssl_source === SslSource::Custom) {
            $params['certificate'] = 'custom';
        }

        if ($ssl && $domain->ssl_source === SslSource::Parent && $domain->parent !== null) {
            $params['certificate'] = 'parent';
            $params['certificate_domain'] = $domain->parent->name;
        }

        if ($ssl && $certificateOptional) {
            $params['certificate_optional'] = true;
        }

        if ($domain->www_mode !== WwwMode::Both && $domain->pointer_mode !== PointerMode::Redirect) {
            $params['www'] = $domain->www_mode->value;
        }

        // An alias serves the folder of the website it shows.
        $root = match (true) {
            $domain->type === DomainType::Pointer => $domain->parent->document_root ?? null,
            default => $domain->document_root,
        };

        if ($root !== null && $domain->pointer_mode !== PointerMode::Redirect) {
            $params['root'] = $root;
        }

        // An alias runs PHP like the website it shows.
        $runsPhp = $domain->type === DomainType::Pointer ? ($domain->parent->php_enabled ?? true) : $domain->php_enabled;

        if (! $runsPhp && $domain->pointer_mode !== PointerMode::Redirect) {
            $params['no_php'] = true;
        }

        // A pointer gets no default page anyway.
        if (! $defaultPage && $domain->type !== DomainType::Pointer) {
            $params['no_default_page'] = true;
        }

        if ($domain->type === DomainType::Pointer) {
            $params['kind'] = ($domain->pointer_mode ?? PointerMode::Alias)->agentKind();
            $params['parent'] = $domain->parent->name ?? throw new LogicException("Pointer {$domain->name} has no parent.");
        }

        // An alias shows (and runs) the website of its domain, with its
        // settings; a redirecting pointer runs no PHP. Upload sizes follow
        // the server's default and limit.
        if ($domain->pointer_mode !== PointerMode::Redirect) {
            $phpSettings = PhpSettings::forAgent(
                $domain->type === DomainType::Pointer ? ($domain->parent->php_settings ?? null) : $domain->php_settings,
                $this->serverSettings->phpDefaults(),
                $this->serverSettings->phpUploadLimit(),
            );

            if ($phpSettings !== []) {
                $params['php_settings'] = $phpSettings;
            }
        }

        if ($domain->canHaveRedirects()) {
            $redirects = $domain->urlRedirects->sortBy('path')->values();

            if ($redirects->isNotEmpty()) {
                $params['redirects'] = $redirects->map(fn (UrlRedirect $redirect): array => $redirect->toAgentParams())->all();
            }

            // An alias shows its domain's folder with its web settings:
            // the same error pages, and the same folders ask for a login.
            // So it has its Nginx rules and the administrator's additions.
            $website = $domain->type === DomainType::Pointer ? $domain->parent : $domain;

            if ($website !== null) {
                $params += WebSettings::forAgent($website);
                $params += NginxRules::forAgent($website, $this->serverSettings->phpUploadLimit());
                $params += $website->config?->forAgent() ?? [];
            }
        }

        // A domain running a Node.js or Python app is reverse-proxied
        // straight to the app instead of to Apache/PHP; the agent then writes
        // no PHP pool and no Apache vhost. An alias of such a domain proxies
        // to the same app; a redirecting pointer serves nothing of its own. A
        // Python app is enabled only once it started (see PythonAppService).
        $appHost = match (true) {
            $domain->type === DomainType::Pointer => $domain->pointer_mode === PointerMode::Alias ? $domain->parent : null,
            default => $domain,
        };

        $nodeApp = $appHost?->nodeApp;
        $pythonApp = $appHost?->pythonApp;

        if ($nodeApp !== null && $nodeApp->enabled && $domain->pointer_mode !== PointerMode::Redirect) {
            $params['node_app'] = true;
        } elseif ($pythonApp !== null && $pythonApp->enabled && $domain->pointer_mode !== PointerMode::Redirect) {
            $params['python_app'] = true;
        }

        // An account with addresses of its own is served there only.
        if ($account->ipv4Address !== null) {
            $params['ipv4'] = $account->ipv4Address->address;
        }

        if ($account->ipv6Address !== null) {
            $params['ipv6'] = $account->ipv6Address->address;
        }

        return $params;
    }

    /**
     * Queue the removal of a website from the server.
     */
    private function dispatchRemove(Domain $domain, User $account, ?User $actor): void
    {
        // Stop the domain's Node.js or Python app (if any) before its vhost
        // goes, so no request reaches an app that is about to go.
        if ($domain->nodeApp()->exists()) {
            $this->tasks->dispatch('nodeapp.deprovision', [
                'username' => $account->username,
                'domain' => $domain->name,
            ], $account, $actor);
        }

        if ($domain->pythonApp()->exists()) {
            $this->tasks->dispatch('pyapp.deprovision', [
                'username' => $account->username,
                'domain' => $domain->name,
            ], $account, $actor);
        }

        // So do its background processes. Their records go with the website's.
        $domain->workers()->orderBy('id')->each(fn (Worker $worker) => $this->workers->remove($worker, $actor));

        $this->tasks->dispatch('web.remove_domain', [
            'username' => $account->username,
            'domain' => $domain->name,
        ], $account, $actor);
    }

    /**
     * @throws ValidationException
     */
    private function ensureCanBeDeleted(Domain $domain, Domain $deleted): void
    {
        $replace = ['domain' => $domain->display_name];

        if (! $domain->status->canBeDeleted()) {
            throw ValidationException::withMessages([
                'domain' => $domain->is($deleted)
                    ? __('This domain is still being set up or is already being deleted.')
                    : __('Wait until :domain has been set up, then delete the domain again.', $replace),
            ]);
        }

        if ($domain->ssl_status?->isBusy()) {
            throw ValidationException::withMessages([
                'domain' => $domain->is($deleted)
                    ? __('Wait until the SSL certificate has been installed or removed.')
                    : __('Wait until the SSL certificate of :domain has been installed or removed.', $replace),
            ]);
        }
    }

    private function recordDeletion(Domain $domain, User $account, User $actor): void
    {
        $this->audit->record($domain->type->value.'.deleted', $domain, [
            'domain' => $domain->name,
            'username' => $account->username,
        ], $actor);
    }

    /**
     * Refuse a website the account's package has no room for. The
     * account's row stays locked until the website is saved, so two
     * requests cannot both take the last free place.
     *
     * @throws ValidationException
     */
    private function ensureLimitIsNotReached(User $account, User $actor, DomainType $type, string $errorKey): void
    {
        $locked = User::query()->with('package')->lockForUpdate()->findOrFail($account->id);
        $limits = AccountLimits::for($locked);
        $key = $type->limitKey();

        if (! $limits->isReached($key)) {
            return;
        }

        $replace = ['limit' => $limits->limit($key)];
        $own = $actor->is($account);

        throw ValidationException::withMessages([
            $errorKey => match ($type) {
                DomainType::Domain => $own
                    ? __('Your package allows :limit domains. Remove a domain or ask your provider for a bigger package.', $replace)
                    : __("This account's package allows :limit domains.", $replace),
                DomainType::Subdomain => $own
                    ? __('Your package allows :limit subdomains. Remove a subdomain or ask your provider for a bigger package.', $replace)
                    : __("This account's package allows :limit subdomains.", $replace),
                DomainType::Pointer => $own
                    ? __('Your package allows :limit pointers. Remove a pointer or ask your provider for a bigger package.', $replace)
                    : __("This account's package allows :limit pointers.", $replace),
            },
        ]);
    }

    /**
     * Only a domain or subdomain has web settings of its own; a pointer
     * shows its domain's. Changes may follow each other before the agent
     * applied the first: the single queue worker runs the website's tasks
     * in order, and each carries all of its settings.
     *
     * @throws ValidationException
     */
    public function ensureWebSettingsCanChange(Domain $website, string $errorKey): void
    {
        if (! $website->hasOwnFolder()) {
            throw ValidationException::withMessages([
                $errorKey => __('A pointer uses the web settings of its domain.'),
            ]);
        }

        if ($website->status === DomainStatus::Deleting) {
            throw ValidationException::withMessages([
                $errorKey => __('This domain is being deleted.'),
            ]);
        }

        if ($website->ssl_status?->isBusy()) {
            throw ValidationException::withMessages([
                $errorKey => __('Wait until the SSL certificate has been installed or removed.'),
            ]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureDomainIsActive(Domain $domain): void
    {
        if ($domain->status !== DomainStatus::Active) {
            throw ValidationException::withMessages([
                'domain' => __('SSL can only be managed for active domains.'),
            ]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureSslIsActive(Domain $domain): void
    {
        $this->ensureDomainIsActive($domain);

        if ($domain->ssl_status === SslStatus::Replacing) {
            throw ValidationException::withMessages([
                'domain' => __('Wait until the SSL certificate has been installed or removed.'),
            ]);
        }

        if (! $domain->hasActiveSsl()) {
            throw ValidationException::withMessages([
                'domain' => __('This domain has no active SSL certificate.'),
            ]);
        }
    }

    /**
     * @return list<string>|null
     */
    private function certificateNames(mixed $names): ?array
    {
        if (! is_array($names)) {
            return null;
        }

        return array_values(array_filter($names, is_string(...)));
    }

    private function certificateExpiry(mixed $expiresAt): ?CarbonImmutable
    {
        if (! is_string($expiresAt)) {
            return null;
        }

        try {
            return CarbonImmutable::parse($expiresAt)->setTimezone((string) config('app.timezone'));
        } catch (InvalidFormatException) {
            return null;
        }
    }

    /**
     * Explain why the account may not use the name, if it may not: the name
     * is taken, or another account owns a parent domain or a subdomain of
     * it. An account may add subdomains of its own domains.
     */
    private function findConflict(User $account, string $name, bool $lock = false): ?string
    {
        if (ValidDomain::isServerHostname($name)) {
            return __('The :attribute belongs to this server\'s own hostname and cannot be added.', ['attribute' => __('domain')]);
        }

        if (ResellerSetting::query()->where('login_domain', $name)->whereIn('login_domain_status', ['pending', 'active'])->exists()) {
            return __('This name is a reseller\'s panel sign-in address.');
        }

        $parents = $this->parentNames($name);

        $existing = Domain::query()
            ->where(fn (Builder $query) => $query
                ->whereIn('name', [$name, ...$parents])
                ->orWhere('name', 'like', '%.'.$name))
            ->when($lock, fn (Builder $query) => $query->lockForUpdate())
            ->get(['id', 'user_id', 'name']);

        $taken = $existing->firstWhere('name', $name);

        if ($taken !== null) {
            return $taken->user_id === $account->id
                ? __('You have already added this domain.')
                : __('This domain is already in use by another account.');
        }

        $foreign = $existing->first(fn (Domain $domain): bool => $domain->user_id !== $account->id);

        if ($foreign === null) {
            return null;
        }

        return in_array($foreign->name, $parents, true)
            ? __('This domain is a subdomain of a domain that belongs to another account.')
            : __('Another account already uses a subdomain of this domain.');
    }

    /**
     * Whether a name is, sits under, or sits above any website on the server,
     * whoever owns it. A reseller's sign-in domain must clear this so it cannot
     * be a subdomain of another account's website (which this server already
     * answers for) or a parent of one.
     */
    public function nameClashesWithAnyWebsite(string $name): bool
    {
        return Domain::query()
            ->where(fn (Builder $query) => $query
                ->whereIn('name', [$name, ...$this->parentNames($name)])
                ->orWhere('name', 'like', '%.'.$name))
            ->exists();
    }

    /**
     * Every parent domain of the name that is itself a valid domain,
     * e.g. "b.example.com" and "example.com" for "a.b.example.com".
     *
     * @return list<string>
     */
    private function parentNames(string $name): array
    {
        $labels = explode('.', $name);
        $parents = [];

        for ($i = 1; $i < count($labels) - 1; $i++) {
            $parents[] = implode('.', array_slice($labels, $i));
        }

        return $parents;
    }
}
