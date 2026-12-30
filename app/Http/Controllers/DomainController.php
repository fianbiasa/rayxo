<?php

namespace App\Http\Controllers;

use App\Enums\DomainType;
use App\Enums\SslStatus;
use App\Enums\WwwMode;
use App\Http\Requests\StoreCustomCertificateRequest;
use App\Http\Requests\StoreDomainRequest;
use App\Http\Requests\UpdatePhpSettingsRequest;
use App\Models\Domain;
use App\Models\DomainRoute;
use App\Rules\DocumentRoot;
use App\Services\DomainService;
use App\Services\PhpVersionService;
use App\Services\ServerSettingsService;
use App\Support\AccountLimits;
use App\Support\PhpSettings;
use DateTimeZone;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

class DomainController extends Controller
{
    public function __construct(
        private DomainService $domains,
        private PhpVersionService $phpVersions,
        private ServerSettingsService $serverSettings,
    ) {}

    /**
     * List the signed-in account's websites: its domains, primary domain
     * first, each followed by its subdomains and then its pointers. With
     * the server's public IP address to point them to and what the
     * account's package allows.
     */
    public function index(Request $request): Response
    {
        $account = $request->user();
        $phpDefaults = $this->serverSettings->phpDefaults();
        $uploadLimit = $this->serverSettings->phpUploadLimit();

        $websites = $account->domains()
            ->with('certificateRequest')
            ->withCount(['mailboxes', 'mailForwarders', 'ftpAccounts', 'wordpressSites', 'workers'])
            ->withExists(['dnsZone', 'dnsZone as dnssec_exists' => fn (Builder $query) => $query->where('dnssec_enabled', true), 'nodeApp', 'pythonApp', 'appInstallation'])
            ->orderBy('name')
            ->get();
        $childrenByParent = $websites->whereNotNull('parent_id')->groupBy('parent_id');
        $routes = DomainRoute::query()->whereIn('domain_id', $websites->modelKeys())->with('domain:id,name')->orderBy('path')->get();

        $domains = $websites
            ->filter(fn (Domain $domain): bool => $domain->parent_id === null)
            ->sortBy([['is_primary', 'desc'], ['name', 'asc']])
            ->flatMap(fn (Domain $domain): array => [
                $domain,
                ...($childrenByParent->get($domain->id)
                    ?->sortBy(fn (Domain $child): array => [$child->type === DomainType::Subdomain ? 0 : 1, $child->name])
                    ->all() ?? []),
            ])
            ->map(fn (Domain $domain): array => [
                'id' => $domain->id,
                'name' => $domain->name,
                'display_name' => $domain->display_name,
                'type' => $domain->type->value,
                'pointer_mode' => $domain->pointer_mode?->value,
                'parent_id' => $domain->parent_id,
                'parent_display_name' => $domain->parent_id === null ? null : $websites->firstWhere('id', $domain->parent_id)?->display_name,
                'children_count' => $childrenByParent->get($domain->id)?->count() ?? 0,
                'deleted_with' => $this->deletedWith($domain, $childrenByParent->get($domain->id) ?? collect(), $routes),
                'php_version' => $domain->php_version,
                'php_settings' => PhpSettings::effective($domain->php_settings, $phpDefaults, $uploadLimit),
                'php_settings_changed' => $domain->php_settings !== null,
                'is_primary' => $domain->is_primary,
                'status' => $domain->status->value,
                'ssl_status' => $domain->ssl_status?->value,
                'ssl_source' => $domain->ssl_source?->value,
                'ssl_wildcard' => $domain->hasWildcardCertificate(),
                'parent_has_wildcard' => $domain->type === DomainType::Subdomain
                    && ($websites->firstWhere('id', $domain->parent_id)?->hasWildcardCertificate() ?? false),
                'ssl_issuer' => $domain->ssl_issuer,
                'ssl_trusted' => $domain->ssl_trusted,
                'ssl_expires_at' => $domain->ssl_expires_at?->toIso8601String(),
                'ssl_error' => $domain->ssl_error,
                'certificate_request' => $domain->certificateRequest === null ? null : [
                    'names' => $domain->certificateRequest->names,
                    'key_type' => $domain->certificateRequest->key_type,
                    'csr' => $domain->certificateRequest->csr,
                    'created_at' => $domain->certificateRequest->created_at?->toIso8601String(),
                ],
                'force_https' => $domain->force_https,
                'www_mode' => $domain->www_mode->value,
                'document_root' => $domain->type === DomainType::Pointer ? null : ($domain->document_root ?? "domains/{$domain->name}/public_html"),
                'document_root_custom' => $domain->document_root !== null,
                'php_enabled' => $domain->type === DomainType::Pointer
                    ? ($websites->firstWhere('id', $domain->parent_id)->php_enabled ?? true)
                    : $domain->php_enabled,
                'created_at' => $domain->created_at?->toIso8601String(),
            ])
            ->values();

        return Inertia::render('domains/index', [
            'domains' => $domains,
            'php_versions' => $this->phpVersions->available(),
            'default_php_version' => $this->phpVersions->default(),
            'php_setting_options' => [
                'defaults' => $phpDefaults,
                'memory_limits' => PhpSettings::MEMORY_LIMITS,
                'sizes' => PhpSettings::sizesUpTo($uploadLimit),
                'timezones' => DateTimeZone::listIdentifiers(),
            ],
            'limits' => AccountLimits::for($account)->toArray(),
            'public_ip' => config('hosting.public_ip') ?: null,
        ]);
    }

