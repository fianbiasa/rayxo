<?php

namespace App\Services;

use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Models\Domain;
use App\Models\DomainRoute;
use App\Models\User;
use App\Models\Worker;
use App\Support\NginxRules;
use Closure;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * Changes how Nginx answers for a website ({@see NginxRules}). The agent
 * writes the rules into the website's configuration, so every change queues
 * the website again, with the alias pointers that show it. The rules go with
 * an account's backup, and come back when the account is made again from it.
 *
 * @phpstan-import-type Header from NginxRules
 * @phpstan-import-type StaticFolder from NginxRules
 * @phpstan-import-type AppLimits from NginxRules
 */
class NginxRulesService
{
    /**
     * The most bytes the rules of an account's websites take in a backup:
     * with its DNS records ({@see DnsBackupService::MAX_BYTES}) and the rules
     * of its mailboxes ({@see MailRulesService::MAX_BACKUP_BYTES}) they stay
     * below the 8 MiB the agent accepts in one request.
     */
    public const MAX_BACKUP_BYTES = 1024 * 1024;

    public function __construct(
        private DomainService $domains,
        private AuditLogger $audit,
    ) {}

    /**
     * The websites that may answer a path of this one: the others of the
     * account with a folder or app of their own.
     *
     * @return Collection<int, Domain>
     */
    public static function targetsFor(Domain $website): Collection
    {
        return Domain::query()
            ->where('user_id', $website->user_id)
            ->whereKeyNot($website->id)
            ->where('type', '!=', DomainType::Pointer)
            ->where('status', '!=', DomainStatus::Deleting)
            ->orderBy('name')
            ->get();
    }

    /**
     * Replace the response headers of the website.
     *
     * @param  list<Header>  $headers
     *
     * @throws ValidationException
     */
    public function updateHeaders(Domain $website, array $headers, User $actor): void
    {
        $describe = fn (array $header): string => $header['name'].' '.$header['path'];

        $this->update($website, 'headers', ['headers' => $headers], 'domain.nginx_headers_changed', $actor, fn (Domain $locked): array => [
            'from' => array_map($describe, NginxRules::headers($locked)),
            'to' => array_map($describe, $headers),
        ]);
    }

    /**
     * Replace the folders Nginx sends from disk instead of asking the app.
     *
     * @param  list<StaticFolder>  $folders
     *
     * @throws ValidationException
     */
    public function updateStaticFolders(Domain $website, array $folders, User $actor): void
    {
        $describe = fn (array $folder): string => $folder['path'].' → '.$folder['folder'];

        $this->update($website, 'static_folders', ['static_folders' => $folders], 'domain.static_folders_changed', $actor, function (Domain $locked) use ($folders, $describe): array {
            $this->ensurePathsAreFree($locked->routes()->pluck('path')->all(), $folders, 'static_folders', __('Another website answers this path already.'));
            $this->ensurePathsAreFree($this->workerPaths($locked), $folders, 'static_folders', __('A background process answers this path already.'));

            return [
                'from' => array_map($describe, NginxRules::staticFolders($locked)),
                'to' => array_map($describe, $folders),
            ];
        });
    }

    /**
     * Change how much and how long the website's app may take.
     *
     * @param  AppLimits  $limits
     *
     * @throws ValidationException
     */
    public function updateApp(Domain $website, array $limits, User $actor): void
    {
        $this->update($website, 'app', $limits, 'domain.app_limits_changed', $actor, fn (Domain $locked): array => [
            'from' => NginxRules::app($locked),
            'to' => $limits,
        ]);
    }

