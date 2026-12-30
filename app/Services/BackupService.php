<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Enums\DatabaseStatus;
use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\MailboxStatus;
use App\Enums\Role;
use App\Enums\TaskStatus;
use App\Models\CronJob;
use App\Models\Database;
use App\Models\DatabaseUser;
use App\Models\Domain;
use App\Models\Mailbox;
use App\Models\MailForwarder;
use App\Models\PostgresUser;
use App\Models\Task;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\ValidationException;

/**
 * Backups a hosting account makes of itself: a .tar.gz in its own
 * ~/backups (so it counts toward its disk quota) with the files of its
 * home, its mail, the dumps of its MariaDB and PostgreSQL databases, and
 * the panel's settings of the account, from which a restore brings back
 * missing databases, their users and mailboxes with the passwords they
 * had, and the Node.js apps its domains no longer run.
 */
class BackupService
{
    /**
     * The version of the manifest and the settings a backup holds.
     */
    public const FORMAT = 1;

    /**
     * What a backup's file is named after the account's username.
     */
    public const NAME_PATTERN = '[A-Za-z0-9][A-Za-z0-9._-]{0,150}\.tar\.gz';

    /**
     * The tasks during which no other backup or restore of the account may
     * start; a restore of a backup the server keeps is one of them.
     */
    private const TASKS = ['backup.create', 'backup.restore', 'backup.server_restore'];

    public function __construct(
        private TaskDispatcher $tasks,
        private AgentClient $agent,
        private AuditLogger $audit,
        private DatabaseService $databases,
        private MailService $mail,
        private NodeAppService $nodeApps,
        private PythonAppService $pythonApps,
        private WorkerService $workers,
        private PostgresService $postgres,
        private GitDeployService $git,
        private DnssecService $dnssec,
        private DnsBackupService $dnsRecords,
        private NginxRulesService $nginxRules,
        private MailRulesService $mailRules,
        private WebSettingsBackupService $webSettings,
        private FtpService $ftp,
        private SshService $ssh,
        private RedisService $redis,
        private DatabaseToolsService $databaseTools,
    ) {}

    /**
     * The backups in the account's ~/backups, newest first.
     *
     * @return list<array{name: string, size: int, modified: int}>
     *
     * @throws ValidationException
     */
    public function list(User $account): array
    {
        try {
            $listing = $this->agent->call('fs.list', ['username' => $account->username, 'path' => 'backups']);
        } catch (AgentException $exception) {
            if ($exception->reason === 'not_found') {
                return [];
            }

            throw $this->failure($exception);
        }

        $backups = [];

        foreach ((array) ($listing['entries'] ?? []) as $entry) {
            if (is_array($entry) && ($entry['type'] ?? null) === 'file' && preg_match('/^'.self::NAME_PATTERN.'$/', (string) ($entry['name'] ?? '')) === 1) {
                $backups[] = ['name' => (string) $entry['name'], 'size' => (int) ($entry['size'] ?? 0), 'modified' => (int) ($entry['modified'] ?? 0)];
            }
        }

        usort($backups, fn (array $a, array $b): int => $b['modified'] <=> $a['modified']);

        return $backups;
    }

    /**
     * Whether a backup or restore of the account is queued or running.
     */
    public function busy(User $account): bool
    {
        return Task::query()
            ->where('user_id', $account->id)
            ->whereIn('action', self::TASKS)
            ->whereIn('status', [TaskStatus::Queued, TaskStatus::Running])
            ->exists();
    }

    /**
     * Queue a backup of the account with the parts asked for, and return
     * the name its file will have.
     *
     * @throws ValidationException
     */
    public function create(User $account, bool $files, bool $email, bool $databases, User $actor): string
    {
        $this->ensureReady($account);

        if (! $files && ! $email && ! $databases) {
            throw ValidationException::withMessages(['items' => __('Choose what the backup holds.')]);
        }

        $name = $account->username.'-'.now()->format('Y-m-d-His').'.tar.gz';
        $databaseNames = $databases ? $this->activeDatabases($account) : [];
        $postgresNames = $databases ? $this->activePostgresDatabases($account) : [];

        $this->tasks->dispatch('backup.create', [
            'username' => $account->username,
            'name' => $name,
            'files' => $files,
            'email' => $email,
            'databases' => $databaseNames,
            ...self::postgresParam($postgresNames),
            'manifest' => $this->manifest($account, $files, $email, $databaseNames, $postgresNames),
            'settings' => $this->settings($account),
        ], $account, $actor);

        $this->audit->record('backup.created', $account, ['name' => $name, 'files' => $files, 'email' => $email, 'databases' => $databaseNames, ...self::postgresParam($postgresNames)], $actor);

        return $name;
    }

