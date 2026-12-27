<?php

namespace App\Support;

use App\Models\Domain;
use App\Models\DomainRoute;
use App\Models\Worker;
use App\Services\NginxRulesService;
use Closure;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Validation\Rule;

/**
 * What the owner of a website may set about how Nginx answers for it: its
 * response headers, the paths another website of the account answers, the
 * folders Nginx sends from disk instead of asking the website's app, and how
 * much and how long that app may take. They are values, never configuration:
 * Nginx reads its configuration as root. The limits and patterns mirror what
 * the agent accepts in `web.apply_domain`, which checks them again.
 *
 * Headers, static folders and the app's limits are in `domains.nginx_rules`;
 * the paths are {@see DomainRoute}s, as they go with the website they lead to.
 *
 * @phpstan-type Header array{path: string, name: string, value: string}
 * @phpstan-type StaticFolder array{path: string, folder: string, cache_seconds: int}
 * @phpstan-type AppLimits array{max_body_mb: int|null, timeout: int|null, streaming: bool}
 */
final class NginxRules
{
    public const MAX_HEADERS = 30;

    public const MAX_ROUTES = 20;

    public const MAX_STATIC_FOLDERS = 20;

    /**
     * The longest value of a header, with the quotes around it and a
     * backslash before each quote in it.
     */
    public const MAX_HEADER_VALUE = 2000;

    public const HEADER_NAME_PATTERN = '/^[A-Za-z][A-Za-z0-9-]{0,45}$/D';

    /**
     * Every printable character but $ and \, which mean something else to
     * Nginx.
     */
    public const HEADER_VALUE_PATTERN = '/^(?! )[ !"#%-\[\]-~]*(?<! )$/D';

    /**
     * The headers Nginx or HTTP itself makes; setting one would break the
     * answer. So would Set-Cookie, which would replace every cookie of the
     * website.
     */
    public const MANAGED_HEADERS = [
        'accept-ranges', 'connection', 'content-encoding', 'content-length', 'content-range', 'content-type', 'date',
        'etag', 'keep-alive', 'last-modified', 'location', 'proxy-authenticate', 'proxy-connection', 'server',
        'set-cookie', 'status', 'te', 'trailer', 'transfer-encoding', 'upgrade', 'www-authenticate',
    ];

    /**
     * Folder names below the document root. They may start with a dot, like
     * the .next of Next.js, but never hold the history of the source code.
     */
    public const FOLDER_PATTERN = '/^(?!(?:.*\/)?(?:\.{1,2}|\.(?:git|svn|hg))(?:\/|$))[A-Za-z0-9._@+-]{1,100}(?:\/[A-Za-z0-9._@+-]{1,100}){0,15}$/Di';

    /**
     * How long browsers may keep the files of a static folder: not said, an
     * hour, a day, thirty days, a year.
     */
    public const CACHE_SECONDS = [0, 3600, 86400, 2592000, 31536000];

    public const MIN_APP_TIMEOUT = 10;

    public const MAX_APP_TIMEOUT = 3600;

    /**
     * What an app gets when its website chose nothing.
     */
    public const DEFAULT_APP_BODY_MB = 256;

    public const DEFAULT_APP_TIMEOUT = 300;

    /**
     * The rules of a list of response headers.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function headerRules(): array
    {
        return [
            'headers' => ['present', 'array', 'list', 'max:'.self::MAX_HEADERS, function (string $attribute, mixed $value, Closure $fail): void {
                $seen = [];

                foreach (is_array($value) ? $value : [] as $header) {
                    if (! is_array($header) || ! is_string($header['name'] ?? null) || ! is_string($header['path'] ?? null)) {
                        continue;
                    }

                    $key = strtolower($header['name']).' '.$header['path'];

                    if (isset($seen[$key])) {
                        $fail(__('The header :name is set twice for :path.', ['name' => $header['name'], 'path' => $header['path']]));

                        return;
                    }

                    $seen[$key] = true;
                }
            }],
            'headers.*' => ['array:path,name,value'],
            'headers.*.path' => ['required', 'string', 'max:255', 'regex:'.WebSettings::PROTECTED_PATH_PATTERN],
            'headers.*.name' => ['required', 'string', 'regex:'.self::HEADER_NAME_PATTERN, function (string $attribute, mixed $value, Closure $fail): void {
                if (is_string($value) && (in_array(strtolower($value), self::MANAGED_HEADERS, true) || str_starts_with(strtolower($value), 'x-accel-'))) {
                    $fail(__('The web server sets the header :name itself.', ['name' => $value]));
                }
            }],
            'headers.*.value' => ['present', 'nullable', 'string', 'regex:'.self::HEADER_VALUE_PATTERN, function (string $attribute, mixed $value, Closure $fail): void {
                if (is_string($value) && strlen($value) + substr_count($value, '"') + 2 > self::MAX_HEADER_VALUE) {
                    $fail(__('The value of a header may have at most :max characters.', ['max' => self::MAX_HEADER_VALUE - 2]));
                }
            }],
        ];
    }

    /**
     * The rules of the paths another website of the same account answers,
     * by the id of that website.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function routeRules(Domain $website): array
    {
        return [
            'routes' => ['present', 'array', 'list', 'max:'.self::MAX_ROUTES],
            'routes.*' => ['array:path,target_id'],
            'routes.*.path' => ['required', 'string', 'max:255', 'distinct:strict', 'not_in:/', 'regex:'.WebSettings::PROTECTED_PATH_PATTERN],
            'routes.*.target_id' => ['required', 'integer', Rule::in(NginxRulesService::targetsFor($website)->modelKeys())],
        ];
    }

    /**
     * The rules of the folders Nginx sends from disk.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function staticFolderRules(): array
    {
        return [
            'static_folders' => ['present', 'array', 'list', 'max:'.self::MAX_STATIC_FOLDERS],
            'static_folders.*' => ['array:path,folder,cache_seconds'],
            'static_folders.*.path' => ['required', 'string', 'max:255', 'distinct:strict', 'not_in:/', 'regex:'.WebSettings::PROTECTED_PATH_PATTERN],
            'static_folders.*.folder' => ['required', 'string', 'max:200', 'regex:'.self::FOLDER_PATTERN],
            'static_folders.*.cache_seconds' => ['required', 'integer', Rule::in(self::CACHE_SECONDS)],
        ];
    }

    /**
     * The rules of what the website's app may take; null is the default.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function appRules(): array
    {
        return [
            'max_body_mb' => ['present', 'nullable', 'integer', Rule::in(self::bodySizes())],
            'timeout' => ['present', 'nullable', 'integer', 'between:'.self::MIN_APP_TIMEOUT.','.self::MAX_APP_TIMEOUT],
            'streaming' => ['required', 'boolean'],
        ];
    }

    /**
     * The uploads an app may take, in megabytes, up to what the server
     * allows ("1024M").
     *
     * @return list<int>
     */
    public static function bodySizes(?string $limit = null): array
    {
        return array_map(PhpSettings::megabytes(...), $limit === null ? PhpSettings::SIZES : PhpSettings::sizesUpTo($limit));
    }