    /**
     * What deleting a website takes with it besides the website itself, for
     * its confirmation: counted over the website and the subdomains and
     * pointers that go with it. The routes are the paths of other websites
     * that one of them answers.
     *
     * @param  Collection<int, Domain>  $children
     * @param  Collection<int, DomainRoute>  $routes  Those of every website of the account.
     * @return array{dns_zone: bool, dnssec: list<string>, mailboxes: int, forwarders: int, ftp_accounts: int, apps: int, workers: int, site_entries: int, routes: list<string>}
     */
    private function deletedWith(Domain $domain, Collection $children, Collection $routes): array
    {
        $websites = collect([$domain, ...$children->all()]);
        $ids = $websites->map(fn (Domain $website): int => $website->id)->all();
        $count = fn (string $attribute): int => (int) $websites->sum(fn (Domain $website): int => (int) $website->getAttribute($attribute));
        $has = fn (string $attribute): int => $websites->filter(fn (Domain $website): bool => (bool) $website->getAttribute($attribute))->count();

        return [
            'dns_zone' => (bool) $domain->getAttribute('dns_zone_exists'),
            'dnssec' => array_values($websites->filter(fn (Domain $website): bool => (bool) $website->getAttribute('dnssec_exists'))->map(fn (Domain $website): string => $website->display_name)->all()),
            'mailboxes' => $count('mailboxes_count'),
            'forwarders' => $count('mail_forwarders_count'),
            'ftp_accounts' => $count('ftp_accounts_count'),
            'apps' => $websites->filter(fn (Domain $website): bool => (bool) $website->getAttribute('node_app_exists') || (bool) $website->getAttribute('python_app_exists'))->count(),
            'workers' => $count('workers_count'),
            'site_entries' => $count('wordpress_sites_count') + $has('app_installation_exists'),
            'routes' => array_values($routes
                ->filter(fn (DomainRoute $route): bool => in_array($route->target_id, $ids, true) && ! in_array($route->domain_id, $ids, true))
                ->map(fn (DomainRoute $route): string => $route->domain->display_name.$route->path)
                ->all()),
        ];
    }