    /**
     * The manifest at the start of a backup: what it holds, of whom. The
     * PostgreSQL databases are a key of their own, so a panel from before
     * they were backed up still reads the backup (and leaves them out).
     *
     * @param  list<string>  $databases
     * @param  list<string>  $postgresDatabases
     * @return array<string, mixed>
     */
    public function manifest(User $account, bool $files, bool $email, array $databases, array $postgresDatabases = []): array
    {
        return [
            'format' => self::FORMAT,
            'panel' => 'RAYXO',
            'username' => $account->username,
            'created_at' => now()->toIso8601String(),
            'files' => $files,
            'email' => $email,
            'databases' => $databases,
            'postgres_databases' => $postgresDatabases,
        ];
    }

    /**
     * The postgres_databases param of a backup task: only when there are
     * any, so an agent from before PostgreSQL was backed up still takes
     * the backups of accounts without them.
     *
     * @param  list<string>  $names
     * @return array{postgres_databases?: list<string>}
     */
    public static function postgresParam(array $names): array
    {
        return $names === [] ? [] : ['postgres_databases' => $names];
    }

    /**
     * The PostgreSQL databases a backup's manifest names that are the
     * account's: <username>_ and lowercase letters, digits and underscores,
     * as PostgreSQL databases are named here. A backup is in the account's
     * home, so nothing in it is trusted.
     *
     * @param  array<mixed>  $manifest
     * @return list<string>
     */
    public static function postgresDatabasesOf(array $manifest, string $username): array
    {
        return array_values(array_unique(array_filter(
            (array) ($manifest['postgres_databases'] ?? []),
            fn (mixed $name): bool => self::isPostgresName($name, $username),
        )));
    }

    /**
     * Whether name is that of a PostgreSQL database or role of the account.
     */
    private static function isPostgresName(mixed $name, string $username): bool
    {
        return is_string($name) && strlen($name) <= 63 && preg_match('/^'.preg_quote($username, '/').'_[a-z0-9_]+$/D', $name) === 1;
    }

    /**
     * What a backup of the account holds, for choosing what to restore.
     *
     * @return array{name: string, created_at: string|null, files: bool, email: bool, databases: list<string>, postgres_databases: list<string>, mailboxes: list<string>, settings: array<string, mixed>}
     *
     * @throws ValidationException
     */
    public function inspect(User $account, string $name): array
    {
        $this->ensureName($name);

        try {
            $meta = $this->agent->call('backup.inspect', ['username' => $account->username, 'name' => $name]);
        } catch (AgentException $exception) {
            throw $this->failure($exception);
        }

        return $this->describe($account->username, $name, $meta);
    }

    /**
     * What the manifest and settings an agent read from backup name say,
     * once they are checked to be a RAYXO backup of the account username.
     *
     * @param  array<string, mixed>  $meta
     * @return array{name: string, created_at: string|null, files: bool, email: bool, databases: list<string>, postgres_databases: list<string>, mailboxes: list<string>, settings: array<string, mixed>}
     *
     * @throws ValidationException
     */
    public function describe(string $username, string $name, array $meta): array
    {
        $manifest = json_decode((string) ($meta['manifest'] ?? ''), true);
        $settings = json_decode((string) ($meta['settings'] ?? ''), true);

        if (! is_array($manifest) || ($manifest['format'] ?? null) !== self::FORMAT || ! is_array($settings)) {
            throw ValidationException::withMessages(['backup' => __('This file is not a RAYXO backup.')]);
        }

        if (($manifest['username'] ?? null) !== $username) {
            throw ValidationException::withMessages(['backup' => __('This backup belongs to another account.')]);
        }

        $databases = array_values(array_filter((array) ($manifest['databases'] ?? []), fn (mixed $database): bool => is_string($database) && str_starts_with($database, $username.'_')));

        return [
            'name' => $name,
            'created_at' => is_string($manifest['created_at'] ?? null) ? $manifest['created_at'] : null,
            'files' => ($manifest['files'] ?? false) === true,
            'email' => ($manifest['email'] ?? false) === true,
            'databases' => $databases,
            'postgres_databases' => self::postgresDatabasesOf($manifest, $username),
            'mailboxes' => array_map(
                fn (array $mailbox): string => $mailbox['local_part'].'@'.$mailbox['domain'],
                $this->mailboxesOf($settings),
            ),
            'settings' => $settings,
        ];
    }

