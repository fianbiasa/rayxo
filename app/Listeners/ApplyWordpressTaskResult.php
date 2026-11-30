<?php

namespace App\Listeners;

use App\Enums\TaskStatus;
use App\Enums\WordpressSiteStatus;
use App\Events\AgentTaskFinished;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use App\Services\WordpressService;
use Illuminate\Support\Arr;
use Illuminate\Support\Str;

/**
 * Bring a WordPress site's panel record in line with what the agent did:
 * the install finished or failed, the site was read (version, plugins,
 * themes, admins, updates), its maintenance mode changed, it was removed.
 * A scan adds the sites the panel did not know yet. The task's error is
 * kept on the site until a later task on it succeeds.
 *
 * The passwords a task carried (the new admin's, the database's, a reset
 * one) are removed from its payload once it is done: nothing needs them
 * again.
 */
class ApplyWordpressTaskResult
{
    /**
     * Payload keys holding passwords.
     *
     * @var list<string>
     */
    private const SECRETS = ['admin_password', 'db_password', 'password'];

    /**
     * Tasks whose output is the site as WP-CLI reports it.
     *
     * @var list<string>
     */
    private const READS_THE_SITE = ['wordpress.install', 'wordpress.info', 'wordpress.update'];

    public function __construct(private WordpressService $wordpress) {}

    public function handle(AgentTaskFinished $event): void
    {
        $task = $event->task;

        if (! str_starts_with($task->action, 'wordpress.')) {
            return;
        }

        $this->forgetSecrets($task);

        $succeeded = $task->status === TaskStatus::Success;

        if ($task->action === 'wordpress.scan') {
            $account = $task->user_id !== null ? User::query()->find($task->user_id) : null;

            if ($succeeded && $account !== null) {
                $this->wordpress->registerFound($account, array_values((array) ($task->output['sites'] ?? [])));
            }

            return;
        }

        $site = WordpressSite::query()->where('task_id', $task->id)->first();

        if ($site === null) {
            return;
        }

        if ($task->action === 'wordpress.delete' && $succeeded) {
            $site->delete();

            return;
        }

        $changes = [
            'task_id' => null,
            'error' => $succeeded ? null : Str::limit((string) $task->error, 1000),
        ];

        if ($task->action === 'wordpress.install') {
            $changes['status'] = $succeeded ? WordpressSiteStatus::Active : WordpressSiteStatus::Failed;
        }

        if ($task->action === 'wordpress.delete') {
            // The files may be half gone; the site stays for another try.
            $changes['status'] = WordpressSiteStatus::Failed;
        }

        if ($task->action === 'wordpress.maintenance' && $succeeded) {
            $changes['maintenance'] = (bool) ($task->output['maintenance'] ?? false);
        }

        if ($succeeded && in_array($task->action, self::READS_THE_SITE, true)) {
            $changes = [...$changes, ...$this->siteAsReported((array) $task->output)];
        }

        $site->forceFill($changes)->save();
    }

    /**
     * The site's columns from what WP-CLI reported.
     *
     * @param  array<string, mixed>  $info
     * @return array<string, mixed>
     */
    private function siteAsReported(array $info): array
    {
        $text = fn (mixed $value, int $limit): string => Str::limit(is_scalar($value) ? (string) $value : '', $limit, '');

        $extensions = fn (mixed $items): array => array_values(array_map(fn (mixed $item): array => [
            'name' => $text(Arr::get((array) $item, 'name'), 100),
            'title' => $text(Arr::get((array) $item, 'title'), 200),
            'status' => $text(Arr::get((array) $item, 'status'), 30),
            'version' => $text(Arr::get((array) $item, 'version'), 40),
            'update' => $text(Arr::get((array) $item, 'update'), 40),
        ], array_slice(is_array($items) ? $items : [], 0, 500)));

        $admins = array_values(array_map(fn (mixed $item): array => [
            'id' => (int) Arr::get((array) $item, 'id', 0),
            'login' => $text(Arr::get((array) $item, 'login'), 60),
            'email' => $text(Arr::get((array) $item, 'email'), 100),
        ], array_slice(is_array($info['admins'] ?? null) ? $info['admins'] : [], 0, 500)));

        $coreUpdate = $text($info['core_update'] ?? '', 40);

        return [
            'version' => $text($info['version'] ?? '', 40) ?: null,
            'site_url' => $text($info['site_url'] ?? '', 300) ?: null,
            'core_update' => $coreUpdate === '' ? null : $coreUpdate,
            'plugins' => $extensions($info['plugins'] ?? []),
            'themes' => $extensions($info['themes'] ?? []),
            'admins' => $admins,
            'maintenance' => (bool) ($info['maintenance'] ?? false),
            'checked_at' => now(),
        ];
    }

    private function forgetSecrets(Task $task): void
    {
        $payload = $task->payload ?? [];
        $kept = Arr::except($payload, self::SECRETS);

        if (count($kept) !== count($payload)) {
            $task->forceFill(['payload' => $kept])->save();
        }
    }
}
