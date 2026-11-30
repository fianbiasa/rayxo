<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\Role;
use App\Jobs\ImportAccount;
use App\Models\AccountImport;
use App\Models\Domain;
use App\Models\Package;
use App\Models\ServerBackup;
use App\Models\User;
use App\Rules\ValidUsername;
use App\Support\ForeignBackup;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Number;
use Illuminate\Validation\ValidationException;

/**
 * Hosting accounts imported from cPanel or DirectAdmin. The administrator
 * makes a backup of the account there (pkgacct or a full backup in cPanel,
 * Admin Backup in DirectAdmin) and copies it into the backups folder here.
 * A job then has the agent read it, turns what it holds into a RAYXO
 * backup (see ForeignBackup), and makes the account again from that, as
 * from any backup of a deleted account.
 */
class AccountImportService
{
    /**
     * How long the agent may read or write one backup.
     */
    public const SECONDS = 6 * 3600;

    public function __construct(
        private AgentClient $agent,
        private ServerBackupService $backups,
        private AccountRestoreService $restores,
        private PhpVersionService $phpVersions,
        private AuditLogger $audit,
    ) {}

    /**
     * The files in the backups folder that are not backups the panel
     * knows: those copied there by hand, backups of other panels among them. The
     * newest first.
     *
     * @return list<array{name: string, size: int, modified: int}>
     *
     * @throws ValidationException
     */
    public function files(): array
    {
        try {
            $listed = (array) ($this->agent->call('backup.server_list', [], 60)['backups'] ?? []);
        } catch (AgentException $exception) {
            throw ValidationException::withMessages(['file' => $this->backups->reason($exception)]);
        }

        $files = [];

        foreach ($listed as $file) {
            if (is_array($file) && is_string($file['name'] ?? null)) {
                $files[] = ['name' => $file['name'], 'size' => (int) ($file['size'] ?? 0), 'modified' => (int) ($file['modified'] ?? 0)];
            }
        }

        $known = ServerBackup::query()->whereIn('name', array_column($files, 'name'))->pluck('name')->all();
        $files = array_values(array_filter($files, fn (array $file): bool => ! in_array($file['name'], $known, true)));
        usort($files, fn (array $a, array $b): int => $b['modified'] <=> $a['modified']);

        return $files;
    }

    /**
     * Queue the import of a backup of another panel in the folder. Without
     * a username the account keeps the one it had there, and without an
     * email address its contact address there. php_versions names the PHP
     * version behind each PHP option of a DirectAdmin server.
     *
     * @param  array{file: string, username?: string|null, email?: string|null, password: string, package_id?: int|null, php_versions?: array<int|string, string>|null}  $data
     *
     * @throws ValidationException
     */
    public function start(array $data, User $actor): AccountImport
    {
        if (! in_array($data['file'], array_column($this->files(), 'name'), true)) {
            throw ValidationException::withMessages(['file' => __('This file is not in the backups folder.')]);
        }

        $going = AccountImport::query()->where('file', $data['file'])->whereIn('status', [AccountImport::STATUS_QUEUED, AccountImport::STATUS_READING, AccountImport::STATUS_CONVERTING])->exists();

        if ($going) {
            throw ValidationException::withMessages(['file' => __('This file is being imported already.')]);
        }

        $import = new AccountImport;
        $import->forceFill([
            'actor_id' => $actor->id,
            'file' => $data['file'],
            'username' => ($data['username'] ?? null) ?: null,
            'email' => ($data['email'] ?? null) ?: null,
            'password_hash' => Hash::make($data['password']),
            'package_id' => $data['package_id'] ?? null,
            'php_versions' => ($data['php_versions'] ?? null) ?: null,
            'status' => AccountImport::STATUS_QUEUED,
        ])->save();

        $this->audit->record('backup.import_started', null, ['file' => $import->file, 'username' => $import->username], $actor);

        ImportAccount::dispatch($import);

        return $import;
    }

