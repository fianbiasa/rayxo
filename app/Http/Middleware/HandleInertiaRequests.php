<?php

namespace App\Http\Middleware;

use App\Enums\Locale;
use App\Services\BrandingService;
use App\Services\ImpersonationService;
use App\Services\SshService;
use App\Support\ServerMode;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\App;
use Illuminate\Support\Facades\Vite;
use Inertia\Middleware;

class HandleInertiaRequests extends Middleware
{
    /**
     * The root template that's loaded on the first page visit.
     *
     * @see https://inertiajs.com/server-side-setup#root-template
     *
     * @var string
     */
    protected $rootView = 'app';

    /**
     * Determines the current asset version.
     *
     * @see https://inertiajs.com/asset-versioning
     */
    public function version(Request $request): ?string
    {
        // Inertia's own version only looks for public/build/manifest.json;
        // the manifest is in public/assets, so a new release still makes
        // open pages load the new assets.
        return Vite::manifestHash();
    }

    /**
     * Define the props that are shared by default.
     *
     * @see https://inertiajs.com/shared-data
     *
     * @return array<string, mixed>
     */
    public function share(Request $request): array
    {
        return [
            ...parent::share($request),
            'name' => config('app.name'),
            'server_mode' => ServerMode::current(),
            'auth' => [
                'user' => $request->user()?->append('avatar'),
                'impersonator' => fn (): ?array => $this->impersonator($request),
                'terminal' => fn (): bool => $request->user() !== null && app(SshService::class)->isActive($request->user()),
            ],
            'locale' => App::getLocale(),
            'locales' => array_map(
                fn (Locale $locale): array => ['value' => $locale->value, 'label' => $locale->label()],
                Locale::cases(),
            ),
            'sidebarOpen' => ! $request->hasCookie('sidebar_state') || $request->cookie('sidebar_state') === 'true',
            'branding' => fn (): ?array => app(BrandingService::class)->forRequest($request),
        ];
    }

    /**
     * Who signed in as the current account ("login as"), so every page can
     * say so and offer the way back.
     *
     * @return array{username: string, name: string}|null
     */
    private function impersonator(Request $request): ?array
    {
        $impersonator = app(ImpersonationService::class)->impersonator($request);

        return $impersonator === null ? null : ['username' => $impersonator->username, 'name' => $impersonator->name];
    }
}
