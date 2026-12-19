<?php

namespace App\Listeners;

use App\Events\AgentTaskFinished;
use App\Services\GitDeployService;

/**
 * Bring a Git repository in line with what the agent did: its deploy key
 * was made, or a deploy finished (then the domain's app restarts and the
 * deploy asked for meanwhile starts).
 */
class ApplyGitTaskResult
{
    public function __construct(private GitDeployService $git) {}

    public function handle(AgentTaskFinished $event): void
    {
        $this->git->applyTaskResult($event->task);
    }
}
