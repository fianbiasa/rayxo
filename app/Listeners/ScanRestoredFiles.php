<?php

namespace App\Listeners;

use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\ScanRestoredAccount;

/**
 * Have the files looked at that a restore put in an account, which an import
 * or a transfer from another panel does as well. A failed restore may have
 * written some of them.
 */
class ScanRestoredFiles
{
    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;

        if (! in_array($task->action, ['backup.restore', 'backup.server_restore'], true)
            || ! in_array($task->status, [TaskStatus::Success, TaskStatus::Failed], true)
            || $task->account === null) {
            return;
        }

        if (($task->payload['files'] ?? false) === true || ($task->payload['email'] ?? false) === true) {
            ScanRestoredAccount::dispatch($task->account);
        }
    }
}