    /**
     * Queue the restore of the parts asked for. Databases, database users
     * and mailboxes the backup holds that the account no longer has come
     * back first, within the package's limits; the data then replaces what
     * is there.
     *
     * @param  list<string>  $databases  Of the MariaDB databases the backup holds.
     * @param  list<string>  $postgresDatabases  Of the PostgreSQL databases the backup holds.
     *
     * @throws ValidationException
     */
    public function restore(User $account, string $name, bool $files, bool $email, array $databases, array $postgresDatabases, User $actor): void
    {
        $this->ensureReady($account);

        $backup = $this->inspect($account, $name);

        DB::transaction(function () use ($account, $name, $files, $email, $databases, $postgresDatabases, $backup, $actor): void {
            [$files, $email, $postgres, $ownerless] = $this->prepareRestore($account, $backup, $files, $email, $databases, $postgresDatabases, $actor);

            self::refuseOwnerless($ownerless);

            if ($files) {
                $this->bringBackApps($account, $backup['settings']);
            }

            $this->tasks->dispatch('backup.restore', [
                'username' => $account->username,
                'name' => $name,
                'files' => $files,
                'email' => $email,
                'databases' => $databases,
                ...$postgres,
                ...$this->defaultPages($account, $files),
            ], $account, $actor);

            $this->audit->record('backup.restored', $account, ['name' => $name, 'files' => $files, 'email' => $email, 'databases' => $databases, ...self::postgresParam($postgresDatabases)], $actor);
        });
    }

    /**
     * Bring back the Node.js and Python apps and the background processes
     * the account does not have anymore, and its Git repositories, with the
     * files of a backup: they need them, so they start once the restore is
     * done.
     *
     * @param  array<string, mixed>  $settings
     */
    public function bringBackApps(User $account, array $settings): void
    {
        $this->nodeApps->bringBack($account, $settings);
        $this->pythonApps->bringBack($account, $settings);
        $this->workers->bringBack($account, $settings);
        $this->git->bringBack($account, $settings);
    }

    /**
     * The websites of the account, for a restore of its files (none when
     * only the mail or the databases come back): the agent deletes the
     * default page it wrote into a website's folder when the files bring
     * the website's own index.php or index.htm there, but no index.html.
     * The page would stay beside them, and be shown instead of an
     * index.htm. Only a file that is the page byte for byte goes.
     *
     * @return array{default_pages?: list<array{domain: string, folder: string}>}
     */
    public function defaultPages(User $account, bool $files): array
    {
        if (! $files) {
            return [];
        }

        $websites = array_values($account->domains()
            ->where('type', '!=', DomainType::Pointer)
            ->where('status', '!=', DomainStatus::Deleting)
            ->orderBy('id')
            ->get()
            ->map(fn (Domain $domain): array => ['domain' => $domain->name, 'folder' => (string) $domain->documentRoot()])
            ->all());

        return $websites === [] ? [] : ['default_pages' => $websites];
    }

    /**
     * Check what is asked of backup (as describe() read it), then bring
     * back the databases, their users and the mailboxes it holds that the
     * account no longer has. Returns whether the files and the mail are
     * restored (only when asked and the backup holds them), the params of
     * the restore task that load the PostgreSQL dumps, and the PostgreSQL
     * databases whose dumps cannot be loaded because no role owns them.
     *
     * @param  array{files: bool, email: bool, databases: list<string>, postgres_databases: list<string>, settings: array<string, mixed>}  $backup
     * @param  list<string>  $databases
     * @param  list<string>  $postgresDatabases
     * @return array{0: bool, 1: bool, 2: array{postgres_databases?: list<string>, postgres_owners?: list<array{name: string, password: string}>}, 3: list<string>}
     *
     * @throws ValidationException
     */
    public function prepareRestore(User $account, array $backup, bool $files, bool $email, array $databases, array $postgresDatabases, User $actor): array
    {
        $files = $files && $backup['files'];
        $email = $email && $backup['email'];

        if ($unknown = array_diff($databases, $backup['databases'])) {
            throw ValidationException::withMessages(['databases' => __('The backup does not hold database :name.', ['name' => implode(', ', $unknown)])]);
        }

        if ($unknown = array_diff($postgresDatabases, $backup['postgres_databases'])) {
            throw ValidationException::withMessages(['postgres_databases' => __('The backup does not hold PostgreSQL database :name.', ['name' => implode(', ', $unknown)])]);
        }

        if (! $files && ! $email && $databases === [] && $postgresDatabases === []) {
            throw ValidationException::withMessages(['items' => __('Choose what to restore.')]);
        }

        $this->bringBackDatabases($account, $databases, $backup['settings'], $actor);
        $ownerless = $this->bringBackPostgres($account, $postgresDatabases, $backup['settings'], $actor);

        if ($email) {
            $this->bringBackMailboxes($account, $backup['settings'], $actor);
        }

        return [$files, $email, $this->postgresRestore($account, array_values(array_diff($postgresDatabases, $ownerless))), $ownerless];
    }

