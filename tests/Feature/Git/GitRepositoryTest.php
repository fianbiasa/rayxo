<?php

namespace Tests\Feature\Git;

use App\Enums\AccountStatus;
use App\Enums\GitDeploymentStatus;
use App\Enums\GitDeployTrigger;
use App\Enums\GitRepositoryStatus;
use App\Enums\NodeAppStatus;
use App\Enums\PythonAppStatus;
use App\Enums\PythonAppType;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\GitDeployment;
use App\Models\GitRepository;
use App\Models\NodeApp;
use App\Models\PythonApp;
use App\Models\Task;
use App\Models\User;
use App\Services\GitDeployService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Validation\ValidationException;
use Inertia\Testing\AssertableInertia as Assert;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class GitRepositoryTest extends TestCase
{
    use RefreshDatabase;

    private const COMMIT = '0123456789abcdef0123456789abcdef01234567';

    private const PUBLIC_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@host';

    private User $account;

    private Domain $domain;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com']);
    }

    /**
     * @param  array<string, mixed>  $overrides
     * @return array<string, mixed>
     */
    private function input(array $overrides = []): array
    {
        return [
            'url' => 'https://github.com/budi/site.git',
            'branch' => 'main',
            'folder' => 'domains/example.com/public_html',
            'post_deploy_command' => '',
            'domain_id' => '',
            ...$overrides,
        ];
    }

    /**
     * Mark the only queued task of action as done by the agent, as
     * RunAgentTask does.
     *
     * @param  array<string, mixed>  $output
     */
    private function finish(string $action, array $output = [], ?string $error = null): Task
    {
        $task = Task::query()->where('action', $action)->where('status', TaskStatus::Queued)->sole();

        if ($error === null) {
            $task->markSucceeded($output);
        } else {
            $task->markFailed($error);
        }

        event(new AgentTaskFinished($task));

        return $task;
    }

    /**
     * @return array{commit: string, subject: string, log: string}
     */
    private function deployed(): array
    {
        return ['commit' => self::COMMIT, 'subject' => 'Add the home page', 'log' => "==> fetching the branch\ndone"];
    }

    /**
     * @return list<string>
     */
    private function queued(string $action): array
    {
        return Task::query()->where('action', $action)->where('status', TaskStatus::Queued)->pluck('id')->all();
    }

    private function nodeApp(): NodeApp
    {
        $app = new NodeApp;
        $app->domain()->associate($this->domain);
        $app->forceFill(['entry' => 'server.js', 'enabled' => true, 'status' => NodeAppStatus::Active])->save();

        return $app;
    }

    public function test_the_page_lists_the_accounts_own_repositories_with_their_webhook()
    {
        $own = GitRepository::factory()->for($this->account, 'account')->create();
        GitRepository::factory()->create(['folder' => 'domains/other.com/public_html']);

        $this->actingAs($this->account)
            ->get(route('git.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->component('git/index')
                ->has('repositories', 1)
                ->where('repositories.0.id', $own->id)
                ->where('repositories.0.webhook_url', route('git.webhook', $own->webhook_token))
                ->where('repositories.0.webhook_secret', $own->webhook_secret)
                ->where('domains.0.folder', 'domains/example.com/public_html')
                ->missing('log'));
    }

    public function test_an_https_repository_is_added_and_deployed_at_once()
    {
        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['post_deploy_command' => "composer install --no-dev\r\nphp artisan migrate --force"]))
            ->assertRedirect(route('git.index'));

        $repository = GitRepository::query()->sole();
        $this->assertSame(GitRepositoryStatus::Deploying, $repository->status);
        $this->assertSame("composer install --no-dev\nphp artisan migrate --force", $repository->post_deploy_command);
        $this->assertMatchesRegularExpression('/^[a-z0-9]{20}$/', $repository->key_id);
        $this->assertSame([], $this->queued('git.key'));

        $task = Task::query()->where('action', 'git.deploy')->sole();
        $this->assertSame([
            'username' => 'budi',
            'key' => $repository->key_id,
            'url' => 'https://github.com/budi/site.git',
            'branch' => 'main',
            'folder' => 'domains/example.com/public_html',
            'command' => "composer install --no-dev\nphp artisan migrate --force",
        ], $task->payload);

        $deployment = GitDeployment::query()->sole();
        $this->assertSame($task->id, $deployment->task_id);
        $this->assertSame(GitDeployTrigger::Manual, $deployment->trigger);
        $this->assertSame($this->account->id, $deployment->actor_id);
        $this->assertTrue(AuditLog::query()->where('action', 'git.created')->exists());
    }

    public function test_an_ssh_repository_gets_its_deploy_key_before_it_can_deploy()
    {
        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['url' => 'git@github.com:budi/site.git']))
            ->assertRedirect(route('git.index'));

        $repository = GitRepository::query()->sole();
        $this->assertSame(GitRepositoryStatus::New, $repository->status);
        $this->assertSame([], $this->queued('git.deploy'));

        $this->actingAs($this->account)
            ->post(route('git.deploy', $repository))
            ->assertSessionHasErrors(['deploy' => 'The deploy key is not ready yet.']);

        $task = $this->finish('git.key', ['public_key' => self::PUBLIC_KEY]);
        $this->assertSame(['username' => 'budi', 'key' => $repository->key_id, 'replace' => false], $task->payload);
        $this->assertSame(self::PUBLIC_KEY, $repository->refresh()->public_key);

        $this->actingAs($this->account)
            ->post(route('git.deploy', $repository))
            ->assertSessionHasNoErrors();

        $this->assertCount(1, $this->queued('git.deploy'));
    }

    public function test_a_deploy_key_that_could_not_be_made_says_why()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create(['url' => 'git@github.com:budi/site.git', 'status' => GitRepositoryStatus::New]);

        $this->actingAs($this->account)->post(route('git.key.replace', $repository))->assertSessionHasNoErrors();
        $this->finish('git.key', error: 'could not make the deploy key; the agent log has the details');

        $repository->refresh();
        $this->assertNull($repository->public_key);
        $this->assertSame('could not make the deploy key; the agent log has the details', $repository->key_error);
    }

    /**
     * @return array<string, array{string}>
     */
    public static function refusedAddresses(): array
    {
        return [
            'local path' => ['/home/sari/site.git'],
            'file url' => ['file:///etc'],
            'plain http' => ['http://github.com/budi/site.git'],
            'git protocol' => ['git://github.com/budi/site.git'],
            'remote helper' => ['ext::sh -c touch% /tmp/pwned'],
            'option' => ['--upload-pack=touch /tmp/pwned'],
            'password in it' => ['https://budi:s3cret@github.com/budi/site.git'],
            'no path' => ['ssh://git@github.com'],
            'scp without user' => ['github.com:budi/site.git'],
            'scp option path' => ['git@github.com:-oProxyCommand=x'],
            'host is an option' => ['ssh://-oProxyCommand=x/repo'],
            'port left out' => ['ssh://git@github.com:/budi/site.git'],
            'port zero' => ['ssh://git@github.com:0/budi/site.git'],
            'query' => ['https://github.com/budi/site.git?x=1'],
        ];
    }

    #[DataProvider('refusedAddresses')]
    public function test_addresses_that_are_not_https_or_ssh_are_refused(string $url)
    {
        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['url' => $url]))
            ->assertSessionHasErrors('url');

        $this->assertSame(0, GitRepository::query()->count());
        $this->assertSame(0, Task::query()->count());
    }

    public function test_https_ssh_and_scp_like_addresses_are_taken()
    {
        foreach (['https://gitlab.example.com:8443/group/sub/site.git', 'ssh://git@git.example.com:2222/budi/site.git', 'deploy@203.0.113.7:repos/site.git'] as $index => $url) {
            $this->actingAs($this->account)
                ->post(route('git.store'), $this->input(['url' => $url, 'folder' => "domains/example.com/site{$index}"]))
                ->assertSessionHasNoErrors();
        }

        $this->assertSame(3, GitRepository::query()->count());
    }

    /**
     * @return array<string, array{string, string}>
     */
    public static function refusedSettings(): array
    {
        return [
            'folder outside domains' => ['folder', '.ssh'],
            'folder going up' => ['folder', 'domains/../.ssh'],
            'domains itself' => ['folder', 'domains'],
            'hidden folder' => ['folder', 'domains/example.com/.git'],
            'option branch' => ['branch', '--force'],
            'branch with dots' => ['branch', 'feature..x'],
            'branch lock' => ['branch', 'main.lock'],
            'head' => ['branch', 'HEAD'],
        ];
    }

    #[DataProvider('refusedSettings')]
    public function test_folders_outside_domains_and_bad_branches_are_refused(string $field, string $value)
    {
        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input([$field => $value]))
            ->assertSessionHasErrors($field);

        $this->assertSame(0, GitRepository::query()->count());
    }

    public function test_a_post_deploy_command_has_a_limit()
    {
        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['post_deploy_command' => str_repeat('x', 4001)]))
            ->assertSessionHasErrors('post_deploy_command');

        $this->assertSame(0, GitRepository::query()->count());
    }

    public function test_a_folder_holds_one_repository_and_none_inside_another()
    {
        GitRepository::factory()->for($this->account, 'account')->create(['folder' => 'domains/example.com/public_html']);

        foreach (['domains/example.com/public_html', 'domains/example.com/public_html/blog', 'domains/example.com'] as $folder) {
            $this->actingAs($this->account)
                ->post(route('git.store'), $this->input(['folder' => $folder]))
                ->assertSessionHasErrors('folder');
        }

        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['folder' => 'domains/example.com/public_html_old']))
            ->assertSessionHasNoErrors();
    }

    public function test_an_account_deploys_from_a_limited_number_of_repositories()
    {
        foreach (range(1, GitDeployService::MAX_REPOSITORIES) as $number) {
            GitRepository::factory()->for($this->account, 'account')->create(['folder' => "domains/example.com/site{$number}"]);
        }

        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['folder' => 'domains/example.com/more']))
            ->assertSessionHasErrors('url');

        $this->assertSame(GitDeployService::MAX_REPOSITORIES, GitRepository::query()->count());
    }

    public function test_another_accounts_domain_is_refused()
    {
        $other = Domain::factory()->create(['name' => 'other.com']);

        $this->actingAs($this->account)
            ->post(route('git.store'), $this->input(['domain_id' => $other->id]))
            ->assertSessionHasErrors('domain_id');

        $this->assertSame(0, GitRepository::query()->count());
    }

    public function test_another_accounts_repository_is_reported_missing()
    {
        $theirs = GitRepository::factory()->create(['folder' => 'domains/other.com/public_html']);

        $this->actingAs($this->account)->put(route('git.update', $theirs), $this->input(['branch' => 'stolen']))->assertNotFound();
        $this->actingAs($this->account)->delete(route('git.destroy', $theirs))->assertNotFound();
        $this->actingAs($this->account)->post(route('git.deploy', $theirs))->assertNotFound();
        $this->actingAs($this->account)->post(route('git.webhook.renew', $theirs))->assertNotFound();
        $this->actingAs($this->account)->post(route('git.key.replace', $theirs))->assertNotFound();

        $this->assertSame(0, Task::query()->count());
        $this->assertSame('main', $theirs->refresh()->branch);
    }

    public function test_only_hosting_accounts_have_the_page()
    {
        $this->actingAs(User::factory()->admin()->create())->get(route('git.index'))->assertForbidden();
    }

    public function test_a_deploy_asked_for_while_one_runs_is_merged_into_one_next_deploy()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create();

        foreach (range(1, 3) as $ignored) {
            $this->actingAs($this->account)->post(route('git.deploy', $repository))->assertSessionHasNoErrors();
        }

        $this->assertCount(1, $this->queued('git.deploy'));
        $this->assertTrue($repository->refresh()->redeploy);

        $this->finish('git.deploy', $this->deployed());

        $this->assertCount(1, $this->queued('git.deploy'));
        $this->assertSame(2, GitDeployment::query()->count());
        $repository->refresh();
        $this->assertSame(GitRepositoryStatus::Deploying, $repository->status);
        $this->assertFalse($repository->redeploy);
    }

    public function test_a_finished_deploy_keeps_its_commit_and_log()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create(['status' => GitRepositoryStatus::New]);

        $this->actingAs($this->account)->post(route('git.deploy', $repository));
        $this->finish('git.deploy', $this->deployed());

        $deployment = GitDeployment::query()->sole();
        $this->assertSame(GitDeploymentStatus::Success, $deployment->status);
        $this->assertSame(self::COMMIT, $deployment->commit);
        $this->assertSame('Add the home page', $deployment->subject);
        $this->assertSame("==> fetching the branch\ndone", $deployment->log);
        $this->assertNotNull($deployment->finished_at);

        $repository->refresh();
        $this->assertSame(GitRepositoryStatus::Active, $repository->status);
        $this->assertSame(self::COMMIT, $repository->last_commit);
        $this->assertNotNull($repository->last_deployed_at);
    }

    public function test_a_failed_deploy_keeps_why_as_its_log_and_the_last_good_commit()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create(['last_commit' => self::COMMIT]);

        $this->actingAs($this->account)->post(route('git.deploy', $repository));
        $this->finish('git.deploy', error: 'the branch main does not exist in the repository');

        $deployment = GitDeployment::query()->sole();
        $this->assertSame(GitDeploymentStatus::Failed, $deployment->status);
        $this->assertSame('the branch main does not exist in the repository', $deployment->log);

        $repository->refresh();
        $this->assertSame(GitRepositoryStatus::Failed, $repository->status);
        $this->assertSame(self::COMMIT, $repository->last_commit);
    }

    public function test_the_history_keeps_the_latest_deploys()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create();

        foreach (range(1, 25) as $ignored) {
            $old = new GitDeployment(['trigger' => GitDeployTrigger::Webhook, 'status' => GitDeploymentStatus::Success]);
            $old->repository()->associate($repository);
            $old->save();
        }

        $this->actingAs($this->account)->post(route('git.deploy', $repository));
        $this->finish('git.deploy', $this->deployed());

        $this->assertSame(GitRepository::KEPT_DEPLOYMENTS, GitDeployment::query()->count());
        $this->assertSame(self::COMMIT, GitDeployment::query()->latest('id')->first()?->commit);
    }

    public function test_a_deploy_restarts_the_node_app_of_the_repositorys_domain()
    {
        $this->nodeApp();
        $repository = GitRepository::factory()->for($this->account, 'account')->create(['domain_id' => $this->domain->id]);

        $this->actingAs($this->account)->post(route('git.deploy', $repository));
        $this->finish('git.deploy', $this->deployed());

        $this->assertCount(1, $this->queued('nodeapp.restart'));
        $this->assertStringContainsString('The Node.js app of example.com restarts.', (string) GitDeployment::query()->sole()->log);
    }

    public function test_a_deploy_installs_the_packages_of_the_domains_python_app_and_restarts_it()
    {
        $app = new PythonApp;
        $app->domain()->associate($this->domain);
        $app->forceFill(['type' => PythonAppType::Wsgi, 'module' => 'app:app', 'enabled' => true, 'status' => PythonAppStatus::Active])->save();
        $repository = GitRepository::factory()->for($this->account, 'account')->create(['domain_id' => $this->domain->id]);

        $this->actingAs($this->account)->post(route('git.deploy', $repository));
        $this->finish('git.deploy', $this->deployed());

        $this->assertCount(1, $this->queued('pyapp.venv'));
        $this->assertSame(PythonAppStatus::Preparing, $app->refresh()->status);
    }

    public function test_a_failed_deploy_leaves_the_app_alone()
    {
        $this->nodeApp();
        $repository = GitRepository::factory()->for($this->account, 'account')->create(['domain_id' => $this->domain->id]);

        $this->actingAs($this->account)->post(route('git.deploy', $repository));
        $this->finish('git.deploy', error: 'fetching the branch failed: fatal: unable to access');

        $this->assertSame([], $this->queued('nodeapp.restart'));
    }

    public function test_a_suspended_account_cannot_deploy()
    {
        $this->account->forceFill(['status' => AccountStatus::Suspended])->save();
        $repository = GitRepository::factory()->for($this->account, 'account')->create();

        try {
            app(GitDeployService::class)->deploy($repository, GitDeployTrigger::Manual, $this->account);
            $this->fail('A suspended account deployed.');
        } catch (ValidationException $exception) {
            $this->assertSame(['deploy' => ['The account is suspended.']], $exception->errors());
        }

        $this->assertSame(0, Task::query()->count());
    }

    public function test_a_repository_can_be_changed_but_not_while_it_deploys()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create();

        $this->actingAs($this->account)
            ->put(route('git.update', $repository), $this->input(['branch' => 'production', 'domain_id' => $this->domain->id]))
            ->assertSessionHasNoErrors();

        $repository->refresh();
        $this->assertSame('production', $repository->branch);
        $this->assertSame($this->domain->id, $repository->domain_id);

        $repository->forceFill(['status' => GitRepositoryStatus::Deploying])->save();

        $this->actingAs($this->account)
            ->put(route('git.update', $repository), $this->input(['branch' => 'main']))
            ->assertSessionHasErrors('deploy');

        $this->assertSame('production', $repository->refresh()->branch);
    }

    public function test_moving_a_repository_to_an_ssh_address_makes_its_deploy_key()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create();

        $this->actingAs($this->account)
            ->put(route('git.update', $repository), $this->input(['url' => 'git@github.com:budi/site.git']))
            ->assertSessionHasNoErrors();

        $this->assertCount(1, $this->queued('git.key'));
    }

    public function test_removing_a_repository_deletes_its_deploy_key_and_keeps_its_files()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->ssh()->create();

        $this->actingAs($this->account)->delete(route('git.destroy', $repository))->assertSessionHasNoErrors();

        $this->assertNull($repository->fresh());
        $this->assertSame(['git.remove'], Task::query()->pluck('action')->all());
        $this->assertSame(['username' => 'budi', 'key' => $repository->key_id], Task::query()->sole()->payload);
    }

    public function test_renewing_the_webhook_changes_its_address_and_secret()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create();
        [$token, $secret] = [$repository->webhook_token, $repository->webhook_secret];

        $this->actingAs($this->account)->post(route('git.webhook.renew', $repository))->assertSessionHasNoErrors();

        $repository->refresh();
        $this->assertNotSame($token, $repository->webhook_token);
        $this->assertNotSame($secret, $repository->webhook_secret);
        $this->assertNotSame($repository->webhook_secret, $repository->getRawOriginal('webhook_secret'));
    }

    public function test_the_log_of_a_deploy_is_sent_when_asked_for_and_only_the_accounts_own()
    {
        $repository = GitRepository::factory()->for($this->account, 'account')->create();
        $own = new GitDeployment(['trigger' => GitDeployTrigger::Manual, 'status' => GitDeploymentStatus::Failed]);
        $own->repository()->associate($repository);
        $own->forceFill(['log' => 'the post-deploy command failed with exit code 1'])->save();

        $theirs = new GitDeployment(['trigger' => GitDeployTrigger::Manual, 'status' => GitDeploymentStatus::Success]);
        $theirs->repository()->associate(GitRepository::factory()->create(['folder' => 'domains/other.com/public_html']));
        $theirs->forceFill(['log' => 'their output'])->save();

        $this->actingAs($this->account)
            ->get(route('git.index', ['deployment' => $own->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('log', fn (Assert $reload) => $reload
                ->where('log.id', $own->id)
                ->where('log.log', 'the post-deploy command failed with exit code 1')));

        $this->actingAs($this->account)
            ->get(route('git.index', ['deployment' => $theirs->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('log', fn (Assert $reload) => $reload->where('log', null)));
    }

    public function test_repositories_come_back_with_a_restore_of_the_accounts_backup()
    {
        $service = app(GitDeployService::class);
        $repository = GitRepository::factory()->for($this->account, 'account')->ssh()->create(['domain_id' => $this->domain->id, 'post_deploy_command' => 'npm ci']);
        $saved = $service->backupSettings($this->account);
        $settings = ['git_repositories' => [
            ...$saved,
            ['url' => 'file:///etc', 'branch' => 'main', 'folder' => 'domains/example.com/bad', 'key_id' => 'abcdefgh12'],
        ]];
        [$token, $secret, $keyId] = [$repository->webhook_token, $repository->webhook_secret, $repository->key_id];
        $repository->delete();

        $skipped = $service->bringBack($this->account, $settings);

        $back = GitRepository::query()->sole();
        $this->assertSame($keyId, $back->key_id);
        $this->assertSame($token, $back->webhook_token);
        $this->assertSame($secret, $back->webhook_secret);
        $this->assertSame(self::PUBLIC_KEY, $back->public_key);
        $this->assertSame($this->domain->id, $back->domain_id);
        $this->assertSame('npm ci', $back->post_deploy_command);
        $this->assertSame(GitRepositoryStatus::New, $back->status);
        $this->assertSame([], $this->queued('git.deploy'));
        $this->assertCount(1, $skipped);
        $this->assertStringStartsWith('The Git repository of domains/example.com/bad: ', $skipped[0]);

        // A restore over the account keeps the repository it has.
        $this->assertSame([], $service->bringBack($this->account, ['git_repositories' => $saved]));
        $this->assertSame(1, GitRepository::query()->count());
    }
}