    /**
     * Add a domain; the agent sets it up on the server in the background.
     */
    public function store(StoreDomainRequest $request): RedirectResponse
    {
        $account = $request->user();

        $domain = $this->domains->create($account, $request->string('domain')->toString(), $account);

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __('Domain :domain is being set up.', ['domain' => $domain->display_name]),
        ]);

        return to_route('domains.index');
    }

    /**
     * Remove a domain from the server, then from the panel. Its files are kept.
     */
    public function destroy(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('delete', $domain);

        $this->domains->delete($domain, $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __('Domain :domain is being removed.', ['domain' => $domain->display_name]),
        ]);

        return back();
    }

    /**
     * Request a Let's Encrypt certificate, or retry a failed request.
     */
    public function requestSsl(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $request->validate(['wildcard' => ['sometimes', 'boolean']]);

        $this->domains->requestSsl($domain, $request->user(), $request->boolean('wildcard'));

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __('An SSL certificate for :domain is being requested.', ['domain' => $domain->display_name]),
        ]);

        return back();
    }

    /**
     * Install a certificate the customer brought, or replace the domain's
     * current one with it; the agent installs it in the background.
     */
    public function installCertificate(StoreCustomCertificateRequest $request, Domain $domain): RedirectResponse
    {
        $this->domains->installCustomCertificate(
            $domain,
            $request->string('certificate')->toString(),
            $request->privateKey(),
            $request->user(),
        );

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __('The certificate for :domain is being installed.', ['domain' => $domain->display_name]),
        ]);

        return back();
    }

    /**
     * Remove the domain's certificate, or forget a request that failed.
     */
    public function removeSsl(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        if ($domain->ssl_status === SslStatus::Failed) {
            $this->domains->cancelSsl($domain, $request->user());

            $message = __('The SSL request for :domain was cancelled.', ['domain' => $domain->display_name]);
        } else {
            $this->domains->removeSsl($domain, $request->user());

            $message = __('The SSL certificate of :domain is being removed.', ['domain' => $domain->display_name]);
        }

        Inertia::flash('toast', ['type' => 'success', 'message' => $message]);

        return back();
    }

    /**
     * Serve a domain or subdomain from another folder of the home, or its
     * own again.
     */
    public function updateDocumentRoot(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $request->merge(['document_root' => DocumentRoot::normalize($request->input('document_root'))]);

        $validated = $request->validate([
            'document_root' => ['nullable', 'string', new DocumentRoot],
        ]);

        $root = $validated['document_root'] ?? null;

        $this->domains->setDocumentRoot($domain, $root === '' ? null : $root, $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __(':domain is now served from :folder.', ['domain' => $domain->display_name, 'folder' => $domain->documentRoot()]),
        ]);

        return back();
    }

    /**
     * Turn PHP on or off for a website.
     */
    public function updatePhpEnabled(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $validated = $request->validate([
            'php_enabled' => ['required', 'boolean'],
        ]);

        $enabled = (bool) $validated['php_enabled'];

        $this->domains->setPhpEnabled($domain, $enabled, $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => $enabled
                ? __(':domain runs PHP again.', ['domain' => $domain->display_name])
                : __(':domain no longer runs PHP; its PHP files are refused.', ['domain' => $domain->display_name]),
        ]);

        return back();
    }

    /**
     * Choose which of the website's two names visitors end up on.
     */
    public function updateWww(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $validated = $request->validate([
            'www_mode' => ['required', Rule::enum(WwwMode::class)],
        ]);

        $mode = WwwMode::from($validated['www_mode']);

        $this->domains->setWwwMode($domain, $mode, $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => match ($mode) {
                WwwMode::Www => __(':domain now always opens as www.:name.', ['domain' => $domain->display_name, 'name' => $domain->display_name]),
                WwwMode::Bare => __(':domain now always opens without www.', ['domain' => $domain->display_name]),
                WwwMode::Both => __(':domain opens with and without www again.', ['domain' => $domain->display_name]),
            },
        ]);

        return back();
    }

    /**
     * Turn the redirect from HTTP to HTTPS on or off.
     */
    public function updateForceHttps(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $validated = $request->validate([
            'force_https' => ['required', 'boolean'],
        ]);

        $forceHttps = (bool) $validated['force_https'];

        $this->domains->setForceHttps($domain, $forceHttps, $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => $forceHttps
                ? __(':domain now always opens over HTTPS.', ['domain' => $domain->display_name])
                : __(':domain can be opened over HTTP again.', ['domain' => $domain->display_name]),
        ]);

        return back();
    }

    /**
     * Run the website on another installed PHP version.
     */
    public function updatePhpVersion(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $validated = $request->validate([
            'php_version' => ['required', 'string', Rule::in($this->phpVersions->available())],
        ]);

        $this->domains->changePhpVersion($domain, $validated['php_version'], $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __(':domain is switching to PHP :version.', [
                'domain' => $domain->display_name,
                'version' => $validated['php_version'],
            ]),
        ]);

        return back();
    }

    /**
     * Change the php.ini settings of a website's PHP-FPM pool.
     */
    public function updatePhpSettings(UpdatePhpSettingsRequest $request, Domain $domain): RedirectResponse
    {
        $this->domains->updatePhpSettings($domain, $request->settings(), $request->user());

        Inertia::flash('toast', [
            'type' => 'success',
            'message' => __('The PHP settings of :domain are being applied.', ['domain' => $domain->display_name]),
        ]);

        return back();
    }
}
