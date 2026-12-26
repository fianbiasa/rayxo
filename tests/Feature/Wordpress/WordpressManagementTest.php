<?php

namespace Tests\Feature\Wordpress;

use App\Enums\AccountStatus;
use App\Enums\DatabaseStatus;
use App\Enums\NodeAppStatus;
use App\Enums\TaskStatus;
use App\Enums\WordpressSiteStatus;
use App\Models\AuditLog;
use App\Models\Database;
use App\Models\DatabaseUser;
use App\Models\Domain;
use App\Models\NodeApp;
use App\Models\Package;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use App\Services\WordpressService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Validation\ValidationException;
use Inertia\Testing\AssertableInertia as Assert;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class WordpressManagementTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi', 'email' => 'budi@example.com']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com', 'php_version' => '8.3']);
    }

    /**
     * @param  array<string, mixed>  $overrides
     * @return array<string, mixed>
     */
    private function installInput(array $overrides = []): array
    {
        return [
            'domain_id' => $this->domain->id,
            'path' => 'blog',
            'title' => 'Toko Budi',
            'admin_user' => 'budiadmin',
            'admin_email' => 'budi@example.com',
            'password' => 'Admin-Pass-1234',
            'language' => 'id',
            ...$overrides,
        ];
    }

    /**
     * @param  array<string, mixed>  $attributes
     */
    private function site(array $attributes = []): WordpressSite
    {
        return WordpressSite::factory()->for($this->domain)->create($attributes);
    }

    private function nodeAppOn(Domain $domain): void
    {
        $app = new NodeApp;
        $app->domain()->associate($domain);
        $app->forceFill([
            'entry' => 'server.js',
            'enabled' => true,
            'status' => NodeAppStatus::Active,
        ])->save();
    }

    public function test_admins_cannot_reach_the_wordpress_page()
    {
        $this->actingAs(User::factory()->admin()->create())
            ->get(route('wordpress.index'))
            ->assertForbidden();
    }

    public function test_the_page_lists_only_the_accounts_own_sites_and_websites()
    {
        $this->site(['path' => 'blog']);
        WordpressSite::factory()->create();
        $this->nodeAppOn(Domain::factory()->for($this->account, 'account')->create(['name' => 'node.example.com']));

        $this->actingAs($this->account)
            ->get(route('wordpress.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('wordpress/index')
                ->has('sites', 1)
                ->where('sites.0.url', 'http://example.com/blog')
                ->where('sites.0.admin_url', 'http://example.com/blog/wp-admin/')
                ->where('sites.0.version', '6.7.1')
                ->where('sites.0.busy', false)
                ->has('domains', 1)
                ->where('domains.0.name', 'example.com')
                ->where('scanning', false)
                ->where('database_limit_reached', false));
    }

    public function test_installing_makes_a_database_and_queues_the_install()
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput())
            ->assertRedirect(route('wordpress.index'))
            ->assertSessionHasNoErrors();

        $site = WordpressSite::query()->sole();
        $this->assertSame(WordpressSiteStatus::Installing, $site->status);
        $this->assertSame('blog', $site->path);
        $this->assertSame('budi_wp1', $site->database->name);
        $this->assertSame('budi_wp1', $site->databaseUser->name);

        $this->assertSame(['db.create_database', 'db.apply_user', 'wordpress.install'], Task::query()->orderBy('id')->pluck('action')->all());

        $install = Task::query()->where('action', 'wordpress.install')->sole();
        $this->assertSame($install->id, $site->task_id);
        $this->assertSame('budi', $install->payload['username']);
        $this->assertSame('domains/example.com/public_html', $install->payload['root']);
        $this->assertSame('blog', $install->payload['path']);
        $this->assertSame('8.3', $install->payload['php_version']);
        $this->assertSame('http://example.com/blog', $install->payload['url']);
        $this->assertSame('id_ID', $install->payload['locale']);
        $this->assertSame('Admin-Pass-1234', $install->payload['admin_password']);
        $this->assertSame('budi_wp1', $install->payload['db_name']);
        $this->assertMatchesRegularExpression('/^[A-Za-z0-9]{32}$/', $install->payload['db_password']);
        $this->assertMatchesRegularExpression('/^wp_[a-z0-9]{4}_$/', $install->payload['table_prefix']);

        $audit = AuditLog::query()->where('action', 'wordpress.installed')->sole();
        $this->assertStringNotContainsString('Admin-Pass-1234', (string) json_encode($audit->changes));
    }

    public function test_an_install_takes_the_next_free_database_name()
    {
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_wp1']);
        DatabaseUser::factory()->for($this->account, 'account')->create(['name' => 'budi_wp2']);

        $this->actingAs($this->account)->post(route('wordpress.store'), $this->installInput());

        $this->assertSame('budi_wp3', WordpressSite::query()->sole()->database->name);
    }

    public function test_an_install_goes_over_https_once_the_domain_has_a_certificate()
    {
        $this->domain->forceFill(['ssl_status' => 'active'])->save();

        $this->actingAs($this->account)->post(route('wordpress.store'), $this->installInput(['path' => '']));

        $this->assertSame('https://example.com', Task::query()->where('action', 'wordpress.install')->sole()->payload['url']);
    }

    public function test_an_install_is_refused_on_another_accounts_domain()
    {
        $foreign = Domain::factory()->create();

        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput(['domain_id' => $foreign->id]))
            ->assertSessionHasErrors('domain_id');

        $this->assertDatabaseCount('wordpress_sites', 0);
        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_an_install_needs_room_for_a_database_in_the_package()
    {
        $this->account->forceFill(['package_id' => Package::factory()->create(['databases' => 0])->id])->save();

        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput())
            ->assertSessionHasErrors([
                'database' => 'Your package allows 0 databases, MariaDB and PostgreSQL together. Remove a database or ask your provider for a bigger package.',
            ]);

        $this->assertDatabaseCount('wordpress_sites', 0);
    }

    public function test_an_install_is_refused_on_a_domain_that_runs_a_node_app()
    {
        $this->nodeAppOn($this->domain);

        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput())
            ->assertSessionHasErrors(['domain_id' => 'This domain runs a Node.js app; turn the app off before installing WordPress.']);
    }

    public function test_an_install_is_refused_where_php_is_off()
    {
        $this->domain->forceFill(['php_enabled' => false])->save();

        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput())
            ->assertSessionHasErrors(['domain_id' => 'Turn PHP on for this domain before installing WordPress.']);
    }

    public function test_an_install_is_refused_in_a_folder_wordpress_is_in_already()
    {
        $this->site(['path' => 'blog']);

        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput())
            ->assertSessionHasErrors(['path' => 'WordPress is already in this folder.']);

        $this->assertDatabaseCount('databases', 0);
    }

    /**
     * @return array<string, array{string, string, string}>
     */
    public static function invalidInstallInput(): array
    {
        return [
            'a folder WordPress itself uses' => ['path', 'wp-content', 'This folder name belongs to WordPress itself; choose another.'],
            'a folder climbing out' => ['path', '../other', 'Use at most two folder names of letters, digits, dots, dashes and underscores.'],
            'a guessable admin' => ['admin_user', 'Admin', 'This username is the first one attackers try; choose another.'],
            'an admin with spaces' => ['admin_user', 'budi admin', 'Use 3 to 60 letters, digits, dots, dashes, underscores or @.'],
            'a password with a line break' => ['password', "Admin-Pass-1234\nx", 'Line breaks and control characters are not allowed.'],
        ];
    }

    #[DataProvider('invalidInstallInput')]
    public function test_an_install_refuses_invalid_input(string $field, string $value, string $message)
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.store'), $this->installInput([$field => $value]))
            ->assertSessionHasErrors([$field => $message]);

        $this->assertDatabaseCount('wordpress_sites', 0);
    }

    public function test_a_suspended_account_cannot_install()
    {
        $this->account->forceFill(['status' => AccountStatus::Suspended])->save();

        $this->actingAs($this->account)->post(route('wordpress.store'), $this->installInput());

        $this->assertDatabaseCount('wordpress_sites', 0);
        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_nobody_installs_wordpress_for_a_suspended_account()
    {
        $this->account->forceFill(['status' => AccountStatus::Suspended])->save();

        try {
            $this->app->make(WordpressService::class)->install($this->account, $this->domain, [
                'title' => 'Toko Budi',
                'admin_user' => 'budiadmin',
                'admin_email' => 'budi@example.com',
                'admin_password' => 'Admin-Pass-1234',
                'language' => 'id',
            ], User::factory()->admin()->create());
            $this->fail('A suspended account got a WordPress install.');
        } catch (ValidationException $exception) {
            $this->assertSame(['WordPress can only be changed while the account is active.'], $exception->errors()['domain_id']);
        }

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_finding_sites_looks_in_the_folders_of_the_accounts_websites()
    {
        Domain::factory()->for($this->account, 'account')->create([
            'name' => 'shop.example.com',
            'document_root' => 'domains/example.com/public_html/shop',
        ]);
        $this->nodeAppOn(Domain::factory()->for($this->account, 'account')->create(['name' => 'node.example.com']));

        $this->actingAs($this->account)
            ->post(route('wordpress.scan'))
            ->assertRedirect();

        $scan = Task::query()->where('action', 'wordpress.scan')->sole();
        $this->assertSame('budi', $scan->payload['username']);
        $this->assertEqualsCanonicalizing(
            ['domains/example.com/public_html', 'domains/example.com/public_html/shop'],
            $scan->payload['roots'],
        );
    }

    public function test_checking_a_site_again_queues_a_read()
    {
        $site = $this->site();

        $this->actingAs($this->account)
            ->post(route('wordpress.refresh', $site))
            ->assertRedirect();

        $task = Task::query()->where('action', 'wordpress.info')->sole();
        $this->assertSame(['username' => 'budi', 'root' => 'domains/example.com/public_html', 'path' => '', 'php_version' => '8.3'], $task->payload);
        $this->assertSame($task->id, $site->fresh()->task_id);
    }

    public function test_an_update_names_what_to_update()
    {
        $site = $this->site();

        $this->actingAs($this->account)
            ->post(route('wordpress.update', $site), ['core' => true, 'plugins' => ['akismet'], 'all_themes' => true])
            ->assertRedirect()
            ->assertSessionHasNoErrors();

        $task = Task::query()->where('action', 'wordpress.update')->sole();
        $this->assertTrue($task->payload['core']);
        $this->assertSame(['akismet'], $task->payload['plugins']);
        $this->assertFalse($task->payload['all_plugins']);
        $this->assertTrue($task->payload['all_themes']);
        $this->assertDatabaseHas('audit_logs', ['action' => 'wordpress.updated']);
    }

    public function test_an_update_needs_something_to_update()
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.update', $this->site()), [])
            ->assertSessionHasErrors(['core' => 'Choose what to update.']);

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_an_update_refuses_a_plugin_the_site_does_not_have()
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.update', $this->site()), ['plugins' => ['evil-plugin']])
            ->assertSessionHasErrors(['plugins.0' => 'This plugin is not part of the site.']);
    }

    public function test_a_new_admin_password_goes_to_the_agent_but_not_into_the_audit_log()
    {
        $site = $this->site();

        $this->actingAs($this->account)
            ->put(route('wordpress.password', $site), ['login' => 'owner', 'password' => 'New-Pass-12345'])
            ->assertRedirect()
            ->assertSessionHasNoErrors();

        $task = Task::query()->where('action', 'wordpress.reset_password')->sole();
        $this->assertSame('owner', $task->payload['login']);
        $this->assertSame('New-Pass-12345', $task->payload['password']);

        $audit = AuditLog::query()->where('action', 'wordpress.password_reset')->sole();
        $this->assertSame('owner', $audit->changes['login']);
        $this->assertStringNotContainsString('New-Pass-12345', (string) json_encode($audit->changes));
    }

    public function test_a_new_password_is_only_for_one_of_the_sites_admins()
    {
        $this->actingAs($this->account)
            ->put(route('wordpress.password', $this->site()), ['login' => 'someone', 'password' => 'New-Pass-12345'])
            ->assertSessionHasErrors(['login' => "Choose one of the site's administrators."]);
    }

    public function test_maintenance_mode_is_turned_on()
    {
        $site = $this->site();

        $this->actingAs($this->account)
            ->put(route('wordpress.maintenance', $site), ['enabled' => true])
            ->assertRedirect();

        $this->assertTrue(Task::query()->where('action', 'wordpress.maintenance')->sole()->payload['enabled']);
    }

    public function test_a_site_takes_one_change_at_a_time()
    {
        $site = $this->site();
        $running = Task::create(['user_id' => $this->account->id, 'action' => 'wordpress.info', 'status' => TaskStatus::Running]);
        $site->forceFill(['task_id' => $running->id])->save();

        $this->actingAs($this->account)
            ->put(route('wordpress.maintenance', $site), ['enabled' => true])
            ->assertSessionHasErrors(['site' => 'Wait until the current task on this site has finished.']);

        $this->assertDatabaseCount('tasks', 1);
    }

    public function test_deleting_keeps_the_database_unless_asked()
    {
        $database = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_wp1']);
        $site = $this->site(['database_id' => $database->id]);

        $this->actingAs($this->account)
            ->delete(route('wordpress.destroy', $site), ['delete_database' => false])
            ->assertRedirect();

        $this->assertSame(WordpressSiteStatus::Deleting, $site->fresh()->status);
        $this->assertSame(['wordpress.delete'], Task::query()->pluck('action')->all());
        $this->assertSame(DatabaseStatus::Active, $database->fresh()->status);
    }

    public function test_deleting_with_the_database_drops_it_and_its_user_after_the_files()
    {
        $database = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_wp1']);
        $user = DatabaseUser::factory()->for($this->account, 'account')->create(['name' => 'budi_wp1']);
        $site = $this->site(['database_id' => $database->id, 'database_user_id' => $user->id]);

        $this->actingAs($this->account)
            ->delete(route('wordpress.destroy', $site), ['delete_database' => true])
            ->assertRedirect();

        $this->assertSame(['wordpress.delete', 'db.delete_database', 'db.delete_user'], Task::query()->orderBy('id')->pluck('action')->all());
        $this->assertSame(DatabaseStatus::Deleting, $database->fresh()->status);
        $this->assertSame(DatabaseStatus::Deleting, $user->fresh()->status);
    }

    /**
     * @return array<string, array{string, string, array<string, mixed>}>
     */
    public static function siteRoutes(): array
    {
        return [
            'check again' => ['post', 'wordpress.refresh', []],
            'update' => ['post', 'wordpress.update', ['core' => true]],
            'password' => ['put', 'wordpress.password', ['login' => 'owner', 'password' => 'New-Pass-12345']],
            'maintenance' => ['put', 'wordpress.maintenance', ['enabled' => true]],
            'delete' => ['delete', 'wordpress.destroy', ['delete_database' => true]],
        ];
    }

    /**
     * @param  array<string, mixed>  $input
     */
    #[DataProvider('siteRoutes')]
    public function test_another_accounts_site_is_reported_missing(string $method, string $route, array $input)
    {
        $foreign = WordpressSite::factory()->create();

        $this->actingAs($this->account)
            ->{$method}(route($route, $foreign), $input)
            ->assertNotFound();

        $this->assertDatabaseCount('tasks', 0);
        $this->assertSame(WordpressSiteStatus::Active, $foreign->fresh()->status);
    }
}