    /**
     * Refuse a restore asked for by hand that has PostgreSQL databases no
     * role owns: their dumps are loaded as the role that owns them.
     *
     * @param  list<string>  $ownerless
     *
     * @throws ValidationException
     */
    public static function refuseOwnerless(array $ownerless): void
    {
        if ($ownerless !== []) {
            throw ValidationException::withMessages(['postgres_databases' => __('PostgreSQL database :name has no role to restore its data with. Give it a role first (create the database again if it was deleted), then restore it.', ['name' => implode(', ', $ownerless)])]);
        }
    }

    /**
     * Delete a backup for good, freeing its space at once.
     *
     * @throws ValidationException
     */
    public function delete(User $account, string $name, User $actor): void
    {
        $this->ensureName($name);

        if ($this->busy($account)) {
            throw ValidationException::withMessages(['backup' => __('Wait until the backup or restore that is running is done.')]);
        }

        try {
            $this->agent->call('backup.delete', ['username' => $account->username, 'name' => $name]);
        } catch (AgentException $exception) {
            throw $this->failure($exception);
        }

        $this->audit->record('backup.deleted', $account, ['name' => $name], $actor);
    }

    /**
     * The panel's settings of the account a backup holds. A restore reads
     * the databases, their users and the mailboxes from it; the rest is
     * there for restoring a whole account later.
     *
     * @return array<string, mixed>
     */
    public function settings(User $account): array
    {
        $mailboxes = Mailbox::query()
            ->with(['mailDomain.domain', 'autoreply', 'filters', 'spamSetting'])
            ->whereHas('mailDomain.domain', fn (Builder $query) => $query->where('user_id', $account->id))
            ->orderBy('id')
            ->get();

        $rules = $this->mailRules->backupSettings($mailboxes);

        $forwarders = MailForwarder::query()
            ->with('mailDomain.domain')
            ->whereHas('mailDomain.domain', fn (Builder $query) => $query->where('user_id', $account->id))
            ->orderBy('id')
            ->get();

        return [
            'format' => self::FORMAT,
            // What a deleted account is made again from.
            'account' => [
                'name' => $account->name,
                'email' => $account->email,
                'password_hash' => $account->getAuthPassword(),
                'package' => $account->package?->name,
                'owner' => $account->owner?->username,
                'cron_email' => $account->cron_email,
                'locale' => $account->locale,
            ],
            'domains' => $account->domains()->with('parent')->orderBy('id')->get()->map(fn (Domain $domain): array => [
                'name' => $domain->name,
                'type' => $domain->type->value,
                'parent' => $domain->parent?->name,
                'pointer_mode' => $domain->pointer_mode?->value,
                'php_version' => $domain->php_version,
                'is_primary' => $domain->is_primary,
                // The folder a domain or subdomain is served from, when it is
                // not its own.
                'document_root' => $domain->document_root,
            ])->all(),
            // The keys of the zones with DNSSEC, so that an account made
            // again still fits the DS records at the registrars.
            'dnssec' => $this->dnssec->backupSettings($account),
            // The records of the zones, so that those the owner added come
            // back, also on another server.
            'dns' => $this->dnsRecords->backupSettings($account),
            // How Nginx answers for each website, as its owner set it. What an
            // administrator added to its configuration is left out on purpose
            // ({@see WebsiteConfigService}).
            'nginx_rules' => $this->nginxRules->backupSettings($account),
            // What the account set for its websites: www, HTTPS, PHP, error
            // pages, protected folders, redirects and so on.
            'web_settings' => $this->webSettings->backupSettings($account),
            'ftp_accounts' => $this->ftp->backupSettings($account),
            'ssh' => $this->ssh->backupSettings($account),
            'redis' => $this->redis->backupSettings($account),
            // Each Node.js app's entry and environment, so a restore runs it
            // again.
            'node_apps' => $this->nodeApps->backupSettings($account),
            // Each Python app's type, app object and environment, so a
            // restore sets it up and runs it again.
            'python_apps' => $this->pythonApps->backupSettings($account),
            // Each background process, so a restore starts it again.
            'workers' => $this->workers->backupSettings($account),
            // Each Git repository with its deploy key's name and webhook, so a
            // restore deploys from it again.
            'git_repositories' => $this->git->backupSettings($account),
            'databases' => $this->activeDatabases($account),
            'database_users' => $account->databaseUsers()->with('databases')->orderBy('name')->get()->map(fn (DatabaseUser $user): array => [
                'name' => $user->name,
                'password_hash' => $user->password_hash,
                'databases' => $user->databases->pluck('name')->sort()->values()->all(),
            ])->all(),
            'database_remote_hosts' => $this->databaseTools->backupSettings($account),
            'postgres_databases' => $this->activePostgresDatabases($account),
            // PostgreSQL keeps only its own verifier of a role's password,
            // so the password itself is kept, as the panel keeps it: a
            // restore makes the role again with it and the apps that use
            // it keep connecting.
            'postgres_users' => $account->postgresUsers()
                ->with('databases')
                ->where('status', '!=', DatabaseStatus::Deleting)
                ->orderBy('name')
                ->get()
                ->map(fn (PostgresUser $user): array => [
                    'name' => $user->name,
                    'password' => $user->password,
                    'databases' => $user->databases->pluck('name')->sort()->values()->all(),
                ])->all(),
            // The domains whose mail is set up, which leave it to another
            // service, and where mail for addresses they do not have goes.
            'mail_domains' => $this->mail->backupSettings($account),
            'mailboxes' => $mailboxes->map(fn (Mailbox $mailbox): array => [
                'domain' => $mailbox->mailDomain->domain->name,
                'local_part' => $mailbox->local_part,
                'password_hash' => $mailbox->password_hash,
                'quota_mb' => $mailbox->quota_mb,
                'daily_send_limit' => $mailbox->daily_send_limit,
                'suspended' => $mailbox->status === MailboxStatus::Suspended,
                'rules' => $rules[$mailbox->id] ?? null,
            ])->all(),
            'forwarders' => $forwarders->map(fn (MailForwarder $forwarder): array => [
                'domain' => $forwarder->mailDomain->domain->name,
                'local_part' => $forwarder->local_part,
                'destinations' => $forwarder->destinationList(),
            ])->all(),
            'cron_jobs' => $account->cronJobs()->orderBy('id')->get()->map(fn (CronJob $job): array => [
                'schedule' => $job->schedule,
                'command' => $job->command,
                'description' => $job->description,
                'enabled' => $job->enabled,
            ])->all(),
        ];
    }

