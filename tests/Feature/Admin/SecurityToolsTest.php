<?php

namespace Tests\Feature\Admin;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Agent\FakeAgentClient;
use App\Console\Commands\CheckMalwareCommand;
use App\Jobs\DeliverAlert;
use App\Models\AuditLog;
use App\Models\NotificationChannel;
use App\Models\Setting;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class SecurityToolsTest extends TestCase
{
    use RefreshDatabase;

    private const FINDING = '7514f4878d55f422c5d071b9de622ea1';

    /**
     * @return array<string, array{string, string, array<string, mixed>, list<array{method: string, params: array<string, mixed>}>, string}>
     */
    public static function changes(): array
    {
        return [
            'CrowdSec on' => ['put', 'admin.brute-force.crowdsec', ['enabled' => true], [['method' => 'security.start', 'params' => ['tool' => 'crowdsec']]], 'server.crowdsec_enabled'],
            'CrowdSec off' => ['put', 'admin.brute-force.crowdsec', ['enabled' => false], [['method' => 'crowdsec.disable', 'params' => []]], 'server.crowdsec_disabled'],
            'audit on' => ['put', 'admin.security-audit.update', ['enabled' => true], [['method' => 'security.start', 'params' => ['tool' => 'lynis']]], 'server.security_audit_enabled'],
            'audit off' => ['put', 'admin.security-audit.update', ['enabled' => false], [['method' => 'lynis.disable', 'params' => []]], 'server.security_audit_disabled'],
            'audit now' => ['post', 'admin.security-audit.run', [], [['method' => 'lynis.run', 'params' => []]], 'server.security_audit_started'],
            'malware check on' => ['put', 'admin.antivirus.malware', ['enabled' => true], [['method' => 'malware.enable', 'params' => []]], 'server.malware_check_enabled'],
            'malware check off' => ['put', 'admin.antivirus.malware', ['enabled' => false], [['method' => 'malware.disable', 'params' => []]], 'server.malware_check_disabled'],
            'malware check now' => ['post', 'admin.antivirus.malware.run', [], [['method' => 'malware.scan', 'params' => []]], 'server.malware_check_started'],
            'finding to quarantine' => ['post', 'admin.antivirus.malware.quarantine', ['id' => self::FINDING], [['method' => 'malware.quarantine', 'params' => ['id' => self::FINDING]]], 'server.malware_quarantined'],
            'finding is safe' => ['post', 'admin.antivirus.malware.ignore', ['id' => self::FINDING], [['method' => 'malware.ignore', 'params' => ['id' => self::FINDING]]], 'server.malware_marked_safe'],
        ];
    }

    /**
     * @param  array<string, mixed>  $input
     * @param  list<array{method: string, params: array<string, mixed>}>  $calls
     */
    #[DataProvider('changes')]
    public function test_each_change_reaches_the_agent_and_the_audit_log(string $verb, string $route, array $input, array $calls, string $action): void
    {
        $agent = $this->app->instance(AgentClient::class, new FakeAgentClient);
        $admin = User::factory()->admin()->create();

        $this->actingAs($admin)
            ->{$verb}(route($route), $input)
            ->assertSessionHasNoErrors()
            ->assertRedirect();

        $this->assertSame($calls, $agent->calls());
        $this->assertDatabaseHas(AuditLog::class, ['action' => $action, 'actor_id' => $admin->id]);
    }

    /**
     * @return array<string, array{string, string, array<string, mixed>}>
     */
    public static function requests(): array
    {
        return array_map(fn (array $change): array => array_slice($change, 0, 3), self::changes());
    }

    /**
     * @param  array<string, mixed>  $input
     */
    #[DataProvider('requests')]
    public function test_only_administrators_change_the_tools(string $verb, string $route, array $input): void
    {
        $agent = $this->app->instance(AgentClient::class, new FakeAgentClient);

        foreach ([User::factory()->create(), User::factory()->reseller()->create()] as $user) {
            $this->actingAs($user)->{$verb}(route($route), $input)->assertForbidden();
        }

        $this->assertSame([], $agent->calls());
    }

    public function test_the_audit_page_is_for_administrators_only(): void
    {
        $this->actingAs(User::factory()->create())->get(route('admin.security-audit.index'))->assertForbidden();
    }

    public function test_the_pages_show_what_the_tools_report(): void
    {
        $this->app->instance(AgentClient::class, new FakeAgentClient);
        $this->actingAs(User::factory()->admin()->create());

        $this->get(route('admin.brute-force.index'))->assertInertia(fn (AssertableInertia $page) => $page
            ->where('crowdsec.enabled', true)
            ->where('crowdsec.shared', 14996)
            ->where('crowdsec.blocked.0.address', '203.0.113.90')
            ->where('job', null));

        $this->get(route('admin.antivirus.index'))->assertInertia(fn (AssertableInertia $page) => $page
            ->where('malware.enabled', true)
            ->where('malware.findings.0.owner', 'budi')
            ->where('malware.total', 1));

        $this->get(route('admin.security-audit.index'))->assertInertia(fn (AssertableInertia $page) => $page
            ->component('admin/security-audit/index')
            ->where('audit.report.score', 64)
            ->where('audit.report.suggestions.0.details.0', 'MaxAuthTries (set 6 to 3)')
            ->where('job', null));
    }

    public function test_a_page_shows_only_the_installation_of_its_own_tool(): void
    {
        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(fn (string $method): array => $method === 'security.job'
                ? ['job' => ['tool' => 'lynis', 'started_at' => '2026-12-25T08:24:03Z', 'running' => true, 'exit_code' => null, 'error' => '', 'log' => []]]
                : (new FakeAgentClient)->call($method));
        });
        $this->actingAs(User::factory()->admin()->create());

        $this->get(route('admin.security-audit.index'))->assertInertia(fn (AssertableInertia $page) => $page->where('job.running', true));
        $this->get(route('admin.brute-force.index'))->assertInertia(fn (AssertableInertia $page) => $page->where('job', null));
    }

    public function test_a_tool_that_does_not_answer_leaves_the_rest_of_the_page(): void
    {
        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(fn (string $method): array => str_starts_with($method, 'crowdsec.')
                ? throw new AgentException('cscli: the API does not answer')
                : (new FakeAgentClient)->call($method));
        });

        $this->actingAs(User::factory()->admin()->create())
            ->get(route('admin.brute-force.index'))
            ->assertOk()
            ->assertInertia(fn (AssertableInertia $page) => $page
                ->where('crowdsec', null)
                ->where('report.jails.0.name', 'sshd'));
    }

    /**
     * @return array<string, array{string|null, string}>
     */
    public static function refusals(): array
    {
        return [
            'changed' => ['changed', 'The file has changed since it was found, so it was left alone. Run the check again to look at its new content.'],
            'gone' => ['not_found', 'The file is no longer there, so there is nothing to do.'],
            'other' => [null, 'The change could not be made: disk is full'],
        ];
    }

    #[DataProvider('refusals')]
    public function test_why_a_file_was_not_moved_is_explained(?string $reason, string $message): void
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andThrow(new AgentException('disk is full', reason: $reason)));

        $this->actingAs(User::factory()->admin()->create())
            ->post(route('admin.antivirus.malware.quarantine'), ['id' => self::FINDING])
            ->assertSessionHasErrors(['security' => $message]);

        $this->assertDatabaseEmpty(AuditLog::class);
    }

    public function test_a_finding_is_named_by_its_id_only(): void
    {
        $agent = $this->app->instance(AgentClient::class, new FakeAgentClient);

        $this->actingAs(User::factory()->admin()->create())
            ->post(route('admin.antivirus.malware.quarantine'), ['id' => '/etc/passwd'])
            ->assertSessionHasErrors(['id']);

        $this->assertSame([], $agent->calls());
    }

    public function test_new_malware_is_reported_to_administrators_once(): void
    {
        $this->app->instance(AgentClient::class, new FakeAgentClient);
        $this->adminWithAlerts();

        $this->artisan('rayxo:check-malware')->assertSuccessful();
        $this->artisan('rayxo:check-malware')->assertSuccessful();

        Queue::assertPushed(DeliverAlert::class, 1);
        $this->assertSame([self::FINDING], Setting::query()->firstWhere('key', CheckMalwareCommand::KNOWN)?->value);
    }

    public function test_findings_wait_for_the_end_of_the_check_and_a_failed_check_is_reported(): void
    {
        $this->adminWithAlerts();
        $status = (new FakeAgentClient)->call('malware.status');

        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturn(
            [...$status, 'scan' => ['state' => 'running', 'started_at' => 1766650000]],
            [...$status, 'findings' => [], 'total' => 0, 'scan' => ['state' => 'failed', 'started_at' => 1766650000, 'finished_at' => 1766650100, 'error' => 'clamscan stopped']],
        ));

        $this->artisan('rayxo:check-malware')->assertSuccessful();
        Queue::assertNothingPushed();

        $this->artisan('rayxo:check-malware')->assertSuccessful();
        Queue::assertPushed(DeliverAlert::class, 1);
    }

    public function test_a_file_an_administrator_moved_to_the_quarantine_raises_no_virus_alert(): void
    {
        $this->adminWithAlerts();
        Setting::query()->create(['key' => 'clamav', 'value' => ['enabled' => true, 'email' => false, 'on_access' => false, 'scheduled' => false]]);

        $entry = ['id' => 'a1', 'original_path' => '/home/budi/a.php', 'owner' => 'budi', 'virus' => 'x', 'quarantined_at' => '2026-12-25T10:00:00Z'];
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->with('clamav.quarantine.list', [], 60)->andReturn(
            ['entries' => [[...$entry, 'source' => 'malware-check']]],
            ['entries' => [[...$entry, 'source' => 'malware-check'], [...$entry, 'id' => 'b2', 'source' => 'on-demand']]],
        ));

        $this->artisan('rayxo:check-virus')->assertSuccessful();
        Queue::assertNothingPushed();

        $this->artisan('rayxo:check-virus')->assertSuccessful();
        Queue::assertPushed(DeliverAlert::class, 1);
    }

    private function adminWithAlerts(): void
    {
        Queue::fake();

        NotificationChannel::factory()->for(User::factory()->admin()->create())->create(['target' => 'admin@example.test']);
    }
}
