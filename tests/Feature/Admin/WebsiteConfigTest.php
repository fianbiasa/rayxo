<?php

namespace Tests\Feature\Admin;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Agent\NoAnswerException;
use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\PointerMode;
use App\Enums\SslStatus;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\Task;
use App\Models\User;
use App\Models\WebsiteConfig;
use App\Services\BackupService;
use App\Services\DomainService;
use App\Services\WebsiteConfigService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

class WebsiteConfigTest extends TestCase
{
    use RefreshDatabase;

    private User $admin;

    private Domain $website;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->admin = User::factory()->admin()->create(['username' => 'boss']);
        $this->website = Domain::factory()->for(User::factory()->create(['username' => 'budi']), 'account')->create(['name' => 'example.com']);
    }

    public function test_only_administrators_reach_the_pages()
    {
        $account = $this->website->account;

        foreach ([$account, User::factory()->reseller()->create()] as $user) {
            $this->actingAs($user)->get(route('admin.website-configs.index'))->assertForbidden();
            $this->actingAs($user)->get(route('admin.website-configs.show', $this->website))->assertForbidden();
            $this->actingAs($user)->put(route('admin.website-configs.update', $this->website), $this->change('# mine'))->assertForbidden();
        }

        $this->assertDatabaseCount('website_configs', 0);
    }

    public function test_the_list_starts_with_the_websites_that_have_additions()
    {
        Domain::factory()->create(['name' => 'aaa.example']);
        Domain::factory()->pointerOf($this->website)->create(['name' => 'alias.example']);
        WebsiteConfig::factory()->for($this->website)->for($this->admin, 'author')->create(['nginx' => '# a', 'apache' => null]);

        $this->actingAs($this->admin)
            ->get(route('admin.website-configs.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('admin/website-configs/index')
                ->has('websites.data', 2)
                ->where('websites.data.0.name', 'example.com')
                ->where('websites.data.0.account', 'budi')
                ->where('websites.data.0.nginx', true)
                ->where('websites.data.0.apache', false)
                ->where('websites.data.0.changed_by', 'boss')
                ->where('websites.data.1.name', 'aaa.example')
                ->where('websites.data.1.changed_at', null));

        $this->get(route('admin.website-configs.index', ['search' => 'BUDI']))
            ->assertInertia(fn (Assert $page) => $page->has('websites.data', 1)->where('filters.search', 'budi'));
    }

    public function test_the_page_shows_the_additions_the_versions_and_what_is_on_the_server()
    {
        WebsiteConfig::factory()->for($this->website)->for($this->admin, 'author')->create(['nginx' => "# first\n"]);
        $current = WebsiteConfig::factory()->for($this->website)->create(['nginx' => "# second\n", 'apache' => "# apache\n"]);
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->with('web.show_domain', ['username' => 'budi', 'domain' => 'example.com'])->andReturn(['nginx' => 'server {}', 'apache' => '']));

        $this->actingAs($this->admin)
            ->get(route('admin.website-configs.show', $this->website))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('admin/website-configs/show')
                ->where('config', ['nginx' => "# second\n", 'apache' => "# apache\n", 'hash' => app(WebsiteConfigService::class)->hash($current)])
                ->has('versions', 1)
                ->where('versions.0.nginx', "# first\n")
                ->where('versions.0.author', 'boss')
                ->missing('generated')
                ->loadDeferredProps(fn (Assert $reload) => $reload->where('generated', ['nginx' => 'server {}', 'apache' => ''])));

        $this->get(route('admin.website-configs.show', Domain::factory()->pointerOf($this->website)->create()))->assertNotFound();
    }

    public function test_additions_are_tried_on_the_server_first_and_then_part_of_the_website()
    {
        $alias = Domain::factory()->pointerOf($this->website)->create(['name' => 'alias.example']);
        Domain::factory()->pointerOf($this->website, PointerMode::Redirect)->create();
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->with('web.apply_domain', [
                'username' => 'budi',
                'domain' => 'example.com',
                'php_version' => '8.4',
                'ssl' => false,
                'force_https' => false,
                'custom_nginx' => "location /ws {\n}\n",
                'custom_apache' => "LimitRequestBody 0\n",
                'explain_rejection' => true,
            ], 120)->andReturn([]));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change("location /ws {\r\n}\r\n\r\n", 'LimitRequestBody 0'))
            ->assertSessionHasNoErrors();

        // Encrypted, as they may hold a password.
        $this->assertStringNotContainsString('location', (string) DB::table('website_configs')->value('nginx'));
        $this->assertSame($this->admin->id, WebsiteConfig::query()->sole()->user_id);

        // Queued as well, for its alias and in case a change was waiting.
        $tasks = Task::query()->where('action', 'web.apply_domain')->orderBy('id')->get();
        $this->assertSame(['example.com', $alias->name], $tasks->pluck('payload.domain')->all());
        $this->assertSame(array_fill(0, 2, "location /ws {\n}\n"), $tasks->pluck('payload.custom_nginx')->all());
        $this->assertSame([], $tasks->pluck('payload.explain_rejection')->filter()->all());

        $log = AuditLog::query()->where('action', 'domain.config_changed')->sole();
        $this->assertSame(['from' => 0, 'to' => 17], $log->changes['nginx_bytes']);
        $this->assertStringNotContainsString('location', (string) json_encode($log->changes));

        // An update of RAYXO writes every website again.
        Task::query()->delete();
        Domain::query()->update(['status' => DomainStatus::Active]);
        app(DomainService::class)->reapplyAll();
        $this->assertSame("LimitRequestBody 0\n", Task::query()->get()->firstWhere('payload.domain', 'example.com')->payload['custom_apache']);
    }

    public function test_what_the_web_server_refuses_is_shown_and_not_kept()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->andThrow(new AgentException('nginx: [emerg] unknown directive "nonsense"', -32000, reason: 'rejected')));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change('nonsense'))
            ->assertSessionHasErrors(['config' => 'The change was not saved: nginx: [emerg] unknown directive "nonsense"']);

        $this->assertDatabaseCount('website_configs', 0);
        $this->assertDatabaseCount('tasks', 0);
        $this->assertSame(DomainStatus::Active, $this->website->fresh()->status);
    }

    public function test_two_administrators_do_not_overwrite_each_other()
    {
        $change = $this->change('# mine');
        WebsiteConfig::factory()->for($this->website)->create(['nginx' => "# theirs\n"]);
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldNotReceive('call'));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $change)
            ->assertSessionHasErrors('config');

        $this->assertSame("# theirs\n", $this->website->config()->first()->nginx);
    }

    public function test_someone_who_saved_while_the_server_was_trying_wins_and_is_applied_again()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andReturnUsing(function (): array {
                WebsiteConfig::factory()->for($this->website)->create(['nginx' => "# theirs\n"]);

                return [];
            }));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change('# mine'))
            ->assertSessionHasErrors('config');

        $this->assertSame("# theirs\n", WebsiteConfig::query()->sole()->nginx);
        $this->assertSame("# theirs\n", Task::query()->sole()->payload['custom_nginx']);
    }

    // Trying does not wait in the queue, where the removal may be done first.
    public function test_a_website_deleted_while_it_is_tried_stays_deleted()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andReturnUsing(function (): array {
                app(DomainService::class)->delete($this->website, $this->admin);

                return [];
            }));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change('# mine'))
            ->assertSessionHasErrors(['config' => 'This domain is being deleted.']);

        $this->assertSame(DomainStatus::Deleting, $this->website->fresh()->status);
        $this->assertDatabaseCount('website_configs', 0);
        $this->assertSame(['web.remove_domain', 'web.remove_domain'], Task::query()->pluck('action')->all());
    }

    public function test_a_website_gone_while_it_is_tried_is_taken_off_the_server_again()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andReturnUsing(function (): array {
                $this->website->delete();

                return [];
            }));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change('# mine'))
            ->assertSessionHasErrors('config');

        $task = Task::query()->sole();
        $this->assertSame('web.remove_domain', $task->action);
        $this->assertSame(['username' => 'budi', 'domain' => 'example.com'], $task->payload);
    }

    public function test_a_try_without_an_answer_is_taken_back()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andThrow(new NoAnswerException('The agent did not respond within 120 seconds.')));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change('# mine'))
            ->assertSessionHasErrors('config');

        $this->assertDatabaseCount('website_configs', 0);
        $task = Task::query()->sole();
        $this->assertSame('web.apply_domain', $task->action);
        $this->assertArrayNotHasKey('custom_nginx', $task->payload);
    }

    public function test_the_last_ten_versions_are_kept_and_empty_fields_take_the_additions_out()
    {
        WebsiteConfig::factory()->for($this->website)->count(WebsiteConfigService::KEEP + 1)->create();
        $first = WebsiteConfig::query()->oldest('id')->first();
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturn([]));

        $this->actingAs($this->admin)
            ->put(route('admin.website-configs.update', $this->website), $this->change(" \n", ''))
            ->assertSessionHasNoErrors();

        $this->assertModelMissing($first);
        $this->assertSame(WebsiteConfigService::KEEP + 1, $this->website->configs()->count());
        $this->assertTrue($this->website->config()->first()->isEmpty());
        $this->assertArrayNotHasKey('custom_nginx', Task::query()->sole()->payload);
    }

    public function test_only_text_of_a_reasonable_size_is_taken()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldNotReceive('call'));

        foreach (["a\0b", str_repeat('#', WebsiteConfigService::MAX_BYTES)] as $content) {
            $this->actingAs($this->admin)
                ->put(route('admin.website-configs.update', $this->website), $this->change('', $content))
                ->assertSessionHasErrors('apache');
        }
    }

    public function test_a_website_that_is_changing_or_not_on_the_server_has_to_wait()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldNotReceive('call'));

        $this->website->forceFill(['ssl_status' => SslStatus::Pending])->save();
        $this->actingAs($this->admin)->put(route('admin.website-configs.update', $this->website), $this->change('# a'))->assertSessionHasErrors('config');

        $this->website->forceFill(['ssl_status' => null])->save();
        $this->website->account->forceFill(['status' => AccountStatus::Failed])->save();
        $this->put(route('admin.website-configs.update', $this->website), $this->change('# a'))->assertSessionHasErrors('config');
    }

    // Whoever can change a backup would otherwise write configuration the
    // web servers read as root.
    public function test_a_backup_of_the_account_does_not_hold_the_additions()
    {
        WebsiteConfig::factory()->for($this->website)->create(['nginx' => 'set $marker "in-the-config";']);

        $this->assertStringNotContainsString('in-the-config', (string) json_encode(app(BackupService::class)->settings($this->website->account)));
    }

    /**
     * What the form of the page sends.
     *
     * @return array{nginx: string, apache: string, hash: string}
     */
    private function change(string $nginx, string $apache = ''): array
    {
        return ['nginx' => $nginx, 'apache' => $apache, 'hash' => app(WebsiteConfigService::class)->hash($this->website->config()->first())];
    }
}
