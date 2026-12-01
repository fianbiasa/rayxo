<?php

namespace App\Http\Controllers;

use App\Enums\AppRecipe;
use App\Http\Requests\StoreAppRequest;
use App\Models\AppInstallation;
use App\Models\Domain;
use App\Services\AppService;
use App\Support\AccountLimits;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

class AppController extends Controller
{
    public function __construct(private AppService $apps) {}

    /**
     * Show the signed-in account's apps, and what a new one can be made
     * from and for.
     */
    public function index(Request $request): Response
    {
        $account = $request->user();

        $apps = $account->appInstallations()
            ->with(['domain', 'database', 'task'])
            ->orderBy('id')
            ->get();

        return Inertia::render('apps/index', [
            'apps' => $apps->map(fn (AppInstallation $app): array => [
                'id' => $app->id,
                'recipe' => $app->recipe->value,
                'name' => $app->recipe->label(),
                'domain' => $app->domain->name,
                'url' => $app->url(),
                'folder' => $app->path(),
                'php_version' => $app->php_version,
                'database' => $app->database?->name,
                'status' => $app->status->value,
                'busy' => $app->isBusy(),
                'version' => $app->version,
                'error' => $app->error,
            ])->values(),
            'recipes' => collect(AppRecipe::cases())->map(fn (AppRecipe $recipe): array => [
                'value' => $recipe->value,
                'name' => $recipe->label(),
                'minimum_php' => $recipe->minimumPhp(),
                'php_versions' => $this->apps->phpVersionsFor($recipe),
            ])->values(),
            'domains' => $this->apps->domainsFor($account)->map(fn (Domain $domain): array => [
                'id' => $domain->id,
                'name' => $domain->name,
                'php_version' => $domain->php_version,
            ])->values(),
            'database_limit_reached' => AccountLimits::for($account)->isReached('databases'),
        ]);
    }

    /**
     * Install an app for one of the account's domains.
     */
    public function store(StoreAppRequest $request): RedirectResponse
    {
        $account = $request->user();
        $domain = Domain::query()->findOrFail($request->integer('domain_id'));

        $this->apps->install($account, $domain, $request->app(), $account);

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The app is being installed.')]);

        return to_route('apps.index');
    }

    /**
     * Remove the app's folder, and its database when asked.
     */
    public function destroy(Request $request, AppInstallation $appInstallation): RedirectResponse
    {
        Gate::authorize('delete', $appInstallation);

        $withDatabase = (bool) $request->validate(['delete_database' => ['required', 'boolean']])['delete_database'];

        $this->apps->delete($appInstallation, $withDatabase, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The app is being deleted.')]);

        return back();
    }
}
