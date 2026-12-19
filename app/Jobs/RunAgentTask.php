<?php

namespace App\Jobs;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\Task;
use App\Services\ServerBackupService;
use DateTimeInterface;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Throwable;

class RunAgentTask implements ShouldQueue
{
    use Queueable;

    /**
     * Unlimited tries so the per-account lock can release the job while
     * another task for the same account is running; real errors are
     * capped by $maxExceptions and agent errors never retry.
     */
    public int $tries = 0;

    public int $maxExceptions = 1;

    public int $timeout = 600;

    /**
     * Tasks that may run for hours (a backup or restore of a large
     * account), with how many seconds they may take; the agent bounds them
     * the same way.
     *
     * @var array<string, int>
     */
    public const LONG_TASKS = [
        'backup.create' => 6 * 3600,
        'backup.restore' => 6 * 3600,
        'backup.server_restore' => 6 * 3600,
        // WP-CLI downloads WordPress, plugins and themes, and asks
        // wordpress.org what updates there are.
        'wordpress.install' => 25 * 60,
        'wordpress.info' => 30 * 60,
        'wordpress.update' => 3600,
        // A staging copy moves a whole site and its database; pushing it
        // back takes a snapshot of the live site first.
        'wordpress.clone' => 2 * 3600,
        'wordpress.push' => 3 * 3600,
        // Composer downloads the app and its packages.
        'app.install' => 30 * 60,
        // pip downloads and installs a Python app's packages: a little longer
        // than the agent's own 30 minutes, so its "took too long" arrives.
        'pyapp.venv' => 35 * 60,
        // git fetches the branch and the post-deploy command runs (Composer,
        // npm): a little longer than the agent's own 30 minutes.
        'git.deploy' => 35 * 60,
    ];

    /**
     * Tasks that need the ones queued for the account before them done
     * first: a restore fills the databases and mailboxes queued before it,
     * an install needs the database and user queued just before it, a
     * staging copy its subdomain too, and a Python app's virtualenv and a
     * Git deploy the folder its website's set-up makes.
     *
     * @var list<string>
     */
    public const WAITS_FOR_EARLIER_TASKS = ['backup.restore', 'backup.server_restore', 'wordpress.install', 'wordpress.clone', 'app.install', 'pyapp.venv', 'git.deploy'];

    /**
     * Tasks that run on the backups queue, with the automatic backups,
     * instead of holding up the panel's own worker.
     *
     * @var list<string>
     */
    public const BACKUP_QUEUE_TASKS = ['backup.server_restore'];

    public function __construct(public Task $task)
    {
        if (isset(self::LONG_TASKS[$task->action])) {
            $this->timeout = self::LONG_TASKS[$task->action] + 300;
        }

        if (in_array($task->action, self::BACKUP_QUEUE_TASKS, true)) {
            $this->onQueue(ServerBackupService::QUEUE);
        }
    }

    /**
     * Long tasks may wait behind a run of backups on their queue.
     */
    public function retryUntil(): DateTimeInterface
    {
        return isset(self::LONG_TASKS[$this->task->action]) ? now()->addDay() : now()->addHour();
    }

    /**
     * Only one task may change the same account at a time.
     *
     * @return array<int, object>
     */
    public function middleware(): array
    {
        return [
            (new WithoutOverlapping('account:'.($this->task->user_id ?? 'system')))
                ->releaseAfter(5)
                ->expireAfter($this->timeout),
        ];
    }

    public function handle(AgentClient $agent): void
    {
        $this->task->refresh();

        // A task found Running on entry was started by an earlier attempt that
        // did not finish: the worker was killed or restarted mid-run (a clean
        // failure goes through failed()). Do not run it again; fail it, so the
        // account's lock (busy()) is released instead of held forever.
        if ($this->task->status === TaskStatus::Running) {
            $this->task->markFailed(__('The task stopped unexpectedly before it finished.'));

            AgentTaskFinished::dispatch($this->task);

            return;
        }

        if ($this->task->status !== TaskStatus::Queued) {
            return;
        }

        // A restore runs on a queue of its own, so it waits here for the
        // tasks queued for the account before it, such as the databases
        // and mailboxes it fills.
        if (in_array($this->task->action, self::WAITS_FOR_EARLIER_TASKS, true) && $this->hasEarlierTasks()) {
            $this->release(10);

            return;
        }

        $this->task->markRunning();

        try {
            $output = $agent->call(
                $this->task->action,
                $this->task->payload ?? [],
                self::LONG_TASKS[$this->task->action] ?? (int) config('agent.task_timeout'),
            );
        } catch (AgentException $exception) {
            $this->task->markFailed($exception->getMessage());

            AgentTaskFinished::dispatch($this->task);

            return;
        }

        $this->task->markSucceeded($output);

        AgentTaskFinished::dispatch($this->task);
    }

    /**
     * Whether a task queued for the account before this one has not
     * finished.
     */
    private function hasEarlierTasks(): bool
    {
        return $this->task->user_id !== null && Task::query()
            ->where('user_id', $this->task->user_id)
            ->where('id', '<', $this->task->id)
            ->whereIn('status', [TaskStatus::Queued, TaskStatus::Running])
            ->exists();
    }

    public function failed(?Throwable $exception): void
    {
        $this->task->markFailed($exception?->getMessage() ?? 'The task failed unexpectedly.');

        AgentTaskFinished::dispatch($this->task);
    }
}