    /**
     * Create the databases that are gone, then the users the backup gave
     * them, with their passwords.
     *
     * @param  list<string>  $names
     * @param  array<string, mixed>  $settings
     *
     * @throws ValidationException
     */
    private function bringBackDatabases(User $account, array $names, array $settings, User $actor): void
    {
        if ($names === []) {
            return;
        }

        $prefix = $account->username.'_';
        $existing = $account->databases()->pluck('name')->all();

        foreach (array_diff($names, $existing) as $name) {
            $this->databases->createDatabase($account, substr($name, strlen($prefix)), $actor);
        }

        $users = $account->databaseUsers()->pluck('name')->all();
        $ids = $account->databases()->whereIn('name', $names)->pluck('id', 'name');

        foreach ((array) ($settings['database_users'] ?? []) as $user) {
            if (! is_array($user) || ! is_string($user['name'] ?? null) || ! str_starts_with($user['name'], $prefix) || in_array($user['name'], $users, true)) {
                continue;
            }

            $access = array_values(array_filter(array_map(fn (mixed $name): ?int => is_string($name) ? $ids[$name] ?? null : null, (array) ($user['databases'] ?? []))));

            if ($access === []) {
                continue;
            }

            $this->databases->restoreUser($account, substr($user['name'], strlen($prefix)), (string) ($user['password_hash'] ?? ''), $access, $actor);
        }
    }