    /**
     * Replace the paths another website of the account answers.
     *
     * @param  list<array{path: string, target_id: int}>  $routes
     *
     * @throws ValidationException
     */
    public function updateRoutes(Domain $website, array $routes, User $actor): void
    {
        $this->domains->ensureWebSettingsCanChange($website, 'routes');

        DB::transaction(function () use ($website, $routes, $actor): void {
            $locked = Domain::query()->lockForUpdate()->findOrFail($website->id);
            $describe = fn (DomainRoute $route): string => $route->path.' → '.$route->target->name;
            $current = fn (): array => array_values($locked->routes()->with('target')->orderBy('path')->get()->map($describe)->all());

            $this->ensurePathsAreFree(array_column(NginxRules::staticFolders($locked), 'path'), $routes, 'routes', __('This path comes from a static folder already.'));
            $this->ensurePathsAreFree($this->workerPaths($locked), $routes, 'routes', __('A background process answers this path already.'));

            $previous = $current();

            $locked->routes()->delete();
            $locked->routes()->createMany($routes);

            if ($previous === $current()) {
                return;
            }

            $this->domains->reapplyWebsite($locked, $actor);

            $this->audit->record('domain.routes_changed', $locked, [
                'domain' => $locked->name,
                'routes' => ['from' => $previous, 'to' => $current()],
                'username' => $locked->account->username,
            ], $actor);
        });
    }

    /**
     * What the backup of an account holds of the rules of its websites, by
     * domain; the rules of a website that do not fit are null.
     *
     * @return list<array{domain: string, rules: array<string, mixed>|null}>
     */
    public function backupSettings(User $account): array
    {
        $saved = [];
        $size = 0;

        foreach ($account->domains()->with('routes.target')->orderBy('id')->get() as $website) {
            $rules = [
                ...$website->nginx_rules ?? [],
                ...$website->routes->isEmpty() ? [] : ['routes' => $website->routes->sortBy('path')->values()->map(fn (DomainRoute $route): array => [
                    'path' => $route->path,
                    'target' => $route->target->name,
                ])->all()],
            ];

            if ($rules === []) {
                continue;
            }

            $bytes = strlen((string) json_encode($rules));
            $fits = $size + $bytes <= self::MAX_BACKUP_BYTES;
            $size += $fits ? $bytes : 0;

            $saved[] = ['domain' => $website->name, 'rules' => $fits ? $rules : null];
        }

        return $saved;
    }

    /**
     * Give the websites of an account made again the rules of its backup,
     * before they are set up on the server. All of them are checked like
     * those of the page. Returns what was left out.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        $websites = $account->domains()->where('type', '!=', DomainType::Pointer)->get()->keyBy('name');
        $skipped = [];

        foreach ((array) ($settings['nginx_rules'] ?? []) as $saved) {
            if (! is_array($saved) || ! is_string($saved['domain'] ?? null) || ($website = $websites->get($saved['domain'])) === null) {
                continue;
            }

            $what = __('The Nginx rules of :domain', ['domain' => $website->name]);

            if (! is_array($saved['rules'] ?? null)) {
                $skipped[] = $what.': '.__('They were too large to keep in the backup.');

                continue;
            }

            $rules = $this->checked($website, $saved['rules'], $websites);

            if (is_string($rules)) {
                $skipped[] = $what.': '.$rules;

                continue;
            }

            [$own, $routes] = $rules;

            $website->forceFill(['nginx_rules' => $own])->save();
            $website->routes()->delete();
            $website->routes()->createMany($routes);
        }

        return $skipped;
    }

    /**
     * The rules a backup holds for a website, as they are stored, or what is
     * wrong with them.
     *
     * @param  array<array-key, mixed>  $saved
     * @param  Collection<string, Domain>  $websites
     * @return array{array<string, mixed>|null, list<array{path: string, target_id: int}>}|string
     */
    private function checked(Domain $website, array $saved, Collection $websites): array|string
    {
        $routes = [];

        foreach (is_array($saved['routes'] ?? null) ? $saved['routes'] : [] as $route) {
            $target = is_array($route) && is_string($route['target'] ?? null) ? $websites->get($route['target']) : null;

            // The website it led to did not come back, and says so itself.
            if ($target !== null) {
                $routes[] = ['path' => $route['path'] ?? null, 'target_id' => $target->id];
            }
        }

        $validator = Validator::make([
            'headers' => $saved['headers'] ?? [],
            'static_folders' => $saved['static_folders'] ?? [],
            'routes' => $routes,
            'max_body_mb' => $saved['max_body_mb'] ?? null,
            'timeout' => $saved['timeout'] ?? null,
            'streaming' => $saved['streaming'] ?? false,
        ], [
            ...NginxRules::headerRules(),
            ...NginxRules::staticFolderRules(),
            ...NginxRules::routeRules($website),
            ...NginxRules::appRules(),
        ], NginxRules::messages());

        if ($validator->fails()) {
            return $validator->errors()->first();
        }

        /** @var array{headers: list<Header>, static_folders: list<StaticFolder>, routes: list<array{path: string, target_id: int}>, max_body_mb: int|null, timeout: int|null, streaming: bool} $rules */
        $rules = $validator->validated();

        if (array_intersect(array_column($rules['routes'], 'path'), array_column($rules['static_folders'], 'path')) !== []) {
            return __('Another website answers this path already.');
        }

        return [$this->stored($rules), $rules['routes']];
    }