    /**
     * Import one account: the job queued by start().
     */
    public function run(AccountImport $import): void
    {
        $import->refresh();

        if ($import->status !== AccountImport::STATUS_QUEUED || $import->password_hash === null) {
            return;
        }

        $actor = User::query()->find($import->actor_id) ?? User::query()->where('role', 'admin')->orderBy('id')->first();

        try {
            if ($actor === null) {
                throw ValidationException::withMessages(['import' => __('No administrator is left to import the account for.')]);
            }

            $this->step($import, AccountImport::STATUS_READING);
            $backup = ForeignBackup::read($this->call('backup.import_inspect', ['name' => $import->file]));
            $username = $import->username ?? $backup->user;
            // Record the resolved username so account creation refuses it while
            // this import is still running (it may be the backup's, not the one
            // the administrator typed).
            $import->forceFill(['username' => $username, 'source' => $backup->kind(), 'source_user' => $backup->user])->save();

            $this->ensureFree($username, $import->email ?? $backup->contactEmail());
            $plan = $backup->plan($username, $this->phpVersions->available(), $import->php_versions ?? []);
            $this->ensureDomainFree($plan['settings']['domains'][0]['name']);

            // A package too small for the account is refused before hours of
            // converting, and a restore that would run out of quota halfway.
            $package = $import->package_id === null ? null : Package::query()->find($import->package_id);
            $this->ensureFits($package, $plan['disk'], null);
            $notes = [...$plan['notes'], ...$this->usageNotes($backup, $package)];

            $this->step($import, AccountImport::STATUS_CONVERTING);
            $name = $username.'-'.now()->format('Y-m-d-His').'-'.$backup->kind().'.tar.gz';
            $converted = $this->call('backup.import_convert', [
                'kind' => $backup->kind(),
                'source' => $import->file,
                'name' => $name,
                'top' => $backup->top,
                'manifest' => $plan['manifest'],
                'settings' => $plan['settings'],
                'databases' => $plan['databases'],
                'rules' => $plan['rules'],
            ]);

            $this->ensureAccountedFor($backup, $converted, $name);

            $server = $this->backups->register($name, (int) ($converted['size'] ?? 0), $converted, $actor);
            $notes = [...$notes, ...$backup->conversionNotes($converted, $plan['website_folders'])];
            $import->forceFill(['server_backup_id' => $server->id, 'notes' => $notes])->save();

            if (array_key_exists('read', $converted)) {
                $files = (int) ($converted['entries'] ?? 0) + (int) ($converted['created'] ?? 0) + count($plan['databases']);
                $this->ensureFits($package, (int) ($converted['disk'] ?? 0) + $backup->dumpBytes(array_column($plan['databases'], 'from')), $files, $server);
            }

            $account = $this->restores->restore($server, [
                'email' => $import->email,
                'password' => $import->password_hash,
                'package_id' => $import->package_id,
            ], $actor);

            $import->forceFill(['status' => AccountImport::STATUS_RESTORING, 'user_id' => $account->id, 'password_hash' => null])->save();
            $this->audit->record('backup.imported', $account, ['file' => $import->file, 'username' => $account->username], $actor);
        } catch (ValidationException $exception) {
            $this->fail($import, (string) collect($exception->errors())->flatten()->first());
        }
    }

    /**
     * Fail imports whose job stopped without a word (a worker that was
     * killed): none takes this long.
     */
    public function closeStale(): void
    {
        AccountImport::query()
            ->whereIn('status', [AccountImport::STATUS_QUEUED, AccountImport::STATUS_READING, AccountImport::STATUS_CONVERTING])
            ->where('updated_at', '<', now()->subHours(13))
            ->each(fn (AccountImport $import) => $this->fail($import, __('The import did not finish.')));
    }

    /**
     * Record that an import failed; the new password is forgotten.
     */
    public function fail(AccountImport $import, string $message): void
    {
        $import->forceFill(['status' => AccountImport::STATUS_FAILED, 'error' => $message, 'password_hash' => null])->save();
    }

    private function step(AccountImport $import, string $status): void
    {
        $import->forceFill(['status' => $status])->save();
    }