    /**
     * Create the PostgreSQL databases that are gone. A database with no
     * role (one made again, or one whose roles were deleted) gets back the
     * roles the backup gave it: those the account deleted come back with
     * their passwords, those it still has are given it again. Its dump is
     * loaded as the role that owns it, and a PostgreSQL database has one
     * owner, so a database that still has a role keeps its roles as they
     * are: a role brought back would become its owner. Returns the
     * databases that still have no role.
     *
     * @param  list<string>  $names
     * @param  array<string, mixed>  $settings
     * @return list<string>
     *
     * @throws ValidationException
     */
    private function bringBackPostgres(User $account, array $names, array $settings, User $actor): array
    {
        if ($names === []) {
            return [];
        }

        $prefix = $account->username.'_';
        $existing = $account->postgresDatabases()->pluck('name')->all();

        foreach (array_diff($names, $existing) as $name) {
            $this->postgres->createDatabase($account, substr($name, strlen($prefix)), $actor);
        }

        $ownerless = fn (): array => array_values($account->postgresDatabases()
            ->whereIn('name', $names)
            ->whereDoesntHave('users', fn (Builder $query) => $query->where('status', '!=', DatabaseStatus::Deleting))
            ->orderBy('name')
            ->pluck('name')
            ->all());

        $left = $ownerless();

        if ($left === []) {
            return [];
        }

        $ids = $account->postgresDatabases()->whereIn('name', $left)->pluck('id', 'name');
        $roles = $account->postgresUsers()->get()->keyBy('name');

        foreach ($this->postgresUsersOf($settings, $account->username) as $role) {
            $access = $this->idsOf($ids, array_intersect($role['databases'], $left));
            $user = $roles->get($role['name']);

            if ($access === [] || $user?->status === DatabaseStatus::Deleting) {
                continue;
            }

            if ($user === null) {
                $this->postgres->restoreUser($account, substr($role['name'], strlen($prefix)), $role['password'], $access, $actor);

                continue;
            }

            $owned = $user->databases()->where('status', '!=', DatabaseStatus::Deleting)->pluck('postgres_databases.id')->all();
            $this->postgres->updateUser($user, null, array_values(array_unique([...$owned, ...$access])), $actor);
        }

        return $ownerless();
    }

    /**
     * The ids of the databases named, of those in ids (name => id).
     *
     * @param  Collection<string, int>  $ids
     * @param  array<string>  $names
     * @return list<int>
     */
    private function idsOf(Collection $ids, array $names): array
    {
        return array_values(array_filter(array_map(fn (string $name): ?int => $ids[$name] ?? null, array_values($names))));
    }

    /**
     * The well-formed PostgreSQL roles of a backup's settings: named for
     * the account, with a password and the account's databases they owned.
     * restoreUser() checks the password.
     *
     * @param  array<string, mixed>  $settings
     * @return list<array{name: string, password: string, databases: list<string>}>
     */
    private function postgresUsersOf(array $settings, string $username): array
    {
        $users = [];

        foreach ((array) ($settings['postgres_users'] ?? []) as $user) {
            if (! is_array($user) || ! self::isPostgresName($user['name'] ?? null, $username) || ! is_string($user['password'] ?? null)) {
                continue;
            }

            $users[] = [
                'name' => $user['name'],
                'password' => $user['password'],
                'databases' => array_values(array_filter((array) ($user['databases'] ?? []), fn (mixed $name): bool => self::isPostgresName($name, $username))),
            ];
        }

        return $users;
    }

    /**
     * The params of a restore task that load the dumps of the PostgreSQL
     * databases named: the databases, and the roles that own them with
     * their passwords, as each dump is loaded as the role that owns its
     * database. Nothing when there are none, so an agent from before
     * PostgreSQL was restored still takes the task.
     *
     * @param  list<string>  $names
     * @return array{postgres_databases?: list<string>, postgres_owners?: list<array{name: string, password: string}>}
     */
    private function postgresRestore(User $account, array $names): array
    {
        if ($names === []) {
            return [];
        }

        $owners = $account->postgresUsers()
            ->where('status', '!=', DatabaseStatus::Deleting)
            ->whereHas('databases', fn (Builder $query) => $query->whereIn('name', $names))
            ->orderBy('name')
            ->get()
            ->map(fn (PostgresUser $user): array => ['name' => $user->name, 'password' => $user->password])
            ->all();

        return ['postgres_databases' => $names, 'postgres_owners' => array_values($owners)];
    }

