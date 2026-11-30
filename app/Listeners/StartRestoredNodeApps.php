<?php

namespace App\Listeners;

use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Services\NodeAppService;

/**
 * Turn on the Node.js apps a restore brought back once it has put their files
 * back: a restore into the account (backup.restore) or of a deleted, moved or
 * imported account (backup.server_restore). They wait for it, because an app
 * started before its files are there only fails. A failed restore turns them
 * on too, so an app is never left waiting: the agent then starts it, or
 * reports that it could not.
 */
class StartRestoredNodeApps
{
    public function __construct(private NodeAppService $nodeApps) {}

    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;

        if (! in_array($task->action, ['backup.restore', 'backup.server_restore'], true)
            || ! in_array($task->status, [TaskStatus::Success, TaskStatus::Failed], true)
            || $task->account === null) {
            return;
        }

        $this->nodeApps->startRestored($task->account, $task->actor);
    }
}
