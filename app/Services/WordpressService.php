<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\Role;
use App\Enums\WordpressAutoUpdate;
use App\Enums\WordpressSiteStatus;
use App\Listeners\ApplyWordpressTaskResult;
use App\Models\Domain;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use Illuminate\Support\Arr;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

/**
 * Installs WordPress in the websites of hosting accounts and looks after the
 * sites: their updates, admin passwords, maintenance mode and removal. The
 * panel record changes right away and the work is queued for the agent,
 * which runs WP-CLI as the account, with the PHP version of the site's
 * domain; {@see ApplyWordpressTaskResult} applies what it reports.
 *
 * Each site holds the task now working on it, so one change at a time runs
 * on a site and the page can tell when it is done.
 */
class WordpressService
{
    /**
     * The languages WordPress is installed in, by the panel's language.
     *
     * @var array<string, string>
     */
    public const LOCALES = ['id' => 'id_ID', 'en' => 'en_US'];

    /** A folder inside a website a site may live in: at most two names. */
    public const PATH_PATTERN = '/^([A-Za-z0-9][A-Za-z0-9._-]{0,99}(\/[A-Za-z0-9][A-Za-z0-9._-]{0,99})?)?$/D';

    /** The first label of a staging copy's subdomain. */
    public const STAGING_LABEL = 'staging';

