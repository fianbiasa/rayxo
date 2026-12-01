<?php

namespace Tests\Feature\Wordpress;

use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\SslSource;
use App\Enums\SslStatus;
use App\Enums\TaskStatus;
use App\Enums\WordpressSiteStatus;
use App\Events\AgentTaskFinished;
use App\Models\AuditLog;
use App\Models\Database;
use App\Models\DatabaseUser;
use App\Models\Domain;
use App\Models\Package;
use App\Models\ProtectedDirectory;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Tests\TestCase;

class WordpressStagingTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    private WordpressSite $site;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com', 'php_version' => '8.2']);
        $database = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_wp1']);
        $this->site = WordpressSite::factory()->for($this->domain)->create(['database_id' => $database->id]);
    }

    /**
     * A staging copy of the site, in staging.example.com, with its own
     * database and user.
     */
    private function stagingCopy(): WordpressSite
    {
        $subdomain = Domain::factory()->for($this->account, 'account')->subdomainOf($this->domain, 'staging')->create(['php_version' => '8.2']);
        $database = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_wp2']);
        $user = DatabaseUser::factory()->for($this->account, 'account')->create(['name' => 'budi_wp2']);

        return WordpressSite::factory()->for($subdomain)->create([
            'database_id' => $database->id,
            'database_user_id' => $user->id,
            'staging_of_id' => $this->site->id,
        ]);
    }

    public function test_a_staging_copy_gets_a_subdomain_and_a_database_of_its_own()
    {
        // Another site in a folder of this one and another website's folder
        // inside it belong to something else.
        WordpressSite::factory()->for($this->domain)->create(['path' => 'blog']);
        Domain::factory()->for($this->account, 'account')->create(['name' => 'shop.example.net', 'document_root' => 'domains/example.com/public_html/shop']);

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => false])
            ->assertRedirect()
            ->assertSessionHasNoErrors();

        $staging = WordpressSite::query()->where('staging_of_id', $this->site->id)->sole();
        $this->assertSame('staging.example.com', $staging->domain->name);
        $this->assertSame(DomainType::Subdomain, $staging->domain->type);
        $this->assertSame('8.2', $staging->domain->php_version);
        $this->assertSame('budi_wp2', $staging->database->name);
        $this->assertSame('budi_wp2', $staging->databaseUser->name);
        $this->assertSame(WordpressSiteStatus::Installing, $staging->status);

        $clone = Task::query()->where('action', 'wordpress.clone')->sole();
        $this->assertSame($clone->id, $staging->task_id);
        $this->assertSame('domains/staging.example.com/public_html', $clone->payload['root']);
        $this->assertSame('', $clone->payload['path']);
        $this->assertSame(['root' => 'domains/example.com/public_html', 'path' => '', 'php_version' => '8.2'], $clone->payload['source']);
        $this->assertSame('http://staging.example.com', $clone->payload['url']);
        $this->assertSame('budi_wp1', $clone->payload['source_database']);
        $this->assertSame('budi_wp2', $clone->payload['database']);
        $this->assertSame('budi_wp2', $clone->payload['database_user']);
        $this->assertMatchesRegularExpression('/^[A-Za-z0-9]{32}$/', $clone->payload['database_password']);
        $this->assertSame(['blog', 'shop'], $clone->payload['exclude']);

        // The subdomain and the database are set up before the copy.
        $actions = Task::query()->orderBy('id')->pluck('action')->all();
        $this->assertSame('wordpress.clone', end($actions));
        $this->assertContains('web.apply_domain', $actions);
        $this->assertContains('db.create_database', $actions);

        $this->assertNull($this->site->fresh()->task_id, 'copying only reads the site');
    }

    public function test_a_staging_copy_can_open_only_with_a_login()
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => true, 'username' => 'tester', 'password' => 'Staging-Pass-123'])
            ->assertSessionHasNoErrors();

        $directory = ProtectedDirectory::query()->sole();
        $this->assertSame('staging.example.com', $directory->domain->name);
        $this->assertSame('/', $directory->path);
        $this->assertSame(['tester'], $directory->logins()->pluck('username')->all());

        $audit = AuditLog::query()->where('action', 'wordpress.staging_created')->sole();
        $this->assertStringNotContainsString('Staging-Pass-123', (string) json_encode($audit->changes));
    }

    public function test_a_login_for_the_copy_needs_a_name_and_a_strong_enough_password()
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => true, 'username' => '', 'password' => 'short'])
            ->assertSessionHasErrors(['username', 'password']);

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_a_copy_of_a_site_in_a_subdomain_folder_gets_a_subdomain_named_after_both()
    {
        $shop = Domain::factory()->for($this->account, 'account')->subdomainOf($this->domain, 'shop')->create(['php_version' => '8.3']);
        $database = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        $site = WordpressSite::factory()->for($shop)->create(['path' => 'blog/v2', 'database_id' => $database->id]);

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $site), ['protect' => false])
            ->assertSessionHasNoErrors();

        $clone = Task::query()->where('action', 'wordpress.clone')->sole();
        $this->assertSame('domains/staging-shop-blog-v2.example.com/public_html', $clone->payload['root']);
        $this->assertSame('blog/v2', $clone->payload['path']);
        $this->assertSame('http://staging-shop-blog-v2.example.com/blog/v2', $clone->payload['url']);
        $this->assertSame('8.3', $clone->payload['php_version']);
    }

    public function test_a_copy_uses_the_domains_wildcard_certificate_and_answers_over_https()
    {
        $this->domain->forceFill([
            'ssl_status' => SslStatus::Active,
            'ssl_source' => SslSource::LetsEncrypt,
            'ssl_names' => ['example.com', '*.example.com'],
            'ssl_expires_at' => now()->addDays(60),
        ])->save();

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => false])
            ->assertSessionHasNoErrors();

        $subdomain = Domain::query()->where('name', 'staging.example.com')->sole();
        $this->assertSame(SslStatus::Active, $subdomain->ssl_status);
        $this->assertSame(SslSource::Parent, $subdomain->ssl_source);
        $this->assertSame('https://staging.example.com', Task::query()->where('action', 'wordpress.clone')->sole()->payload['url']);
    }

    public function test_a_copy_needs_room_for_a_subdomain_in_the_package()
    {
        $this->account->forceFill(['package_id' => Package::factory()->create(['subdomains' => 0])->id])->save();

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => false])
            ->assertSessionHasErrors('site');

        $this->assertDatabaseCount('tasks', 0);
        $this->assertSame(1, Domain::query()->count());
        $this->assertSame(1, WordpressSite::query()->count());
        $this->assertSame(1, Database::query()->count());
    }

    public function test_a_site_has_one_staging_copy_and_a_copy_has_none()
    {
        $staging = $this->stagingCopy();

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => false])
            ->assertSessionHasErrors(['site' => 'This site has a staging copy already.']);

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $staging), ['protect' => false])
            ->assertSessionHasErrors(['site' => 'This site is a staging copy itself.']);

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_a_site_whose_database_the_panel_does_not_know_cannot_be_copied()
    {
        $this->site->forceFill(['database_id' => null])->save();

        $this->actingAs($this->account)
            ->post(route('wordpress.staging', $this->site), ['protect' => false])
            ->assertSessionHasErrors('site');

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_pushing_backs_the_live_site_up_first_and_keeps_both_sites_busy()
    {
        $staging = $this->stagingCopy();
        WordpressSite::factory()->for($this->domain)->create(['path' => 'blog']);

        $this->actingAs($this->account)
            ->post(route('wordpress.push', $staging))
            ->assertRedirect()
            ->assertSessionHasNoErrors();

        $push = Task::query()->where('action', 'wordpress.push')->sole();
        $this->assertSame('domains/staging.example.com/public_html', $push->payload['root']);
        $this->assertSame(['root' => 'domains/example.com/public_html', 'path' => '', 'php_version' => '8.2'], $push->payload['live']);
        $this->assertSame('budi_wp2', $push->payload['database']);
        $this->assertSame('budi_wp1', $push->payload['live_database']);
        $this->assertSame(['blog'], $push->payload['exclude']);
        $this->assertMatchesRegularExpression('/^wordpress-example\.com-\d{4}-\d{2}-\d{2}-\d{6}\.tar\.gz$/', $push->payload['snapshot']['name']);
        $this->assertSame('budi', $push->payload['snapshot']['manifest']['username']);
        $this->assertTrue($push->payload['snapshot']['manifest']['files']);
        $this->assertSame(['budi_wp1'], $push->payload['snapshot']['manifest']['databases']);

        $this->assertSame($push->id, $staging->fresh()->task_id);
        $this->assertSame($push->id, $this->site->fresh()->task_id);

        $this->actingAs($this->account)
            ->post(route('wordpress.push', $staging))
            ->assertSessionHasErrors(['site' => 'Wait until the current task on this site has finished.']);
    }

    public function test_only_a_staging_copy_can_be_pushed()
    {
        $this->actingAs($this->account)
            ->post(route('wordpress.push', $this->site))
            ->assertSessionHasErrors(['site' => 'This site is not a staging copy.']);

        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_deleting_a_staging_copy_removes_its_folder_database_and_subdomain()
    {
        $staging = $this->stagingCopy();

        $this->actingAs($this->account)
            ->delete(route('wordpress.destroy', $staging), ['delete_database' => false])
            ->assertSessionHasNoErrors();

        $this->assertSame(['wordpress.delete', 'db.delete_database', 'db.delete_user', 'web.remove_domain'], Task::query()->orderBy('id')->pluck('action')->all());
        $this->assertSame('domains/staging.example.com', Task::query()->where('action', 'wordpress.delete')->sole()->payload['remove_folder']);
        $this->assertSame(DomainStatus::Deleting, $staging->domain->fresh()->status);
    }

    public function test_a_site_with_a_staging_copy_goes_after_its_copy()
    {
        $this->stagingCopy();

        $this->actingAs($this->account)
            ->delete(route('wordpress.destroy', $this->site), ['delete_database' => true])
            ->assertSessionHasErrors(['site' => 'Delete the staging copy of this site first.']);

        $this->assertDatabaseCount('tasks', 0);
    }

    /**
     * A task on the sites, finished as given, as the agent reported it.
     *
     * @param  list<WordpressSite>  $sites
     * @param  array<string, mixed>  $payload
     * @param  array<string, mixed>|null  $output
     */
    private function finish(array $sites, string $action, TaskStatus $status, array $payload = [], ?array $output = null, ?string $error = null): Task
    {
        $task = Task::create([
            'user_id' => $this->account->id,
            'action' => $action,
            'payload' => ['username' => 'budi', ...$payload],
            'status' => $status,
        ]);
        $task->forceFill(['output' => $output, 'error' => $error])->save();

        foreach ($sites as $site) {
            $site->forceFill(['task_id' => $task->id])->save();
        }

        event(new AgentTaskFinished($task));

        return $task;
    }

    public function test_a_finished_copy_is_ready_and_its_database_password_forgotten()
    {
        $staging = $this->stagingCopy();
        $staging->forceFill(['status' => WordpressSiteStatus::Installing, 'version' => null])->save();

        $task = $this->finish([$staging], 'wordpress.clone', TaskStatus::Success, ['database_password' => 'testdbpasswordxxxxxx'], ['version' => '6.7.2', 'site_url' => 'http://staging.example.com']);

        $staging->refresh();
        $this->assertSame(WordpressSiteStatus::Active, $staging->status);
        $this->assertSame('6.7.2', $staging->version);
        $this->assertNull($staging->task_id);
        $this->assertArrayNotHasKey('database_password', $task->fresh()->payload);
    }

    public function test_a_push_reports_the_live_site_and_frees_both_sites()
    {
        $staging = $this->stagingCopy();

        $this->finish([$staging, $this->site], 'wordpress.push', TaskStatus::Success, [], ['version' => '6.8.1', 'site_url' => 'https://example.com']);

        $live = $this->site->fresh();
        $this->assertSame('6.8.1', $live->version);
        $this->assertSame('https://example.com', $live->site_url);
        $this->assertNull($live->task_id);

        $staging->refresh();
        $this->assertSame('6.7.1', $staging->version, 'the copy keeps what was read of it');
        $this->assertNull($staging->task_id);
    }

    public function test_a_failed_push_names_the_snapshot_on_both_sites()
    {
        $staging = $this->stagingCopy();
        $error = 'the database could not be copied: ERROR 1114; the site as it was before is in backups/wordpress-example.com-2026-12-01-031500.tar.gz';

        $this->finish([$staging, $this->site], 'wordpress.push', TaskStatus::Failed, [], null, $error);

        $this->assertSame($error, $this->site->fresh()->error);
        $this->assertSame($error, $staging->fresh()->error);
        $this->assertSame(WordpressSiteStatus::Active, $this->site->fresh()->status);
    }
}
