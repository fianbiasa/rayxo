<?php

namespace Tests\Feature\Domains;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\SslSource;
use App\Enums\SslStatus;
use App\Enums\TaskStatus;
use App\Jobs\DeliverAlert;
use App\Jobs\RunAgentTask;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\NotificationChannel;
use App\Models\Task;
use App\Models\User;
use App\Services\DomainService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Queue;
use Mockery;
use Tests\TestCase;

/**
 * The queue is faked so that follow-up tasks are recorded rather than run;
 * each test runs the task under test against a mocked agent itself.
 */
class ApplySslTaskResultTest extends TestCase
{
    use RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
    }

    public function test_an_issued_certificate_is_recorded_and_the_website_switched_to_https()
    {
        $account = User::factory()->create(['username' => 'budi']);
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'example.com']);
        $admin = User::factory()->admin()->create();

        $this->app->make(DomainService::class)->requestSsl($domain, $admin);
        $this->runTask($this->soleTask('ssl.issue'), [
            'names' => ['example.com', 'www.example.com'],
            'expires_at' => '2027-02-05T10:30:00+07:00',
        ]);

        $domain->refresh();

        $this->assertSame(SslStatus::Active, $domain->ssl_status);
        $this->assertSame(['example.com', 'www.example.com'], $domain->ssl_names);
        $this->assertSame('2027-02-05T03:30:00+00:00', $domain->ssl_expires_at->toIso8601String());
        $this->assertNull($domain->ssl_error);

        $apply = $this->soleTask('web.apply_domain');

        $this->assertSame([
            'username' => 'budi',
            'domain' => 'example.com',
            'php_version' => '8.4',
            'ssl' => true,
            'force_https' => false,
        ], $apply->payload);
        $this->assertSame($account->id, $apply->user_id);
        $this->assertSame($admin->id, $apply->actor_id);

        Queue::assertPushed(RunAgentTask::class, fn (RunAgentTask $job) => $job->task->is($apply));
    }

    public function test_a_wildcard_that_fell_back_to_a_standard_certificate_is_recorded()
    {
        $account = User::factory()->create(['username' => 'budi']);
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'example.com']);
        $admin = User::factory()->admin()->create();

        $this->app->make(DomainService::class)->requestSsl($domain, $admin);
        $this->runTask($this->soleTask('ssl.issue'), [
            'names' => ['example.com', 'www.example.com'],
            'expires_at' => '2027-02-05T10:30:00Z',
            'wildcard_fallback' => true,
        ]);

        $domain->refresh();

        $this->assertSame(SslStatus::Active, $domain->ssl_status);
        $this->assertFalse($domain->hasWildcardCertificate());
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'domain.ssl_fell_back', 'actor_id' => $admin->id]);
    }

    public function test_a_failed_certificate_request_keeps_the_agents_error()
    {
        $account = User::factory()->create();
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'example.com']);

        $this->app->make(DomainService::class)->requestSsl($domain, $account);
        $this->runTask($this->soleTask('ssl.issue'), new AgentException('example.com does not point to this server yet.'));

        $domain->refresh();

        $this->assertSame(SslStatus::Failed, $domain->ssl_status);
        $this->assertSame('example.com does not point to this server yet.', $domain->ssl_error);
        $this->assertSame(DomainStatus::Active, $domain->status);
        $this->assertFalse(Task::query()->where('action', 'web.apply_domain')->exists());
    }

    public function test_a_website_whose_certificate_is_missing_gets_a_new_one_from_lets_encrypt()
    {
        $account = User::factory()->create(['username' => 'budi']);
        NotificationChannel::factory()->for($account)->create();
        $domain = Domain::factory()->for($account, 'account')->create([
            'name' => 'example.com',
            'ssl_status' => SslStatus::Active,
            'ssl_source' => SslSource::LetsEncrypt,
            'ssl_names' => ['example.com', '*.example.com'],
            'ssl_expires_at' => '2027-02-05T03:30:00Z',
            'force_https' => true,
        ]);

        $this->app->make(DomainService::class)->reapplyAll();
        $apply = $this->soleTask('web.apply_domain');
        $this->assertTrue($apply->payload['certificate_optional']);

        $this->runTask($apply, ['domain' => 'example.com', 'without_certificate' => true]);

        $domain->refresh();
        $this->assertSame([DomainStatus::Active, SslStatus::Pending], [$domain->status, $domain->ssl_status]);
        $this->assertNull($domain->ssl_expires_at);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'domain.ssl_missing']);

        $issue = $this->soleTask('ssl.issue');
        $this->assertTrue($issue->payload['wildcard']);

        // The DNS still points to the old server. Nobody asked for this
        // certificate, so the customer gets no alert about it.
        $this->runTask($issue, new AgentException('example.com does not reach this server over HTTP'));

        $domain->refresh();
        $this->assertSame(SslStatus::Failed, $domain->ssl_status);
        $this->assertSame('example.com does not reach this server over HTTP', $domain->ssl_error);
        Queue::assertNotPushed(DeliverAlert::class);

        // Asked for by hand later, it works, and HTTPS is forced as before.
        Task::query()->delete();
        $this->app->make(DomainService::class)->requestSsl($domain, $account);
        $this->runTask($this->soleTask('ssl.issue'), ['names' => ['example.com'], 'expires_at' => '2027-03-05T10:30:00Z']);

        $this->assertSame([true, true], array_values(Arr::only($this->soleTask('web.apply_domain')->payload, ['ssl', 'force_https'])));
    }

    public function test_a_missing_certificate_the_customer_brought_must_be_installed_again()
    {
        $domain = Domain::factory()->create(['ssl_status' => SslStatus::Active, 'ssl_source' => SslSource::Custom]);

        $this->app->make(DomainService::class)->reapplyAll();
        $this->runTask($this->soleTask('web.apply_domain'), ['without_certificate' => true]);

        $domain->refresh();
        $this->assertSame([SslStatus::Failed, null], [$domain->ssl_status, $domain->ssl_source]);
        $this->assertSame('The certificate is not on this server. Install it again.', $domain->ssl_error);
        $this->assertSame(0, Task::query()->where('action', 'ssl.issue')->count());
    }

    public function test_a_missing_certificate_is_not_asked_for_while_the_account_is_suspended()
    {
        $account = User::factory()->suspended()->create();
        $domain = Domain::factory()->for($account, 'account')->create(['ssl_status' => SslStatus::Active, 'ssl_source' => SslSource::LetsEncrypt]);

        $this->app->make(DomainService::class)->reapplyAll();
        $this->runTask($this->soleTask('web.apply_domain'), ['without_certificate' => true]);

        $this->assertSame(SslStatus::Failed, $domain->fresh()->ssl_status);
        $this->assertSame(0, Task::query()->where('action', 'ssl.issue')->count());
    }

    public function test_a_certificate_issued_while_the_account_is_being_deleted_is_not_applied()
    {
        $account = User::factory()->create();
        $domain = Domain::factory()->for($account, 'account')->create();

        $this->app->make(DomainService::class)->requestSsl($domain, $account);
        $account->forceFill(['status' => AccountStatus::Deleting])->save();
        $this->runTask($this->soleTask('ssl.issue'), ['names' => [$domain->name], 'expires_at' => '2027-02-05T10:30:00Z']);

        $this->assertSame(SslStatus::Active, $domain->fresh()->ssl_status);
        $this->assertFalse(Task::query()->where('action', 'web.apply_domain')->exists());
    }

    public function test_a_removed_certificate_is_deleted_once_the_website_no_longer_uses_it()
    {
        $account = User::factory()->create(['username' => 'budi']);
        $domain = Domain::factory()->for($account, 'account')->sslActive()->create(['name' => 'example.com']);
        $admin = User::factory()->admin()->create();

        $this->app->make(DomainService::class)->removeSsl($domain, $admin);
        $this->runTask($this->soleTask('web.apply_domain'), []);

        $this->assertSame(SslStatus::Removing, $domain->fresh()->ssl_status);

        $delete = $this->soleTask('ssl.delete');

        $this->assertSame(['username' => 'budi', 'domain' => 'example.com'], $delete->payload);
        $this->assertSame($account->id, $delete->user_id);
        $this->assertSame($admin->id, $delete->actor_id);

        Queue::assertPushed(RunAgentTask::class, fn (RunAgentTask $job) => $job->task->is($delete));

        $this->runTask($delete, []);

        $domain->refresh();

        $this->assertNull($domain->ssl_status);
        $this->assertNull($domain->ssl_names);
        $this->assertNull($domain->ssl_expires_at);
        $this->assertNull($domain->ssl_error);
        $this->assertFalse($domain->force_https);
        $this->assertSame(DomainStatus::Active, $domain->status);
    }

    public function test_a_certificate_the_agent_could_not_delete_is_still_no_longer_used()
    {
        $account = User::factory()->create();
        $domain = Domain::factory()->for($account, 'account')->sslActive()->create();

        $this->app->make(DomainService::class)->removeSsl($domain, $account);
        $this->runTask($this->soleTask('web.apply_domain'), []);

        $delete = $this->soleTask('ssl.delete');
        $this->runTask($delete, new AgentException('certbot delete failed'));

        $this->assertNull($domain->fresh()->ssl_status);
        $this->assertSame(TaskStatus::Failed, $delete->fresh()->status);
        $this->assertSame('certbot delete failed', $delete->fresh()->error);
    }

    public function test_a_certificate_stays_active_when_the_website_could_not_stop_using_it()
    {
        $account = User::factory()->create();
        $domain = Domain::factory()->for($account, 'account')->sslActive()->create();

        $this->app->make(DomainService::class)->removeSsl($domain, $account);
        $this->runTask($this->soleTask('web.apply_domain'), new AgentException('nginx -t failed'));

        $this->assertSame(SslStatus::Active, $domain->fresh()->ssl_status);
        $this->assertFalse(Task::query()->where('action', 'ssl.delete')->exists());
    }

    public function test_an_earlier_apply_with_the_certificate_does_not_delete_it()
    {
        $account = User::factory()->create();
        $domain = Domain::factory()->for($account, 'account')->sslActive()->create();
        $domains = $this->app->make(DomainService::class);

        $domains->setForceHttps($domain, true, $account);
        $domains->removeSsl($domain, $account);

        $applies = Task::query()->where('action', 'web.apply_domain')->get();
        $withCertificate = $applies->sole(fn (Task $task) => $task->payload['ssl'] === true);
        $withoutCertificate = $applies->sole(fn (Task $task) => $task->payload['ssl'] === false);

        $this->runTask($withCertificate, []);

        $this->assertFalse(Task::query()->where('action', 'ssl.delete')->exists());

        $this->runTask($withoutCertificate, []);

        $this->assertTrue(Task::query()->where('action', 'ssl.delete')->exists());
    }

    /**
     * Run the task's job as the queue worker would, with the agent answering
     * the task's exact payload.
     *
     * @param  array<string, mixed>|AgentException  $result
     */
    private function runTask(Task $task, array|AgentException $result): void
    {
        $agent = Mockery::mock(AgentClient::class);
        $call = $agent->shouldReceive('call')->once()->with($task->action, $task->payload, config('agent.task_timeout'));

        $result instanceof AgentException ? $call->andThrow($result) : $call->andReturn($result);

        (new RunAgentTask($task))->handle($agent);
    }

    private function soleTask(string $action): Task
    {
        return Task::query()->where('action', $action)->sole();
    }
}