    /** The most folders of other sites and websites a copy leaves out. */
    private const MAX_FOREIGN_FOLDERS = 100;

    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private DatabaseService $databases,
        private DomainService $domains,
        private WebSettingsService $webSettings,
        private BackupService $backups,
    ) {}

    /**
     * Install WordPress in a folder of one of the account's websites: a new
     * database and user for it first (within the package's database limit),
     * then the agent downloads WordPress, writes its wp-config.php and sets
     * it up with the given title and admin.
     *
     * @param  array{path?: string|null, title: string, admin_user: string, admin_email: string, admin_password: string, language: string, version?: string|null}  $input
     *
     * @throws ValidationException
     */
    public function install(User $account, Domain $domain, array $input, User $actor): WordpressSite
    {
        $this->ensureAccountIsActive($account, 'domain_id');
        $this->ensureDomainCanHostASite($account, $domain);

        $path = trim((string) ($input['path'] ?? ''), '/');

        if ($domain->wordpressSites()->where('path', $path)->exists()) {
            throw ValidationException::withMessages([
                'path' => __('WordPress is already in this folder.'),
            ]);
        }

        $name = $this->freeDatabaseName($account);
        $databasePassword = Str::random(32);

        return DB::transaction(function () use ($account, $domain, $input, $actor, $path, $name, $databasePassword): WordpressSite {
            try {
                $database = $this->databases->createDatabase($account, $name, $actor, ['name' => $name, 'password' => $databasePassword]);
            } catch (ValidationException $exception) {
                throw ValidationException::withMessages(['database' => Arr::flatten($exception->errors())]);
            }

            $databaseUser = $account->databaseUsers()->where('name', $database->name)->firstOrFail();

            $site = new WordpressSite(['path' => $path]);
            $site->forceFill([
                'user_id' => $account->id,
                'domain_id' => $domain->id,
                'database_id' => $database->id,
                'database_user_id' => $databaseUser->id,
                'status' => WordpressSiteStatus::Installing,
            ])->save();
            $site->setRelation('domain', $domain);

            $task = $this->tasks->dispatch('wordpress.install', [
                ...$this->siteParams($site, $account),
                'url' => $site->url(),
                'title' => $input['title'],
                'admin_user' => $input['admin_user'],
                'admin_email' => $input['admin_email'],
                'admin_password' => $input['admin_password'],
                'locale' => self::LOCALES[$input['language']] ?? self::LOCALES['en'],
                'version' => (string) ($input['version'] ?? ''),
                'db_name' => $database->name,
                'db_user' => $databaseUser->name,
                'db_password' => $databasePassword,
                'table_prefix' => 'wp_'.Str::lower(Str::random(4)).'_',
            ], $account, $actor);

            $site->forceFill(['task_id' => $task->id])->save();

            $this->audit->record('wordpress.installed', $site, [
                'domain' => $domain->name,
                'path' => $path,
                'database' => $database->name,
                'admin_user' => $input['admin_user'],
            ], $actor);

            return $site;
        });
    }

    /**
     * Have the agent look for WordPress sites in the account's websites; the
     * ones the panel does not know yet are added when it reports back.
     *
     * @throws ValidationException
     */
    public function scan(User $account, User $actor): Task
    {
        $this->ensureAccountIsActive($account, 'scan');

        return $this->tasks->dispatch('wordpress.scan', [
            'username' => $account->username,
            'roots' => $this->websiteFolders($account)->keys()->values()->all(),
        ], $account, $actor);
    }

    /**
     * Add the sites a scan found that the panel does not know yet, and have
     * the agent read each of them. A site's database is linked when its
     * wp-config.php names one of the account's databases.
     *
     * @param  list<mixed>  $found
     */
    public function registerFound(User $account, array $found): int
    {
        if ($account->status !== AccountStatus::Active) {
            return 0;
        }

        $folders = $this->websiteFolders($account);
        $added = 0;

        foreach ($found as $item) {
            $root = is_array($item) ? ($item['root'] ?? null) : null;
            $path = is_array($item) ? ($item['path'] ?? '') : null;

            if (! is_string($root) || ! is_string($path) || ! $folders->has($root) || preg_match(self::PATH_PATTERN, $path) !== 1) {
                continue;
            }

            $domain = $folders->get($root);

            if ($domain->wordpressSites()->where('path', $path)->exists()) {
                continue;
            }

            $databaseName = $item['db_name'] ?? null;
            $database = is_string($databaseName) ? $account->databases()->where('name', $databaseName)->first() : null;
            $version = $item['version'] ?? null;

            $site = new WordpressSite(['path' => $path]);
            $site->forceFill([
                'user_id' => $account->id,
                'domain_id' => $domain->id,
                'database_id' => $database?->id,
                'status' => WordpressSiteStatus::Active,
                'version' => is_string($version) && $version !== '' ? Str::limit($version, 40, '') : null,
            ])->save();
            $site->setRelation('domain', $domain);

            $this->dispatchOnSite($site, $account, 'wordpress.info', [], null);
            $added++;
        }

        return $added;
    }

    /**
     * Have the agent read the site again: its version, plugins, themes,
     * admins and the updates on offer.
     *
     * @throws ValidationException
     */
    public function refresh(WordpressSite $site, ?User $actor): void
    {
        $this->ensureSiteIsReady($site);

        $this->dispatchOnSite($site, $site->account, 'wordpress.info', [], $actor);
    }

    /**
     * Update the WordPress core and all or some of the site's plugins and
     * themes.
     *
     * @param  array{core?: bool, all_plugins?: bool, plugins?: list<string>, all_themes?: bool, themes?: list<string>}  $what
     *
     * @throws ValidationException
     */
    public function update(WordpressSite $site, array $what, User $actor): void
    {
        $this->ensureSiteIsReady($site);

        $params = [
            'core' => (bool) ($what['core'] ?? false),
            'all_plugins' => (bool) ($what['all_plugins'] ?? false),
            'plugins' => $what['plugins'] ?? [],
            'all_themes' => (bool) ($what['all_themes'] ?? false),
            'themes' => $what['themes'] ?? [],
        ];

        DB::transaction(function () use ($site, $params, $actor): void {
            $this->dispatchOnSite($site, $site->account, 'wordpress.update', $params, $actor);

            $this->audit->record('wordpress.updated', $site, [
                'site' => $site->url(),
                'core' => $params['core'],
                'plugins' => $params['all_plugins'] ? ['*'] : $params['plugins'],
                'themes' => $params['all_themes'] ? ['*'] : $params['themes'],
            ], $actor);
        });
    }

    /**
     * Give one of the site's WordPress users a new password.
     *
     * @throws ValidationException
     */
    public function resetPassword(WordpressSite $site, string $login, string $password, User $actor): void
    {
        $this->ensureSiteIsReady($site);

        DB::transaction(function () use ($site, $login, $password, $actor): void {
            $this->dispatchOnSite($site, $site->account, 'wordpress.reset_password', ['login' => $login, 'password' => $password], $actor);

            $this->audit->record('wordpress.password_reset', $site, ['site' => $site->url(), 'login' => $login], $actor);
        });
    }

    /**
     * Turn the site's maintenance mode on or off.
     *
     * @throws ValidationException
     */
    public function setMaintenance(WordpressSite $site, bool $on, User $actor): void
    {
        $this->ensureSiteIsReady($site);

        DB::transaction(function () use ($site, $on, $actor): void {
            $this->dispatchOnSite($site, $site->account, 'wordpress.maintenance', ['enabled' => $on], $actor);

            $this->audit->record('wordpress.maintenance_changed', $site, ['site' => $site->url(), 'maintenance' => $on], $actor);
        });
    }

    /**
     * Remove the site's WordPress files (other files in its folder stay),
     * and, when asked, its database and database user too. A staging copy
     * goes whole: its website folder, its database and user, and the
     * subdomain made for it. A site with a staging copy goes only after the
     * copy. The record goes once the agent reports success.
     *
     * @throws ValidationException
     */
    public function delete(WordpressSite $site, bool $withDatabase, User $actor): void
    {
        if ($site->isBusy() || ! in_array($site->status, [WordpressSiteStatus::Active, WordpressSiteStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'site' => __('Wait until the current task on this site has finished.'),
            ]);
        }

        if ($site->staging()->exists()) {
            throw ValidationException::withMessages([
                'site' => __('Delete the staging copy of this site first.'),
            ]);
        }

        $account = $site->account;
        $this->ensureAccountIsActive($account, 'site');

        $staging = $site->isStaging();
        $withDatabase = $withDatabase || $staging;
        $domain = $site->domain;

        // The subdomain a staging copy was made in goes with it, unless
        // something else lives there too by now.
        $removeDomain = $staging
            && $domain->type === DomainType::Subdomain
            && ! $domain->wordpressSites()->whereKeyNot($site->id)->exists()
            && ! $domain->appInstallation()->exists();

        DB::transaction(function () use ($site, $account, $withDatabase, $domain, $removeDomain, $actor): void {
            $site->forceFill(['status' => WordpressSiteStatus::Deleting])->save();

            $this->dispatchOnSite($site, $account, 'wordpress.delete', $removeDomain && $domain->document_root === null
                ? ['remove_folder' => 'domains/'.$domain->name]
                : [], $actor);

            $database = $withDatabase ? $site->database : null;
            $databaseUser = $withDatabase ? $site->databaseUser : null;

            if ($database !== null && $database->status->isSettled()) {
                $this->databases->deleteDatabase($database, $actor);
            }

            if ($databaseUser !== null && $databaseUser->status->isSettled()) {
                $this->databases->deleteUser($databaseUser, $actor);
            }

            if ($removeDomain) {
                try {
                    $this->domains->delete($domain, $actor);
                } catch (ValidationException $exception) {
                    throw ValidationException::withMessages(['site' => Arr::flatten($exception->errors())]);
                }
            }

            $this->audit->record('wordpress.deleted', $site, [
                'site' => $site->url(),
                'database' => $database?->name,
            ], $actor);
        });
    }

    /**
     * Make a staging copy of the site to try changes on: a subdomain of its
     * own (within the package's subdomain limit), staging.<domain>, with a
     * database and user of its own (within the database limit). The agent
     * copies the site's files and database there and changes the copy's
     * addresses; the copy asks search engines to stay away and, with a
     * login, opens only for those who know it. Folders inside the site's
     * folder that belong to other sites or websites are left out.
     *
     * @param  array{username: string, password: string}|null  $login
     *
     * @throws ValidationException
     */
    public function createStaging(WordpressSite $site, ?array $login, User $actor): WordpressSite
    {
        $this->ensureSiteIsReady($site);

        $message = match (true) {
            $site->isStaging() => __('This site is a staging copy itself.'),
            $site->staging()->exists() => __('This site has a staging copy already.'),
            $site->database === null => __('The panel does not know the database of this site, so it cannot copy it.'),
            default => null,
        };

        if ($message !== null) {
            throw ValidationException::withMessages(['site' => $message]);
        }

        $account = $site->account;
        $sourceDatabase = $site->database;
        [$parent, $label] = $this->stagingName($site);
        $exclude = $this->foreignFolders($site);
        $name = $this->freeDatabaseName($account);
        $databasePassword = Str::random(32);

        return DB::transaction(function () use ($site, $login, $actor, $account, $sourceDatabase, $parent, $label, $exclude, $name, $databasePassword): WordpressSite {
            try {
                $subdomain = $this->domains->createSubdomain($parent, $label, $actor, $site->domain->php_version);
                $database = $this->databases->createDatabase($account, $name, $actor, ['name' => $name, 'password' => $databasePassword]);
            } catch (ValidationException $exception) {
                throw ValidationException::withMessages(['site' => Arr::flatten($exception->errors())]);
            }

            $this->domains->useWildcardCertificate($subdomain, $actor);

            if ($login !== null) {
                $directory = $this->webSettings->protectDirectory($subdomain, '/', 'Staging', $actor);
                $this->webSettings->addLogin($directory, $login['username'], $login['password'], $actor);
            }

            $databaseUser = $account->databaseUsers()->where('name', $database->name)->firstOrFail();

            $staging = new WordpressSite(['path' => $site->path]);
            $staging->forceFill([
                'user_id' => $account->id,
                'domain_id' => $subdomain->id,
                'database_id' => $database->id,
                'database_user_id' => $databaseUser->id,
                'staging_of_id' => $site->id,
                'status' => WordpressSiteStatus::Installing,
            ])->save();
            $staging->setRelation('domain', $subdomain);

            $task = $this->tasks->dispatch('wordpress.clone', [
                ...$this->siteParams($staging, $account),
                'source' => $this->folderParams($site),
                'url' => $staging->url(),
                'source_database' => $sourceDatabase->name,
                'database' => $database->name,
                'database_user' => $databaseUser->name,
                'database_password' => $databasePassword,
                'exclude' => $exclude,
            ], $account, $actor);

            $staging->forceFill(['task_id' => $task->id])->save();

            $this->audit->record('wordpress.staging_created', $staging, [
                'site' => $site->url(),
                'staging' => $staging->url(),
                'database' => $database->name,
                'login' => $login['username'] ?? null,
            ], $actor);

            return $staging;
        });
    }

    /**
     * Make the live site what its staging copy is: the agent first backs
     * the live site (its folder and database) up to ~/backups, as a backup
     * the Backups page restores, then the copy's database and files replace
     * the live site's, with the copy's addresses changed back. The live
     * site's wp-config.php and the folders of other sites and websites in
     * its folder stay. Returns the snapshot's name.
     *
     * @throws ValidationException
     */
    public function pushStaging(WordpressSite $staging, User $actor): string
    {
        $live = $staging->stagingOf;

        if ($live === null) {
            throw ValidationException::withMessages([
                'site' => __('This site is not a staging copy.'),
            ]);
        }

        $this->ensureSiteIsReady($staging);
        $this->ensureSiteIsReady($live);

        if ($staging->database === null || $live->database === null) {
            throw ValidationException::withMessages([
                'site' => __('The panel does not know the database of this site, so it cannot copy it.'),
            ]);
        }

        $account = $live->account;
        $exclude = $this->foreignFolders($live);
        $snapshot = $this->snapshotName($live);

        DB::transaction(function () use ($staging, $live, $account, $exclude, $snapshot, $actor): void {
            $task = $this->dispatchOnSite($staging, $account, 'wordpress.push', [
                'live' => $this->folderParams($live),
                'database' => $staging->database->name,
                'live_database' => $live->database->name,
                'exclude' => $exclude,
                'snapshot' => [
                    'name' => $snapshot,
                    'manifest' => $this->backups->manifest($account, true, false, [$live->database->name]),
                    'settings' => $this->backups->settings($account),
                ],
            ], $actor);

            // The live site is busy too until the push is done.
            $live->forceFill(['task_id' => $task->id])->save();
            $live->setRelation('task', $task);

            $this->audit->record('wordpress.staging_pushed', $live, [
                'site' => $live->url(),
                'staging' => $staging->url(),
                'snapshot' => $snapshot,
            ], $actor);
        });

        return $snapshot;
    }

    /**
     * Choose what the scheduler updates on the site at night.
     *
     * @throws ValidationException
     */
    public function setAutoUpdate(WordpressSite $site, WordpressAutoUpdate $mode, User $actor): void
    {
        $this->ensureAccountIsActive($site->account, 'auto_update');

        if ($site->auto_update === $mode) {
            return;
        }

        DB::transaction(function () use ($site, $mode, $actor): void {
            $previous = $site->auto_update;
            $site->forceFill(['auto_update' => $mode])->save();

            $this->audit->record('wordpress.auto_update_changed', $site, [
                'site' => $site->url(),
                'auto_update' => ['from' => $previous->value, 'to' => $mode->value],
            ], $actor);
        });
    }

    /**
     * Queue the nightly update of every ready site of an active account that
     * asked for one: minor core releases, or the core, plugins and themes.
     * A failure is told to the account (see ApplyWordpressTaskResult); a
     * site busy with another task waits for the next night.
     */
    public function autoUpdateAll(): int
    {
        $queued = 0;

        WordpressSite::query()
            ->where('status', WordpressSiteStatus::Active)
            ->where('auto_update', '!=', WordpressAutoUpdate::Off)
            ->whereHas('account', fn ($query) => $query->where('status', AccountStatus::Active))
            ->with(['account', 'domain', 'task'])
            ->orderBy('id')
            ->each(function (WordpressSite $site) use (&$queued): void {
                if ($site->isBusy()) {
                    return;
                }

                $all = $site->auto_update === WordpressAutoUpdate::All;

                $this->dispatchOnSite($site, $site->account, 'wordpress.update', [
                    'core' => true,
                    'core_minor' => ! $all,
                    'all_plugins' => $all,
                    'plugins' => [],
                    'all_themes' => $all,
                    'themes' => [],
                ], null);
                $queued++;
            });

        return $queued;
    }

    /**
     * Queue a fresh read of every ready site of an active account, for the
     * daily check of updates.
     */
    public function checkAll(): int
    {
        $queued = 0;

        WordpressSite::query()
            ->where('status', WordpressSiteStatus::Active)
            ->whereHas('account', fn ($query) => $query->where('status', AccountStatus::Active))
            ->with(['account', 'domain', 'task'])
            ->orderBy('id')
            ->each(function (WordpressSite $site) use (&$queued): void {
                if (! $site->isBusy()) {
                    $this->dispatchOnSite($site, $site->account, 'wordpress.info', [], null);
                    $queued++;
                }
            });

        return $queued;
    }

    /**
     * The account's websites a WordPress site can live in, by their folder
     * relative to the home: active domains and subdomains that run PHP, not
     * a Node.js or Python app.
     *
     * @return Collection<string, Domain>
     */
    public function websiteFolders(User $account): Collection
    {
        return $account->domains()
            ->where('type', '!=', DomainType::Pointer)
            ->where('status', DomainStatus::Active)
            ->whereDoesntHave('nodeApp')
            ->whereDoesntHave('pythonApp')
            ->whereDoesntHave('appInstallation')
            ->orderBy('name')
            ->get()
            ->filter(fn (Domain $domain): bool => $domain->documentRoot() !== null)
            ->keyBy(fn (Domain $domain): string => (string) $domain->documentRoot());
    }

    /**
     * Queue action on the site with its params, and remember the task as the
     * one working on it. The site's last error stays until a task succeeds,
     * so the account still sees why its last change failed.
     *
     * @param  array<string, mixed>  $params
     */
    private function dispatchOnSite(WordpressSite $site, User $account, string $action, array $params, ?User $actor): Task
    {
        $task = $this->tasks->dispatch($action, [...$this->siteParams($site, $account), ...$params], $account, $actor);

        $site->forceFill(['task_id' => $task->id])->save();
        $site->setRelation('task', $task);

        return $task;
    }

    /**
     * What names the site to the agent.
     *
     * @return array{username: string, root: string, path: string, php_version: string}
     */
    private function siteParams(WordpressSite $site, User $account): array
    {
        $domain = $site->domain;

        return [
            'username' => $account->username,
            'root' => (string) $domain->documentRoot(),
            'path' => $site->path,
            'php_version' => (string) ($domain->php_version ?? config('hosting.default_php_version')),
        ];
    }

    /**
     * What names the site's folder to the agent when another site of the
     * account is the one named: a staging copy's source, a push's live site.
     *
     * @return array{root: string, path: string, php_version: string}
     */
    private function folderParams(WordpressSite $site): array
    {
        $params = $this->siteParams($site, $site->account);

        return ['root' => $params['root'], 'path' => $params['path'], 'php_version' => $params['php_version']];
    }

    /**
     * The folders inside the site's folder that belong to something else,
     * relative to it: other WordPress sites of the account, and the website
     * folders of its other domains (an addon domain moved over from cPanel,
     * say). A staging copy leaves them out, and pushing it leaves them
     * alone.
     *
     * @return list<string>
     *
     * @throws ValidationException
     */
    private function foreignFolders(WordpressSite $site): array
    {
        $prefix = $site->folder().'/';
        $account = $site->account;

        $folders = $account->wordpressSites()->with('domain')->whereKeyNot($site->id)->get()->toBase()
            ->map(fn (WordpressSite $other): string => $other->folder())
            ->merge($account->domains()->where('type', '!=', DomainType::Pointer)->get()->toBase()
                ->map(fn (Domain $domain): string => (string) $domain->documentRoot()))
            ->filter(fn (string $folder): bool => str_starts_with($folder, $prefix))
            ->map(fn (string $folder): string => substr($folder, strlen($prefix)))
            ->unique()
            ->sort()
            ->values();

        if ($folders->count() > self::MAX_FOREIGN_FOLDERS) {
            throw ValidationException::withMessages([
                'site' => __('The folder of this site holds too many other sites and websites to copy it.'),
            ]);
        }

        return array_values($folders->all());
    }

    /**
     * The subdomain a staging copy of the site is made in, as its domain and
     * label: staging.<domain> for a site at the top of a domain; for a site
     * in a subdomain or a folder, staging-<subdomain>-<folder>.<domain>, so
     * each site's copy has a subdomain of its own.
     *
     * @return array{0: Domain, 1: string}
     *
     * @throws ValidationException
     */
    private function stagingName(WordpressSite $site): array
    {
        $domain = $site->domain;
        $parent = $domain->type === DomainType::Subdomain ? $domain->parent : $domain;

        if ($parent === null || $parent->type !== DomainType::Domain) {
            throw ValidationException::withMessages([
                'site' => __('A staging copy can only be made of a site on a domain or a subdomain.'),
            ]);
        }

        $words = array_filter([
            $domain->is($parent) ? '' : Str::before($domain->name, '.'.$parent->name),
            $site->path,
        ]);

        $label = trim((string) preg_replace('/[^a-z0-9]+/', '-', Str::lower(implode('-', [self::STAGING_LABEL, ...$words]))), '-');

        if (strlen($label) > 63) {
            throw ValidationException::withMessages([
                'site' => __('The name of the staging copy would be too long; move the site to a shorter folder first.'),
            ]);
        }

        return [$parent, $label];
    }

    /**
     * The name the snapshot of the site a push takes first gets in the
     * account's ~/backups: wordpress-<domain>[-<folder>]-<time>.tar.gz.
     */
    private function snapshotName(WordpressSite $site): string
    {
        $base = Str::limit(implode('-', array_filter(['wordpress', $site->domain->name, str_replace('/', '-', $site->path)])), 120, '');

        return $base.'-'.now()->format('Y-m-d-His').'.tar.gz';
    }

    /**
     * The first free name for a site's database and user: wp1, wp2, and on.
     */
    private function freeDatabaseName(User $account): string
    {
        return $this->databases->freeName($account, 'wp');
    }

    /**
     * @throws ValidationException
     */
    private function ensureDomainCanHostASite(User $account, Domain $domain): void
    {
        $message = match (true) {
            $domain->user_id !== $account->id => __('This domain is not part of the account.'),
            $domain->type === DomainType::Pointer => __('A pointer has no website folder of its own; install WordPress on its domain.'),
            $domain->status !== DomainStatus::Active => __('This domain is still being set up or is already being deleted.'),
            $domain->nodeApp()->exists() => __('This domain runs a Node.js app; turn the app off before installing WordPress.'),
            $domain->pythonApp()->exists() => __('This domain runs a Python app; turn the app off before installing WordPress.'),
            $domain->appInstallation()->exists() => __('This domain serves an app; delete the app before installing WordPress.'),
            ! $domain->php_enabled => __('Turn PHP on for this domain before installing WordPress.'),
            default => null,
        };

        if ($message !== null) {
            throw ValidationException::withMessages(['domain_id' => $message]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureSiteIsReady(WordpressSite $site): void
    {
        $this->ensureAccountIsActive($site->account, 'site');

        if ($site->isBusy()) {
            throw ValidationException::withMessages([
                'site' => __('Wait until the current task on this site has finished.'),
            ]);
        }

        if ($site->status !== WordpressSiteStatus::Active) {
            throw ValidationException::withMessages([
                'site' => __('This site is not ready yet.'),
            ]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureAccountIsActive(User $account, string $errorKey): void
    {
        if (! $account->hasRole(Role::User) || $account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages([
                $errorKey => __('WordPress can only be changed while the account is active.'),
            ]);
        }
    }
}
