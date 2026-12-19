<?php

namespace Tests\Feature\Git;

use App\Enums\AccountStatus;
use App\Enums\GitDeployTrigger;
use App\Enums\GitRepositoryStatus;
use App\Enums\TaskStatus;
use App\Models\GitDeployment;
use App\Models\GitRepository;
use App\Models\Task;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;
use Tests\TestCase;

class GitWebhookTest extends TestCase
{
    use RefreshDatabase;

    private GitRepository $repository;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $account = User::factory()->create(['username' => 'budi']);
        $this->repository = GitRepository::factory()->for($account, 'account')->create(['branch' => 'main']);
    }

    /**
     * Post a raw body to a webhook, with the headers a Git server sends.
     *
     * @param  array<string, string>  $headers
     * @param  array<string, string>  $form
     */
    private function deliver(string $body, array $headers, ?string $token = null, array $form = []): TestResponse
    {
        $server = ['CONTENT_TYPE' => $form === [] ? 'application/json' : 'application/x-www-form-urlencoded'];

        foreach ($headers as $name => $value) {
            $server['HTTP_'.strtoupper(str_replace('-', '_', $name))] = $value;
        }

        return $this->call('POST', route('git.webhook', $token ?? $this->repository->webhook_token), $form, [], [], $server, $body);
    }

    private function signature(string $body, ?string $secret = null): string
    {
        return hash_hmac('sha256', $body, $secret ?? $this->repository->webhook_secret);
    }

    /**
     * @param  array<string, mixed>  $payload
     */
    private function github(array $payload, string $event = 'push', ?string $secret = null): TestResponse
    {
        $body = (string) json_encode($payload);

        return $this->deliver($body, [
            'X-GitHub-Event' => $event,
            'X-Hub-Signature-256' => 'sha256='.$this->signature($body, $secret),
        ]);
    }

    /**
     * @return array<string, mixed>
     */
    private function push(string $ref = 'refs/heads/main'): array
    {
        return ['ref' => $ref, 'after' => '0123456789abcdef0123456789abcdef01234567', 'deleted' => false];
    }

    private function deploys(): int
    {
        return Task::query()->where('action', 'git.deploy')->where('status', TaskStatus::Queued)->count();
    }

    public function test_a_signed_push_to_the_branch_deploys_it()
    {
        $this->github($this->push())
            ->assertStatus(202)
            ->assertJson(['message' => 'The branch is being deployed.']);

        $this->assertSame(1, $this->deploys());
        $deployment = GitDeployment::query()->sole();
        $this->assertSame(GitDeployTrigger::Webhook, $deployment->trigger);
        $this->assertNull($deployment->actor_id);
        $this->assertSame(GitRepositoryStatus::Deploying, $this->repository->refresh()->status);
    }

    public function test_a_delivery_not_signed_with_the_secret_is_refused()
    {
        $body = (string) json_encode($this->push());

        $this->github($this->push(), secret: 'not the secret')->assertForbidden();
        $this->deliver($body, ['X-GitHub-Event' => 'push'])->assertForbidden();
        $this->deliver($body, ['X-GitHub-Event' => 'push', 'X-Hub-Signature-256' => 'sha256='])->assertForbidden();
        // A signature of another body.
        $this->deliver($body, ['X-GitHub-Event' => 'push', 'X-Hub-Signature-256' => 'sha256='.$this->signature('{}')])->assertForbidden();

        $this->assertSame(0, $this->deploys());
    }

    public function test_an_unknown_webhook_is_not_found()
    {
        $this->deliver('{}', [], str_repeat('a', 48))->assertNotFound();
        $this->deliver('{}', [], 'short')->assertNotFound();

        $this->assertSame(0, $this->deploys());
    }

    public function test_a_ping_is_answered_and_deploys_nothing()
    {
        $this->github(['zen' => 'Keep it logically awesome.'], 'ping')->assertOk()->assertJson(['message' => 'The webhook works.']);

        $this->assertSame(0, $this->deploys());
    }

    public function test_other_events_branches_tags_and_deleted_branches_deploy_nothing()
    {
        $this->github(['action' => 'opened'], 'issues')->assertStatus(202);
        $this->github($this->push('refs/heads/develop'))->assertStatus(202)->assertJson(['message' => 'The push is to develop, not to main; nothing to deploy.']);
        $this->github($this->push('refs/tags/v1.0.0'))->assertStatus(202);
        $this->github(['ref' => 'refs/heads/main', 'after' => str_repeat('0', 40), 'deleted' => true])->assertStatus(202);

        $this->assertSame(0, $this->deploys());
    }

    public function test_pushes_in_a_burst_are_merged_into_one_next_deploy()
    {
        $this->github($this->push())->assertStatus(202);
        $this->github($this->push())->assertStatus(202)->assertJson(['message' => 'A deploy is running; the branch deploys again when it is done.']);
        $this->github($this->push())->assertStatus(202);

        $this->assertSame(1, $this->deploys());
        $this->assertTrue($this->repository->refresh()->redeploy);
    }

    public function test_gitlab_sends_the_secret_as_its_token()
    {
        $body = (string) json_encode($this->push());

        $this->deliver($body, ['X-Gitlab-Event' => 'Push Hook', 'X-Gitlab-Token' => 'wrong'])->assertForbidden();
        $this->deliver($body, ['X-Gitlab-Event' => 'Push Hook', 'X-Gitlab-Token' => $this->repository->webhook_secret])->assertStatus(202);

        $this->assertSame(1, $this->deploys());
    }

    public function test_gitea_signs_with_plain_hex()
    {
        $body = (string) json_encode($this->push());

        $this->deliver($body, ['X-Gitea-Event' => 'push', 'X-Gitea-Signature' => $this->signature($body)])->assertStatus(202);

        $this->assertSame(1, $this->deploys());
    }

    public function test_bitbucket_names_the_branch_in_its_changes()
    {
        $body = (string) json_encode(['push' => ['changes' => [['new' => ['type' => 'branch', 'name' => 'main']]]]]);

        $this->deliver($body, ['X-Event-Key' => 'repo:push', 'X-Hub-Signature' => 'sha256='.$this->signature($body)])->assertStatus(202);

        $this->assertSame(1, $this->deploys());
    }

    public function test_a_push_sent_as_a_form_deploys_too()
    {
        $json = (string) json_encode($this->push());
        $body = 'payload='.urlencode($json);

        $this->deliver($body, [
            'X-GitHub-Event' => 'push',
            'X-Hub-Signature-256' => 'sha256='.$this->signature($body),
        ], form: ['payload' => $json])->assertStatus(202);

        $this->assertSame(1, $this->deploys());
    }

    public function test_a_suspended_accounts_webhook_deploys_nothing()
    {
        $this->repository->account->forceFill(['status' => AccountStatus::Suspended])->save();

        $this->github($this->push())->assertForbidden();

        $this->assertSame(0, $this->deploys());
    }

    public function test_an_ssh_repository_without_its_key_says_so()
    {
        $this->repository->forceFill(['url' => 'git@github.com:budi/site.git', 'public_key' => null])->save();

        $this->github($this->push())->assertStatus(409)->assertJson(['message' => 'The deploy key is not ready yet.']);

        $this->assertSame(0, $this->deploys());
    }

    public function test_a_webhook_takes_a_limited_number_of_deliveries_a_minute()
    {
        foreach (range(1, 30) as $ignored) {
            $this->github(['action' => 'opened'], 'issues')->assertStatus(202);
        }

        $this->github($this->push())->assertTooManyRequests();

        $this->assertSame(0, $this->deploys());
    }
}
