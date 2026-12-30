<?php

namespace App\Support;

use App\Enums\ModSecurityMode;
use App\Models\Domain;
use App\Models\ProtectedDirectory;
use App\Models\ProtectedDirectoryUser;
use App\Rules\ValidDomain;
use App\Rules\ValidRedirectDestination;
use Closure;
use Illuminate\Validation\Rule;

/**
 * The web settings of a website beyond its PHP: its own error pages,
 * folders that ask for a login, hotlink protection, content types and the
 * extensions that run as PHP. The limits and patterns mirror what the
 * agent accepts in `web.apply_domain`, which checks them again.
 */
final class WebSettings
{
    /**
     * The HTTP statuses a website may show its own page for. The 503 page
     * also stands in for 502 and 504.
     */
    public const ERROR_PAGE_STATUSES = [400, 401, 403, 404, 500, 503];

    /**
     * The folder below the document root that holds the error pages.
     */
    public const ERROR_PAGES_FOLDER = '.errors';

    /**
     * The largest error page, in bytes.
     */
    public const MAX_ERROR_PAGE_BYTES = 65_536;

    /**
     * The files the web server sends straight from disk: hotlink protection
     * covers some of them, and none of them may run as PHP.
     */
    public const STATIC_EXTENSIONS = [
        'css', 'js', 'mjs', 'map', 'jpg', 'jpeg', 'png', 'gif', 'webp', 'avif', 'svg', 'ico', 'bmp',
        'woff', 'woff2', 'ttf', 'otf', 'eot', 'mp4', 'webm', 'ogg', 'mp3', 'wav', 'pdf', 'txt',
        'zip', 'gz', 'tgz', 'rar', '7z',
    ];

    /**
     * What hotlink protection covers when it is first turned on.
     */
    public const DEFAULT_HOTLINK_EXTENSIONS = ['jpg', 'jpeg', 'png', 'gif', 'webp', 'avif', 'svg', 'mp4', 'webm', 'mp3'];

    /**
     * The extensions every website with PHP runs as PHP.
     */
    public const ALWAYS_PHP = ['php', 'phtml'];

    public const MAX_PROTECTED_DIRECTORIES = 20;

    public const MAX_PROTECTED_USERS = 50;

    public const MAX_MIME_TYPES = 100;

    public const MAX_PHP_EXTENSIONS = 20;

    public const MAX_HOTLINK_DOMAINS = 50;

    /**
     * "/" or folders below the document root of letters, digits and ._-
     * that do not start with a dot.
     */
    public const PROTECTED_PATH_PATTERN = '/^(?:\/|(?:\/[A-Za-z0-9_-][A-Za-z0-9._-]{0,99})+)$/D';

    /**
     * What the browser shows when it asks for the login: no quotes,
     * backslashes or $, and no space at either end.
     */
    public const REALM_PATTERN = '/^[A-Za-z0-9._,:()!?@&+\/-](?:[A-Za-z0-9 ._,:()!?@&+\/-]{0,62}[A-Za-z0-9._,:()!?@&+\/-])?$/D';

    public const LOGIN_PATTERN = '/^[A-Za-z0-9._-]{1,64}$/D';

    public const EXTENSION_PATTERN = '/^[a-z0-9]{1,16}$/D';

    public const MEDIA_TYPE_PATTERN = '/^[a-z0-9][a-z0-9._+-]{0,63}\/[a-z0-9][a-z0-9._+-]{0,63}$/D';

    /**
     * The rules of hotlink protection that is on, of the website domain. The
     * page and a backup that brings it back check the same.
     *
     * @return array<string, array<mixed>>
     */
    public static function hotlinkRules(string $domain): array
    {
        return [
            'extensions' => ['required', 'array', 'max:'.count(self::STATIC_EXTENSIONS)],
            'extensions.*' => ['string', 'distinct', Rule::in(self::STATIC_EXTENSIONS)],
            'domains' => ['array', 'max:'.self::MAX_HOTLINK_DOMAINS],
            'domains.*' => ['string', function (string $attribute, mixed $value, Closure $fail): void {
                if (! is_string($value) || ! ValidDomain::isWellFormed($value)) {
                    $fail(__(':value is not a valid domain name.', ['value' => is_string($value) ? $value : '']));
                }
            }],
            'allow_direct' => ['required', 'boolean'],
            'redirect_to' => ['nullable', 'string', new ValidRedirectDestination, function (string $attribute, mixed $value, Closure $fail) use ($domain): void {
                $host = is_string($value) ? strtolower((string) parse_url($value, PHP_URL_HOST)) : '';

                if ($host === $domain || str_ends_with($host, '.'.$domain)) {
                    $fail(__('Send refused requests to another website: this one would refuse them again.'));
                }
            }],
        ];
    }

