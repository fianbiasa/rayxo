<?php

namespace App\Models;

use App\Enums\WorkerKind;
use App\Enums\WorkerStatus;
use Database\Factories\WorkerFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * A background process of a hosting account ("Background processes" in the
 * panel): a command that keeps running, such as a queue worker, or Laravel
 * Reverb. The agent runs it as systemd services of the account, in its slice,
 * and starts it again whenever it stops. It belongs to one of the account's
 * websites: it runs with that website's PHP version and goes with it, and
 * Reverb answers visitors at two paths of it.
 *
 * `user_id`, `domain_id`, `enabled`, `status` and `task_id` are deliberately
 * not mass assignable.
 *
 * @property int $id
 * @property int $user_id
 * @property int $domain_id
 * @property string $name
 * @property WorkerKind $kind
 * @property string|null $command One line, run by bash in the folder; none for Reverb.
 * @property string $folder Relative to the home, inside domains/.
 * @property string|null $path What the paths of Reverb start with, such as /reverb.
 * @property int $copies How many of it run side by side.
 * @property bool $enabled Off while its owner paused it.
 * @property WorkerStatus $status
 * @property string|null $task_id The task the status waits for.
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read User $account
 * @property-read Domain $domain
 */
#[Fillable(['name', 'kind', 'command', 'folder', 'path', 'copies'])]
class Worker extends Model
{
    /** @use HasFactory<WorkerFactory> */
    use HasFactory;

    /**
     * The params of the agent's worker.apply and worker.check.
     *
     * @return array<string, mixed>
     */
    public function toAgentParams(): array
    {
        return [
            ...$this->toIdParams(),
            'kind' => $this->kind->value,
            'folder' => $this->folder,
            'command' => (string) $this->command,
            'path' => (string) $this->path,
            'php_version' => $this->domain->php_version,
            'copies' => $this->copies,
        ];
    }

    /**
     * The params of worker.remove, worker.restart and worker.output.
     *
     * @return array{username: string, id: int}
     */
    public function toIdParams(): array
    {
        return ['username' => $this->account->username, 'id' => $this->id];
    }

    /**
     * The paths of its website that Reverb answers: visitors connect to the
     * first, the app publishes its events to the second.
     *
     * @return list<string>
     */
    public function paths(): array
    {
        return $this->kind === WorkerKind::Reverb ? self::reverbPaths($this->path) : [];
    }

    /**
     * @return list<string>
     */
    public static function reverbPaths(?string $prefix): array
    {
        return [$prefix.'/app', $prefix.'/apps'];
    }

    /**
     * Whether its website sends visitors to it.
     */
    public function answersVisitors(): bool
    {
        return $this->kind === WorkerKind::Reverb && $this->enabled && $this->status !== WorkerStatus::Restoring;
    }

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'kind' => WorkerKind::class,
            'copies' => 'integer',
            'enabled' => 'boolean',
            'status' => WorkerStatus::class,
        ];
    }

    /**
     * The hosting account it runs as.
     *
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * The website it belongs to.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }
}
