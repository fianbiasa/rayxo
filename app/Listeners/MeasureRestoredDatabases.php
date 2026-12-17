<?php

namespace App\Listeners;

use App\Agent\AgentException;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Services\DatabaseService;
use App\Services\PostgresService;

/**
 * Measure database sizes as soon as a restore has loaded their data, so an
 * imported, restored or transferred account shows real database sizes at
 * once instead of zero until the next scheduled collection: the MariaDB
 * ones, and the PostgreSQL ones when the restore loaded any. A failure here
 * is swallowed: the scheduled collection measures them within the hour.
 */
class MeasureRestoredDatabases
{
    public function __construct(
        private DatabaseService $databases,
        private PostgresService $postgres,
    ) {}

    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;

        if ($task->action !== 'backup.server_restore' || $task->status !== TaskStatus::Success) {
            return;
        }

        try {
            $this->databases->collectSizes();
        } catch (AgentException) {
            // The scheduled collection will measure the sizes shortly.
        }

        if (($task->payload['postgres_databases'] ?? []) === []) {
            return;
        }

        try {
            $this->postgres->collectSizes();
        } catch (AgentException) {
            // The scheduled collection will measure the sizes shortly.
        }
    }
}
