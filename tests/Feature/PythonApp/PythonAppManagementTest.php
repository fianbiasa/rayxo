<?php

namespace Tests\Feature\PythonApp;

use App\Agent\AgentClient;
use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\NodeAppStatus;
use App\Enums\PythonAppStatus;
use App\Enums\PythonAppType;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AppInstallation;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\NodeApp;
use App\Models\PythonApp;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use App\Services\AccountService;
use App\Services\AppService;
use App\Services\DomainService;
use App\Services\DriftService;
use App\Services\PythonAppService;
use App\Services\RebuildService;
use App\Services\WordpressService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Validation\ValidationException;
use Inertia\Testing\AssertableInertia as Assert;
use Tests\TestCase;

class PythonAppManagementTest extends TestCase
{
    use RefreshDatabase;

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
     * An app that runs and serves its domain.
     *
     * @param  array<string, string>|null  $env
     */
    private function runningApp(?Domain $domain = null, ?array $env = ['SECRET_KEY' => 's3cret']): PythonApp
    {
        $app = new PythonApp;
        $app->domain()->associate($domain ?? $this->domain);
        $app->forceFill([
            'type' => PythonAppType::Wsgi,
            'module' => 'app:app',
            'env' => $env,
            'enabled' => true,
            'status' => PythonAppStatus::Active,
        ])->save();

        return $app;
    }

    /**
     * Mark the only queued task of action as done by the agent, as
     * RunAgentTask does.
     */
    private function finish(string $action, TaskStatus $status = TaskStatus::Success): void
    {
        $task = Task::query()->where('action', $action)->where('status', TaskStatus::Queued)->sole();

        if ($status === TaskStatus::Success) {
            $task->markSucceeded([]);
        } else {
            $task->markFailed('pip failed: ERROR: No matching distribution found for nope');
        }

        event(new AgentTaskFinished($task));
    }

    /**
     * @return list<string>
     */
    private function actions(): array
    {
        return Task::query()->orderBy('id')->pluck('action')->all();
    }

