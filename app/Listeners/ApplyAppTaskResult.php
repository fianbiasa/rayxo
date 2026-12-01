<?php

namespace App\Listeners;

use App\Enums\AppInstallationStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AppInstallation;
use App\Models\Task;
use App\Services\AppService;
use Illuminate\Support\Arr;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

/**
 * Bring an app's panel record in line with what the agent did: once the
 * app is made, its domain is served from the app's public folder; a failed
 * install keeps its error; a removed app's record goes. The database
 * password the install carried is removed from its payload once it is
 * done.
 */
class ApplyAppTaskResult
{
    public function __construct(private AppService $apps) {}

    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;

        if (! str_starts_with($task->action, 'app.')) {
            return;
        }

        $this->forgetSecrets($task);

        $app = AppInstallation::query()->where('task_id', $task->id)->with(['account', 'domain'])->first();

        if ($app === null) {
            return;
        }

        $succeeded = $task->status === TaskStatus::Success;

        if ($task->action === 'app.delete' && $succeeded) {
            $app->delete();

            return;
        }

        if (! $succeeded) {
            // A failed install removed what it made; a failed removal may
            // have left some of it. Either way the app can be deleted again.
            $app->forceFill([
                'task_id' => null,
                'status' => AppInstallationStatus::Failed,
                'error' => Str::limit((string) $task->error, 1000),
            ])->save();

            return;
        }

        $version = Str::limit(is_scalar($task->output['version'] ?? null) ? (string) $task->output['version'] : '', 40, '');

        $app->forceFill([
            'task_id' => null,
            'status' => AppInstallationStatus::Active,
            'version' => $version === '' ? null : $version,
            'error' => null,
        ])->save();

        try {
            $this->apps->serve($app, $task->actor ?? $app->account);
        } catch (ValidationException $exception) {
            $app->forceFill([
                'error' => Str::limit(__('The app is installed, but :domain could not be served from it: :reason Set the website folder of :domain to :folder on the Domains page.', [
                    'domain' => $app->domain->name,
                    'reason' => implode(' ', Arr::flatten($exception->errors())),
                    'folder' => $app->publicPath(),
                ]), 1000),
            ])->save();
        }
    }

    private function forgetSecrets(Task $task): void
    {
        $payload = $task->payload ?? [];

        if (array_key_exists('database_password', $payload)) {
            $task->forceFill(['payload' => Arr::except($payload, 'database_password')])->save();
        }
    }
}
