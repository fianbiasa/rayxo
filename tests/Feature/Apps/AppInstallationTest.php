<?php

namespace Tests\Feature\Apps;

use App\Enums\AppInstallationStatus;
use App\Enums\DatabaseStatus;
use App\Enums\DomainStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AppInstallation;
use App\Models\Database;
use App\Models\DatabaseUser;
use App\Models\Domain;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class AppInstallationTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com', 'php_version' => '8.2']);
    }

    /**
     * @param  array<string, mixed>  $overrides
     * @return array<string, mixed>
     */
    private function input(array $overrides = []): array
    {
        return [
            'domain_id' => $this->domain->id,
            'recipe' => 'laravel',
            'folder' => 'laravel',
            'php_version' => '8.4',
            'database' => true,
            ...$overrides,
        ];
    }

    public function test_the_page_lists_the_apps_and_the_domains_free_for_one()
    {
        AppInstallation::factory()->for(Domain::factory()->for($this->account, 'account')->create(['name' => 'app.example.com']))->create();
        WordpressSite::factory()->for(Domain::factory()->for($this->account, 'account')->create(['name' => 'blog.example.com']))->create();
        AppInstallation::factory()->create();

        $this->actingAs($this->account)
            ->get(route('apps.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('apps/index')
                ->has('apps', 1)
                ->where('apps.0.domain', 'app.example.com')
                ->where('apps.0.folder', 'domains/app.example.com/laravel')
                ->where('apps.0.name', 'Laravel')
                ->has('domains', 1)
                ->where('domains.0.name', 'example.com')
                ->where('recipes.0.value', 'laravel')
                ->where('recipes.0.minimum_php', '8.3')
                ->where('recipes.0.php_versions', ['8.3', '8.4', '8.5']));
    }

    public function test_installing_laravel_makes_its_database_and_queues_the_install_after_the_domain()
    {
        $this->actingAs($this->account)
            ->post(route('apps.store'), $this->input())
            ->assertRedirect(route('apps.index'))
            ->assertSessionHasNoErrors();

        $app = AppInstallation::query()->sole();
        $this->assertSame(AppInstallationStatus::Installing, $app->status);
        $this->assertSame('budi_app1', $app->database->name);
        $this->assertSame('budi_app1', $app->databaseUser->name);

        // The website runs on the app's PHP version before the app is made.
        $this->assertSame('8.4', $this->domain->fresh()->php_version);
        $this->assertSame(['db.create_database', 'db.apply_user', 'web.apply_domain', 'app.install'], Task::query()->orderBy('id')->pluck('action')->all());

        $install = Task::query()->where('action', 'app.install')->sole();
        $this->assertSame($install->id, $app->task_id);
        $this->assertSame([
            'username' => 'budi',
            'folder' => 'domains/example.com/laravel',
            'recipe' => 'laravel',
            'php_version' => '8.4',
            'url' => 'http://example.com',
            'database' => 'budi_app1',
            'database_user' => 'budi_app1',
        ], array_diff_key($install->payload, ['database_password' => true]));
        $this->assertMatchesRegularExpression('/^[A-Za-z0-9]{32}$/', $install->payload['database_password']);
    }

    public function test_without_a_database_of_its_own_laravel_keeps_sqlite()
    {
        $this->domain->forceFill(['php_version' => '8.4'])->save();

        $this->actingAs($this->account)
            ->post(route('apps.store'), $this->input(['database' => false]))
            ->assertSessionHasNoErrors();

        $this->assertSame(['app.install'], Task::query()->pluck('action')->all());
        $install = Task::query()->sole();
        $this->assertSame('', $install->payload['database']);
        $this->assertSame('', $install->payload['database_password']);
        $this->assertDatabaseCount('databases', 0);
    }

    public function test_laravel_needs_a_new_enough_php()
    {
        $this->actingAs($this->account)
            ->post(route('apps.store'), $this->input(['php_version' => '8.2']))
            ->assertSessionHasErrors(['php_version' => 'Laravel needs PHP 8.3 or newer.']);

        $this->assertDatabaseCount('tasks', 0);
        $this->assertDatabaseCount('app_installations', 0);
    }

    /**
     * @return array<string, array{array<string, mixed>, string}>
     */
    public static function refusedInput(): array
    {
        return [
            'the website folder' => [['folder' => 'public_html'], 'folder'],
            'a folder climbing out' => [['folder' => '../laravel'], 'folder'],
            'a folder with capitals' => [['folder' => 'Laravel'], 'folder'],
            'an unknown recipe' => [['recipe' => 'drupal'], 'recipe'],
        ];
    }

    /**
     * @param  array<string, mixed>  $overrides
     */
    #[DataProvider('refusedInput')]
    public function test_an_install_refuses_bad_input(array $overrides, string $field)
    {
        $this->actingAs($this->account)
            ->post(route('apps.store'), $this->input($overrides))
            ->assertSessionHasErrors($field);

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_an_app_takes_a_domain_that_serves_nothing_else_yet()
    {
        WordpressSite::factory()->for($this->domain)->create();

        $this->actingAs($this->account)
            ->post(route('apps.store'), $this->input())
            ->assertSessionHasErrors(['domain_id' => 'This domain has a WordPress site, which the app would take the place of.']);

        $this->assertDatabaseCount('tasks', 0);
        $this->assertDatabaseCount('databases', 0);
    }

    public function test_an_app_is_refused_on_another_accounts_domain()
    {
        $foreign = Domain::factory()->create(['name' => 'other.example.com']);

        $this->actingAs($this->account)
            ->post(route('apps.store'), $this->input(['domain_id' => $foreign->id]))
            ->assertSessionHasErrors(['domain_id' => 'This domain is not part of the account.']);

        $this->assertDatabaseCount('tasks', 0);
    }

    /**
     * The install task of the app, finished as given.
     *
     * @param  array<string, mixed>|null  $output
     */
    private function finishInstall(AppInstallation $app, TaskStatus $status, ?array $output = null, ?string $error = null): Task
    {
        $task = Task::create([
            'user_id' => $this->account->id,
            'actor_id' => $this->account->id,
            'action' => 'app.install',
            'payload' => ['username' => 'budi', 'database_password' => 'testdbpasswordxxxxxx'],
            'status' => $status,
        ]);
        $task->forceFill(['output' => $output, 'error' => $error])->save();
        $app->forceFill(['task_id' => $task->id])->save();

        event(new AgentTaskFinished($task));

        return $task;
    }

    public function test_a_made_app_serves_its_domain_from_its_public_folder()
    {
        $app = AppInstallation::factory()->installing()->for($this->domain)->create();

        $task = $this->finishInstall($app, TaskStatus::Success, ['version' => '13.2.0']);

        $app->refresh();
        $this->assertSame(AppInstallationStatus::Active, $app->status);
        $this->assertSame('13.2.0', $app->version);
        $this->assertNull($app->task_id);
        $this->assertArrayNotHasKey('database_password', $task->fresh()->payload);

        $domain = $this->domain->fresh();
        $this->assertSame('domains/example.com/laravel/public', $domain->document_root);
        $this->assertSame(DomainStatus::Pending, $domain->status);
        $this->assertSame('domains/example.com/laravel/public', Task::query()->where('action', 'web.apply_domain')->sole()->payload['root']);
    }

    public function test_a_failed_install_keeps_its_error_and_leaves_the_domain_alone()
    {
        $app = AppInstallation::factory()->installing()->for($this->domain)->create();

        $this->finishInstall($app, TaskStatus::Failed, null, 'composer failed: Your requirements could not be resolved');

        $app->refresh();
        $this->assertSame(AppInstallationStatus::Failed, $app->status);
        $this->assertSame('composer failed: Your requirements could not be resolved', $app->error);
        $this->assertNull($this->domain->fresh()->document_root);
    }

    public function test_deleting_an_app_gives_the_domain_its_folder_back_first()
    {
        $database = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_app1']);
        $user = DatabaseUser::factory()->for($this->account, 'account')->create(['name' => 'budi_app1']);
        $app = AppInstallation::factory()->for($this->domain)->create(['database_id' => $database->id, 'database_user_id' => $user->id]);
        $this->domain->forceFill(['document_root' => 'domains/example.com/laravel/public'])->save();

        $this->actingAs($this->account)
            ->delete(route('apps.destroy', $app), ['delete_database' => true])
            ->assertRedirect()
            ->assertSessionHasNoErrors();

        $this->assertNull($this->domain->fresh()->document_root);
        $this->assertSame(['web.apply_domain', 'app.delete', 'db.delete_database', 'db.delete_user'], Task::query()->orderBy('id')->pluck('action')->all());
        $this->assertSame('domains/example.com/laravel', Task::query()->where('action', 'app.delete')->sole()->payload['folder']);
        $this->assertSame(AppInstallationStatus::Deleting, $app->fresh()->status);
        $this->assertSame(DatabaseStatus::Deleting, $database->fresh()->status);

        $delete = Task::query()->where('action', 'app.delete')->sole();
        $delete->forceFill(['status' => TaskStatus::Success])->save();
        event(new AgentTaskFinished($delete));

        $this->assertDatabaseCount('app_installations', 0);
    }

    public function test_another_accounts_app_is_reported_missing()
    {
        $foreign = AppInstallation::factory()->create();

        $this->actingAs($this->account)
            ->delete(route('apps.destroy', $foreign), ['delete_database' => true])
            ->assertNotFound();

        $this->assertDatabaseCount('tasks', 0);
        $this->assertSame(AppInstallationStatus::Active, $foreign->fresh()->status);
    }

    public function test_admins_cannot_reach_the_apps_page()
    {
        $this->actingAs(User::factory()->admin()->create())
            ->get(route('apps.index'))
            ->assertForbidden();
    }
}
