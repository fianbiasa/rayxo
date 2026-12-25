<?php

namespace Tests\Feature\Admin;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Jobs\DeliverAlert;
use App\Models\NotificationChannel;
use App\Models\Setting;
use App\Models\User;
use App\Services\SoftwareService;
use App\Services\UpdateService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Mockery\MockInterface;
use Tests\TestCase;

class CheckUpdatesCommandTest extends TestCase
{
    use RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();

        Cache::flush();
        $this->agent([]);
    }

    /**
     * A server with these PHP versions, as [release, release after an update,
     * packages to update], or one whose agent cannot tell.
     *
     * @param  array<string, array{string, string, int}>|null  $php
     */
    private function agent(?array $php): void
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(
            fn (string $method): array => match (true) {
                $method === 'system.info' => ['agent_version' => 'dev'],
                $method === 'software.status' && $php === null => throw new AgentException('apt is busy'),
                $method === 'software.status' => ['php' => array_map(fn (string $version): array => [
                    'version' => $version,
                    'installed' => true,
                    'release' => $php[$version][0],
                    'update_release' => $php[$version][1],
                    'update_packages' => $php[$version][2],
                ], array_keys($php))],
                default => [],
            },
        ));
    }

    /**
     * The alerts queued so far, each as its subject and body.
     *
     * @return list<string>
     */
    private function alerts(): array
    {
        return Queue::pushed(DeliverAlert::class)->map(fn (DeliverAlert $job): string => $job->subject.': '.$job->body)->values()->all();
    }

    /**
     * @param  list<string>  $versions
     */
    private function fakeReleases(array $versions): void
    {
        $body = array_map(fn (string $version): array => [
            'tag_name' => 'v'.$version,
            'name' => 'RAYXO '.$version,
            'html_url' => 'https://github.com/fianbiasa/rayxo/releases/tag/v'.$version,
            'published_at' => '2026-11-20T00:00:00Z',
            'draft' => false,
            'prerelease' => false,
            'assets' => [],
        ], $versions);

        Http::fake(['api.github.com/*' => Http::response($body, 200)]);
    }

    public function test_it_notifies_admins_about_a_newer_release_once()
    {
        Queue::fake();
        $this->fakeReleases(['0.9.0']);

        $admin = User::factory()->admin()->create();
        NotificationChannel::factory()->for($admin)->create(['target' => 'admin@example.test']);

        $this->artisan('rayxo:check-updates')->assertSuccessful();

        Queue::assertPushed(DeliverAlert::class, 1);
        $this->assertDatabaseHas(Setting::class, ['key' => UpdateService::LAST_NOTIFIED, 'value' => json_encode('0.9.0')]);

        // Running it again announces nothing new for the same version.
        $this->artisan('rayxo:check-updates')->assertSuccessful();

        Queue::assertPushed(DeliverAlert::class, 1);
    }

    public function test_it_is_quiet_when_there_is_no_newer_release()
    {
        Queue::fake();
        $this->fakeReleases([]);

        $admin = User::factory()->admin()->create();
        NotificationChannel::factory()->for($admin)->create(['target' => 'admin@example.test']);

        $this->artisan('rayxo:check-updates')->assertSuccessful();

        Queue::assertNotPushed(DeliverAlert::class);
        $this->assertDatabaseMissing(Setting::class, ['key' => UpdateService::LAST_NOTIFIED]);
    }

    public function test_it_announces_each_newer_php_release_once()
    {
        Queue::fake();
        $this->fakeReleases([]);
        NotificationChannel::factory()->for(User::factory()->admin()->create())->create(['target' => 'admin@example.test']);

        // A newer build of the same release is not worth an alert.
        $this->agent(['7.4' => ['7.4.33', '7.4.33', 16], '8.3' => ['8.3.37', '8.3.38', 17], '8.4' => ['8.4.29', '', 0]]);

        $this->artisan('rayxo:check-updates')->assertSuccessful();
        Cache::flush();
        $this->artisan('rayxo:check-updates')->assertSuccessful();

        $first = 'PHP update available: Newer PHP releases can be installed from the Software page in the panel: PHP 8.3.37 → 8.3.38.';
        $this->assertSame([$first], $this->alerts());

        // One more version has a newer release; the alert names both.
        $this->agent(['8.3' => ['8.3.37', '8.3.38', 17], '8.5' => ['8.5.13', '8.5.14', 15]]);
        $this->artisan('rayxo:check-updates')->assertSuccessful();

        $this->assertSame([$first, 'PHP update available: Newer PHP releases can be installed from the Software page in the panel: PHP 8.3.37 → 8.3.38, PHP 8.5.13 → 8.5.14.'], $this->alerts());

        // 8.3 is updated, and nothing is new.
        $this->agent(['8.3' => ['8.3.38', '', 0], '8.5' => ['8.5.13', '8.5.14', 15]]);
        $this->artisan('rayxo:check-updates')->assertSuccessful();

        $this->assertCount(2, $this->alerts());
        $this->assertSame(['8.3' => '8.3.38', '8.5' => '8.5.14'], Setting::query()->where('key', SoftwareService::ANNOUNCED)->value('value'));
    }

    public function test_a_panel_release_is_announced_when_the_php_versions_are_unknown()
    {
        Queue::fake();
        $this->fakeReleases(['0.9.0']);
        $this->agent(null);
        NotificationChannel::factory()->for(User::factory()->admin()->create())->create(['target' => 'admin@example.test']);

        $this->artisan('rayxo:check-updates')->assertSuccessful();

        $this->assertCount(1, $this->alerts());
    }
}
