<?php

namespace App\Listeners;

use App\Events\AgentTaskFinished;
use App\Services\PythonAppService;

/**
 * Move a domain's Python app on once the agent finished one of its steps
 * (set up its virtualenv, start or restart it): the next step is queued, an
 * app that answers is marked active and, when it is being turned on, gets
 * its domain; a failed step marks it failed. The task's error is shown in the
 * task list.
 */
class ApplyPythonAppTaskResult
{
    public function __construct(private PythonAppService $pythonApps) {}

    public function handle(AgentTaskFinished $event): void
    {
        $this->pythonApps->applyTaskResult($event->task);
    }
}
