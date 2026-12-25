<?php

namespace App\Http\Middleware;

use App\Support\ServerMode;
use Closure;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Symfony\Component\HttpFoundation\Response;

/**
 * A DNS server has only the pages that make sense there: signing in and the
 * administrator's own account, the servers it answers for, and the server's
 * own settings. Everything about hosting does not exist on it, and the
 * pages of a DNS server do not exist on a hosting server.
 */
class LimitToServerMode
{
    /**
     * The pages of a DNS server only.
     */
    private const DNS_SERVER = 'admin.dns-server.*';

    /**
     * The other routes a DNS server has.
     */
    private const SHARED = [
        'home',
        'dashboard',
        'locale.update',
        'login',
        'login.store',
        'logout',
        'passkey.*',
        'passkeys.*',
        'password.*',
        'two-factor.*',
        'user-password.update',
        'verification.*',
        'well-known.passkeys',
        'profile.*',
        'security.edit',
        'appearance.edit',
        'notifications.*',
        'admin.audit-logs.index',
        'admin.login-history.index',
        'admin.server-settings.index',
        'admin.server-settings.custom-smtp',
        'admin.server-settings.custom-smtp.test',
        'admin.server-settings.hostname',
        'admin.server-settings.hostname-certificate',
        'admin.server-settings.locale',
        'admin.server-settings.port',
        'admin.server-settings.port.cancel',
        'admin.server-settings.port.confirm',
        'admin.server-settings.security-policy',
        'admin.server-settings.telegram',
        'admin.server-settings.telegram.destroy',
        'admin.server-settings.timezone',
        'admin.server-settings.update',
        'admin.server-settings.update-channel',
        'admin.server-settings.update-check',
    ];

    /**
     * Paths without a route name that every server has.
     */
    private const UNNAMED = ['up', 'settings', '_inertia/*'];

    /**
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next): Response
    {
        $name = $request->route()?->getName();

        $exists = ServerMode::isDnsServer()
            ? ($name === null ? $request->is(...self::UNNAMED) : Str::is([self::DNS_SERVER, ...self::SHARED], $name))
            : ! Str::is(self::DNS_SERVER, (string) $name);

        abort_unless($exists, Response::HTTP_NOT_FOUND);

        return $next($request);
    }
}
