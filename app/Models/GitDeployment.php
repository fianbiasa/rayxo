<?php

namespace App\Models;

use App\Enums\GitDeploymentStatus;
use App\Enums\GitDeployTrigger;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * One deploy of a Git repository: what started it, which commit it checked
 * out and the end of what git and the post-deploy command printed (or why it
 * failed). The agent task that runs it tells the listener which deploy
 * finished.
 *
 * @property int $id
 * @property int $git_repository_id
 * @property string|null $task_id
 * @property int|null $actor_id
 * @property GitDeployTrigger $trigger
 * @property GitDeploymentStatus $status
 * @property string|null $commit
 * @property string|null $subject
 * @property string|null $log
 * @property Carbon|null $finished_at
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read GitRepository $repository
 * @property-read User|null $actor
 */
#[Fillable(['trigger', 'status', 'actor_id'])]
class GitDeployment extends Model
{
    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'trigger' => GitDeployTrigger::class,
            'status' => GitDeploymentStatus::class,
            'finished_at' => 'datetime',
        ];
    }

    /**
     * @return BelongsTo<GitRepository, $this>
     */
    public function repository(): BelongsTo
    {
        return $this->belongsTo(GitRepository::class, 'git_repository_id');
    }

    /**
     * Who asked for the deploy; none for a webhook.
     *
     * @return BelongsTo<User, $this>
     */
    public function actor(): BelongsTo
    {
        return $this->belongsTo(User::class, 'actor_id');
    }
}