    /**
     * What is wrong with the values, for every form and for a backup.
     *
     * @return array<string, string>
     */
    public static function messages(): array
    {
        $path = __('Enter a path of the website like /api: names of letters, digits and ._- that do not start with a dot.');

        return [
            'headers.*.path.regex' => $path,
            'headers.*.name.regex' => __('A header name has up to 46 letters, digits and dashes, and starts with a letter.'),
            'headers.*.value.regex' => __('The value of a header may hold letters, digits and signs, but no $, no \\ and no accents.'),
            'routes.*.path.regex' => $path,
            'routes.*.path.not_in' => __('Choose a path below the website, such as /api: / is the whole website.'),
            'routes.*.path.distinct' => __('Each path can lead to one website.'),
            'routes.*.target_id.*' => __('Choose another website of this account.'),
            'static_folders.*.path.regex' => $path,
            'static_folders.*.path.not_in' => __('Choose a path below the website, such as /api: / is the whole website.'),
            'static_folders.*.path.distinct' => __('Each path can come from one folder.'),
            'static_folders.*.folder.regex' => __('Enter a folder inside the website folder, such as .next/static: names of letters, digits and ._@+-.'),
        ];
    }

    /**
     * "api/" means /api; anything that is not text is left for the rules.
     */
    public static function path(mixed $path): mixed
    {
        return is_string($path) ? '/'.trim(trim($path), '/') : $path;
    }

    /**
     * "./.next/static/" means .next/static.
     */
    public static function folder(mixed $folder): mixed
    {
        return is_string($folder) ? trim((string) preg_replace('/^(?:\.?\/)+/', '', trim($folder)), '/') : $folder;
    }

    /**
     * @return list<Header>
     */
    public static function headers(Domain $website): array
    {
        return $website->nginx_rules['headers'] ?? [];
    }

    /**
     * @return list<StaticFolder>
     */
    public static function staticFolders(Domain $website): array
    {
        return $website->nginx_rules['static_folders'] ?? [];
    }

    /**
     * @return AppLimits
     */
    public static function app(Domain $website): array
    {
        $rules = $website->nginx_rules ?? [];

        return [
            'max_body_mb' => $rules['max_body_mb'] ?? null,
            'timeout' => $rules['timeout'] ?? null,
            'streaming' => $rules['streaming'] ?? false,
        ];
    }

    /**
     * The rules of a website as the agent's `web.apply_domain` expects them;
     * only those that are set, so the payload of a website without them
     * stays as it was. An upload is never larger than the server allows
     * ("1024M"), also when that became less after the website chose it.
     *
     * @return array<string, mixed>
     */
    public static function forAgent(Domain $website, string $uploadLimit): array
    {
        $app = self::app($website);

        return array_filter([
            'headers' => self::headers($website),
            'routes' => $website->routes->sortBy('path')->values()->map(fn (DomainRoute $route): array => [
                'path' => $route->path,
                'target' => $route->target->name,
            ])->all(),
            'static_folders' => self::staticFolders($website),
            'worker_routes' => $website->workers
                ->filter(fn (Worker $worker): bool => $worker->answersVisitors())
                ->flatMap(fn (Worker $worker): array => array_map(fn (string $path): array => ['path' => $path, 'worker' => $worker->id], $worker->paths()))
                ->sortBy('path')
                ->values()
                ->all(),
            'app_max_body_mb' => $app['max_body_mb'] === null ? null : min($app['max_body_mb'], PhpSettings::megabytes($uploadLimit)),
            'app_timeout' => $app['timeout'],
            'app_streaming' => $app['streaming'],
        ]);
    }
}
