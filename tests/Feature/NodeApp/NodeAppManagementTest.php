<?php

namespace Tests\Feature\NodeApp;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\DomainStatus;
use App\Enums\NodeAppStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AppInstallation;
use App\Models\Domain;
use App\Models\NodeApp;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use App\Services\DomainService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Tests\TestCase;

class NodeAppManagementTest extends TestCase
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

    private function enableApp(): NodeApp
    {
        $app = new NodeApp;
        $app->domain()->associate($this->domain);
        $app->forceFill([
            'entry' => '.output/server/index.mjs',
            'env' => ['DATABASE_URL' => 'mysql://u:p@127.0.0.1/db'],
            'enabled' => true,
            'status' => NodeAppStatus::Active,
        ])->save();

        return $app;
    }

    public function test_the_web_page_shows_the_node_app_off_by_default()
    {
        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('domains/web')
                ->where('node_app.enabled', false)
                ->where('node_app.status', null)
                ->where('node_app.env', [])
                ->where('app_state', null));
    }

    public function test_enabling_stores_the_app_and_queues_provision_and_reapply()
    {
        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $this->domain), [
                'entry' => '.output/server/index.mjs',
                'env' => [['name' => 'APP_KEY', 'value' => 'secret']],
            ])
            ->assertRedirect();

        $app = $this->domain->nodeApp()->sole();
        $this->assertTrue($app->enabled);
        $this->assertSame('.output/server/index.mjs', $app->entry);
        $this->assertSame(['APP_KEY' => 'secret'], $app->env);
        $this->assertSame(NodeAppStatus::Pending, $app->status);

        // The app listens on a unix socket, so no port is sent; a domain served
        // from its own folder sends no root (the agent's default).
        $provision = Task::query()->where('action', 'nodeapp.provision')->sole();
        $this->assertSame(['username' => 'budi', 'domain' => 'example.com', 'entry' => '.output/server/index.mjs', 'env' => ['APP_KEY' => 'secret']], $provision->payload);

        $apply = Task::query()->where('action', 'web.apply_domain')->sole();
        $this->assertTrue($apply->payload['node_app']);
        $this->assertArrayNotHasKey('node_port', $apply->payload);
    }

    public function test_a_subdomain_served_from_another_folder_runs_its_app_there()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create(['document_root' => 'domains/example.com/blog']);

        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $blog), [
                'entry' => 'server.mjs',
                'env' => [],
            ])
            ->assertRedirect();

        $provision = Task::query()->where('action', 'nodeapp.provision')->sole();
        $this->assertSame(['username' => 'budi', 'domain' => 'blog.example.com', 'entry' => 'server.mjs', 'root' => 'domains/example.com/blog'], $provision->payload);
    }

    public function test_moving_a_subdomain_to_another_folder_runs_its_app_from_there()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create();
        $app = new NodeApp;
        $app->domain()->associate($blog);
        $app->forceFill(['entry' => 'server.mjs', 'enabled' => true, 'status' => NodeAppStatus::Active])->save();

        $this->actingAs($this->account)
            ->put(route('domains.document-root.update', $blog), ['document_root' => 'domains/example.com/blog'])
            ->assertSessionHasNoErrors();

        $this->assertSame(NodeAppStatus::Pending, $app->fresh()->status);
        $provision = Task::query()->where('action', 'nodeapp.provision')->sole();
        $this->assertSame(['username' => 'budi', 'domain' => 'blog.example.com', 'entry' => 'server.mjs', 'root' => 'domains/example.com/blog'], $provision->payload);
        // The website's set-up, which makes the new folder, comes first.
        $this->assertSame(['web.apply_domain', 'nodeapp.provision'], Task::query()->orderBy('id')->pluck('action')->all());

        // Back to its own folder (once the move is applied): the app runs from
        // there again.
        Task::query()->delete();
        $blog->refresh()->forceFill(['status' => DomainStatus::Active])->save();

        $this->actingAs($this->account)
            ->put(route('domains.document-root.update', $blog), ['document_root' => ''])
            ->assertSessionHasNoErrors();

        $this->assertArrayNotHasKey('root', Task::query()->where('action', 'nodeapp.provision')->sole()->payload);
    }

    public function test_moving_a_subdomain_without_an_app_queues_no_app()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create();

        $this->actingAs($this->account)
            ->put(route('domains.document-root.update', $blog), ['document_root' => 'domains/example.com/blog'])
            ->assertSessionHasNoErrors();

        $this->assertDatabaseMissing('tasks', ['action' => 'nodeapp.provision']);
    }

    public function test_the_page_shows_no_port_and_an_app_waiting_for_its_restore()
    {
        $app = $this->enableApp();

        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page
                ->where('node_app.enabled', true)
                ->where('node_app.status', 'active')
                ->missing('node_app.port'));

        $app->forceFill(['enabled' => false, 'status' => NodeAppStatus::Restoring])->save();

        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page
                ->where('node_app.enabled', false)
                ->where('node_app.status', 'restoring')
                ->where('node_app.entry', '.output/server/index.mjs'));
    }

    public function test_enabling_with_no_environment_omits_env_from_the_provision_payload()
    {
        // The task payload is stored and reloaded as an associative array, so
        // an empty env map would reach the agent as a JSON array ([]) and fail
        // its map[string]string decode. With no variables the key is omitted
        // instead, which the agent reads as an empty (nil) map.
        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $this->domain), [
                'entry' => 'index.mjs',
                'env' => [],
            ])
            ->assertRedirect();

        $this->assertNull($this->domain->nodeApp()->sole()->env);

        $provision = Task::query()->where('action', 'nodeapp.provision')->sole();
        $this->assertArrayNotHasKey('env', $provision->payload);
    }

    public function test_an_alias_of_a_domain_running_an_app_is_proxied_to_it()
    {
        $alias = Domain::factory()->pointerOf($this->domain)->create(['name' => 'example.net']);
        $this->enableApp();

        $this->actingAs($this->account)
            ->post(route('domains.node-app.restart', $this->domain))
            ->assertRedirect();

        app(DomainService::class)->reapplyWebsite($this->domain, $this->account);

        $apply = Task::query()->where('action', 'web.apply_domain')->get()->first(fn (Task $task): bool => $task->payload['domain'] === 'example.net');
        $this->assertTrue($apply->payload['node_app']);
        $this->assertSame('example.com', $apply->payload['parent']);
        $this->assertArrayNotHasKey('node_port', $apply->payload);
        $this->assertSame($alias->id, Domain::query()->where('name', 'example.net')->value('id'));
    }

    public function test_enabling_rejects_an_entry_outside_the_app_folder()
    {
        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $this->domain), [
                'entry' => '../../etc/passwd',
                'env' => [],
            ])
            ->assertSessionHasErrors('entry');

        $this->assertDatabaseCount('node_apps', 0);
    }

    public function test_enabling_rejects_an_entry_with_whitespace_or_a_leading_dash()
    {
        // A space, a tab or a leading dash would let the entry smuggle extra
        // node options (e.g. "-e <code>") into the systemd ExecStart; the agent
        // rejects the same, this keeps it out of the UI.
        foreach (['-e console.log(1)', 'server.mjs --inspect', "a\tb.mjs"] as $entry) {
            $this->actingAs($this->account)
                ->post(route('domains.node-app.store', $this->domain), [
                    'entry' => $entry,
                    'env' => [],
                ])
                ->assertSessionHasErrors('entry');
        }

        $this->assertDatabaseCount('node_apps', 0);
    }

    public function test_enabling_rejects_a_bad_environment_name()
    {
        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $this->domain), [
                'entry' => 'index.mjs',
                'env' => [['name' => '1BAD NAME', 'value' => 'x']],
            ])
            ->assertSessionHasErrors('env.0.name');

        $this->assertDatabaseCount('node_apps', 0);
    }

    public function test_a_domain_with_a_wordpress_site_or_another_app_runs_no_node_app()
    {
        WordpressSite::factory()->for($this->domain)->create();
        $shop = Domain::factory()->for($this->account, 'account')->create(['name' => 'shop.com']);
        AppInstallation::factory()->for($shop)->create();

        // The app would take the whole domain, so the site or app there would
        // no longer be served.
        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $this->domain), ['entry' => 'index.mjs', 'env' => []])
            ->assertSessionHasErrors(['node_app' => 'This domain has a WordPress site, which the Node.js app would take the place of.']);

        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $shop), ['entry' => 'index.mjs', 'env' => []])
            ->assertSessionHasErrors(['node_app' => 'This domain serves an app; delete the app before turning on Node.js.']);

        $this->assertSame(0, NodeApp::query()->count());
        $this->assertSame(0, Task::query()->count());
    }

    public function test_updating_changes_the_entry_and_queues_provision()
    {
        $this->enableApp();

        $this->actingAs($this->account)
            ->put(route('domains.node-app.update', $this->domain), [
                'entry' => 'server.mjs',
                'env' => [['name' => 'FOO', 'value' => 'bar']],
            ])
            ->assertRedirect();

        $app = $this->domain->nodeApp()->sole();
        $this->assertSame('server.mjs', $app->entry);
        $this->assertSame(['FOO' => 'bar'], $app->env);
        $this->assertSame(NodeAppStatus::Pending, $app->status);
        $this->assertDatabaseHas('tasks', ['action' => 'nodeapp.provision']);
    }

    public function test_a_variable_may_be_empty()
    {
        $this->actingAs($this->account)
            ->post(route('domains.node-app.store', $this->domain), [
                'entry' => 'index.mjs',
                'env' => [['name' => 'SENTRY_DSN', 'value' => ''], ['name' => 'APP_KEY', 'value' => 'secret']],
            ])
            ->assertSessionHasNoErrors();

        $this->assertSame(['SENTRY_DSN' => '', 'APP_KEY' => 'secret'], $this->domain->nodeApp()->sole()->env);
        $this->assertSame(['SENTRY_DSN' => '', 'APP_KEY' => 'secret'], Task::query()->where('action', 'nodeapp.provision')->sole()->payload['env']);
    }

    public function test_disabling_queues_deprovision_and_reapply_and_removes_the_record()
    {
        $this->enableApp();

        $this->actingAs($this->account)
            ->delete(route('domains.node-app.destroy', $this->domain))
            ->assertRedirect();

        $this->assertDatabaseCount('node_apps', 0);
        $this->assertDatabaseHas('tasks', ['action' => 'nodeapp.deprovision', 'user_id' => $this->account->id]);
        $this->assertDatabaseHas('tasks', ['action' => 'web.apply_domain', 'user_id' => $this->account->id]);
    }

    public function test_restarting_queues_a_restart()
    {
        $this->enableApp();

        $this->actingAs($this->account)
            ->post(route('domains.node-app.restart', $this->domain))
            ->assertRedirect();

        $this->assertDatabaseHas('tasks', ['action' => 'nodeapp.restart', 'user_id' => $this->account->id]);
        $this->assertSame(NodeAppStatus::Pending, $this->domain->nodeApp()->sole()->status);
    }

    public function test_the_app_follows_how_its_restart_went()
    {
        $app = $this->enableApp();

        foreach ([[TaskStatus::Failed, NodeAppStatus::Failed], [TaskStatus::Success, NodeAppStatus::Active]] as [$result, $status]) {
            $this->actingAs($this->account)->post(route('domains.node-app.restart', $this->domain));
            $task = Task::query()->where('action', 'nodeapp.restart')->latest('id')->firstOrFail();
            $task->forceFill(['status' => $result])->save();
            event(new AgentTaskFinished($task));

            $this->assertSame($status, $app->fresh()->status);
        }
    }

    public function test_the_page_says_how_the_app_is_doing_right_now()
    {
        $this->enableApp();
        $this->mock(AgentClient::class)
            ->shouldReceive('call')
            ->once()
            ->with('nodeapp.status', ['username' => 'budi', 'domain' => 'example.com'], 10)
            ->andReturn(['running' => false, 'state' => 'restarting', 'message' => "Error: Cannot find module 'express'"]);

        // The page does not wait for the server: it asks once it is open.
        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page
                ->missing('app_state')
                ->where('node_app.status', 'active')
                ->loadDeferredProps('app', fn (Assert $reload) => $reload
                    ->where('app_state', ['state' => 'restarting', 'message' => "Error: Cannot find module 'express'"])));
    }

    public function test_the_page_says_so_when_the_server_does_not_answer()
    {
        $this->enableApp();
        $this->mock(AgentClient::class)->shouldReceive('call')->andThrow(new AgentException('no answer'));

        $this->actingAs($this->account)
            ->get(route('domains.web.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page->loadDeferredProps('app', fn (Assert $reload) => $reload
                ->where('app_state', ['state' => 'unknown', 'message' => ''])));
    }

    public function test_another_account_cannot_touch_the_app()
    {
        $this->enableApp();
        $other = User::factory()->create(['username' => 'siti']);

        $this->actingAs($other)
            ->post(route('domains.node-app.restart', $this->domain))
            ->assertNotFound();
    }

    public function test_a_successful_provision_marks_the_app_active()
    {
        $app = $this->enableApp();
        $app->forceFill(['status' => NodeAppStatus::Pending])->save();

        event(new AgentTaskFinished($this->provisionTask(TaskStatus::Success)));

        $this->assertSame(NodeAppStatus::Active, $this->domain->nodeApp()->sole()->status);
    }

    public function test_a_failed_provision_marks_the_app_failed()
    {
        $app = $this->enableApp();
        $app->forceFill(['status' => NodeAppStatus::Pending])->save();

        event(new AgentTaskFinished($this->provisionTask(TaskStatus::Failed)));

        $this->assertSame(NodeAppStatus::Failed, $this->domain->nodeApp()->sole()->status);
    }

    private function provisionTask(TaskStatus $status): Task
    {
        return Task::create([
            'user_id' => $this->account->id,
            'actor_id' => $this->account->id,
            'action' => 'nodeapp.provision',
            'payload' => ['username' => 'budi', 'domain' => 'example.com'],
            'status' => $status,
        ]);
    }
}
