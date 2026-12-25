<?php

namespace Tests\Feature\Admin;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Agent\FakeAgentClient;
use App\Enums\TaskStatus;
use App\Models\AuditLog;
use App\Models\CronJob;
use App\Models\Domain;
use App\Models\GitRepository;
use App\Models\Task;
use App\Models\User;
use App\Services\PhpVersionService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class SoftwareTest extends TestCase
{
    use RefreshDatabase;

    private const BUSY = 'Another change of the server is running: a panel update, a new hostname or port, or a change of its software. Try again when it is done.';

    protected function setUp(): void
    {
        parent::setUp();

        Cache::flush();
    }

    /**
     * An agent whose answers a test can change along the way: the installed
     * versions, the latest change, and why it refuses the next one.
     *
     * @param  list<string>  $versions
     */
    private function agent(array $versions = ['7.4', '8.3', '8.4']): object
    {
        $agent = new class($versions)
        {
            /** @var array<string, mixed>|null */
            public ?array $job = null;

            public ?AgentException $refusal = null;

            /** @var list<array<string, mixed>> */
            public array $started = [];

            /** @param list<string> $versions */
            public function __construct(public array $versions) {}
        };

        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(
            function (string $method, array $params = []) use ($agent): array {
                if ($method === 'software.start') {
                    if ($agent->refusal !== null) {
                        throw $agent->refusal;
                    }

                    $agent->started[] = $params;
                    $agent->job = ['operation' => $params['operation'], 'php_version' => $params['php_version'], 'running' => true];
                }

                return match ($method) {
                    'php.versions' => ['versions' => $agent->versions],
                    'software.job' => ['job' => $agent->job],
                    default => [],
                };
            },
        ));

        return $agent;
    }

    private function admin(): User
    {
        return User::factory()->admin()->create();
    }

    public function test_only_the_administrator_reaches_the_software_page()
    {
        $agent = $this->agent();

        foreach ([User::factory()->create(), User::factory()->reseller()->create()] as $user) {
            $this->actingAs($user)->get(route('admin.software.index'))->assertForbidden();
            $this->actingAs($user)->post(route('admin.software.php.install'), ['version' => '8.6'])->assertForbidden();
            $this->actingAs($user)->post(route('admin.software.php.update'))->assertForbidden();
            $this->actingAs($user)->post(route('admin.software.php.check'))->assertForbidden();
            $this->actingAs($user)->delete(route('admin.software.php.remove', '7.4'))->assertForbidden();
            $this->actingAs($user)->put(route('admin.software.php.extensions', '8.3'), ['extensions' => ['apcu']])->assertForbidden();
            $this->actingAs($user)->put(route('admin.software.ioncube'), ['enabled' => true])->assertForbidden();
        }

        $this->assertSame([], $agent->started);
    }

    public function test_the_page_shows_the_php_versions_and_what_uses_them()
    {
        $this->travelTo('2027-01-01 08:00:00');
        $this->app->instance(AgentClient::class, new FakeAgentClient);
        Domain::factory()->count(2)->create(['php_version' => '8.3']);
        CronJob::factory()->create(['command' => '/usr/bin/php7.4 artisan schedule:run']);
        CronJob::factory()->create(['command' => 'php7.40 nothing to do with it']);
        GitRepository::factory()->create(['post_deploy_command' => 'composer install && php7.4 artisan migrate --force']);

        $this->actingAs($this->admin())
            ->get(route('admin.software.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('admin/software/index')
                ->where('job', null)
                ->missing('overview')
                ->loadDeferredProps(fn (Assert $page) => $page
                    ->where('overview.command_line', '8.4')
                    ->where('overview.ioncube.enabled', false)
                    ->where('overview.software.0', ['name' => 'MariaDB', 'version' => '10.11.14'])
                    ->where('overview.php', function ($versions): bool {
                        $php = collect($versions)->keyBy('version');

                        $this->assertSame(['7.3', '7.4', '8.0', '8.1', '8.2'], $php->where('outdated', true)->pluck('version')->all());
                        $this->assertSame(['7.3', '8.6'], $php->where('installed', false)->pluck('version')->all());
                        $this->assertSame(['8.4'], $php->where('default', true)->pluck('version')->all());
                        $this->assertSame(['8.4'], $php->where('panel', true)->pluck('version')->all());
                        $this->assertSame(['8.3' => 2], $php->where('websites', '>', 0)->map(fn ($entry): int => $entry['websites'])->all());
                        $this->assertSame(['7.4' => 2], $php->where('commands', '>', 0)->map(fn ($entry): int => $entry['commands'])->all());
                        $this->assertSame(['7.4' => ['7.4.33', '7.4.33', 1], '8.3' => ['8.3.37', '8.3.38', 17]], $php->where('update_packages', '>', 0)
                            ->map(fn ($entry): array => [$entry['release'], $entry['update_release'], $entry['update_packages']])->all());

                        return true;
                    })));
    }

    public function test_an_agent_that_does_not_answer_leaves_the_page_without_an_overview()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->andThrow(new AgentException('agent is not running')));

        $this->actingAs($this->admin())
            ->get(route('admin.software.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->where('job', null)
                ->loadDeferredProps(fn (Assert $page) => $page->where('overview', null)));
    }

    public function test_a_php_version_is_installed_and_offered_to_websites_once_it_is_there()
    {
        $agent = $this->agent();
        $admin = $this->admin();
        $versions = app(PhpVersionService::class);
        $this->assertSame(['7.4', '8.3', '8.4'], $versions->available());

        $this->actingAs($admin)
            ->post(route('admin.software.php.install'), ['version' => '8.6'])
            ->assertSessionHasNoErrors()
            ->assertInertiaFlash('toast.message', 'Installing PHP 8.6 has started; follow it on this page.');

        $this->assertSame([['operation' => 'php_install', 'php_version' => '8.6', 'extensions' => []]], $agent->started);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'server.php_install_started', 'actor_id' => $admin->id]);

        // A website asks for the versions while apt is still busy.
        $this->assertSame(['7.4', '8.3', '8.4'], $versions->available());

        $agent->versions[] = '8.6';
        $agent->job = [...$agent->job, 'running' => false, 'exit_code' => 0];
        $this->actingAs($admin)->get(route('admin.software.index'))->assertOk();

        $this->assertSame(['7.4', '8.3', '8.4', '8.6'], $versions->available());
    }

    /**
     * @return array<string, array{array<string, string>, string, string, string}>
     */
    public static function phpUpdates(): array
    {
        return [
            'one version' => [['version' => '8.3'], '8.3', '8.3', 'Updating PHP 8.3 has started; follow it on this page.'],
            'every version' => [[], '', 'all', 'Updating PHP has started; follow it on this page.'],
        ];
    }

    /**
     * @param  array<string, string>  $input
     */
    #[DataProvider('phpUpdates')]
    public function test_the_administrator_updates_php(array $input, string $version, string $audited, string $message)
    {
        $agent = $this->agent();
        $admin = $this->admin();

        $this->actingAs($admin)
            ->post(route('admin.software.php.update'), $input)
            ->assertSessionHasNoErrors()
            ->assertInertiaFlash('toast.message', $message);

        $this->assertSame([['operation' => 'php_update', 'php_version' => $version, 'extensions' => []]], $agent->started);
        $this->assertSame(['version' => $audited], AuditLog::query()->where('action', 'server.php_update_started')->where('actor_id', $admin->id)->firstOrFail()->changes);

        // Websites can choose the same versions while it runs.
        $this->assertSame(['7.4', '8.3', '8.4'], app(PhpVersionService::class)->available());
    }

    public function test_only_an_installed_php_version_is_updated()
    {
        $agent = $this->agent();

        foreach (['8.6', '8.3 8.4', '--all', ['8.3']] as $version) {
            $this->actingAs($this->admin())
                ->post(route('admin.software.php.update'), ['version' => $version])
                ->assertSessionHasErrors('version');
        }

        $this->assertSame([], $agent->started);
    }

    public function test_the_administrator_checks_for_php_updates_now()
    {
        $agent = $this->agent();

        $this->actingAs($this->admin())
            ->post(route('admin.software.php.check'))
            ->assertSessionHasNoErrors()
            ->assertInertiaFlash('toast.message', 'The check for PHP updates has started; follow it on this page.');

        $this->assertSame([['operation' => 'php_check', 'php_version' => '', 'extensions' => []]], $agent->started);
    }

    public function test_only_a_php_version_that_is_not_there_yet_is_installed()
    {
        $agent = $this->agent();
        $admin = $this->admin();

        $this->actingAs($admin)
            ->post(route('admin.software.php.install'), ['version' => '8.3'])
            ->assertSessionHasErrors(['version' => 'PHP 8.3 is already installed.']);

        foreach (['', '8', '8.6; reboot', '--all'] as $version) {
            $this->actingAs($admin)
                ->post(route('admin.software.php.install'), ['version' => $version])
                ->assertSessionHasErrors('version');
        }

        $this->assertSame([], $agent->started);
    }

    public function test_no_website_moves_to_a_php_version_that_is_being_removed()
    {
        $agent = $this->agent();
        $admin = $this->admin();
        $versions = app(PhpVersionService::class);

        $this->actingAs($admin)
            ->delete(route('admin.software.php.remove', '7.4'))
            ->assertSessionHasNoErrors()
            ->assertInertiaFlash('toast.message', 'Removing PHP 7.4 has started; follow it on this page.');

        $this->assertSame([['operation' => 'php_remove', 'php_version' => '7.4', 'extensions' => []]], $agent->started);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'server.php_remove_started', 'actor_id' => $admin->id]);
        $this->assertSame(['8.3', '8.4'], $versions->available());

        // Following it changes nothing while it runs.
        $this->actingAs($admin)->get(route('admin.software.index'))->assertOk();
        $this->assertSame(['8.3', '8.4'], $versions->available());

        // It failed: the version is still there, and websites may use it.
        $agent->job = [...$agent->job, 'running' => false, 'exit_code' => 1];
        $this->actingAs($admin)->get(route('admin.software.index'))->assertOk();
        $this->assertSame(['7.4', '8.3', '8.4'], $versions->available());
    }

    public function test_a_php_version_in_use_stays()
    {
        $agent = $this->agent();

        foreach (['a', 'b', 'c', 'd', 'e', 'f'] as $name) {
            Domain::factory()->create(['name' => "{$name}.example.com", 'php_version' => '7.4']);
        }

        $this->actingAs($this->admin())
            ->delete(route('admin.software.php.remove', '7.4'))
            ->assertSessionHasErrors(['version' => 'These websites still use PHP 7.4: a.example.com, b.example.com, c.example.com, d.example.com, e.example.com, …. Choose another PHP version for them first.']);

        $this->assertSame([], $agent->started);
        $this->assertSame(['7.4', '8.3', '8.4'], app(PhpVersionService::class)->available());
    }

    public function test_the_php_version_of_new_websites_stays()
    {
        $agent = $this->agent();

        $this->actingAs($this->admin())
            ->delete(route('admin.software.php.remove', '8.4'))
            ->assertSessionHasErrors(['version' => 'PHP 8.4 is the version new websites get, so it stays.']);

        $this->assertSame([], $agent->started);
    }

    public function test_a_php_version_stays_while_a_task_could_still_need_it()
    {
        $agent = $this->agent();
        $admin = $this->admin();
        Task::query()->forceCreate(['action' => 'web.configure_domain', 'payload' => [], 'status' => TaskStatus::Queued]);

        $this->actingAs($admin)
            ->delete(route('admin.software.php.remove', '7.4'))
            ->assertSessionHasErrors(['version' => 'A backup or task is running. Wait for it to finish before removing a PHP version.']);

        $this->assertSame([], $agent->started);
    }

    public function test_a_php_version_that_is_not_installed_has_nothing_to_change()
    {
        $agent = $this->agent();
        $admin = $this->admin();

        $this->actingAs($admin)->delete(route('admin.software.php.remove', '8.6'))->assertNotFound();
        $this->actingAs($admin)->put(route('admin.software.php.extensions', '8.6'), ['extensions' => []])->assertNotFound();

        $this->assertSame([], $agent->started);
    }

    public function test_the_extensions_of_a_php_version_are_set_as_a_whole()
    {
        $agent = $this->agent();
        $admin = $this->admin();

        $this->actingAs($admin)
            ->putJson(route('admin.software.php.extensions', '8.3'), ['extensions' => ['apcu', 'memcached']])
            ->assertRedirect();
        $this->actingAs($admin)
            ->putJson(route('admin.software.php.extensions', '8.3'), ['extensions' => []])
            ->assertRedirect();

        $this->assertSame([['apcu', 'memcached'], []], array_column($agent->started, 'extensions'));
        $this->assertSame(['version' => '8.3', 'extensions' => ['apcu', 'memcached']], AuditLog::query()->where('action', 'server.php_extensions_started')->firstOrFail()->changes);

        foreach ([['../apcu'], ['apcu nginx'], ['apcu', 'apcu'], [['apcu']]] as $extensions) {
            $this->actingAs($admin)
                ->putJson(route('admin.software.php.extensions', '8.3'), ['extensions' => $extensions])
                ->assertUnprocessable();
        }

        $this->actingAs($admin)->putJson(route('admin.software.php.extensions', '8.3'))->assertJsonValidationErrorFor('extensions');
        $this->assertCount(2, $agent->started);
    }

    /**
     * @return array<string, array{string|null, string, string}>
     */
    public static function refusedChanges(): array
    {
        return [
            'a panel update is running' => ['busy', 'an update of the panel is running; try again when it is done', self::BUSY],
            'the server still has a website on it' => ['in_use', 'PHP 7.4 still runs websites', 'The server still runs websites on PHP 7.4. Wait until the tasks of those websites are done, then try again.'],
            'something else' => [null, 'no space left on device', 'The change could not be started: no space left on device'],
        ];
    }

    #[DataProvider('refusedChanges')]
    public function test_a_change_the_agent_refuses_says_why_and_leaves_the_versions(?string $reason, string $detail, string $message)
    {
        $agent = $this->agent();
        $agent->refusal = new AgentException($detail, -32000, reason: $reason);

        $this->actingAs($this->admin())
            ->delete(route('admin.software.php.remove', '7.4'))
            ->assertSessionHasErrors(['version' => $message]);

        $this->assertDatabaseMissing(AuditLog::class, ['action' => 'server.php_remove_started']);
        $this->assertSame(['7.4', '8.3', '8.4'], app(PhpVersionService::class)->available());
    }

    public function test_a_second_change_does_not_bring_back_the_version_that_is_leaving()
    {
        $agent = $this->agent();
        $admin = $this->admin();
        $this->actingAs($admin)->delete(route('admin.software.php.remove', '7.4'))->assertSessionHasNoErrors();
        $agent->refusal = new AgentException('busy', -32000, reason: 'busy');

        $this->actingAs($admin)
            ->post(route('admin.software.php.install'), ['version' => '8.6'])
            ->assertSessionHasErrors(['version' => self::BUSY]);

        $this->assertSame(['8.3', '8.4'], app(PhpVersionService::class)->available());
    }

    public function test_the_administrator_turns_the_ioncube_loader_on_and_off()
    {
        $admin = User::factory()->admin()->create();
        $calls = [];
        $this->mock(AgentClient::class, function (MockInterface $mock) use (&$calls): void {
            $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params) use (&$calls): array {
                $calls[] = [$method, $params];

                return ($params['enabled'] ?? false) === true
                    ? ['enabled' => true, 'versions' => ['8.3', '8.4'], 'missing' => ['8.5'], 'loader' => '15.0.0']
                    : ['enabled' => false, 'versions' => [], 'missing' => [], 'loader' => ''];
            });
        });

        $this->actingAs($admin)
            ->put(route('admin.software.ioncube'), ['enabled' => true])
            ->assertSessionHasNoErrors()
            ->assertInertiaFlash('toast.message', 'The ionCube Loader 15.0.0 is on for PHP 8.3, 8.4.');

        $this->assertDatabaseHas(AuditLog::class, ['action' => 'server.ioncube_changed', 'actor_id' => $admin->id]);

        $this->actingAs($admin)
            ->put(route('admin.software.ioncube'), ['enabled' => false])
            ->assertInertiaFlash('toast.message', 'The ionCube Loader is off.');

        $this->assertSame([['php.ioncube', ['enabled' => true]], ['php.ioncube', ['enabled' => false]]], $calls);

        $this->actingAs(User::factory()->create())
            ->put(route('admin.software.ioncube'), ['enabled' => true])
            ->assertForbidden();
    }

    public function test_an_ioncube_loader_that_cannot_be_downloaded_says_why()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()
            ->andThrow(new AgentException('download the ionCube Loader: HTTP 503', -32000)));

        $this->actingAs(User::factory()->admin()->create())
            ->put(route('admin.software.ioncube'), ['enabled' => true])
            ->assertSessionHasErrors(['enabled' => 'The ionCube Loader could not be changed: download the ionCube Loader: HTTP 503']);

    }

    /**
     * @return array<string, array{string, string, string}>
     */
    public static function refusedIonCubeChanges(): array
    {
        return [
            'not the archive RAYXO trusts' => [
                'checksum',
                'the ionCube Loader 15.5.1 download does not have the SHA-256 this RAYXO version expects (it has 00), so nothing was installed',
                'The ionCube Loader was not installed: the download from ionCube does not match the checksum this RAYXO version expects, so nothing was changed. Try again later, or update RAYXO if it keeps happening.',
            ],
            'another change of the server is running' => [
                'busy',
                'a change of the server\'s software is running; try again when it is done',
                'Another change of the server is running: a panel update, a new hostname or port, or a change of its software. Try again when it is done.',
            ],
            'no longer offered by ionCube' => [
                'unavailable',
                'ionCube no longer offers the ionCube Loader 15.5.1 that this RAYXO version installs (HTTP 302); update RAYXO to install a newer one',
                'ionCube no longer offers the ionCube Loader this RAYXO version installs, so nothing was changed. Update RAYXO to install a newer one.',
            ],
        ];
    }

    #[DataProvider('refusedIonCubeChanges')]
    public function test_an_ioncube_change_the_agent_refuses_changes_nothing_and_says_why(string $reason, string $detail, string $message)
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()
            ->andThrow(new AgentException($detail, -32000, reason: $reason)));

        $this->actingAs(User::factory()->admin()->create())
            ->put(route('admin.software.ioncube'), ['enabled' => true])
            ->assertSessionHasErrors(['enabled' => $message]);

        $this->assertDatabaseMissing(AuditLog::class, ['action' => 'server.ioncube_changed']);
    }
}
