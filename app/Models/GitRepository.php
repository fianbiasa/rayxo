<?php

namespace App\Models;

use App\Enums\GitRepositoryStatus;
use Database\Factories\GitRepositoryFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Support\Carbon;

/**
 * A Git repository an account deploys one of its folders from. The agent
 * runs git as the account: the first deploy makes the folder a repository,
 * later ones fetch the branch and check it out by force, then the
 * post-deploy command runs. A repository fetched over SSH has a deploy key
 * of its own, made in the account's ~/.ssh; only its public half is kept
 * here, to be added to the Git server.
 *
 * A push reaches /api/git/webhook/<webhook_token>, signed with the
 * webhook's secret (stored encrypted), and deploys the branch.
 *
 * `user_id`, `key_id`, the webhook, the key and the deploy state are
 * deliberately not mass assignable.
 *
 * @property int $id
 * @property int $user_id
 * @property int|null $domain_id
 * @property string $key_id
 * @property string $url
 * @property string $branch
 * @property string $folder
 * @property string|null $post_deploy_command
 * @property string|null $public_key
 * @property string|null $key_error
 * @property string $webhook_token
 * @property string $webhook_secret
 * @property GitRepositoryStatus $status
 * @property bool $redeploy
 * @property string|null $last_commit
 * @property string|null $last_subject
 * @property Carbon|null $last_deployed_at
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read User $account
 * @property-read Domain|null $domain
 */
#[Fillable(['url', 'branch', 'folder', 'post_deploy_command'])]
#[Hidden(['webhook_secret', 'webhook_token'])]
class GitRepository extends Model
{
    /** @use HasFactory<GitRepositoryFactory> */
    use HasFactory;

    /**
     * How many deploys of a repository the history keeps.
     */
    public const KEPT_DEPLOYMENTS = 20;

    /**
     * @var array<string, mixed>
     */
    protected $attributes = [
        'status' => 'new',
        'redeploy' => false,
    ];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'webhook_secret' => 'encrypted',
            'status' => GitRepositoryStatus::class,
            'redeploy' => 'boolean',
            'last_deployed_at' => 'datetime',
        ];
    }

    /**
     * Whether the repository is fetched over SSH, with its deploy key:
     * ssh://… or user@host:path. HTTPS addresses are fetched without one.
     */
    public static function isSshUrl(string $url): bool
    {
        return ! str_contains($url, '://') || str_starts_with(strtolower($url), 'ssh://');
    }

    public function usesSsh(): bool
    {
        return self::isSshUrl($this->url);
    }

    /**
     * The params of git.key (and, without replace, of git.remove).
     *
     * @return array{username: string, key: string}
     */
    public function toKeyParams(): array
    {
        return [
            'username' => $this->account->username,
            'key' => $this->key_id,
        ];
    }

    /**
     * The params of git.deploy.
     *
     * @return array<string, string>
     */
    public function toDeployParams(): array
    {
        return [
            ...$this->toKeyParams(),
            'url' => $this->url,
            'branch' => $this->branch,
            'folder' => $this->folder,
            'command' => $this->post_deploy_command ?? '',
        ];
    }

    /**
     * The hosting account the repository belongs to.
     *
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * The domain whose Node.js or Python app restarts after a deploy.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }

    /**
     * The repository's deploys, the latest first.
     *
     * @return HasMany<GitDeployment, $this>
     */
    public function deployments(): HasMany
    {
        return $this->hasMany(GitDeployment::class)->latest('id');
    }
}
