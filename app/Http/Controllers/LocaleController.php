<?php

namespace App\Http\Controllers;

use App\Enums\Locale;
use App\Http\Middleware\SetLocale;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cookie;
use Illuminate\Validation\Rule;

/**
 * The language the panel is shown in, picked on the sign-in pages, in the
 * user menu or in the account's settings. A signed-in account keeps it on
 * its record, so its email and alerts follow it too; everyone also keeps it
 * in a cookie, so the sign-in pages show it after signing out. No language
 * (null) follows the server's default again.
 */
class LocaleController extends Controller
{
    /**
     * How long the cookie keeps the language: a year, in minutes.
     */
    private const COOKIE_MINUTES = 525_600;

    public function update(Request $request): RedirectResponse
    {
        $validated = $request->validate([
            'locale' => ['nullable', Rule::enum(Locale::class)],
        ]);

        $locale = $validated['locale'] ?? null;

        $request->user()?->forceFill(['locale' => $locale])->save();

        if ($locale === null) {
            Cookie::expire(SetLocale::COOKIE);
        } else {
            Cookie::queue(SetLocale::COOKIE, $locale, self::COOKIE_MINUTES);
        }

        return back();
    }
}
