<?php

namespace App\Listeners;

use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AccountRestore;
use App\Models\Task;
use App\Models\User;
use App\Services\SshService;
use Illuminate\Database\Eloquent\Builder;

/**
 * Files restored from a backup bring back ~/.ssh/authorized_keys as it was.
 * Write the keys the panel shows into it again, so a key that was removed
 * after the backup does not sign in anymore. Also after a restore that
 * failed: it may have got as far as that file.
 */
class WriteRestoredSshKeys
{
    public function __construct(private SshService $ssh) {}

    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;
        $account = $task->account;

        if (! in_array($task->action, ['backup.restore', 'backup.server_restore'], true)
            || ! in_array($task->status, [TaskStatus::Success, TaskStatus::Failed], true)
            || ($task->payload['files'] ?? false) !== true
            || $account === null) {
            return;
        }

        if ($this->hasOnlyThoseOfItsFiles($account, $task)) {
            return;
        }

        $this->ssh->syncRestoredKeys($account, $task->actor);
    }

    /**
     * Whether the account was just made again from this backup and the panel
     * knows no key of it. A backup made before backups held the keys brings
     * them in its files only, and they keep working.
     */
    private function hasOnlyThoseOfItsFiles(User $account, Task $task): bool
    {
        return $account->sshKeys()->doesntExist() && AccountRestore::query()
            ->where('user_id', $account->id)
            ->whereHas('backup', fn (Builder $query) => $query->where('name', $task->payload['name'] ?? ''))
            ->exists();
    }
}
