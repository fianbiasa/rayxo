<?php

namespace Tests\Feature\Admin;

use App\Agent\AgentClient;
use App\Agent\FakeAgentClient;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

class AntivirusTest extends TestCase
{
    use RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();

        $this->app->instance(AgentClient::class, new FakeAgentClient);
    }

    public function test_admin_can_view_the_antivirus_page(): void
    {
        $admin = User::factory()->admin()->create();

        $this->actingAs($admin)
            ->get(route('admin.antivirus.index'))
            ->assertOk();
    }

    public function test_the_page_shows_the_last_scheduled_scan_the_agent_reports(): void
    {
        $admin = User::factory()->admin()->create();

        $this->mock(AgentClient::class, function (MockInterface $mock) {
            $mock->shouldReceive('call')->with('clamav.status', [], 30)->andReturn([
                'enabled' => true, 'running' => true, 'database' => true, 'email' => false, 'on_access' => false, 'scheduled' => true,
                'scan' => ['state' => 'failed', 'started_at' => 1764448468, 'finished_at' => 1764450752, 'infected' => 0, 'accounts' => 40, 'done' => 39, 'failed' => ['budi'], 'error' => 'Communication error'],
            ]);
            $mock->shouldReceive('call')->with('clamav.quarantine.list', [], 60)->andReturn([]);
            $mock->shouldReceive('call')->with('malware.status', [], 30)->andReturn([]);
        });

        $this->actingAs($admin)
            ->get(route('admin.antivirus.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('status.scan.state', 'failed')
                ->where('status.scan.finished_at', 1764450752)
                ->where('status.scan.accounts', 40)
                ->where('status.scan.done', 39)
                ->where('status.scan.failed', ['budi'])
                ->where('status.scan.error', 'Communication error'));
    }

    public function test_an_agent_that_does_not_report_the_last_scan_shows_it_as_unknown(): void
    {
        $admin = User::factory()->admin()->create();

        // An agent from before the last scan was reported, as while an update runs.
        $this->mock(AgentClient::class, function (MockInterface $mock) {
            $mock->shouldReceive('call')->with('clamav.status', [], 30)->andReturn([
                'enabled' => true, 'running' => true, 'database' => true, 'email' => false, 'on_access' => false, 'scheduled' => true,
            ]);
            $mock->shouldReceive('call')->with('clamav.quarantine.list', [], 60)->andReturn([]);
            $mock->shouldReceive('call')->with('malware.status', [], 30)->andReturn([]);
        });

        $this->actingAs($admin)
            ->get(route('admin.antivirus.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('status.scan.state', 'unknown')
                ->where('status.scan.failed', [])
                ->where('status.scan.infected', -1));
    }

    public function test_a_non_admin_cannot_view_the_antivirus_page(): void
    {
        $user = User::factory()->create();

        $this->actingAs($user)
            ->get(route('admin.antivirus.index'))
            ->assertForbidden();
    }

    public function test_admin_can_restore_a_quarantined_file(): void
    {
        $admin = User::factory()->admin()->create();

        $this->actingAs($admin)
            ->from(route('admin.antivirus.index'))
            ->post(route('admin.antivirus.quarantine.restore'), ['id' => 'a1b2c3d4'])
            ->assertRedirect(route('admin.antivirus.index'));
    }

    public function test_restore_requires_an_id(): void
    {
        $admin = User::factory()->admin()->create();

        $this->actingAs($admin)
            ->post(route('admin.antivirus.quarantine.restore'), [])
            ->assertSessionHasErrors('id');
    }

    public function test_a_non_admin_cannot_delete_from_quarantine(): void
    {
        $user = User::factory()->create();

        $this->actingAs($user)
            ->post(route('admin.antivirus.quarantine.delete'), ['id' => 'a1b2c3d4'])
            ->assertForbidden();
    }
}
