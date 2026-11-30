<?php

namespace Tests\Feature\Wordpress;

use App\Enums\AccountStatus;
use App\Enums\TaskStatus;
use App\Enums\WordpressSiteStatus;
use App\Events\AgentTaskFinished;
use App\Models\Database;
use App\Models\Domain;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Tests\TestCase;

class WordpressTaskResultTest extends TestCase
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
     * A task on the site, finished as given, as the agent reported it.
     *
     * @param  array<string, mixed>  $payload
     * @param  array<string, mixed>|null  $output
     */
    private function finish(WordpressSite $site, string $action, TaskStatus $status, array $payload = [], ?array $output = null, ?string $error = null): Task
    {
        $task = Task::create([
            'user_id' => $this->account->id,
            'action' => $action,
            'payload' => ['username' => 'budi', 'root' => 'domains/example.com/public_html', 'path' => '', 'php_version' => '8.4', ...$payload],
            'status' => $status,
        ]);
        $task->forceFill(['output' => $output, 'error' => $error])->save();
        $site->forceFill(['task_id' => $task->id])->save();

        event(new AgentTaskFinished($task));

        return $task;
    }

    /**
     * @return array<string, mixed>
     */
    private function reported(): array
    {
        return [
            'version' => '6.8.1',
            'site_url' => 'https://example.com',
            'core_update' => '',
            'plugins' => [['name' => 'akismet', 'title' => 'Akismet', 'status' => 'active', 'version' => '5.4', 'update' => '']],
            'themes' => [['name' => 'twentytwentyfive', 'title' => 'Twenty Twenty-Five', 'status' => 'active', 'version' => '1.1', 'update' => '1.2']],
            'admins' => [['id' => 1, 'login' => 'budiadmin', 'email' => 'budi@example.com']],
            'maintenance' => false,
        ];
    }

    public function test_a_finished_install_makes_the_site_active_and_forgets_its_passwords()
    {
        $site = WordpressSite::factory()->installing()->for($this->domain)->create();

        $task = $this->finish($site, 'wordpress.install', TaskStatus::Success, [
            'admin_password' => 'Admin-Pass-1234',
            'db_password' => 'Db-Secret-0123456789',
            'admin_user' => 'budiadmin',
        ], $this->reported());

        $site->refresh();
        $this->assertSame(WordpressSiteStatus::Active, $site->status);
        $this->assertNull($site->task_id);
        $this->assertSame('6.8.1', $site->version);
        $this->assertNull($site->core_update);
        $this->assertSame(['budiadmin'], array_column($site->admins ?? [], 'login'));
        $this->assertSame(1, $site->extensionUpdates());
        $this->assertNotNull($site->checked_at);

        $payload = $task->fresh()->payload ?? [];
        $this->assertArrayNotHasKey('admin_password', $payload);
        $this->assertArrayNotHasKey('db_password', $payload);
        $this->assertSame('budiadmin', $payload['admin_user']);
    }

    public function test_a_failed_install_marks_the_site_failed_with_wp_clis_message()
    {
        $site = WordpressSite::factory()->installing()->for($this->domain)->create();

        $this->finish($site, 'wordpress.install', TaskStatus::Failed, ['admin_password' => 'Admin-Pass-1234'], null, 'Error establishing a database connection.');

        $site->refresh();
        $this->assertSame(WordpressSiteStatus::Failed, $site->status);
        $this->assertSame('Error establishing a database connection.', $site->error);
        $this->assertNull($site->task_id);
    }

    public function test_a_failed_update_keeps_the_site_and_its_error_until_a_later_task_succeeds()
    {
        $site = WordpressSite::factory()->for($this->domain)->create();

        $this->finish($site, 'wordpress.update', TaskStatus::Failed, ['core' => false, 'all_plugins' => true], null, 'Could not update akismet.');

        $site->refresh();
        $this->assertSame(WordpressSiteStatus::Active, $site->status);
        $this->assertSame('Could not update akismet.', $site->error);
        $this->assertSame('6.7.1', $site->version);

        $this->finish($site, 'wordpress.info', TaskStatus::Success, [], $this->reported());

        $this->assertNull($site->fresh()->error);
    }

    public function test_maintenance_mode_follows_what_the_agent_did()
    {
        $site = WordpressSite::factory()->for($this->domain)->create();

        $this->finish($site, 'wordpress.maintenance', TaskStatus::Success, ['enabled' => true], ['maintenance' => true]);

        $this->assertTrue($site->fresh()->maintenance);
    }

    public function test_a_removed_site_goes_from_the_panel()
    {
        $site = WordpressSite::factory()->for($this->domain)->create(['status' => WordpressSiteStatus::Deleting]);

        $this->finish($site, 'wordpress.delete', TaskStatus::Success);

        $this->assertModelMissing($site);
    }

    public function test_a_removal_that_failed_keeps_the_site_for_another_try()
    {
        $site = WordpressSite::factory()->for($this->domain)->create(['status' => WordpressSiteStatus::Deleting]);

        $this->finish($site, 'wordpress.delete', TaskStatus::Failed, [], null, 'could not remove wp-content');

        $site->refresh();
        $this->assertSame(WordpressSiteStatus::Failed, $site->status);
        $this->assertSame('could not remove wp-content', $site->error);
    }

    public function test_the_result_of_an_earlier_task_leaves_a_site_busy_with_a_newer_one_alone()
    {
        $site = WordpressSite::factory()->for($this->domain)->create();
        $earlier = Task::create(['user_id' => $this->account->id, 'action' => 'wordpress.info', 'status' => TaskStatus::Success]);
        $current = Task::create(['user_id' => $this->account->id, 'action' => 'wordpress.update', 'status' => TaskStatus::Running]);
        $site->forceFill(['task_id' => $current->id])->save();

        event(new AgentTaskFinished($earlier));

        $this->assertSame($current->id, $site->fresh()->task_id);
    }

    public function test_a_scan_adds_the_sites_the_panel_does_not_know_and_reads_them()
    {
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        $known = WordpressSite::factory()->for($this->domain)->create(['path' => 'blog']);
        $scan = Task::create([
            'user_id' => $this->account->id,
            'action' => 'wordpress.scan',
            'payload' => ['username' => 'budi', 'roots' => ['domains/example.com/public_html']],
            'status' => TaskStatus::Success,
        ]);
        $scan->forceFill(['output' => ['sites' => [
            ['root' => 'domains/example.com/public_html', 'path' => 'shop', 'version' => '6.5', 'db_name' => 'budi_shop'],
            ['root' => 'domains/example.com/public_html', 'path' => 'blog', 'version' => '6.7.1', 'db_name' => ''],
            ['root' => 'domains/other.com/public_html', 'path' => '', 'version' => '6.7.1', 'db_name' => ''],
            ['root' => 'domains/example.com/public_html', 'path' => '../escape', 'version' => '6.7.1', 'db_name' => ''],
        ]]])->save();

        event(new AgentTaskFinished($scan));

        $this->assertSame(2, WordpressSite::query()->count());

        $found = WordpressSite::query()->where('path', 'shop')->sole();
        $this->assertSame(WordpressSiteStatus::Active, $found->status);
        $this->assertSame('6.5', $found->version);
        $this->assertSame('budi_shop', $found->database?->name);
        $this->assertSame('wordpress.info', $found->task?->action);
        $this->assertSame('shop', $found->task?->payload['path'] ?? null);

        $this->assertNull($known->fresh()->task_id);
    }

    public function test_the_daily_check_reads_every_ready_site_of_an_active_account()
    {
        $ready = WordpressSite::factory()->for($this->domain)->create();
        $busy = WordpressSite::factory()->for($this->domain)->create(['path' => 'busy']);
        $busy->forceFill(['task_id' => Task::create(['user_id' => $this->account->id, 'action' => 'wordpress.update', 'status' => TaskStatus::Running])->id])->save();
        WordpressSite::factory()->for($this->domain)->create(['path' => 'failed', 'status' => WordpressSiteStatus::Failed]);

        $suspended = User::factory()->create(['status' => AccountStatus::Suspended]);
        WordpressSite::factory()->for(Domain::factory()->for($suspended, 'account'))->create();

        $this->artisan('rayxo:check-wordpress')->assertSuccessful();

        $reads = Task::query()->where('action', 'wordpress.info')->get();
        $this->assertCount(1, $reads);
        $this->assertSame($reads->first()?->id, $ready->fresh()->task_id);
    }
}
