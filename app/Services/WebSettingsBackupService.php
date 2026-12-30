<?php

namespace App\Services;

use App\Enums\ModSecurityMode;
use App\Enums\SslSource;
use App\Enums\WwwMode;
use App\Models\Domain;
use App\Models\ProtectedDirectory;
use App\Models\ProtectedDirectoryUser;
use App\Models\UrlRedirect;
use App\Models\User;
use App\Rules\ValidRedirectDestination;
use App\Rules\ValidRedirectPath;
use App\Support\CryptPassword;
use App\Support\PhpSettings;
use App\Support\WebSettings;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;

/**
 * What an account set for its websites, in its backups: www, HTTPS, PHP,
 * error pages, protected folders, redirects and the rest of the web settings.
 * An account made again from a backup gets them before its websites are set
 * up, so a protected folder never stands open. The Nginx rules have a
 * service of their own ({@see NginxRulesService}).
 */
class WebSettingsBackupService
{
    /**
     * How much of a backup these settings may take. The agent reads at most
     * 16 MB of settings, and the Nginx rules and the filters of the mailboxes
     * have their own share ({@see NginxRulesService::MAX_BACKUP_BYTES}).
     */
    public const MAX_BACKUP_BYTES = 4 * 1024 * 1024;

    public function __construct(private ServerSettingsService $serverSettings) {}

    /**
     * What each website has that is not as a new one has it. The settings of
     * a website that do not fit are null, so the backup is still made.
     *
     * @return list<array{domain: string, settings: array<string, mixed>|null}>
     */
    public function backupSettings(User $account): array
    {
        $saved = [];
        $size = 0;

        foreach ($account->domains()->with(['protectedDirectories.logins', 'urlRedirects'])->orderBy('id')->get() as $website) {
            $settings = $this->settingsOf($website);

            if ($settings === []) {
                continue;
            }

            $bytes = strlen((string) json_encode($settings));
            $fits = $size + $bytes <= self::MAX_BACKUP_BYTES;
            $size += $fits ? $bytes : 0;

            $saved[] = ['domain' => $website->name, 'settings' => $fits ? $settings : null];
        }

        return $saved;
    }

    /**
     * Give the websites of an account made again the settings of its backup,
     * before they are set up on the server. All of them are checked like
     * those of the pages; one that is wrong is left out, the others come
     * back. What the package does not include, such as CGI, stays off until
     * it does. Returns what was left out.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        if (! array_key_exists('web_settings', $settings)) {
            return [__('FTP accounts, SSH keys, redirects, protected folders and other web settings: the backup was made before backups held them. Set them up again.')];
        }

        $websites = $account->domains()->get()->keyBy('name');
        $skipped = [];

        // Backups of other panels hold none (null).
        foreach ((array) $settings['web_settings'] as $saved) {
            // A website that did not come back is reported already.
            if (! is_array($saved) || ! is_string($saved['domain'] ?? null) || ($website = $websites->get($saved['domain'])) === null) {
                continue;
            }

            if (! is_array($saved['settings'] ?? null)) {
                $skipped[] = __('The web settings of :domain', ['domain' => $website->name]).': '.__('They were too large to keep in the backup.');

                continue;
            }

            $skipped = [...$skipped, ...$this->give($website, $saved['settings'])];
        }

        return $skipped;
    }

    /**
     * The settings of the website that are not those of a new one.
     *
     * @return array<string, mixed>
     */
    private function settingsOf(Domain $website): array
    {
        return array_filter([
            'www_mode' => $website->www_mode === WwwMode::Both ? null : $website->www_mode->value,
            'force_https' => $website->force_https,
            // The key of a certificate stays on the server, so its owner has
            // to install it again.
            'custom_certificate' => $website->hasActiveSsl() && $website->ssl_source === SslSource::Custom,
            'php_disabled' => ! $website->php_enabled,
            'php_settings' => $website->php_settings,
            'php_extensions' => $website->php_extensions,
            'error_pages' => $website->error_pages,
            'hotlink' => $website->hotlink,
            'mime_types' => $website->mime_types,
            'cgi_enabled' => $website->cgi_enabled,
            'proc_open_enabled' => $website->proc_open_enabled,
            'modsecurity_mode' => $website->modsecurity_mode === ModSecurityMode::Inherit ? null : $website->modsecurity_mode->value,
            'bandwidth_limit_mb' => $website->bandwidth_limit_mb,
            'disk_limit_mb' => $website->disk_limit_mb,
            'protected_directories' => $website->protectedDirectories->sortBy('path')->values()->map(fn (ProtectedDirectory $directory): array => [
                'path' => $directory->path,
                'realm' => $directory->realm,
                'logins' => $directory->logins->sortBy('username')->values()->map(fn (ProtectedDirectoryUser $login): array => [
                    'username' => $login->username,
                    'password_hash' => $login->password_hash,
                ])->all(),
            ])->all(),
            'redirects' => $website->urlRedirects->sortBy('path')->values()->map(fn (UrlRedirect $redirect): array => [
                'path' => $redirect->path,
                'destination' => $redirect->destination,
                'status_code' => $redirect->status_code,
                'wildcard' => $redirect->wildcard,
            ])->all(),
        ]);
    }

