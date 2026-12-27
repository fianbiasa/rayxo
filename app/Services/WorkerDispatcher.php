<?php

namespace App\Services;

use App\Enums\WorkerStatus;
use App\Models\User;
use App\Models\Worker;
use Illuminate\Support\Facades\DB;

/**
 * Queues what the agent does with a background process, and keeps which of
 * those tasks the process waits for: only the last one says whether the
 * server has it as it is set. Every worker.apply carries all of its settings,
 * so applying it again is always safe.
 */
class WorkerDispatcher
{
    public function __construct(private TaskDispatcher $tasks) {}

    /**
     * Bring the server in line with the process: run it as it is set, or
     * take it off the server while it is paused.
     */
    public function sync(Worker $worker, ?User $actor): void
    {
        $this->queue($worker, $worker->enabled ? 'worker.apply' : 'worker.remove', $actor);
    }

    /**
     * Start its copies again, each once it finished its job.
     */
    public function restart(Worker $worker, ?User $actor): void
    {
        $this->queue($worker, 'worker.restart', $actor);
    }

    /**
     * Take a process off the server whose record is about to go.
     */
    public function remove(Worker $worker, ?User $actor): void
    {
        $this->tasks->dispatch('worker.remove', $worker->toIdParams(), $worker->account, $actor);
    }

    /**
     * Compare what the server runs it with to its settings.
     */
    public function check(Worker $worker, ?User $actor): void
    {
        $this->tasks->dispatch('worker.check', $worker->toAgentParams(), $worker->account, $actor);
    }

    /**
     * The task only starts once the process knows that it waits for it.
     */
    private function queue(Worker $worker, string $action, ?User $actor): void
    {
        DB::transaction(function () use ($worker, $action, $actor): void {
            $task = $this->tasks->dispatch(
                $action,
                $action === 'worker.apply' ? $worker->toAgentParams() : $worker->toIdParams(),
                $worker->account,
                $actor,
            );

            $worker->forceFill(['status' => WorkerStatus::Pending, 'task_id' => $task->id])->save();
        });
    }
}