    /**
     * Change some of the rules in the website's record, and apply them when
     * they are different.
     *
     * @param  array<string, mixed>  $change
     * @param  Closure(Domain): array<string, mixed>  $describe  What changed, for the audit log.
     *
     * @throws ValidationException
     */
    private function update(Domain $website, string $errorKey, array $change, string $action, User $actor, Closure $describe): void
    {
        $this->domains->ensureWebSettingsCanChange($website, $errorKey);

        DB::transaction(function () use ($website, $errorKey, $change, $action, $actor, $describe): void {
            $locked = Domain::query()->lockForUpdate()->findOrFail($website->id);
            $changes = $describe($locked);
            $rules = $this->stored([...$locked->nginx_rules ?? [], ...$change]);

            if ($rules === $this->stored($locked->nginx_rules ?? [])) {
                return;
            }

            $locked->forceFill(['nginx_rules' => $rules])->save();
            $this->domains->reapplyWebsite($locked, $actor);

            $this->audit->record($action, $locked, [
                'domain' => $locked->name,
                $errorKey => $changes,
                'username' => $locked->account->username,
            ], $actor);
        });
    }

    /**
     * The rules as the website's record holds them, always in the same order:
     * only those that are set, and null without any.
     *
     * @param  array<string, mixed>  $rules
     * @return array<string, mixed>|null
     */
    private function stored(array $rules): ?array
    {
        $stored = array_filter([
            'headers' => array_map(fn (array $header): array => [
                'path' => $header['path'],
                'name' => $header['name'],
                'value' => (string) $header['value'],
            ], $rules['headers'] ?? []),
            'static_folders' => array_map(fn (array $folder): array => [
                'path' => $folder['path'],
                'folder' => $folder['folder'],
                'cache_seconds' => (int) $folder['cache_seconds'],
            ], $rules['static_folders'] ?? []),
            'max_body_mb' => isset($rules['max_body_mb']) ? (int) $rules['max_body_mb'] : null,
            'timeout' => isset($rules['timeout']) ? (int) $rules['timeout'] : null,
            'streaming' => (bool) ($rules['streaming'] ?? false),
        ]);

        return $stored === [] ? null : $stored;
    }

    /**
     * The paths the background processes of the website answer, also those
     * that are paused: they answer them again when they are resumed.
     *
     * @return list<string>
     */
    private function workerPaths(Domain $website): array
    {
        return array_values($website->workers()->get()->flatMap(fn (Worker $worker): array => $worker->paths())->all());
    }

    /**
     * Nginx answers a path in one way: from a folder or through another
     * website.
     *
     * @param  array<array-key, string>  $taken
     * @param  list<array{path: string, ...}>  $rules
     *
     * @throws ValidationException
     */
    private function ensurePathsAreFree(array $taken, array $rules, string $key, string $message): void
    {
        foreach ($rules as $index => $rule) {
            if (in_array($rule['path'], $taken, true)) {
                throw ValidationException::withMessages(["{$key}.{$index}.path" => $message]);
            }
        }
    }
}