    /**
     * Give the website the settings a backup holds for it, and return what
     * was left out.
     *
     * @param  array<array-key, mixed>  $saved
     * @return list<string>
     */
    private function give(Domain $website, array $saved): array
    {
        $columns = [];
        $skipped = [];

        // A pointer has the rest from its domain.
        $allowed = $website->hasOwnFolder() ? self::names() : array_intersect_key(self::names(), ['www_mode' => true, 'force_https' => true]);

        foreach (array_intersect_key($allowed, $saved) as $setting => $name) {
            [$values, $error] = $this->checked($website, $setting, $saved[$setting]);
            $columns = [...$columns, ...$values];

            if ($error !== null) {
                $skipped[] = "{$website->name}, {$name}: {$error}";
            }
        }

        $website->forceFill($columns)->save();

        if ($website->hasOwnFolder()) {
            $skipped = [...$skipped, ...$this->protectFolders($website, $saved['protected_directories'] ?? null)];
        }

        if ($website->canHaveRedirects()) {
            $skipped = [...$skipped, ...$this->addRedirects($website, $saved['redirects'] ?? null)];
        }

        if (($saved['custom_certificate'] ?? false) === true) {
            $skipped[] = $website->name.': '.__('Its own certificate is not in the backup. Install it again, or ask for one from Let\'s Encrypt.');
        }

        return $skipped;
    }

    /**
     * The settings that are columns of the website, as the pages call them.
     *
     * @return array<string, string>
     */
    private static function names(): array
    {
        return [
            'www_mode' => 'www',
            'force_https' => __('Force HTTPS'),
            'php_disabled' => 'PHP',
            'php_settings' => 'PHP',
            'php_extensions' => __('PHP extensions'),
            'error_pages' => __('Error pages'),
            'hotlink' => __('Hotlink protection'),
            'mime_types' => 'MIME',
            'cgi_enabled' => 'CGI',
            'proc_open_enabled' => 'proc_open',
            'modsecurity_mode' => 'ModSecurity',
            'bandwidth_limit_mb' => __('Bandwidth'),
            'disk_limit_mb' => __('Disk'),
        ];
    }

