<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\BackupRunStatus;
use App\Enums\DomainStatus;
use App\Enums\RemoteCopyStatus;
use App\Enums\Role;
use App\Enums\ServerBackupStatus;
use App\Enums\SslStatus;
use App\Enums\TaskStatus;
use App\Models\AccountRestore;
use App\Models\BackupRun;
use App\Models\Domain;
use App\Models\MailDomain;
use App\Models\ServerBackup;
use App\Models\SystemBackup;
use App\Models\Task;
use App\Models\User;
use Illuminate\Support\Facades\DB;

/**
 * A panel brought back from a backup of itself on a new server (setup.sh
 * --restore-system). Its database says which accounts, websites,
 * databases and mailboxes there are; this makes them on the server again,
 * empty: the Linux users, the MariaDB databases with their users and
 * passwords, their Redis caches, then the configuration of every website,
 * quota, crontab, FTP folder, DNS zone and mail domain (as "rayxo rebuild"
 * does) and the resellers' login domains. The SSL certificates are on the
 * server already (setup.sh put them back); a website whose certificate is
 * not is served over HTTP. The data of
 * the accounts comes back afterwards from their own backups, so the
 * websites of an account with a backup of its files get no default page.
 */
class ServerRestoreService
{
    public function __construct(
        private TaskDispatcher $tasks,
        private DatabaseService $databases,
        private PostgresService $postgres,
        private RebuildService $rebuild,
        private SshService $ssh,
        private RedisService $redis,
        private BrandingService $branding,
    ) {}

    /**
     * Queue it all. What was queued or running when the backup was made
     * never finishes on this server, so it is closed first; the backup of
     * the panel restored from (named systemBackup) was itself still being
     * made then, and is done.
     *
     * @return array{accounts: int, databases: int, websites: int, quotas: int, crontabs: int, ftp_folders: int, dns_zones: int, mail_domains: int}
     */
    public function recreate(?string $systemBackup = null): array
    {
        if ($systemBackup !== null) {
            SystemBackup::query()->where('name', $systemBackup)
                ->update(['status' => ServerBackupStatus::Completed, 'finished_at' => now()]);
        }

        $this->closeWhatWasGoing();
        $this->leaveBackupsOnTheDestination();

        // The accounts are made again empty here; their data comes back from
        // their own backups afterwards. Turn the schedule off so a scheduled
        // run does not back up the empty accounts and rotate the real backups
        // away before then. The administrator turns it on again after.
        app(ServerBackupService::class)->pauseSchedule();

        $accounts = User::query()
            ->where('role', Role::User)
            ->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended, AccountStatus::Pending])
            ->orderBy('id')
            ->get();

        foreach ($accounts as $account) {
            $this->tasks->dispatch('account.create', ['username' => $account->username], $account);
        }

        // Accounts that were being deleted are deleted here too.
        User::query()->where('role', Role::User)->where('status', AccountStatus::Deleting)->each(
            fn (User $account) => $this->tasks->dispatch('account.delete', ['username' => $account->username], $account),
        );

        $databases = $this->databases->reapplyAll();
        $this->postgres->reapplyAll();
        $this->redis->reapplyAll();
        $rebuilt = $this->rebuild->queueAll(withoutDefaultPages: $this->filledFromBackups());
        $this->ssh->reapply(User::query(), null);
        $this->branding->reapplyLoginDomains();

        foreach ($accounts->where('status', AccountStatus::Suspended) as $account) {
            $this->tasks->dispatch('account.suspend', ['username' => $account->username], $account);
        }

        return ['accounts' => $accounts->count(), 'databases' => $databases, ...$rebuilt];
    }

    /**
     * The accounts whose files come back from a backup of them: one that
     * finished and holds files, whether its file is copied here or taken
     * back from the remote destination. Their websites are set up without
     * a default page, which would stay beside the files; an account without
     * such a backup gets it, as a new website does.
     *
     * @return list<int>
     */
    private function filledFromBackups(): array
    {
        return array_values(ServerBackup::query()
            ->whereNotNull('user_id')
            ->where('status', ServerBackupStatus::Completed)
            ->where('files', true)
            ->distinct()
            ->pluck('user_id')
            ->map(fn (mixed $id): int => (int) $id)
            ->all());
    }

    /**
     * The backups the old server kept are not on this one. Those with a copy
     * on the remote destination are there only now, and come back to this
     * server with "Ambil dari remote"; the others come back when their
     * files are copied here by hand. Backups of the panel are root's, so
     * the panel cannot look for them: all with a copy count as there only.
     */
    private function leaveBackupsOnTheDestination(): void
    {
        ServerBackup::query()->where('remote_status', RemoteCopyStatus::Uploaded)->where('on_server', true)->each(function (ServerBackup $backup): void {
            if (! is_file($backup->path())) {
                $backup->forceFill(['on_server' => false])->save();
            }
        });

        SystemBackup::query()->where('remote_status', RemoteCopyStatus::Uploaded)->update(['on_server' => false]);
    }

    private function closeWhatWasGoing(): void
    {
        $note = __('Stopped: the panel was restored from a backup on another server.');

        // The queued jobs, cache locks and login sessions in the restored
        // database are the old server's: its jobs must not run here, a lock it
        // left behind must not block new work, and its sessions must not sign
        // anyone in on this server.
        DB::table('jobs')->delete();
        DB::table('cache_locks')->delete();
        DB::table('sessions')->delete();

        Task::query()->whereIn('status', [TaskStatus::Queued, TaskStatus::Running])
            ->update(['status' => TaskStatus::Failed, 'error' => $note, 'finished_at' => now()]);

        // A website or certificate that was being set up or removed when the
        // backup was made: the task that would have finished it is gone. A
        // website that failed is made again with the others.
        Domain::query()->where('status', DomainStatus::Pending)->update(['status' => DomainStatus::Failed]);
        Domain::query()->where('ssl_status', SslStatus::Pending)->update(['ssl_status' => SslStatus::Failed, 'ssl_error' => $note]);
        Domain::query()->whereIn('ssl_status', [SslStatus::Removing, SslStatus::Replacing])->update(['ssl_status' => SslStatus::Active]);

        // The certificate of mail.<domain> is looked up on this server once
        // the domain takes mail here, and asked for when it is not there.
        MailDomain::query()->whereNotNull('ssl_status')->update(['ssl_status' => null, 'ssl_error' => null]);

        foreach ([ServerBackup::class, SystemBackup::class] as $model) {
            $model::query()->whereIn('status', [ServerBackupStatus::Queued, ServerBackupStatus::Running])
                ->update(['status' => ServerBackupStatus::Failed, 'error' => $note, 'finished_at' => now()]);
            $model::query()->where('remote_status', RemoteCopyStatus::Uploading)
                ->update(['remote_status' => RemoteCopyStatus::Failed, 'remote_error' => $note]);
            $model::query()->where('remote_status', RemoteCopyStatus::Fetching)
                ->update(['remote_status' => RemoteCopyStatus::Uploaded]);
        }

        BackupRun::query()->where('status', BackupRunStatus::Running)
            ->update(['status' => BackupRunStatus::Completed, 'message' => $note, 'finished_at' => now()]);

        AccountRestore::query()->whereIn('status', [AccountRestore::STATUS_WAITING])
            ->update(['status' => AccountRestore::STATUS_FAILED, 'error' => $note]);
    }
}