    /**
     * The rules of the content types a website sets itself.
     *
     * @return array<string, array<mixed>>
     */
    public static function mimeTypeRules(): array
    {
        return [
            'mime_types' => ['present', 'array', 'max:'.self::MAX_MIME_TYPES],
            'mime_types.*' => ['array:extension,type'],
            'mime_types.*.extension' => ['required', 'string', 'distinct', 'regex:'.self::EXTENSION_PATTERN],
            'mime_types.*.type' => ['required', 'string', 'regex:'.self::MEDIA_TYPE_PATTERN],
        ];
    }

    /**
     * The rules of the extensions that also run as PHP. Files the web server
     * sends from disk never can, since it would show their source.
     *
     * @return array<string, array<mixed>>
     */
    public static function phpExtensionRules(): array
    {
        return [
            'php_extensions' => ['present', 'array', 'max:'.self::MAX_PHP_EXTENSIONS],
            'php_extensions.*' => [
                'string',
                'distinct',
                'regex:'.self::EXTENSION_PATTERN,
                Rule::notIn([...self::STATIC_EXTENSIONS, ...self::ALWAYS_PHP]),
            ],
        ];
    }

    /**
     * The rules of a folder that asks for a login: the folder, relative to
     * the document root, and the text of the prompt.
     *
     * @return array<string, array<mixed>>
     */
    public static function protectedDirectoryRules(): array
    {
        return [
            'path' => ['required', 'string', 'max:255', 'regex:'.self::PROTECTED_PATH_PATTERN],
            'realm' => ['required', 'string', 'regex:'.self::REALM_PATTERN],
        ];
    }

    /**
     * The rules of the bandwidth per calendar month and the disk of a
     * website, in megabytes; null is no limit.
     *
     * @return array<string, array<mixed>>
     */
    public static function limitRules(): array
    {
        return [
            'bandwidth_limit_mb' => ['nullable', 'integer', 'between:1,1000000000'],
            'disk_limit_mb' => ['nullable', 'integer', 'between:1,1000000000'],
        ];
    }

    /**
     * The path of the error page of status, relative to the home.
     */
    public static function errorPagePath(Domain $website, int $status): string
    {
        return $website->documentRoot().'/'.self::ERROR_PAGES_FOLDER."/{$status}.html";
    }

    /**
     * The web settings of a website as the agent's `web.apply_domain`
     * expects them; only those that are set, so the payload of a website
     * without them stays as it was.
     *
     * @return array<string, mixed>
     */
    public static function forAgent(Domain $website): array
    {
        $params = [];

        if ($website->error_pages !== null && $website->error_pages !== []) {
            $params['error_pages'] = $website->error_pages;
        }

        $directories = $website->protectedDirectories->sortBy('path')->values();

        if ($directories->isNotEmpty()) {
            $params['protected_directories'] = $directories->map(fn (ProtectedDirectory $directory): array => [
                'path' => $directory->path,
                'realm' => $directory->realm,
                'users' => $directory->logins->sortBy('username')->values()->map(fn (ProtectedDirectoryUser $user): array => [
                    'name' => $user->username,
                    'hash' => $user->password_hash,
                ])->all(),
            ])->all();
        }

        if ($website->hotlink !== null) {
            $params['hotlink'] = [
                'extensions' => $website->hotlink['extensions'],
                'domains' => $website->hotlink['domains'],
                'allow_direct' => $website->hotlink['allow_direct'],
                'redirect_to' => $website->hotlink['redirect_to'] ?? '',
            ];
        }

        if ($website->mime_types !== null && $website->mime_types !== []) {
            $params['mime_types'] = $website->mime_types;
        }

        if ($website->php_extensions !== null && $website->php_extensions !== []) {
            $params['php_extensions'] = $website->php_extensions;
        }

        // Over one of its limits, the website (and an alias that shows it)
        // only shows the page of a suspended account.
        if ($website->limit_reached !== null) {
            $params['suspended'] = true;
        }

        // CGI can start any program as the account, so it only runs while
        // the account's package allows it.
        if ($website->cgi_enabled && AccountLimits::for($website->account)->allowsCgi()) {
            $params['cgi'] = true;
        }

        // So can PHP with proc_open; it, too, only works while the package
        // allows it.
        if ($website->proc_open_enabled && AccountLimits::for($website->account)->allowsProcOpen()) {
            $params['proc_open'] = true;
        }

        // A website follows the server-wide ModSecurity mode unless it set its
        // own; only an override is sent, so "inherit" leaves the vhost default.
        if ($website->modsecurity_mode !== ModSecurityMode::Inherit) {
            $params['modsecurity'] = $website->modsecurity_mode->value;
        }

        return $params;
    }
}
