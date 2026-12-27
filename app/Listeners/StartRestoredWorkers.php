<?php

namespace App\Listeners;

use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Services\WorkerService;

/**
 * Start the background processes a restore brought back once it has put their
 * files back, like the Node.js and Python apps. A failed restore starts them
 * too, so none is left waiting: one without its files says so itself.
 */
class StartRestoredWorkers
{
    public function __construct(private WorkerService $workers) {}

    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;

        if (! in_array($task->action, ['backup.restore', 'backup.server_restore'], true)
            || ! in_array($task->status, [TaskStatus::Success, TaskStatus::Failed], true)
            || $task->account === null) {
            return;
        }

        $this->workers->startRestored($task->account, $task->actor);
    }
}
