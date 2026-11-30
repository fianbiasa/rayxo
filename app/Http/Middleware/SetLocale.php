<?php

namespace App\Http\Middleware;

use App\Enums\Locale;
use App\Services\ServerSettingsService;
use Closure;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\App;
use Symfony\Component\HttpFoundation\Response;

/**
 * Shows the panel, and the messages it answers with, in the request's
 * language: the one the signed-in account picked, else the one picked on
 * the sign-in pages (kept in a cookie), else the server's default. A
 * request without a session (the API) always gets the server's default.
 */
class SetLocale
{
    /**
     * The cookie that keeps the language picked on the sign-in pages.
     */
    public const COOKIE = 'locale';

    public function __construct(private ServerSettingsService $settings) {}

    /**
     * Handle an incoming request.
     *
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next): Response
    {
        App::setLocale($this->localeFor($request));

        return $next($request);
    }

    private function localeFor(Request $request): string
    {
        if (! $request->hasSession()) {
            return $this->settings->defaultLocale();
        }

        $picked = $request->user()->locale ?? $request->cookie(self::COOKIE);

        return Locale::tryFrom(is_string($picked) ? $picked : '')->value ?? $this->settings->defaultLocale();
    }
}