    /**
     * Refuse before the long conversion what would stop the account from
     * being made: a username that is not one here, or taken, or an email
     * address another account has.
     *
     * @throws ValidationException
     */
    private function ensureFree(string $username, ?string $email): void
    {
        if (preg_match(ValidUsername::PATTERN, $username) !== 1 || in_array($username, ValidUsername::RESERVED, true)) {
            throw ValidationException::withMessages(['username' => __('The username :username from the backup cannot be used here; enter another username.', ['username' => $username])]);
        }

        if (User::query()->where('username', $username)->exists()) {
            throw ValidationException::withMessages(['username' => __('The username :username is taken; enter another username.', ['username' => $username])]);
        }

        // Hosting accounts may share an address, but not with an administrator
        // or reseller.
        if ($email !== null && User::query()->where('email', $email)->whereIn('role', [Role::Admin, Role::Reseller])->exists()) {
            throw ValidationException::withMessages(['email' => __('An administrator or reseller uses the email address :email; enter another one.', ['email' => $email])]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureDomainFree(string $domain): void
    {
        if (Domain::query()->where('name', $domain)->exists()) {
            throw ValidationException::withMessages(['domain' => __('The domain :domain is on this server already.', ['domain' => $domain])]);
        }
    }

    /**
     * Refuse a package whose disk quota is below disk bytes or whose inode
     * quota is below files (unchecked when null): the restore would stop
     * halfway, once the account's quota is full. A converted backup (kept)
     * stays, so it can be restored on a larger package.
     *
     * @throws ValidationException
     */
    private function ensureFits(?Package $package, int $disk, ?int $files, ?ServerBackup $kept = null): void
    {
        if ($package === null) {
            return;
        }

        $problems = [];

        if ($package->disk_mb !== null && $disk > $package->disk_mb * 1048576) {
            $problems[] = __('The account needs about :needed of disk space here, but the package :package allows :allowed.', [
                'needed' => Number::fileSize($disk, maxPrecision: 1),
                'package' => $package->name,
                'allowed' => Number::fileSize($package->disk_mb * 1048576, maxPrecision: 1),
            ]);
        }

        if ($files !== null && $package->inodes !== null && $files > $package->inodes) {
            $problems[] = __('The account has :needed files and folders, but the package :package allows :allowed.', [
                'needed' => Number::format($files),
                'package' => $package->name,
                'allowed' => Number::format($package->inodes),
            ]);
        }

        if ($problems === []) {
            return;
        }

        $problems[] = $kept === null
            ? __('Choose a larger package and import again.')
            : __('The converted backup :name is kept: restore it on a larger package in Backups, or import again.', ['name' => $kept->name]);

        throw ValidationException::withMessages(['package_id' => implode(' ', $problems)]);
    }

    /**
     * A note when the old panel counted more for the account than the
     * package allows, though the files the import brings fit: the old
     * panel's own files, logs and mail caches stay behind.
     *
     * @return list<string>
     */
    private function usageNotes(ForeignBackup $backup, ?Package $package): array
    {
        $usage = $backup->usage();

        if ($usage === null || $package === null) {
            return [];
        }

        $over = ($package->disk_mb !== null && $usage['disk_mb'] > $package->disk_mb) || ($package->inodes !== null && $usage['files'] > $package->inodes);

        if (! $over) {
            return [];
        }

        return [__(':panel counted :disk and :files files for the account, more than the package :package allows; the files the import brings take less, and are checked again before the restore.', [
            'panel' => $backup->panel(),
            'disk' => Number::fileSize((int) round($usage['disk_mb'] * 1048576), maxPrecision: 1),
            'files' => Number::format($usage['files']),
            'package' => $package->name,
        ])];
    }

    /**
     * Refuse a conversion that did not read the home of the backup as it
     * was read at first: the agent accounts for every entry it read, and
     * when those are not the entries of the first reading, files may be
     * missing (a damaged backup, or one that changed meanwhile). The
     * converted file is deleted then. An agent that does not account says
     * nothing, and nothing is checked.
     *
     * @param  array<string, mixed>  $converted
     *
     * @throws ValidationException
     */
    private function ensureAccountedFor(ForeignBackup $backup, array $converted, string $name): void
    {
        if (! array_key_exists('read', $converted)) {
            return;
        }

        $read = (int) $converted['read'];
        $bytes = (int) ($converted['read_bytes'] ?? 0);

        if ($read === $backup->size['entries'] && $bytes === $backup->size['bytes']) {
            return;
        }

        try {
            $this->agent->call('backup.server_delete', ['names' => [$name]], 60);
        } catch (AgentException) {
            // The import fails either way; a file left behind shows in the folder.
        }

        throw ValidationException::withMessages(['import' => __('The backup read differently the second time: :first files and folders (:first_size) at first, :second (:second_size) now. It may be damaged, or it changed during the import: copy it here again and import it again.', [
            'first' => Number::format($backup->size['entries']),
            'first_size' => Number::fileSize($backup->size['bytes'], maxPrecision: 1),
            'second' => Number::format($read),
            'second_size' => Number::fileSize($bytes, maxPrecision: 1),
        ])]);
    }

    /**
     * Call the agent about a backup, for as long as a backup may take.
     *
     * @param  array<string, mixed>  $params
     * @return array<string, mixed>
     *
     * @throws ValidationException
     */
    private function call(string $method, array $params): array
    {
        try {
            return $this->agent->call($method, $params, self::SECONDS);
        } catch (AgentException $exception) {
            throw ValidationException::withMessages(['import' => $this->backups->reason($exception)]);
        }
    }
}
