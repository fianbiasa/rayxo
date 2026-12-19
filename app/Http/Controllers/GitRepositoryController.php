<?php

namespace App\Http\Controllers;

use App\Enums\GitDeployTrigger;
use App\Http\Requests\GitRepositoryRequest;
use App\Models\Domain;
use App\Models\GitDeployment;
use App\Models\GitRepository;
use App\Models\User;
use App\Services\GitDeployService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

class GitRepositoryController extends Controller
{
    /**
     * How many of a repository's deploys the page lists.
     */
    private const LISTED_DEPLOYMENTS = 10;

    public function __construct(private GitDeployService $git) {}

    /**
     * List the signed-in account's repositories with their webhook, deploy
     * key and latest deploys. The log of one deploy is sent when asked for.
     */
    public function index(Request $request): Response
    {
        /** @var User $account */
        $account = $request->user();

        $repositories = $account->gitRepositories()
            ->with(['domain', 'deployments' => fn ($query) => $query->with('actor')->limit(self::LISTED_DEPLOYMENTS)])
            ->orderBy('id')
            ->get();

        return Inertia::render('git/index', [
            'repositories' => $repositories->map(fn (GitRepository $repository): array => [
                'id' => $repository->id,
                'url' => $repository->url,
                'branch' => $repository->branch,
                'folder' => $repository->folder,
                'post_deploy_command' => $repository->post_deploy_command,
                'domain_id' => $repository->domain_id,
                'domain' => $repository->domain?->name,
                'uses_ssh' => $repository->usesSsh(),
                'public_key' => $repository->public_key,
                'key_error' => $repository->key_error,
                'status' => $repository->status->value,
                'redeploy' => $repository->redeploy,
                'last_commit' => $repository->last_commit,
                'last_subject' => $repository->last_subject,
                'last_deployed_at' => $repository->last_deployed_at?->toIso8601String(),
                'webhook_url' => route('git.webhook', $repository->webhook_token),
                'webhook_secret' => $repository->webhook_secret,
                'deployments' => $repository->deployments
                    ->map(fn (GitDeployment $deployment): array => [
                        'id' => $deployment->id,
                        'trigger' => $deployment->trigger->value,
                        'status' => $deployment->status->value,
                        'commit' => $deployment->commit,
                        'subject' => $deployment->subject,
                        'actor' => $deployment->actor?->username,
                        'created_at' => $deployment->created_at?->toIso8601String(),
                        'finished_at' => $deployment->finished_at?->toIso8601String(),
                    ])
                    ->values(),
            ]),
            'domains' => $account->domains()
                ->orderBy('name')
                ->get()
                ->filter(fn (Domain $domain): bool => $domain->hasOwnFolder())
                ->map(fn (Domain $domain): array => [
                    'id' => $domain->id,
                    'name' => $domain->name,
                    'folder' => $domain->documentRoot(),
                ])
                ->values(),
            'home' => '/home/'.$account->username,
            'max_repositories' => GitDeployService::MAX_REPOSITORIES,
            'log' => Inertia::optional(fn (): ?array => $this->log($request, $account)),
        ]);
    }

    /**
     * Add a repository: an HTTPS one deploys at once, an SSH one gets its
     * deploy key made first.
     */
    public function store(GitRepositoryRequest $request): RedirectResponse
    {
        /** @var User $account */
        $account = $request->user();

        $repository = $this->git->create($account, $request->validated(), $account);

        Inertia::flash('toast', ['type' => 'success', 'message' => $repository->usesSsh()
            ? __('The repository was added. Add its deploy key to the Git server, then deploy it.')
            : __('The repository was added and is being deployed.')]);

        return to_route('git.index');
    }

    /**
     * Change a repository.
     */
    public function update(GitRepositoryRequest $request, GitRepository $gitRepository): RedirectResponse
    {
        $this->git->update($gitRepository, $request->validated(), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The repository was saved.')]);

        return back();
    }

    /**
     * Stop deploying from a repository; its files stay.
     */
    public function destroy(Request $request, GitRepository $gitRepository): RedirectResponse
    {
        Gate::authorize('delete', $gitRepository);

        $this->git->delete($gitRepository, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The repository was removed. Its files stay in :folder.', ['folder' => $gitRepository->folder])]);

        return back();
    }

    /**
     * Deploy the repository's branch now.
     */
    public function deploy(Request $request, GitRepository $gitRepository): RedirectResponse
    {
        Gate::authorize('update', $gitRepository);

        $result = $this->git->deploy($gitRepository, GitDeployTrigger::Manual, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => $result === 'merged'
            ? __('A deploy is running; the branch deploys again when it is done.')
            : __('The repository is being deployed.')]);

        return back();
    }

    /**
     * Make a new webhook address and secret.
     */
    public function renewWebhook(Request $request, GitRepository $gitRepository): RedirectResponse
    {
        Gate::authorize('update', $gitRepository);

        $this->git->renewWebhook($gitRepository, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The webhook has a new address and secret. Change them on the Git server too.')]);

        return back();
    }

    /**
     * Make a new deploy key.
     */
    public function replaceKey(Request $request, GitRepository $gitRepository): RedirectResponse
    {
        Gate::authorize('update', $gitRepository);

        $this->git->replaceKey($gitRepository, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('A new deploy key is being made. Add it to the Git server in place of the old one.')]);

        return back();
    }

    /**
     * The log of the deploy asked for, when it is one of the account's.
     *
     * @return array{id: int, log: string|null}|null
     */
    private function log(Request $request, User $account): ?array
    {
        $id = $request->integer('deployment');

        if ($id <= 0) {
            return null;
        }

        $deployment = GitDeployment::query()
            ->whereKey($id)
            ->whereHas('repository', fn ($query) => $query->where('user_id', $account->id))
            ->first();

        return $deployment === null ? null : ['id' => $deployment->id, 'log' => $deployment->log];
    }
}
