<?php

namespace Tests\Feature\Workers;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\DomainStatus;
use App\Enums\GitDeployTrigger;
use App\Enums\SslStatus;
use App\Enums\TaskStatus;
use App\Enums\WorkerKind;
use App\Enums\WorkerStatus;
use App\Enums\WwwMode;
use App\Events\AgentTaskFinished;
use App\Models\AuditLog;
use App\Models\ConfigDrift;
use App\Models\Domain;
use App\Models\GitRepository;
use App\Models\Package;
use App\Models\Task;
use App\Models\User;
use App\Models\Worker;
use App\Services\BackupService;
use App\Services\DomainService;
use App\Services\DriftService;
use App\Services\GitDeployService;
use App\Services\NginxRulesService;
use App\Services\RebuildService;
use App\Services\WorkerService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Validation\ValidationException;
use Inertia\Testing\AssertableInertia as Assert;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class WorkerManagementTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com', 'php_version' => '8.4']);
    }

    /**
     * @param  array<string, mixed>  $changes
     * @return array<string, mixed>
     */
    private function form(array $changes = []): array
    {
        return [
            'name' => 'Queue worker',
            'kind' => 'command',
            'domain_id' => $this->domain->id,
            'folder' => 'domains/example.com/app',
            'command' => 'php artisan queue:work',
            'copies' => 1,
            ...$changes,
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private function reverbForm(?string $path = null): array
    {
        return $this->form(['name' => 'Reverb', 'kind' => 'reverb', 'command' => null, 'path' => $path]);
    }

    /**
     * What was asked of the agent since the last call, in order.
     *
     * @return list<string>
     */
    private function takeActions(): array
    {
        $actions = Task::query()->where('status', TaskStatus::Queued)->orderBy('id')->pluck('action')->all();
        Task::query()->update(['status' => TaskStatus::Success]);

        return $actions;
    }

    private function finish(Task $task, TaskStatus $status = TaskStatus::Success): void
    {
        $status === TaskStatus::Success ? $task->markSucceeded([]) : $task->markFailed('no such folder');

        event(new AgentTaskFinished($task));
    }

    /**
     * @return list<array{path: string, worker: int}>|null
     */
    private function workerRoutes(?Domain $domain = null): ?array
    {
        $domain = ($domain ?? $this->domain)->fresh();

        return app(DomainService::class)->agentParams($domain, $this->account)['worker_routes'] ?? null;
    }

    public function test_only_hosting_accounts_reach_the_page()
    {
        $this->actingAs(User::factory()->admin()->create())->get(route('workers.index'))->assertForbidden();
    }

    public function test_the_page_lists_the_accounts_processes_and_how_they_are_doing()
    {
        $worker = Worker::factory()->for($this->domain)->create(['copies' => 2]);
        Worker::factory()->for($this->domain)->paused()->create();
        Worker::factory()->create();

        $this->mock(AgentClient::class)
            ->shouldReceive('call')
            ->with('worker.status', ['username' => 'budi', 'ids' => [$worker->id]], 10)
            ->andReturn(['workers' => [
                ['id' => $worker->id, 'state' => 'restarting', 'running' => 1, 'copies' => 2, 'message' => 'Class not found'],
                ['id' => 999, 'state' => 'running', 'running' => 1, 'copies' => 1, 'message' => ''],
            ]]);

        $this->actingAs($this->account)
            ->get(route('workers.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('workers/index')
                ->has('workers', 2)
                ->where('workers.0.command', 'php artisan queue:work')
                ->where('workers.0.domain', 'example.com')
                ->where('workers.0.php_version', '8.4')
                ->where('workers.0.env', null)
                ->where('workers.1.enabled', false)
                ->where('domains.0.folder', 'domains/example.com/public_html')
                ->missing('states')
                ->missing('output')
                ->loadDeferredProps(fn (Assert $page) => $page
                    ->where('states', [$worker->id => ['state' => 'restarting', 'running' => 1, 'message' => 'Class not found']])));
    }

    public function test_a_process_the_agent_cannot_tell_about_is_unknown()
    {
        $worker = Worker::factory()->for($this->domain)->create();

        $this->mock(AgentClient::class)->shouldReceive('call')->andThrow(new AgentException('down'));

        $this->actingAs($this->account)
            ->get(route('workers.index'))
            ->assertInertia(fn (Assert $page) => $page->loadDeferredProps(fn (Assert $page) => $page
                ->where("states.{$worker->id}.state", 'unknown')));
    }

    public function test_the_suggested_folder_is_the_one_above_public()
    {
        $this->domain->forceFill(['document_root' => 'domains/example.com/app/public'])->save();

        $this->actingAs($this->account)
            ->get(route('workers.index'))
            ->assertInertia(fn (Assert $page) => $page->where('domains.0.folder', 'domains/example.com/app'));
    }

    public function test_adding_a_process_starts_it()
    {
        $this->actingAs($this->account)
            ->post(route('workers.store'), $this->form(['name' => ' Queue ', 'command' => ' php artisan queue:work ', 'folder' => '/domains/example.com/app/', 'path' => '/ignored', 'copies' => '2']))
            ->assertSessionHasNoErrors()
            ->assertRedirect(route('workers.index'));

        $worker = Worker::query()->sole();
        $this->assertSame(['Queue', WorkerKind::Command, 'php artisan queue:work', null, 2, true, WorkerStatus::Pending], [$worker->name, $worker->kind, $worker->command, $worker->path, $worker->copies, $worker->enabled, $worker->status]);

        $task = Task::query()->sole();
        $this->assertSame('worker.apply', $task->action);
        $this->assertSame([
            'username' => 'budi',
            'id' => $worker->id,
            'kind' => 'command',
            'folder' => 'domains/example.com/app',
            'command' => 'php artisan queue:work',
            'path' => '',
            'php_version' => '8.4',
            'copies' => 2,
        ], $task->payload);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'worker.created', 'actor_id' => $this->account->id]);

        // Nothing leads visitors to a command.
        $this->assertNull($this->workerRoutes());

        $this->finish($task);
        $this->assertSame(WorkerStatus::Active, $worker->fresh()->status);
    }

    public function test_reverb_answers_two_paths_of_its_website_and_its_aliases()
    {
        $this->domain->forceFill(['ssl_status' => SslStatus::Active, 'www_mode' => WwwMode::Www])->save();
        $alias = Domain::factory()->for($this->account, 'account')->pointerOf($this->domain)->create();

        $this->actingAs($this->account)
            ->post(route('workers.store'), [...$this->reverbForm(' reverb/ '), 'command' => 'rm -rf ~', 'copies' => 5])
            ->assertSessionHasNoErrors();

        $worker = Worker::query()->sole();
        $this->assertSame([null, 1, '/reverb'], [$worker->command, $worker->copies, $worker->path]);
        $this->assertSame(['worker.apply', 'web.apply_domain', 'web.apply_domain'], $this->takeActions());

        $routes = [['path' => '/reverb/app', 'worker' => $worker->id], ['path' => '/reverb/apps', 'worker' => $worker->id]];
        $this->assertSame($routes, $this->workerRoutes());
        $this->assertSame($routes, $this->workerRoutes($alias));

        $this->get(route('workers.index'))->assertInertia(fn (Assert $page) => $page
            ->where('workers.0.env', ['host' => 'www.example.com', 'port' => 443, 'scheme' => 'https']));
    }

    public function test_without_ssl_reverb_is_reached_over_http()
    {
        Worker::factory()->for($this->domain)->reverb()->create();

        $this->actingAs($this->account)->get(route('workers.index'))->assertInertia(fn (Assert $page) => $page
            ->where('workers.0.env', ['host' => 'example.com', 'port' => 80, 'scheme' => 'http']));
    }

    /**
     * @return array<string, array{array<string, mixed>, string}>
     */
    public static function invalidForms(): array
    {
        return [
            'no name' => [['name' => ' '], 'name'],
            'an unknown kind' => [['kind' => 'daemon'], 'kind'],
            'no command' => [['command' => ''], 'command'],
            'two lines' => [['command' => "php a\nphp b"], 'command'],
            'a command that is too long' => [['command' => str_repeat('é', 600)], 'command'],
            'a folder outside domains' => [['folder' => 'mail/example.com'], 'folder'],
            'a folder of someone else' => [['folder' => 'domains/../../sari/domains/x'], 'folder'],
            'no copies' => [['copies' => 0], 'copies'],
            'too many copies' => [['copies' => 11], 'copies'],
            'a path of Nginx' => [['kind' => 'reverb', 'path' => '/a {}'], 'path'],
            'a hidden path' => [['kind' => 'reverb', 'path' => '/.env'], 'path'],
        ];
    }

    /**
     * @param  array<string, mixed>  $changes
     */
    #[DataProvider('invalidForms')]
    public function test_invalid_processes_are_refused(array $changes, string $error)
    {
        $this->actingAs($this->account)
            ->post(route('workers.store'), $this->form($changes))
            ->assertSessionHasErrors($error);

        $this->assertDatabaseCount(Worker::class, 0);
        $this->assertDatabaseCount(Task::class, 0);
    }

    public function test_a_process_belongs_to_a_website_of_the_account_with_a_folder()
    {
        $pointer = Domain::factory()->for($this->account, 'account')->pointerOf($this->domain)->create();
        $deleting = Domain::factory()->for($this->account, 'account')->create(['status' => DomainStatus::Deleting]);

        foreach ([Domain::factory()->create()->id, $pointer->id, $deleting->id, 0] as $id) {
            $this->actingAs($this->account)
                ->post(route('workers.store'), $this->form(['domain_id' => $id]))
                ->assertSessionHasErrors('domain_id');
        }

        $this->assertDatabaseCount(Worker::class, 0);
    }

    public function test_the_paths_of_reverb_are_not_taken_twice()
    {
        $other = Domain::factory()->for($this->account, 'account')->create();
        $this->domain->routes()->create(['path' => '/app', 'target_id' => $other->id]);
        $this->domain->forceFill(['nginx_rules' => ['static_folders' => [['path' => '/files/apps', 'folder' => 'files', 'cache_seconds' => 0]]]])->save();
        Worker::factory()->for($this->domain)->reverb('/ws')->paused()->create();

        $this->actingAs($this->account);

        foreach ([null, '/files', '/ws'] as $path) {
            $this->post(route('workers.store'), $this->reverbForm($path))->assertSessionHasErrors('path');
        }

        $this->post(route('workers.store'), $this->reverbForm('/reverb'))->assertSessionHasNoErrors();

        // On another website they are free.
        $this->post(route('workers.store'), [...$this->reverbForm(), 'domain_id' => $other->id])->assertSessionHasNoErrors();
    }

    public function test_the_rules_of_the_website_leave_the_paths_of_reverb_alone()
    {
        Worker::factory()->for($this->domain)->reverb()->create();
        $other = Domain::factory()->for($this->account, 'account')->create();
        $rules = app(NginxRulesService::class);

        foreach ([
            'routes.0.path' => fn () => $rules->updateRoutes($this->domain, [['path' => '/app', 'target_id' => $other->id]], $this->account),
            'static_folders.0.path' => fn () => $rules->updateStaticFolders($this->domain, [['path' => '/apps', 'folder' => 'files', 'cache_seconds' => 0]], $this->account),
        ] as $key => $change) {
            try {
                $change();
                $this->fail("{$key} took a path of Reverb.");
            } catch (ValidationException $exception) {
                $this->assertSame([$key], array_keys($exception->errors()));
            }
        }
    }

    public function test_the_copies_of_all_processes_count_against_the_package()
    {
        $this->account->forceFill(['package_id' => Package::factory()->create(['workers' => 3])->id])->save();
        $worker = Worker::factory()->for($this->domain)->create(['copies' => 2]);

        $this->actingAs($this->account);
        $this->post(route('workers.store'), $this->form(['copies' => 2]))->assertSessionHasErrors('copies');
        $this->put(route('workers.update', $worker), $this->form(['copies' => 4]))->assertSessionHasErrors('copies');
        $this->put(route('workers.update', $worker), $this->form(['copies' => 3]))->assertSessionHasNoErrors();

        $this->get(route('workers.index'))->assertInertia(fn (Assert $page) => $page
            ->where('limits.quotas.workers', ['limit' => 3, 'used' => 3]));

        // Over a limit that became smaller, it may still be changed.
        $this->account->package->update(['workers' => 1]);
        $this->put(route('workers.update', $worker), $this->form(['copies' => 2]))->assertSessionHasNoErrors();
        $this->assertSame(2, $worker->fresh()->copies);
    }

    public function test_a_package_includes_no_processes_until_it_says_so()
    {
        $package = Package::query()->create(['name' => 'Old']);
        $this->assertSame(0, $package->fresh()->limit('workers'));

        $this->account->forceFill(['package_id' => $package->id])->save();

        $this->actingAs($this->account)
            ->post(route('workers.store'), $this->form())
            ->assertSessionHasErrors(['copies' => 'Your package does not include background processes. Ask your provider for a package that does.']);
    }

    public function test_an_account_without_a_package_has_a_limit_too()
    {
        Worker::factory()->for($this->domain)->count(5)->create(['copies' => 10]);

        $this->actingAs($this->account)
            ->post(route('workers.store'), $this->form())
            ->assertSessionHasErrors('copies');
    }

    public function test_changing_a_process_applies_it_again()
    {
        $worker = Worker::factory()->for($this->domain)->create();

        $this->actingAs($this->account)
            ->put(route('workers.update', $worker), $this->form(['kind' => 'reverb', 'command' => 'php artisan horizon']))
            ->assertSessionHasNoErrors();

        // It stays the kind it is.
        $this->assertSame([WorkerKind::Command, 'php artisan horizon'], [$worker->fresh()->kind, $worker->fresh()->command]);
        $this->assertSame(['worker.apply'], $this->takeActions());

        // Only the panel shows its name.
        $this->put(route('workers.update', $worker), $this->form(['command' => 'php artisan horizon', 'name' => 'Horizon']))->assertSessionHasNoErrors();
        $this->assertSame('Horizon', $worker->fresh()->name);
        $this->assertSame([], $this->takeActions());
    }

    public function test_reverb_that_moves_leaves_its_old_website()
    {
        $worker = Worker::factory()->for($this->domain)->reverb()->create();
        $other = Domain::factory()->for($this->account, 'account')->create();

        $this->actingAs($this->account)
            ->put(route('workers.update', $worker), [...$this->reverbForm('/ws'), 'domain_id' => $other->id])
            ->assertSessionHasNoErrors();

        $this->assertSame(['worker.apply', 'web.apply_domain', 'web.apply_domain'], $this->takeActions());
        $this->assertNull($this->workerRoutes());
        $this->assertSame(['/ws/app', '/ws/apps'], array_column($this->workerRoutes($other), 'path'));
    }

    public function test_a_paused_process_is_stopped_until_it_is_resumed()
    {
        $worker = Worker::factory()->for($this->domain)->reverb()->create();

        $this->actingAs($this->account)
            ->put(route('workers.toggle', $worker), ['enabled' => false])
            ->assertSessionHasNoErrors();

        $this->assertFalse($worker->fresh()->enabled);
        $this->assertSame(['worker.remove', 'web.apply_domain'], $this->takeActions());
        $this->assertNull($this->workerRoutes());

        // Changed meanwhile, it stays stopped.
        $this->put(route('workers.update', $worker), $this->reverbForm('/ws'))->assertSessionHasNoErrors();
        $this->post(route('workers.restart', $worker))->assertSessionHasErrors('worker');
        $this->assertSame([], $this->takeActions());

        $this->put(route('workers.toggle', $worker), ['enabled' => true])->assertSessionHasNoErrors();
        $this->assertSame(['worker.apply', 'web.apply_domain'], $this->takeActions());
        $this->assertSame(['/ws/app', '/ws/apps'], array_column($this->workerRoutes(), 'path'));
    }

    public function test_restarting_sets_a_failed_process_up_again()
    {
        $worker = Worker::factory()->for($this->domain)->create();

        $this->actingAs($this->account)->post(route('workers.restart', $worker))->assertSessionHasNoErrors();
        $task = Task::query()->sole();
        $this->assertSame(['worker.restart', ['username' => 'budi', 'id' => $worker->id]], [$task->action, $task->payload]);

        $this->finish($task, TaskStatus::Failed);
        $this->assertSame(WorkerStatus::Failed, $worker->fresh()->status);

        $this->post(route('workers.restart', $worker))->assertSessionHasNoErrors();
        $this->assertSame(['worker.apply'], $this->takeActions());
    }

    public function test_only_the_last_task_says_how_a_change_went()
    {
        $worker = Worker::factory()->for($this->domain)->create();

        $this->actingAs($this->account)->post(route('workers.restart', $worker));
        $this->post(route('workers.restart', $worker));
        [$first, $last] = Task::query()->orderBy('id')->get()->all();

        $this->finish($first, TaskStatus::Failed);
        $this->assertSame(WorkerStatus::Pending, $worker->fresh()->status);

        $this->finish($last);
        $this->assertSame(WorkerStatus::Active, $worker->fresh()->status);
    }

    public function test_a_deleted_process_goes_from_the_server_and_its_website()
    {
        $worker = Worker::factory()->for($this->domain)->reverb()->create();

        $this->actingAs($this->account)->delete(route('workers.destroy', $worker))->assertSessionHasNoErrors();

        $this->assertModelMissing($worker);
        $this->assertSame(['username' => 'budi', 'id' => $worker->id], Task::query()->where('action', 'worker.remove')->sole()->payload);
        $this->assertSame(['worker.remove', 'web.apply_domain'], $this->takeActions());
        $this->assertNull($this->workerRoutes());
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'worker.deleted']);
    }

    public function test_the_processes_of_other_accounts_are_missing()
    {
        $worker = Worker::factory()->create();

        $this->actingAs($this->account);
        $this->put(route('workers.update', $worker), $this->form())->assertNotFound();
        $this->put(route('workers.toggle', $worker), ['enabled' => false])->assertNotFound();
        $this->post(route('workers.restart', $worker))->assertNotFound();
        $this->delete(route('workers.destroy', $worker))->assertNotFound();
        $this->get(route('workers.index', ['worker' => $worker->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('output', fn (Assert $page) => $page->where('output', null)));

        $this->assertModelExists($worker);
        $this->assertDatabaseCount(Task::class, 0);
    }

    public function test_the_page_shows_what_a_process_printed_when_asked()
    {
        $worker = Worker::factory()->for($this->domain)->create();

        $this->mock(AgentClient::class)
            ->shouldReceive('call')
            ->once()
            ->with('worker.output', ['username' => 'budi', 'id' => $worker->id], 10)
            ->andReturn(['lines' => [
                ['time' => '2026-12-27T01:00:00Z', 'copy' => 1, 'text' => '', 'event' => 'stopped', 'code' => '1'],
                ['time' => '2026-12-27T01:00:03Z', 'copy' => 1, 'text' => 'halo'],
            ]]);

        $this->actingAs($this->account)
            ->get(route('workers.index', ['worker' => $worker->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('output', fn (Assert $page) => $page->where('output', [
                'id' => $worker->id,
                'lines' => [
                    ['time' => '2026-12-27T01:00:00Z', 'copy' => 1, 'text' => '', 'event' => 'stopped', 'code' => '1'],
                    ['time' => '2026-12-27T01:00:03Z', 'copy' => 1, 'text' => 'halo', 'event' => null, 'code' => null],
                ],
            ])));
    }

    public function test_a_suspended_account_changes_nothing()
    {
        $suspended = User::factory()->suspended()->create();

        $this->expectException(ValidationException::class);

        app(WorkerService::class)->create($suspended, $this->form(), $this->account);
    }

    public function test_processes_follow_the_php_version_of_their_website()
    {
        Worker::factory()->for($this->domain)->create();
        Worker::factory()->for($this->domain)->paused()->create();

        app(DomainService::class)->changePhpVersion($this->domain, '8.5', $this->account);

        $task = Task::query()->where('action', 'like', 'worker.%')->sole();
        $this->assertSame(['worker.apply', '8.5'], [$task->action, $task->payload['php_version']]);
    }

    public function test_processes_go_with_their_website()
    {
        $worker = Worker::factory()->for($this->domain)->create();

        $this->actingAs($this->account)->get(route('domains.index'))->assertInertia(fn (Assert $page) => $page
            ->where('domains.0.deleted_with.workers', 1));

        app(DomainService::class)->delete($this->domain, $this->account);

        $this->assertSame(['worker.remove', 'web.remove_domain'], $this->takeActions());

        // Until it is gone, nothing starts them again.
        $this->post(route('workers.restart', $worker))->assertSessionHasErrors('worker');

        app(DomainService::class)->completeRemoval($this->domain->fresh(), null);
        $this->assertModelMissing($worker);
    }

    public function test_a_deploy_restarts_the_processes_of_its_website()
    {
        $worker = Worker::factory()->for($this->domain)->create();
        Worker::factory()->for($this->domain)->paused()->create();
        Worker::factory()->for(Domain::factory()->for($this->account, 'account')->create())->create();

        $repository = GitRepository::factory()->for($this->account, 'account')->for($this->domain, 'domain')->create();
        app(GitDeployService::class)->deploy($repository, GitDeployTrigger::Manual, $this->account);
        $this->finish(Task::query()->where('action', 'git.deploy')->sole());

        $this->assertSame(['username' => 'budi', 'id' => $worker->id], Task::query()->where('action', 'worker.restart')->sole()->payload);
        $this->assertStringContainsString('1 background process of example.com restarts.', (string) $repository->deployments()->sole()->log);
    }

    public function test_a_rebuild_and_a_drift_scan_reach_every_process_that_is_on()
    {
        Worker::factory()->for($this->domain)->create();
        Worker::factory()->for($this->domain)->paused()->create();
        Worker::factory()->for($this->domain)->create(['status' => WorkerStatus::Restoring]);

        $this->assertSame(1, app(RebuildService::class)->queueAll()['workers']);
        $this->assertSame(1, Task::query()->where('action', 'worker.apply')->count());

        app(DriftService::class)->scan();
        $this->assertSame(1, Task::query()->where('action', 'worker.check')->count());
    }

    public function test_rewriting_drifted_files_uses_the_process_as_it_is_now()
    {
        $worker = Worker::factory()->for($this->domain)->create(['command' => 'php artisan horizon']);
        $gone = Worker::factory()->for($this->domain)->create();
        $gone->delete();
        $drift = app(DriftService::class);

        foreach ([$worker, $gone] as $checked) {
            $drift->rewrite(ConfigDrift::query()->create([
                'user_id' => $this->account->id,
                'kind' => 'worker-unit',
                'path' => "/etc/systemd/system/rayxo-worker-budi-{$checked->id}-1.service",
                'apply_action' => 'worker.apply',
                'payload' => [...$checked->toAgentParams(), 'command' => 'php artisan old'],
                'missing' => false,
                'checked_at' => now(),
            ]), $this->account);
        }

        $this->assertSame('php artisan horizon', Task::query()->where('action', 'worker.apply')->sole()->payload['command']);
        $this->assertSame(['username' => 'budi', 'id' => $gone->id], Task::query()->where('action', 'worker.remove')->sole()->payload);
    }

    public function test_a_restore_brings_back_the_processes_the_account_does_not_have()
    {
        $kept = Worker::factory()->for($this->domain)->create();
        Worker::factory()->for($this->domain)->reverb('/ws')->create();
        Worker::factory()->for($this->domain)->paused()->create(['command' => 'php artisan horizon', 'copies' => 2]);
        $service = app(WorkerService::class);
        $settings = ['workers' => $service->backupSettings($this->account)];
        Worker::query()->whereKeyNot($kept->id)->delete();

        app(BackupService::class)->bringBackApps($this->account, $settings);

        $restored = Worker::query()->whereKeyNot($kept->id)->orderBy('id')->get();
        $this->assertSame([
            [WorkerKind::Reverb, '/ws', 1, true, WorkerStatus::Restoring],
            [WorkerKind::Command, null, 2, false, WorkerStatus::Active],
        ], $restored->map(fn (Worker $worker): array => [$worker->kind, $worker->path, $worker->copies, $worker->enabled, $worker->status])->all());

        // They wait for their files, and nothing leads to them yet.
        $this->assertSame([], $this->takeActions());
        $this->assertNull($this->workerRoutes());
        $this->actingAs($this->account)->post(route('workers.restart', $restored[0]))->assertSessionHasErrors('worker');

        $task = Task::query()->create(['user_id' => $this->account->id, 'action' => 'backup.restore', 'payload' => [], 'status' => TaskStatus::Running]);
        $this->finish($task);

        $this->assertSame(['worker.apply', 'web.apply_domain'], $this->takeActions());
        $this->assertSame(['/ws/app', '/ws/apps'], array_column($this->workerRoutes(), 'path'));
    }

    public function test_a_restore_says_which_processes_it_left_out()
    {
        $this->account->forceFill(['package_id' => Package::factory()->create(['workers' => 1])->id])->save();
        $saved = ['domain' => 'example.com', 'name' => 'Queue', 'kind' => 'command', 'command' => 'php artisan queue:work', 'folder' => 'domains/example.com/app', 'path' => null, 'copies' => 1, 'enabled' => true];

        $skipped = app(WorkerService::class)->bringBack($this->account->fresh(), ['workers' => [
            [...$saved, 'name' => 'Elsewhere', 'domain' => 'gone.example'],
            [...$saved, 'name' => 'Broken', 'folder' => '../sari'],
            $saved,
            [...$saved, 'name' => 'Too many', 'command' => 'php artisan horizon'],
            'nonsense',
        ]]);

        $this->assertSame([
            'The background process “Elsewhere”: Its domain did not come back.',
            'The background process “Broken”: The folder must be a folder inside domains/, such as domains/example.com/public_html/blog.',
            'The background process “Too many”: This account\'s package allows 1 background processes, all copies together.',
        ], $skipped);
        $this->assertSame('Queue', Worker::query()->sole()->name);
    }
}
