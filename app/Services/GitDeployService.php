<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\GitDeploymentStatus;
use App\Enums\GitDeployTrigger;
use App\Enums\GitRepositoryStatus;
use App\Enums\TaskStatus;
use App\Http\Requests\GitRepositoryRequest;
use App\Models\Domain;
use App\Models\GitDeployment;
use App\Models\GitRepository;
use App\Models\Task;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

/**
 * Git deploys of an account's folders. Adding a repository makes its deploy
 * key when it is fetched over SSH (the key's public half is to be added to
 * the Git server) and otherwise deploys it at once. A deploy asked for while
 * one runs is merged into a single next deploy, so a burst of pushes deploys
 * the latest commit once. After a deploy, the Node.js or Python app and the
 * background processes of the repository's domain restart so they run the new
 * code.
 */
class GitDeployService
{
    /**
     * How many repositories an account may deploy from.
     */
    public const MAX_REPOSITORIES = 20;

    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private NodeAppService $nodeApps,
        private PythonAppService $pythonApps,
        private WorkerService $workers,
    ) {}

    /**
     * Add a repository: an SSH one gets its deploy key made, an HTTPS one is
     * deployed at once.
     *
     * @param  array<string, mixed>  $data  url, branch, folder, post_deploy_command, domain_id
     *
     * @throws ValidationException
     */
    public function create(User $account, array $data, User $actor): GitRepository
    {
        if ($account->gitRepositories()->count() >= self::MAX_REPOSITORIES) {
            throw ValidationException::withMessages(['url' => __('An account can deploy from at most :count repositories.', ['count' => self::MAX_REPOSITORIES])]);
        }

        $domain = $this->domainOf($account, $data['domain_id'] ?? null);
        $this->ensureFolderIsFree($account, $data['folder']);

        $repository = DB::transaction(function () use ($account, $data, $domain, $actor): GitRepository {
            $repository = new GitRepository([
                'url' => $data['url'],
                'branch' => $data['branch'],
                'folder' => $data['folder'],
                'post_deploy_command' => $data['post_deploy_command'] ?? null,
            ]);
            $repository->account()->associate($account);
            $repository->domain()->associate($domain);
            $repository->forceFill([
                'key_id' => $this->newKeyId(),
                'webhook_token' => $this->newWebhookToken(),
                'webhook_secret' => Str::random(40),
                'status' => GitRepositoryStatus::New,
            ])->save();

            $this->audit->record('git.created', $account, [
                'url' => $repository->url,
                'branch' => $repository->branch,
                'folder' => $repository->folder,
            ], $actor);

            if ($repository->usesSsh()) {
                $this->tasks->dispatch('git.key', [...$repository->toKeyParams(), 'replace' => false], $account, $actor);
            }

            return $repository;
        });

        if (! $repository->usesSsh()) {
            $this->deploy($repository, GitDeployTrigger::Manual, $actor);
        }

        return $repository;
    }

    /**
     * Change where a repository deploys from or to. A repository that moves
     * to an SSH address gets its deploy key made.
     *
     * @param  array<string, mixed>  $data  url, branch, folder, post_deploy_command, domain_id
     *
     * @throws ValidationException
     */
    public function update(GitRepository $repository, array $data, User $actor): void
    {
        $this->ensureIdle($repository);

        $account = $repository->account;
        $domain = $this->domainOf($account, $data['domain_id'] ?? null);
        $this->ensureFolderIsFree($account, $data['folder'], $repository);

        DB::transaction(function () use ($repository, $data, $domain, $account, $actor): void {
            $repository->fill([
                'url' => $data['url'],
                'branch' => $data['branch'],
                'folder' => $data['folder'],
                'post_deploy_command' => $data['post_deploy_command'] ?? null,
            ]);
            $repository->domain()->associate($domain);

            $urlChanged = $repository->isDirty('url');
            $repository->save();

            $this->audit->record('git.updated', $account, [
                'url' => $repository->url,
                'branch' => $repository->branch,
                'folder' => $repository->folder,
            ], $actor);

            if ($urlChanged && $repository->usesSsh() && $repository->public_key === null) {
                $repository->forceFill(['key_error' => null])->save();
                $this->tasks->dispatch('git.key', [...$repository->toKeyParams(), 'replace' => false], $account, $actor);
            }
        });
    }

    /**
     * Stop deploying from a repository: its deploy key is deleted, its
     * folder and the files in it stay (they are the account's website).
     */
    public function delete(GitRepository $repository, User $actor): void
    {
        $account = $repository->account;

        DB::transaction(function () use ($repository, $account, $actor): void {
            $this->tasks->dispatch('git.remove', $repository->toKeyParams(), $account, $actor);

            $this->audit->record('git.deleted', $account, [
                'url' => $repository->url,
                'folder' => $repository->folder,
            ], $actor);

            $repository->delete();
        });
    }

    /**
     * Make a new webhook address and secret: the old ones stop working.
     */
    public function renewWebhook(GitRepository $repository, User $actor): void
    {
        $repository->forceFill([
            'webhook_token' => $this->newWebhookToken(),
            'webhook_secret' => Str::random(40),
        ])->save();

        $this->audit->record('git.webhook_renewed', $repository->account, ['folder' => $repository->folder], $actor);
    }

    /**
     * Make a new deploy key in place of the old one, which stops working.
     *
     * @throws ValidationException
     */
    public function replaceKey(GitRepository $repository, User $actor): void
    {
        if (! $repository->usesSsh()) {
            throw ValidationException::withMessages(['key' => __('Only a repository with an SSH address has a deploy key.')]);
        }

        $this->ensureIdle($repository);

        DB::transaction(function () use ($repository, $actor): void {
            $repository->forceFill(['public_key' => null, 'key_error' => null])->save();

            $this->tasks->dispatch('git.key', [...$repository->toKeyParams(), 'replace' => true], $repository->account, $actor);

            $this->audit->record('git.key_replaced', $repository->account, ['folder' => $repository->folder], $actor);
        });
    }

    /**
     * Deploy the repository's branch. One that is deploying deploys once more
     * when it is done, however many deploys were asked for meanwhile.
     * Returns whether the deploy was queued or merged into the next one.
     *
     * @return 'queued'|'merged'
     *
     * @throws ValidationException
     */
    public function deploy(GitRepository $repository, GitDeployTrigger $trigger, ?User $actor): string
    {
        if ($repository->usesSsh() && $repository->public_key === null) {
            throw ValidationException::withMessages(['deploy' => __('The deploy key is not ready yet.')]);
        }

        if ($repository->account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages(['deploy' => __('The account is suspended.')]);
        }

        return DB::transaction(function () use ($repository, $trigger, $actor): string {
            $locked = GitRepository::query()->lockForUpdate()->findOrFail($repository->id);

            if ($locked->status === GitRepositoryStatus::Deploying) {
                $locked->forceFill(['redeploy' => true])->save();
                $repository->forceFill(['redeploy' => true]);

                return 'merged';
            }

            $locked->setRelation('account', $repository->account);
            $this->start($locked, $trigger, $actor);
            $repository->forceFill(['status' => $locked->status, 'redeploy' => false]);

            return 'queued';
        });
    }

    /**
     * Bring a repository in line with what the agent did: its deploy key was
     * made, or a deploy finished. A finished deploy restarts the domain's app
     * and starts the deploy that was asked for meanwhile.
     */
    public function applyTaskResult(Task $task): void
    {
        match ($task->action) {
            'git.key' => $this->applyKey($task),
            'git.deploy' => $this->applyDeploy($task),
            default => null,
        };
    }

    /**
     * The account's repositories for its backups, so a restore can bring
     * them back with their deploy key (kept in the home, which the backup
     * holds) and webhook.
     *
     * @return list<array<string, mixed>>
     */
    public function backupSettings(User $account): array
    {
        $repositories = $account->gitRepositories()
            ->with('domain')
            ->orderBy('id')
            ->get()
            ->map(fn (GitRepository $repository): array => [
                'url' => $repository->url,
                'branch' => $repository->branch,
                'folder' => $repository->folder,
                'post_deploy_command' => $repository->post_deploy_command,
                'domain' => $repository->domain?->name,
                'key_id' => $repository->key_id,
                'public_key' => $repository->public_key,
                'webhook_token' => $repository->webhook_token,
                'webhook_secret' => $repository->webhook_secret,
            ])
            ->all();

        return array_values($repositories);
    }

    /**
     * Bring back the repositories of a backup's settings that the account
     * has none for in their folder now, as {@see backupSettings()} wrote
     * them. They are not deployed: the restore put their files back. Returns
     * what was left out, with why.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        $skipped = [];

        foreach ((array) ($settings['git_repositories'] ?? []) as $saved) {
            if (! is_array($saved) || ! is_string($saved['folder'] ?? null)) {
                continue;
            }

            $what = __('The Git repository of :folder', ['folder' => $saved['folder']]);
            $validator = Validator::make($saved, [
                ...GitRepositoryRequest::repositoryRules(),
                'key_id' => ['required', 'string', 'regex:/^[a-z0-9]{8,32}$/D'],
                'public_key' => ['nullable', 'string', 'max:1000'],
                'webhook_token' => ['nullable', 'string', 'regex:/^[A-Za-z0-9]{32,64}$/D'],
                'webhook_secret' => ['nullable', 'string', 'max:200'],
            ]);

            if ($validator->fails()) {
                $skipped[] = $what.': '.$validator->errors()->first();

                continue;
            }

            if ($this->folderOverlaps($account, $saved['folder'])
                || $account->gitRepositories()->where('key_id', $saved['key_id'])->exists()) {
                continue;
            }

            if ($account->gitRepositories()->count() >= self::MAX_REPOSITORIES) {
                $skipped[] = $what.': '.__('An account can deploy from at most :count repositories.', ['count' => self::MAX_REPOSITORIES]);

                continue;
            }

            $domain = is_string($saved['domain'] ?? null)
                ? $account->domains()->where('name', $saved['domain'])->first()
                : null;

            $token = $saved['webhook_token'] ?? null;

            if (! is_string($token) || GitRepository::query()->where('webhook_token', $token)->exists()) {
                $token = $this->newWebhookToken();
            }

            $repository = new GitRepository([
                'url' => $saved['url'],
                'branch' => $saved['branch'],
                'folder' => $saved['folder'],
                'post_deploy_command' => $saved['post_deploy_command'] ?? null,
            ]);
            $repository->account()->associate($account);
            $repository->domain()->associate($domain?->hasOwnFolder() ? $domain : null);
            $repository->forceFill([
                'key_id' => $saved['key_id'],
                'public_key' => GitRepository::isSshUrl($saved['url']) ? ($saved['public_key'] ?? null) : null,
                'webhook_token' => $token,
                'webhook_secret' => is_string($saved['webhook_secret'] ?? null) ? $saved['webhook_secret'] : Str::random(40),
                'status' => GitRepositoryStatus::New,
            ])->save();
        }

        return $skipped;
    }

    private function start(GitRepository $repository, GitDeployTrigger $trigger, ?User $actor): void
    {
        $deployment = new GitDeployment([
            'trigger' => $trigger,
            'status' => GitDeploymentStatus::Running,
            'actor_id' => $actor?->id,
        ]);
        $deployment->repository()->associate($repository);
        $deployment->save();

        $task = $this->tasks->dispatch('git.deploy', $repository->toDeployParams(), $repository->account, $actor);

        $deployment->forceFill(['task_id' => $task->id])->save();
        $repository->forceFill(['status' => GitRepositoryStatus::Deploying, 'redeploy' => false])->save();

        if ($actor !== null) {
            $this->audit->record('git.deployed', $repository->account, [
                'folder' => $repository->folder,
                'branch' => $repository->branch,
            ], $actor);
        }
    }

    private function applyKey(Task $task): void
    {
        $key = $task->payload['key'] ?? null;

        if (! is_string($key) || $task->user_id === null) {
            return;
        }

        $repository = GitRepository::query()
            ->where('user_id', $task->user_id)
            ->where('key_id', $key)
            ->first();

        if ($repository === null) {
            return;
        }

        if ($task->status === TaskStatus::Success && is_string($task->output['public_key'] ?? null)) {
            $repository->forceFill(['public_key' => $task->output['public_key'], 'key_error' => null])->save();

            return;
        }

        if ($task->status === TaskStatus::Failed) {
            $repository->forceFill(['key_error' => Str::limit((string) $task->error, 1000)])->save();
        }
    }

    private function applyDeploy(Task $task): void
    {
        $deployment = GitDeployment::query()
            ->where('task_id', $task->id)
            ->where('status', GitDeploymentStatus::Running)
            ->with('repository.account', 'repository.domain', 'actor')
            ->first();

        if ($deployment === null) {
            return;
        }

        $repository = $deployment->repository;
        $succeeded = $task->status === TaskStatus::Success;
        $output = (array) $task->output;

        $deployment->forceFill([
            'status' => $succeeded ? GitDeploymentStatus::Success : GitDeploymentStatus::Failed,
            'commit' => $this->commit($output['commit'] ?? null),
            'subject' => is_string($output['subject'] ?? null) ? Str::limit($output['subject'], 250) : null,
            'log' => $succeeded ? (is_string($output['log'] ?? null) ? $output['log'] : null) : (string) $task->error,
            'finished_at' => now(),
        ])->save();

        $changes = ['status' => $succeeded ? GitRepositoryStatus::Active : GitRepositoryStatus::Failed];

        if ($succeeded) {
            $changes += [
                'last_commit' => $deployment->commit,
                'last_subject' => $deployment->subject,
                'last_deployed_at' => now(),
            ];
        }

        $repository->forceFill($changes)->save();

        $this->prune($repository);

        if ($succeeded) {
            $this->restartApp($repository, $deployment);
            $this->restartWorkers($repository, $deployment);
        }

        if ($repository->redeploy) {
            try {
                $this->deploy($repository, $deployment->trigger, $deployment->actor);
            } catch (ValidationException) {
                $repository->forceFill(['redeploy' => false])->save();
            }
        }
    }

    /**
     * Restart the Node.js or Python app of the repository's domain, so it
     * runs the code just deployed. A Python app installs its packages first,
     * in case requirements.txt changed.
     */
    private function restartApp(GitRepository $repository, GitDeployment $deployment): void
    {
        $domain = $repository->domain;

        if ($domain === null) {
            return;
        }

        $actor = $deployment->actor ?? $repository->account;

        try {
            if ($domain->nodeApp?->enabled) {
                $this->nodeApps->restart($domain, $actor);
                $note = __('The Node.js app of :domain restarts.', ['domain' => $domain->name]);
            } elseif ($domain->pythonApp?->enabled) {
                $this->pythonApps->installPackages($domain, $actor);
                $note = __('The Python app of :domain installs its packages and restarts.', ['domain' => $domain->name]);
            } else {
                return;
            }
        } catch (ValidationException $exception) {
            $note = __('The app of :domain did not restart: :reason', [
                'domain' => $domain->name,
                'reason' => collect($exception->errors())->flatten()->first(),
            ]);
        }

        $this->note($deployment, $note);
    }

    /**
     * Restart the background processes of the repository's domain: a queue
     * worker keeps running the code it started with.
     */
    private function restartWorkers(GitRepository $repository, GitDeployment $deployment): void
    {
        $domain = $repository->domain;

        if ($domain === null) {
            return;
        }

        $restarted = $this->workers->restartOf($domain, $deployment->actor ?? $repository->account);

        if ($restarted > 0) {
            $this->note($deployment, trans_choice(':count background process of :domain restarts.|:count background processes of :domain restart.', $restarted, ['domain' => $domain->name]));
        }
    }

    /**
     * Add what happened after the deploy to its log.
     */
    private function note(GitDeployment $deployment, string $note): void
    {
        $deployment->forceFill(['log' => trim(($deployment->log ?? '')."\n\n==> ".$note)])->save();
    }

    /**
     * Keep the latest deploys of a repository only.
     */
    private function prune(GitRepository $repository): void
    {
        $kept = $repository->deployments()
            ->limit(GitRepository::KEPT_DEPLOYMENTS)
            ->pluck('id');

        GitDeployment::query()
            ->where('git_repository_id', $repository->id)
            ->whereNotIn('id', $kept)
            ->delete();
    }

    /**
     * @throws ValidationException
     */
    private function ensureIdle(GitRepository $repository): void
    {
        if ($repository->status === GitRepositoryStatus::Deploying) {
            throw ValidationException::withMessages(['deploy' => __('Wait for the deploy to finish.')]);
        }
    }

    /**
     * The account's domain the repository restarts the app of, if any.
     *
     * @throws ValidationException
     */
    private function domainOf(User $account, mixed $domainId): ?Domain
    {
        if ($domainId === null || $domainId === '') {
            return null;
        }

        $domain = $account->domains()->whereKey($domainId)->first();

        if ($domain === null || ! $domain->hasOwnFolder()) {
            throw ValidationException::withMessages(['domain_id' => __('Choose one of your domains with a folder of its own.')]);
        }

        return $domain;
    }

    /**
     * A folder may hold one repository, and none inside another's.
     *
     * @throws ValidationException
     */
    private function ensureFolderIsFree(User $account, string $folder, ?GitRepository $except = null): void
    {
        if ($this->folderOverlaps($account, $folder, $except)) {
            throw ValidationException::withMessages(['folder' => __('Another repository deploys to this folder, or to a folder around or inside it.')]);
        }
    }

    private function folderOverlaps(User $account, string $folder, ?GitRepository $except = null): bool
    {
        return $account->gitRepositories()
            ->when($except !== null, fn ($query) => $query->whereKeyNot($except->id))
            ->pluck('folder')
            ->contains(fn (string $other): bool => $other === $folder
                || str_starts_with($folder, $other.'/')
                || str_starts_with($other, $folder.'/'));
    }

    private function newKeyId(): string
    {
        return strtolower(Str::random(20));
    }

    private function newWebhookToken(): string
    {
        do {
            $token = Str::random(48);
        } while (GitRepository::query()->where('webhook_token', $token)->exists());

        return $token;
    }

    private function commit(mixed $commit): ?string
    {
        return is_string($commit) && preg_match('/^[0-9a-f]{40}$/D', $commit) === 1 ? $commit : null;
    }
}