    /**
     * Create the mailboxes of the backup that are gone, on domains the
     * account still has.
     *
     * @param  array<string, mixed>  $settings
     *
     * @throws ValidationException
     */
    private function bringBackMailboxes(User $account, array $settings, User $actor): void
    {
        $domains = $account->domains()->pluck('id', 'name');

        foreach ($this->mailboxesOf($settings) as $mailbox) {
            $domainId = $domains[$mailbox['domain']] ?? null;

            $exists = Mailbox::query()
                ->where('local_part', $mailbox['local_part'])
                ->whereHas('mailDomain', fn (Builder $query) => $query->where('domain_id', $domainId))
                ->exists();

            if ($domainId === null || $exists || preg_match('/^[a-z0-9](?:[a-z0-9._+-]{0,62}[a-z0-9])?$/', $mailbox['local_part']) !== 1) {
                continue;
            }

            $made = $this->mail->restoreMailbox($account, $domainId, $mailbox['local_part'], $mailbox['password_hash'], $mailbox['quota_mb'], $actor);
            $this->mailRules->bringBack($made, $mailbox['rules'], $actor);
            $this->mail->restoreMailboxState($made, $mailbox, $actor);
        }
    }

    /**
     * The well-formed mailboxes of a backup's settings.
     *
     * @param  array<string, mixed>  $settings
     * @return list<array{domain: string, local_part: string, password_hash: string, quota_mb: int|null, daily_send_limit: int|null, suspended: bool, rules: array<mixed>}>
     */
    private function mailboxesOf(array $settings): array
    {
        $mailboxes = [];

        foreach ((array) ($settings['mailboxes'] ?? []) as $mailbox) {
            if (is_array($mailbox) && is_string($mailbox['domain'] ?? null) && is_string($mailbox['local_part'] ?? null) && is_string($mailbox['password_hash'] ?? null)) {
                $quota = $mailbox['quota_mb'] ?? null;
                $sendLimit = $mailbox['daily_send_limit'] ?? null;
                $mailboxes[] = [
                    'domain' => $mailbox['domain'],
                    'local_part' => $mailbox['local_part'],
                    'password_hash' => $mailbox['password_hash'],
                    'quota_mb' => is_int($quota) && $quota > 0 ? $quota : null,
                    'daily_send_limit' => is_int($sendLimit) && $sendLimit > 0 ? $sendLimit : null,
                    'suspended' => ($mailbox['suspended'] ?? false) === true,
                    'rules' => is_array($mailbox['rules'] ?? null) ? $mailbox['rules'] : [],
                ];
            }
        }

        return $mailboxes;
    }

    /**
     * The databases of the account a backup dumps.
     *
     * @return list<string>
     */
    public function activeDatabases(User $account): array
    {
        $names = [];

        foreach ($account->databases()->where('status', DatabaseStatus::Active)->orderBy('name')->get() as $database) {
            $names[] = $database->name;
        }

        return $names;
    }

    /**
     * The PostgreSQL databases of the account a backup dumps.
     *
     * @return list<string>
     */
    public function activePostgresDatabases(User $account): array
    {
        return array_values($account->postgresDatabases()->where('status', DatabaseStatus::Active)->orderBy('name')->pluck('name')->all());
    }

    /**
     * Refuse unless the account is an active hosting account with no other
     * backup or restore going.
     *
     * @throws ValidationException
     */
    public function ensureReady(User $account): void
    {
        if (! $account->hasRole(Role::User) || $account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages(['backup' => __('Backups can only be made and restored while the account is active.')]);
        }

        if ($this->busy($account)) {
            throw ValidationException::withMessages(['backup' => __('Wait until the backup or restore that is running is done.')]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureName(string $name): void
    {
        if (preg_match('/^'.self::NAME_PATTERN.'$/', $name) !== 1) {
            throw ValidationException::withMessages(['backup' => __('This file is not a RAYXO backup.')]);
        }
    }

    private function failure(AgentException $exception): ValidationException
    {
        if ($exception->reason === null) {
            report($exception);
        }

        return ValidationException::withMessages(['backup' => FileManagerService::reasonMessage($exception->reason)]);
    }
}