    /**
     * What to store for a setting of a backup, or what is wrong with it.
     *
     * @return array{array<string, mixed>, string|null}
     */
    private function checked(Domain $website, string $setting, mixed $value): array
    {
        if ($setting === 'php_settings') {
            return $this->checkedPhpSettings($value);
        }

        if ($setting === 'hotlink') {
            return $this->checkedHotlink($website, $value);
        }

        $rules = match ($setting) {
            'www_mode' => ['www_mode' => ['required', Rule::enum(WwwMode::class)]],
            'modsecurity_mode' => ['modsecurity_mode' => ['required', Rule::enum(ModSecurityMode::class)]],
            'error_pages' => [
                'error_pages' => ['required', 'array', 'max:'.count(WebSettings::ERROR_PAGE_STATUSES)],
                'error_pages.*' => ['integer', 'distinct', Rule::in(WebSettings::ERROR_PAGE_STATUSES)],
            ],
            'mime_types' => WebSettings::mimeTypeRules(),
            'php_extensions' => WebSettings::phpExtensionRules(),
            'bandwidth_limit_mb', 'disk_limit_mb' => [$setting => WebSettings::limitRules()[$setting]],
            default => [$setting => ['required', 'boolean']],
        };

        $validator = Validator::make([$setting => $value], $rules);

        if ($validator->fails()) {
            return [[], $validator->errors()->first()];
        }

        return [match ($setting) {
            'php_disabled' => ['php_enabled' => ! $value],
            'error_pages' => ['error_pages' => collect((array) $value)->map(fn (mixed $status): int => (int) $status)->sort()->values()->all()],
            'php_extensions' => ['php_extensions' => collect((array) $value)->sort()->values()->all() ?: null],
            'mime_types' => ['mime_types' => collect((array) $value)->sortBy('extension')->values()->all() ?: null],
            'force_https', 'cgi_enabled', 'proc_open_enabled' => [$setting => (bool) $value],
            default => [$setting => $value],
        }, null];
    }

    /**
     * The PHP settings of a backup, checked like those of the page. Uploads
     * larger than this server allows become as large as it does.
     *
     * @return array{array<string, mixed>, string|null}
     */
    private function checkedPhpSettings(mixed $saved): array
    {
        $names = [...array_keys(PhpSettings::DEFAULTS), 'date.timezone'];
        $own = is_array($saved) ? array_filter(array_intersect_key($saved, array_flip($names)), is_string(...)) : [];
        $limit = $this->serverSettings->phpUploadLimit();
        $defaults = $this->serverSettings->phpDefaults();
        $settings = PhpSettings::effective($own, $defaults, $limit);

        $fields = [
            ...array_diff_key($settings, ['date.timezone' => true]),
            // Anything but on and off is refused by its rule.
            'display_errors' => ['on' => true, 'off' => false][$settings['display_errors']] ?? null,
            'date_timezone' => $settings['date.timezone'] ?? null,
        ];

        $validator = Validator::make($fields, PhpSettings::rules($limit));

        if ($validator->fails()) {
            return [[], $validator->errors()->first()];
        }

        /** @var array{memory_limit: string, upload_max_filesize: string, post_max_size: string, max_execution_time: numeric-string, max_input_time: numeric-string, max_input_vars: numeric-string, display_errors: bool, date_timezone: string|null} $fields */
        if (PhpSettings::megabytes($fields['post_max_size']) < PhpSettings::megabytes($fields['upload_max_filesize'])) {
            return [[], __('The POST limit must be at least the upload limit.')];
        }

        $settings = PhpSettings::fromFields([
            ...$fields,
            'max_execution_time' => (int) $fields['max_execution_time'],
            'max_input_time' => (int) $fields['max_input_time'],
            'max_input_vars' => (int) $fields['max_input_vars'],
        ], $defaults);

        return [['php_settings' => $settings === [] ? null : $settings], null];
    }

    /**
     * @return array{array<string, mixed>, string|null}
     */
    private function checkedHotlink(Domain $website, mixed $saved): array
    {
        $validator = Validator::make(is_array($saved) ? $saved : [], WebSettings::hotlinkRules($website->name));

        if ($validator->fails()) {
            return [[], $validator->errors()->first()];
        }

        $hotlink = $validator->validated();
        $redirect = $hotlink['redirect_to'] ?? null;

        return [['hotlink' => [
            'extensions' => array_values(array_intersect(WebSettings::STATIC_EXTENSIONS, $hotlink['extensions'])),
            'domains' => array_values($hotlink['domains'] ?? []),
            'allow_direct' => (bool) $hotlink['allow_direct'],
            'redirect_to' => $redirect === '' ? null : $redirect,
        ]], null];
    }