    public function test_the_web_page_shows_the_python_app_off_by_default()
    {
        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('domains/web')
                ->where('python_app.enabled', false)
                ->where('python_app.status', null)
                ->where('python_app.type', 'wsgi')
                ->where('python_app.env', [])
                ->where('options.max_python_env', 100));
    }

    public function test_the_web_page_shows_the_app_and_its_environment()
    {
        $this->runningApp();

        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page
                ->where('python_app.enabled', true)
                ->where('python_app.status', 'active')
                ->where('python_app.module', 'app:app')
                ->where('python_app.env', [['name' => 'SECRET_KEY', 'value' => 's3cret']]));
    }

    public function test_turning_on_sets_up_the_virtualenv_then_starts_the_app_then_points_the_domain_at_it()
    {
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), [
                'type' => 'asgi',
                'module' => ' main:app ',
                'env' => [['name' => 'SECRET_KEY', 'value' => 's3cret']],
            ])
            ->assertSessionHasNoErrors()
            ->assertRedirect();

        // First only the virtualenv: the domain keeps serving PHP meanwhile.
        $app = $this->domain->pythonApp()->sole();
        $this->assertSame([false, PythonAppStatus::Preparing, PythonAppType::Asgi, 'main:app', ['SECRET_KEY' => 's3cret']], [$app->enabled, $app->status, $app->type, $app->module, $app->env]);
        $this->assertSame(['pyapp.venv'], $this->actions());
        $this->assertSame(['username' => 'budi', 'domain' => 'example.com', 'type' => 'asgi'], Task::query()->sole()->payload);

        // Then the app starts, restarted so it loads what pip installed.
        $this->finish('pyapp.venv');

        $this->assertSame(PythonAppStatus::Pending, $app->fresh()->status);
        $this->assertSame(
            ['username' => 'budi', 'domain' => 'example.com', 'type' => 'asgi', 'module' => 'main:app', 'env' => ['SECRET_KEY' => 's3cret'], 'restart' => true],
            Task::query()->where('action', 'pyapp.provision')->sole()->payload,
        );
        $this->assertFalse(Task::query()->where('action', 'web.apply_domain')->exists());

        // Only an app that answers gets its domain.
        $this->finish('pyapp.provision');

        $app->refresh();
        $this->assertSame([true, PythonAppStatus::Active], [$app->enabled, $app->status]);
        $apply = Task::query()->where('action', 'web.apply_domain')->sole();
        $this->assertTrue($apply->payload['python_app']);
        $this->assertArrayNotHasKey('node_app', $apply->payload);
        $this->assertSame(DomainStatus::Pending, $this->domain->fresh()->status);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'pythonapp.enabled']);
    }

    public function test_a_virtualenv_that_fails_leaves_the_app_off_and_the_domain_as_it_was()
    {
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasNoErrors();

        $this->finish('pyapp.venv', TaskStatus::Failed);

        $app = $this->domain->pythonApp()->sole();
        $this->assertSame([false, PythonAppStatus::Failed], [$app->enabled, $app->status]);
        $this->assertSame(['pyapp.venv'], $this->actions());

        // Fixed, it is turned on again from the start.
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'wsgi:application', 'env' => []])
            ->assertSessionHasNoErrors();

        $this->assertSame([PythonAppStatus::Preparing, 'wsgi:application'], [$app->fresh()->status, $app->fresh()->module]);
        $this->assertSame(1, PythonApp::query()->count());
    }

    public function test_an_app_that_does_not_start_stays_off()
    {
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasNoErrors();

        $this->finish('pyapp.venv');
        $this->finish('pyapp.provision', TaskStatus::Failed);

        $app = $this->domain->pythonApp()->sole();
        $this->assertSame([false, PythonAppStatus::Failed], [$app->enabled, $app->status]);
        $this->assertFalse(Task::query()->where('action', 'web.apply_domain')->exists());
    }

    public function test_a_step_of_an_app_that_moved_on_changes_nothing()
    {
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasNoErrors();

        $venv = Task::query()->sole();

        // Turned off and on again while the first set-up still ran, and the
        // new one is further along already.
        $this->actingAs($this->account)->delete(route('domains.python-app.destroy', $this->domain))->assertSessionHasNoErrors();
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasNoErrors();
        $this->domain->pythonApp()->sole()->forceFill(['status' => PythonAppStatus::Pending])->save();

        $venv->markSucceeded([]);
        event(new AgentTaskFinished($venv));

        $this->assertSame(PythonAppStatus::Pending, $this->domain->pythonApp()->sole()->status);
        $this->assertFalse(Task::query()->where('action', 'pyapp.provision')->exists());
    }

    public function test_a_subdomain_served_from_another_folder_runs_its_app_there()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create(['document_root' => 'domains/example.com/blog']);

        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $blog), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasNoErrors();

        $this->assertSame(['username' => 'budi', 'domain' => 'blog.example.com', 'type' => 'wsgi', 'root' => 'domains/example.com/blog'], Task::query()->sole()->payload);

        // No variables: the env is left out, which the agent reads as none.
        $this->finish('pyapp.venv');
        $this->assertSame(
            ['username' => 'budi', 'domain' => 'blog.example.com', 'type' => 'wsgi', 'root' => 'domains/example.com/blog', 'module' => 'app:app', 'restart' => true],
            Task::query()->where('action', 'pyapp.provision')->sole()->payload,
        );
    }

    public function test_moving_a_subdomain_to_another_folder_sets_up_its_app_there()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create();
        $app = $this->runningApp($blog);

        $this->actingAs($this->account)
            ->put(route('domains.document-root.update', $blog), ['document_root' => 'domains/example.com/blog'])
            ->assertSessionHasNoErrors();

        // The website's set-up, which makes the new folder, comes first; the
        // virtualenv is set up there before the app starts from it.
        $this->assertSame(['web.apply_domain', 'pyapp.venv'], $this->actions());
        $this->assertSame(PythonAppStatus::Preparing, $app->fresh()->status);
        $this->assertSame('domains/example.com/blog', Task::query()->where('action', 'pyapp.venv')->sole()->payload['root']);

        $this->finish('pyapp.venv');
        $this->assertSame('domains/example.com/blog', Task::query()->where('action', 'pyapp.provision')->sole()->payload['root']);
    }

    public function test_updating_restarts_with_the_new_settings_and_a_new_type_sets_up_the_virtualenv_again()
    {
        $app = $this->runningApp();

        $this->actingAs($this->account)
            ->put(route('domains.python-app.update', $this->domain), [
                'type' => 'wsgi',
                'module' => 'wsgi:application',
                'env' => [['name' => 'DEBUG', 'value' => '0']],
            ])
            ->assertSessionHasNoErrors();

        $this->assertSame([PythonAppStatus::Pending, 'wsgi:application', ['DEBUG' => '0']], [$app->fresh()->status, $app->fresh()->module, $app->fresh()->env]);
        // The agent restarts the app only when its unit or env changed.
        $this->assertArrayNotHasKey('restart', Task::query()->where('action', 'pyapp.provision')->sole()->payload);

        $this->finish('pyapp.provision');
        $this->assertSame([true, PythonAppStatus::Active], [$app->fresh()->enabled, $app->fresh()->status]);
        Task::query()->delete();

        // ASGI needs uvicorn's worker in the virtualenv first.
        $this->actingAs($this->account)
            ->put(route('domains.python-app.update', $this->domain), ['type' => 'asgi', 'module' => 'main:app', 'env' => []])
            ->assertSessionHasNoErrors();

        $this->assertSame(PythonAppStatus::Preparing, $app->fresh()->status);
        $this->assertSame(['pyapp.venv'], $this->actions());
        $this->assertSame('asgi', Task::query()->sole()->payload['type']);
    }

    public function test_a_variable_may_be_empty()
    {
        $app = $this->runningApp();

        $this->actingAs($this->account)
            ->put(route('domains.python-app.update', $this->domain), [
                'type' => 'wsgi',
                'module' => 'app:app',
                'env' => [['name' => 'SENTRY_DSN', 'value' => ''], ['name' => 'DEBUG', 'value' => '0']],
            ])
            ->assertSessionHasNoErrors();

        $this->assertSame(['SENTRY_DSN' => '', 'DEBUG' => '0'], $app->fresh()->env);
        $this->assertSame(['SENTRY_DSN' => '', 'DEBUG' => '0'], Task::query()->where('action', 'pyapp.provision')->sole()->payload['env']);
    }

    public function test_installing_the_packages_again_restarts_the_app_afterwards()
    {
        $app = $this->runningApp();

        $this->actingAs($this->account)
            ->post(route('domains.python-app.packages', $this->domain))
            ->assertSessionHasNoErrors();

        $this->assertSame(PythonAppStatus::Preparing, $app->fresh()->status);
        $this->assertSame(['pyapp.venv'], $this->actions());

        $this->finish('pyapp.venv');
        $this->assertTrue(Task::query()->where('action', 'pyapp.provision')->sole()->payload['restart']);

        $this->finish('pyapp.provision');
        $this->assertSame(PythonAppStatus::Active, $app->fresh()->status);
        // It served its domain all along: the website is not set up again.
        $this->assertFalse(Task::query()->where('action', 'web.apply_domain')->exists());
    }

    public function test_the_page_says_how_the_app_is_doing_right_now()
    {
        $this->runningApp();
        $this->mock(AgentClient::class)
            ->shouldReceive('call')
            ->once()
            ->with('pyapp.status', ['username' => 'budi', 'domain' => 'example.com'], 10)
            ->andReturn(['running' => false, 'state' => 'stopped', 'message' => '']);

        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page->loadDeferredProps('app', fn (Assert $reload) => $reload
                ->where('app_state', ['state' => 'stopped', 'message' => ''])));
    }

    public function test_restarting_queues_a_restart_and_reports_how_it_went()
    {
        $app = $this->runningApp();

        $this->actingAs($this->account)
            ->post(route('domains.python-app.restart', $this->domain))
            ->assertSessionHasNoErrors();

        $this->assertSame(['username' => 'budi', 'domain' => 'example.com'], Task::query()->where('action', 'pyapp.restart')->sole()->payload);
        $this->assertSame(PythonAppStatus::Pending, $app->fresh()->status);

        $this->finish('pyapp.restart', TaskStatus::Failed);
        $this->assertSame([true, PythonAppStatus::Failed], [$app->fresh()->enabled, $app->fresh()->status]);

        $this->actingAs($this->account)->post(route('domains.python-app.restart', $this->domain))->assertSessionHasNoErrors();
        $this->finish('pyapp.restart');
        $this->assertSame(PythonAppStatus::Active, $app->fresh()->status);
    }

    public function test_nothing_else_starts_while_the_agent_works_on_the_app()
    {
        $app = $this->runningApp();
        $app->forceFill(['status' => PythonAppStatus::Preparing])->save();

        foreach (['domains.python-app.restart', 'domains.python-app.packages'] as $route) {
            $this->actingAs($this->account)
                ->post(route($route, $this->domain))
                ->assertSessionHasErrors('python_app');
        }

        $this->actingAs($this->account)
            ->put(route('domains.python-app.update', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasErrors('python_app');

        $this->assertSame(0, Task::query()->count());
    }

    public function test_turning_off_sends_the_domain_back_to_php_before_the_app_stops()
    {
        $this->runningApp();

        $this->actingAs($this->account)
            ->delete(route('domains.python-app.destroy', $this->domain))
            ->assertSessionHasNoErrors();

        $this->assertSame(0, PythonApp::query()->count());
        $this->assertSame(['web.apply_domain', 'pyapp.deprovision'], $this->actions());
        $this->assertArrayNotHasKey('python_app', Task::query()->where('action', 'web.apply_domain')->sole()->payload);
        $this->assertSame(['username' => 'budi', 'domain' => 'example.com'], Task::query()->where('action', 'pyapp.deprovision')->sole()->payload);
    }

    public function test_turning_off_an_app_that_never_came_on_only_removes_its_service()
    {
        $app = $this->runningApp();
        $app->forceFill(['enabled' => false, 'status' => PythonAppStatus::Failed])->save();

        $this->actingAs($this->account)
            ->delete(route('domains.python-app.destroy', $this->domain))
            ->assertSessionHasNoErrors();

        $this->assertSame(['pyapp.deprovision'], $this->actions());
        $this->assertSame(0, PythonApp::query()->count());
    }

    public function test_an_alias_of_a_domain_running_an_app_is_proxied_to_it()
    {
        Domain::factory()->pointerOf($this->domain)->create(['name' => 'example.net']);
        $this->runningApp();

        app(DomainService::class)->reapplyWebsite($this->domain, $this->account);

        $apply = Task::query()->where('action', 'web.apply_domain')->get()->first(fn (Task $task): bool => $task->payload['domain'] === 'example.net');
        $this->assertTrue($apply->payload['python_app']);
        $this->assertSame('example.com', $apply->payload['parent']);
    }

    public function test_a_domain_runs_one_kind_of_app()
    {
        $node = new NodeApp;
        $node->domain()->associate($this->domain);
        $node->forceFill(['entry' => 'index.mjs', 'enabled' => true, 'status' => NodeAppStatus::Active])->save();

        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasErrors('python_app');

        $this->assertSame(0, PythonApp::query()->count());

        // And the other way round.
        $other = Domain::factory()->for($this->account, 'account')->create(['name' => 'other.com']);
        $this->runningApp($other);

        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $other), ['entry' => 'index.mjs', 'env' => []])
            ->assertSessionHasErrors('node_app');

        $this->assertNull($other->nodeApp()->first());
    }

    public function test_a_python_domain_takes_no_wordpress_site_or_other_app()
    {
        $this->runningApp();
        Domain::factory()->for($this->account, 'account')->create(['name' => 'free.com']);

        $this->assertSame(['free.com'], app(AppService::class)->domainsFor($this->account)->pluck('name')->all());
        $this->assertSame(['free.com'], app(WordpressService::class)->websiteFolders($this->account)->pluck('name')->values()->all());
    }

    public function test_a_domain_with_a_wordpress_site_or_another_app_runs_no_python_app()
    {
        WordpressSite::factory()->for($this->domain)->create();
        $shop = Domain::factory()->for($this->account, 'account')->create(['name' => 'shop.com']);
        AppInstallation::factory()->for($shop)->create();

        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasErrors(['python_app' => 'This domain has a WordPress site, which the Python app would take the place of.']);

        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $shop), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasErrors(['python_app' => 'This domain serves an app; delete the app before turning on Python.']);

        $this->assertSame(0, PythonApp::query()->count());
        $this->assertSame(0, Task::query()->count());
    }

    public function test_a_suspended_account_cannot_turn_an_app_on()
    {
        $this->account->forceFill(['status' => AccountStatus::Suspended])->save();

        // The account itself is stopped at the door; an admin acting for it
        // is stopped by the service.
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertSessionHasErrors();

        try {
            app(PythonAppService::class)->enable($this->domain, PythonAppType::Wsgi, 'app:app', [], User::factory()->admin()->create());
            $this->fail('A suspended account turned a Python app on.');
        } catch (ValidationException $e) {
            $this->assertArrayHasKey('python_app', $e->errors());
        }

        $this->assertSame(0, PythonApp::query()->count());
        $this->assertSame(0, Task::query()->count());
    }

    public function test_turning_on_refuses_what_gunicorn_or_the_agent_would_not_take()
    {
        $bad = [
            ['type' => 'cgi', 'module' => 'app:app', 'env' => [], 'error' => 'type'],
            ['type' => 'wsgi', 'module' => 'app', 'env' => [], 'error' => 'module'],
            // A second argument or an option would reach gunicorn's command line.
            ['type' => 'wsgi', 'module' => 'app:app --reload', 'env' => [], 'error' => 'module'],
            ['type' => 'wsgi', 'module' => '-c:app', 'env' => [], 'error' => 'module'],
            ['type' => 'wsgi', 'module' => 'app:create_app(1)', 'env' => [], 'error' => 'module'],
            ['type' => 'wsgi', 'module' => 'app:app', 'env' => [['name' => '1BAD', 'value' => 'x']], 'error' => 'env.0.name'],
            // RAYXO sets these itself.
            ['type' => 'wsgi', 'module' => 'app:app', 'env' => [['name' => 'PATH', 'value' => '/tmp']], 'error' => 'env.0.name'],
            ['type' => 'wsgi', 'module' => 'app:app', 'env' => [['name' => 'A', 'value' => "line\nbreak"]], 'error' => 'env.0.value'],
        ];

        foreach ($bad as $input) {
            $this->actingAs($this->account)
                ->post(route('domains.python-app.store', $this->domain), $input)
                ->assertSessionHasErrors($input['error']);
        }

        $this->assertSame(0, PythonApp::query()->count());

        // An app factory called without arguments is fine.
        $this->actingAs($this->account)
            ->post(route('domains.python-app.store', $this->domain), ['type' => 'wsgi', 'module' => 'mysite.app:create_app()', 'env' => []])
            ->assertSessionHasNoErrors();
    }

    public function test_another_account_cannot_touch_the_app()
    {
        $this->runningApp();
        $other = User::factory()->create(['username' => 'siti']);

        foreach (['domains.python-app.restart', 'domains.python-app.packages'] as $route) {
            $this->actingAs($other)->post(route($route, $this->domain))->assertNotFound();
        }

        $this->actingAs($other)->delete(route('domains.python-app.destroy', $this->domain))->assertNotFound();
        $this->actingAs($other)
            ->put(route('domains.python-app.update', $this->domain), ['type' => 'wsgi', 'module' => 'app:app', 'env' => []])
            ->assertNotFound();

        $this->assertSame(0, Task::query()->count());
    }

    public function test_removing_the_domain_stops_its_app_first()
    {
        $this->runningApp();

        app(DomainService::class)->delete($this->domain, $this->account);

        $actions = $this->actions();
        $this->assertContains('pyapp.deprovision', $actions);
        $this->assertLessThan(array_search('web.remove_domain', $actions, true), array_search('pyapp.deprovision', $actions, true));
    }

    public function test_deleting_the_account_stops_its_apps_before_its_user_goes()
    {
        $this->runningApp();

        app(AccountService::class)->delete($this->account, User::factory()->admin()->create());

        $actions = $this->actions();
        $this->assertContains('pyapp.deprovision', $actions);
        $this->assertLessThan(array_search('account.delete', $actions, true), array_search('pyapp.deprovision', $actions, true));
    }

    public function test_rebuilds_and_drift_scans_cover_the_apps_that_are_on()
    {
        $this->runningApp();
        $off = $this->runningApp(Domain::factory()->for($this->account, 'account')->create(['name' => 'off.com']));
        $off->forceFill(['enabled' => false, 'status' => PythonAppStatus::Failed])->save();

        $queued = app(RebuildService::class)->queueAll();

        $this->assertSame(1, $queued['python_apps']);
        $provision = Task::query()->where('action', 'pyapp.provision')->sole();
        $this->assertSame(['username' => 'budi', 'domain' => 'example.com', 'type' => 'wsgi', 'module' => 'app:app', 'env' => ['SECRET_KEY' => 's3cret']], $provision->payload);
        // The app first, then the website that proxies to it.
        $website = Task::query()->where('action', 'web.apply_domain')->get()->first(fn (Task $task): bool => $task->payload['domain'] === 'example.com');
        $this->assertLessThan($website->id, $provision->id);

        app(DriftService::class)->scan();

        $this->assertSame(['example.com'], Task::query()->where('action', 'pyapp.check')->get()->pluck('payload.domain')->all());
        $this->assertSame('pyapp.provision', DriftService::APPLY_ACTIONS['pyapp.check']);
    }
}
