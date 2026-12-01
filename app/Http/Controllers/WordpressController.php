<?php

namespace App\Http\Controllers;

use App\Enums\TaskStatus;
use App\Enums\WordpressAutoUpdate;
use App\Enums\WwwMode;
use App\Http\Requests\CreateWordpressStagingRequest;
use App\Http\Requests\InstallWordpressRequest;
use App\Http\Requests\ResetWordpressPasswordRequest;
use App\Http\Requests\UpdateWordpressRequest;
use App\Models\Domain;
use App\Models\Task;
use App\Models\WordpressSite;
use App\Services\WordpressService;
use App\Support\AccountLimits;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

class WordpressController extends Controller
{
    public function __construct(private WordpressService $wordpress) {}

    /**
     * Show the signed-in account's WordPress sites, and the websites a new
     * one can be installed in.
     */
    public function index(Request $request): Response
    {
        $account = $request->user();

        $sites = $account->wordpressSites()
            ->with(['domain', 'database', 'task', 'staging', 'stagingOf.domain'])
            ->orderBy('id')
            ->get();

        return Inertia::render('wordpress/index', [
            'sites' => $sites->map(fn (WordpressSite $site): array => $this->siteProps($site))->values(),
            'domains' => $this->wordpress->websiteFolders($account)->values()->map(fn (Domain $domain): array => [
                'id' => $domain->id,
                'name' => $domain->name,
                'url' => ($domain->hasActiveSsl() ? 'https://' : 'http://').($domain->www_mode === WwwMode::Www ? 'www.' : '').$domain->name,
                'php_enabled' => $domain->php_enabled,
            ]),
            'scanning' => Task::query()
                ->where('user_id', $account->id)
                ->where('action', 'wordpress.scan')
                ->whereIn('status', [TaskStatus::Queued, TaskStatus::Running])
                ->exists(),
            'database_limit_reached' => AccountLimits::for($account)->isReached('databases'),
            'language' => app()->getLocale() === 'id' ? 'id' : 'en',
        ]);
    }

    /**
     * Install WordPress in one of the account's websites.
     */
    public function store(InstallWordpressRequest $request): RedirectResponse
    {
        $account = $request->user();
        $domain = Domain::query()->findOrFail($request->integer('domain_id'));

        $this->wordpress->install($account, $domain, $request->site(), $account);

        Inertia::flash('toast', ['type' => 'success', 'message' => __('WordPress is being installed.')]);

        return to_route('wordpress.index');
    }

    /**
     * Look for WordPress sites the panel does not know yet in the account's
     * websites.
     */
    public function scan(Request $request): RedirectResponse
    {
        $this->wordpress->scan($request->user(), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('Looking for WordPress sites in your websites…')]);

        return back();
    }

    /**
     * Read the site again: its version, plugins, themes and updates.
     */
    public function refresh(Request $request, WordpressSite $wordpressSite): RedirectResponse
    {
        Gate::authorize('update', $wordpressSite);

        $this->wordpress->refresh($wordpressSite, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The site is being checked.')]);

        return back();
    }

    /**
     * Update the site's core, plugins or themes.
     */
    public function update(UpdateWordpressRequest $request, WordpressSite $wordpressSite): RedirectResponse
    {
        $this->wordpress->update($wordpressSite, $request->what(), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The update has started.')]);

        return back();
    }

    /**
     * Give one of the site's administrators a new password.
     */
    public function password(ResetWordpressPasswordRequest $request, WordpressSite $wordpressSite): RedirectResponse
    {
        $this->wordpress->resetPassword(
            $wordpressSite,
            $request->string('login')->toString(),
            $request->string('password')->toString(),
            $request->user(),
        );

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The password is being changed.')]);

        return back();
    }

    /**
     * Turn the site's maintenance mode on or off.
     */
    public function maintenance(Request $request, WordpressSite $wordpressSite): RedirectResponse
    {
        Gate::authorize('update', $wordpressSite);

        $on = $request->validate(['enabled' => ['required', 'boolean']])['enabled'];

        $this->wordpress->setMaintenance($wordpressSite, (bool) $on, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => $on
            ? __('Maintenance mode is being turned on.')
            : __('Maintenance mode is being turned off.')]);

        return back();
    }

    /**
     * Make a staging copy of the site, on a subdomain of its own.
     */
    public function staging(CreateWordpressStagingRequest $request, WordpressSite $wordpressSite): RedirectResponse
    {
        $staging = $this->wordpress->createStaging($wordpressSite, $request->login(), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The staging copy is being made at :url.', ['url' => $staging->url()])]);

        return back();
    }

    /**
     * Make the live site what its staging copy is, after a snapshot of the
     * live site.
     */
    public function push(Request $request, WordpressSite $wordpressSite): RedirectResponse
    {
        Gate::authorize('update', $wordpressSite);

        $snapshot = $this->wordpress->pushStaging($wordpressSite, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The staging copy is going live. The site as it is now is saved first, as backups/:name.', ['name' => $snapshot])]);

        return back();
    }

    /**
     * Choose what the site updates by itself at night.
     */
    public function autoUpdate(Request $request, WordpressSite $wordpressSite): RedirectResponse
    {
        Gate::authorize('update', $wordpressSite);

        $mode = $request->validate(['auto_update' => ['required', Rule::enum(WordpressAutoUpdate::class)]])['auto_update'];

        $this->wordpress->setAutoUpdate($wordpressSite, WordpressAutoUpdate::from($mode), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('Automatic updates saved.')]);

        return back();
    }

    /**
     * Remove the site's WordPress files, and its database when asked.
     */
    public function destroy(Request $request, WordpressSite $wordpressSite): RedirectResponse
    {
        Gate::authorize('delete', $wordpressSite);

        $withDatabase = (bool) $request->validate(['delete_database' => ['required', 'boolean']])['delete_database'];

        $this->wordpress->delete($wordpressSite, $withDatabase, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The site is being deleted.')]);

        return back();
    }

    /**
     * What the page shows of a site.
     *
     * @return array<string, mixed>
     */
    private function siteProps(WordpressSite $site): array
    {
        $url = $site->site_url ?: $site->url();

        return [
            'id' => $site->id,
            'domain' => $site->domain->name,
            'path' => $site->path,
            'url' => $url,
            'admin_url' => rtrim($url, '/').'/wp-admin/',
            'status' => $site->status->value,
            'busy' => $site->isBusy(),
            'version' => $site->version,
            'core_update' => $site->core_update,
            'plugins' => $site->plugins ?? [],
            'themes' => $site->themes ?? [],
            'admins' => array_column($site->admins ?? [], 'login'),
            'maintenance' => $site->maintenance,
            'database' => $site->database?->name,
            'error' => $site->error,
            'checked_at' => $site->checked_at?->toIso8601String(),
            'auto_update' => $site->auto_update->value,
            'is_staging' => $site->isStaging(),
            'staging_id' => $site->staging?->id,
            'live_url' => $site->stagingOf === null ? null : ($site->stagingOf->site_url ?: $site->stagingOf->url()),
        ];
    }
}