    /**
     * Protect the folders of a backup again, with the logins and passwords
     * they had. A folder whose logins are all wrong stays closed to everyone
     * rather than open.
     *
     * @return list<string>
     */
    private function protectFolders(Domain $website, mixed $saved): array
    {
        $skipped = [];
        $folders = [];

        foreach (is_array($saved) ? $saved : [] as $folder) {
            $folder = is_array($folder) ? $folder : [];
            $path = is_string($folder['path'] ?? null) ? $folder['path'] : '';
            $what = $website->name.', '.__('Protected folders')." {$path}: ";
            $validator = Validator::make($folder, WebSettings::protectedDirectoryRules());

            if ($validator->fails()) {
                $skipped[] = $what.$validator->errors()->first();

                continue;
            }

            // The database does not tell capitals apart.
            if (isset($folders[strtolower($path)])) {
                $skipped[] = $what.__('This folder is protected already.');

                continue;
            }

            if (count($folders) >= WebSettings::MAX_PROTECTED_DIRECTORIES) {
                $skipped[] = $what.__('A website can have at most :limit protected folders.', ['limit' => WebSettings::MAX_PROTECTED_DIRECTORIES]);

                continue;
            }

            $folders[strtolower($path)] = $directory = $website->protectedDirectories()->create(['path' => $path, 'realm' => $folder['realm']]);
            $names = [];

            foreach (is_array($folder['logins'] ?? null) ? $folder['logins'] : [] as $login) {
                $name = is_array($login) && is_string($login['username'] ?? null) ? $login['username'] : '';
                $hash = is_array($login) ? $login['password_hash'] ?? null : null;

                if (isset($names[strtolower($name)]) || preg_match(WebSettings::LOGIN_PATTERN, $name) !== 1 || ! CryptPassword::isHash($hash) || count($names) >= WebSettings::MAX_PROTECTED_USERS) {
                    $skipped[] = $what.__('The login :name could not be brought back. Add it again.', ['name' => $name]);

                    continue;
                }

                $names[strtolower($name)] = true;
                $directory->logins()->make(['username' => $name])->forceFill(['password_hash' => $hash])->save();
            }
        }

        return $skipped;
    }

    /**
     * Add the redirects of a backup again.
     *
     * @return list<string>
     */
    private function addRedirects(Domain $website, mixed $saved): array
    {
        $skipped = [];
        $paths = [];

        foreach (is_array($saved) ? $saved : [] as $redirect) {
            $redirect = is_array($redirect) ? $redirect : [];
            $path = is_string($redirect['path'] ?? null) ? $redirect['path'] : '';
            $what = $website->name.', '.__('Redirects')." {$path}: ";

            $validator = Validator::make($redirect, [
                'path' => ['required', 'string', new ValidRedirectPath],
                'destination' => ['required', 'string', new ValidRedirectDestination(($redirect['wildcard'] ?? false) === true)],
                'status_code' => ['required', 'integer', Rule::in([301, 302])],
                'wildcard' => ['nullable', 'boolean'],
            ]);

            if ($validator->fails()) {
                $skipped[] = $what.$validator->errors()->first();

                continue;
            }

            if (isset($paths[strtolower($path)])) {
                $skipped[] = $what.__('This website already has a redirect for this path.');

                continue;
            }

            if (count($paths) >= UrlRedirect::MAX_PER_DOMAIN) {
                $skipped[] = $what.__('A website can have at most :limit redirects.', ['limit' => UrlRedirect::MAX_PER_DOMAIN]);

                continue;
            }

            $paths[strtolower($path)] = true;
            $website->urlRedirects()->create([
                'path' => $path,
                'destination' => $redirect['destination'],
                'status_code' => (int) $redirect['status_code'],
                'wildcard' => ($redirect['wildcard'] ?? false) === true,
            ]);
        }

        return $skipped;
    }
}
