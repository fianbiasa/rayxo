<?php

namespace App\Http\Controllers;

use App\Http\Requests\UpdateAppLimitsRequest;
use App\Http\Requests\UpdateDomainRoutesRequest;
use App\Http\Requests\UpdateNginxHeadersRequest;
use App\Http\Requests\UpdateStaticFoldersRequest;
use App\Models\Domain;
use App\Models\DomainRoute;
use App\Services\NginxRulesService;
use App\Services\ServerSettingsService;
use App\Support\NginxRules;
use Illuminate\Http\RedirectResponse;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The page where the owner of a domain or subdomain sets how Nginx answers
 * for it ({@see NginxRules}). A pointer shows what its domain does.
 */
class DomainNginxController extends Controller
{
    public function __construct(private NginxRulesService $rules, private ServerSettingsService $serverSettings) {}

    /**
     * Show the Nginx rules of the website.
     */
    public function show(Domain $domain): Response
    {
        Gate::authorize('update', $domain);

        abort_unless($domain->hasOwnFolder(), 404);

        $app = match (true) {
            $domain->nodeApp?->enabled === true => 'node',
            $domain->pythonApp?->enabled === true => 'python',
            default => null,
        };

        return Inertia::render('domains/nginx', [
            'domain' => [
                'id' => $domain->id,
                'name' => $domain->name,
                'display_name' => $domain->display_name,
                'status' => $domain->status->value,
                'document_root' => $domain->documentRoot(),
                'app' => $app,
            ],
            'headers' => NginxRules::headers($domain),
            'routes' => $domain->routes()->orderBy('path')->get()->map(fn (DomainRoute $route): array => $route->only(['path', 'target_id'])),
            'targets' => NginxRulesService::targetsFor($domain)->map(fn (Domain $target): array => ['id' => $target->id, 'name' => $target->display_name])->values(),
            'static_folders' => NginxRules::staticFolders($domain),
            'limits' => NginxRules::app($domain),
            // The owner cannot see it, but should know why something may not
            // work the way this page says.
            'has_admin_config' => $domain->config !== null && ! $domain->config->isEmpty(),
            'options' => [
                'max_headers' => NginxRules::MAX_HEADERS,
                'max_routes' => NginxRules::MAX_ROUTES,
                'max_static_folders' => NginxRules::MAX_STATIC_FOLDERS,
                'cache_seconds' => NginxRules::CACHE_SECONDS,
                'body_sizes' => NginxRules::bodySizes($this->serverSettings->phpUploadLimit()),
                'default_body_mb' => NginxRules::DEFAULT_APP_BODY_MB,
                'default_timeout' => NginxRules::DEFAULT_APP_TIMEOUT,
                'min_timeout' => NginxRules::MIN_APP_TIMEOUT,
                'max_timeout' => NginxRules::MAX_APP_TIMEOUT,
            ],
        ]);
    }

    /**
     * Replace the response headers of the website.
     */
    public function updateHeaders(UpdateNginxHeadersRequest $request, Domain $domain): RedirectResponse
    {
        $this->rules->updateHeaders($domain, $request->headers(), $request->user());

        return $this->applied(__('The headers of :domain are being applied.', ['domain' => $domain->display_name]));
    }

    /**
     * Replace the paths another website of the account answers.
     */
    public function updateRoutes(UpdateDomainRoutesRequest $request, Domain $domain): RedirectResponse
    {
        $this->rules->updateRoutes($domain, $request->routes(), $request->user());

        return $this->applied(__('The paths of :domain are being applied.', ['domain' => $domain->display_name]));
    }

    /**
     * Replace the folders Nginx sends from disk instead of asking the app.
     */
    public function updateStaticFolders(UpdateStaticFoldersRequest $request, Domain $domain): RedirectResponse
    {
        $this->rules->updateStaticFolders($domain, $request->staticFolders(), $request->user());

        return $this->applied(__('The static folders of :domain are being applied.', ['domain' => $domain->display_name]));
    }

    /**
     * Change how much and how long the website's app may take.
     */
    public function updateLimits(UpdateAppLimitsRequest $request, Domain $domain): RedirectResponse
    {
        $this->rules->updateApp($domain, $request->limits(), $request->user());

        return $this->applied(__('The app limits of :domain are being applied.', ['domain' => $domain->display_name]));
    }

    /**
     * Back to the page, with a toast saying what happens next.
     */
    private function applied(string $message): RedirectResponse
    {
        Inertia::flash('toast', ['type' => 'success', 'message' => $message]);

        return back();
    }
}
