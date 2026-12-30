<?php

namespace App\Listeners;

use App\Events\AgentTaskFinished;
use App\Services\WorkerService;

/**
 * Mark a background process active or failed once the agent finished what
 * was asked of it. The task's error is shown in the task list.
 */
class ApplyWorkerTaskResult
{
    public function __construct(private WorkerService $workers) {}

    public function handle(AgentTaskFinished $event): void
    {
        $this->workers->applyTaskResult($event->task);
    }
}
