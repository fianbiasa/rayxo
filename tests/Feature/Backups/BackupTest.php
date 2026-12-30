<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Enums\NodeAppStatus;
use App\Enums\PythonAppStatus;
use App\Enums\PythonAppType;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\RunAgentTask;
use App\Models\AppInstallation;
use App\Models\AuditLog;
use App\Models\Database;
use App\Models\DatabaseUser;
use App\Models\Domain;
use App\Models\MailAutoreply;
use App\Models\Mailbox;
use App\Models\MailDomain;
use App\Models\MailFilter;
use App\Models\MailSpamSetting;
use App\Models\NodeApp;
use App\Models\Package;
use App\Models\PythonApp;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use App\Services\MailRulesService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

class BackupTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        $this->travelTo('2026-11-14 10:20:30');

        $this->account = User::factory()->create(['username' => 'budi', 'package_id' => Package::factory()->create(['databases' => 5, 'email_accounts' => 5])->id]);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'tokobudi.com']);
    }

    public function test_an_account_backs_itself_up_with_the_parts_it_chooses()
    {
        $shop = Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        Database::factory()->for($this->account, 'account')->pending()->create(['name' => 'budi_new']);
        $user = DatabaseUser::factory()->for($this->account, 'account')->create(['name' => 'budi_wp', 'password_hash' => DatabaseUser::hashPassword('secret-password')]);
        $user->databases()->attach($shop);
        $mailbox = Mailbox::factory()->for(MailDomain::factory()->for($this->domain), 'mailDomain')->create(['local_part' => 'info', 'quota_mb' => 500]);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => true, 'email' => false, 'databases' => true])
            ->assertSessionHasNoErrors();

        $task = Task::query()->sole();
        $this->assertSame('backup.create', $task->action);
        $this->assertSame($this->account->id, $task->user_id);
        $this->assertSame('budi-2026-11-14-102030.tar.gz', $task->payload['name']);
        $this->assertSame([true, false, ['budi_shop']], [$task->payload['files'], $task->payload['email'], $task->payload['databases']]);
        $this->assertSame(['format' => 1, 'username' => 'budi', 'files' => true, 'email' => false, 'databases' => ['budi_shop']], array_intersect_key($task->payload['manifest'], array_flip(['format', 'username', 'files', 'email', 'databases'])));
        $this->assertSame([['name' => 'budi_wp', 'password_hash' => $user->password_hash, 'databases' => ['budi_shop']]], $task->payload['settings']['database_users']);
        $this->assertSame([['domain' => 'tokobudi.com', 'local_part' => 'info', 'password_hash' => $mailbox->password_hash, 'quota_mb' => 500, 'daily_send_limit' => null, 'suspended' => false, 'rules' => ['autoreply' => null, 'filters' => [], 'spam' => null]]], $task->payload['settings']['mailboxes']);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.created', 'actor_id' => $this->account->id]);
        $this->assertSame(21600, (new RunAgentTask($task))->timeout - 300);
    }

    public function test_an_empty_or_a_second_backup_is_refused()
    {
        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => false, 'email' => false, 'databases' => false])
            ->assertSessionHasErrors(['items' => 'Choose what the backup holds.']);

        Task::create(['user_id' => $this->account->id, 'action' => 'backup.restore', 'status' => TaskStatus::Running]);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => true])
            ->assertSessionHasErrors(['backup' => 'Wait until the backup or restore that is running is done.']);

        $this->assertSame(1, Task::query()->count());
    }

    public function test_the_page_lists_the_backups_in_the_home_newest_first()
    {
        $this->agentAnswers('fs.list', ['username' => 'budi', 'path' => 'backups'], ['entries' => [
            ['name' => 'budi-2026-11-01-010000.tar.gz', 'type' => 'file', 'size' => 1000, 'modified' => 100],
            ['name' => 'uploaded-from-elsewhere.tar.gz', 'type' => 'file', 'size' => 3000, 'modified' => 300],
            ['name' => 'notes.txt', 'type' => 'file', 'size' => 5, 'modified' => 400],
            ['name' => 'old.tar.gz', 'type' => 'directory', 'size' => 0, 'modified' => 500],
        ]]);

        $this->actingAs($this->account)
            ->get(route('backups.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->component('backups/index')
                ->where('backups', [
                    ['name' => 'uploaded-from-elsewhere.tar.gz', 'size' => 3000, 'modified' => 300],
                    ['name' => 'budi-2026-11-01-010000.tar.gz', 'size' => 1000, 'modified' => 100],
                ])
                ->where('busy', false)
                ->missing('inspected'));
    }

    public function test_restoring_brings_back_missing_databases_their_users_and_mailboxes_first()
    {
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        $mailDomain = MailDomain::factory()->for($this->domain)->create();
        Mailbox::factory()->for($mailDomain, 'mailDomain')->create(['local_part' => 'info']);
        $oldHash = DatabaseUser::hashPassword('old-db-password');
        $mailHash = Mailbox::hashPassword('old-mail-password');

        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta(['budi_shop', 'budi_old'], [
            'database_users' => [['name' => 'budi_olduser', 'password_hash' => $oldHash, 'databases' => ['budi_old', 'budi_shop']]],
            'mailboxes' => [
                ['domain' => 'tokobudi.com', 'local_part' => 'info', 'password_hash' => $mailHash, 'quota_mb' => null],
                ['domain' => 'tokobudi.com', 'local_part' => 'sales', 'password_hash' => $mailHash, 'quota_mb' => 200],
                ['domain' => 'gone.example', 'local_part' => 'x', 'password_hash' => $mailHash, 'quota_mb' => null],
            ],
        ]));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => true, 'email' => true, 'databases' => ['budi_old', 'budi_shop']])
            ->assertSessionHasNoErrors()
            ->assertRedirect(route('backups.index'));

        $actions = Task::query()->orderBy('id')->pluck('action')->all();
        $this->assertSame('db.create_database', $actions[0]);
        $this->assertContains('db.apply_user', $actions);
        $this->assertSame('backup.restore', end($actions));
        $this->assertSame([
            'username' => 'budi', 'name' => 'b.tar.gz', 'files' => true, 'email' => true, 'databases' => ['budi_old', 'budi_shop'],
            'default_pages' => [['domain' => 'tokobudi.com', 'folder' => 'domains/tokobudi.com/public_html']],
        ], Task::query()->latest('id')->first()->payload);

        $this->assertSame($oldHash, DatabaseUser::query()->where('name', 'budi_olduser')->sole()->password_hash);
        $this->assertSame(['budi_old', 'budi_shop'], DatabaseUser::query()->where('name', 'budi_olduser')->sole()->databases()->orderBy('name')->pluck('name')->all());
        $this->assertSame($mailHash, Mailbox::query()->where('local_part', 'sales')->sole()->password_hash);
        $this->assertSame(200, Mailbox::query()->where('local_part', 'sales')->sole()->quota_mb);
        $this->assertSame(2, Mailbox::query()->count());
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.restored']);
    }

    public function test_a_mailbox_made_again_gets_back_the_rules_it_had()
    {
        $mailDomain = MailDomain::factory()->for($this->domain)->create();
        $mailbox = Mailbox::factory()->for($mailDomain, 'mailDomain')->create(['local_part' => 'info']);
        MailAutoreply::query()->forceCreate(['mailbox_id' => $mailbox->id, 'enabled' => true, 'subject' => 'Away', 'body' => "Back on Monday.\nBudi", 'starts_on' => '2026-11-01', 'ends_on' => null, 'interval_days' => 3]);
        MailFilter::query()->forceCreate(['mailbox_id' => $mailbox->id, 'field' => 'subject', 'operator' => 'contains', 'value' => 'invoice', 'action' => 'move', 'target' => 'Invoices']);
        MailFilter::query()->forceCreate(['mailbox_id' => $mailbox->id, 'field' => 'from', 'operator' => 'is', 'value' => 'spam@example.net', 'action' => 'discard', 'target' => null]);
        MailSpamSetting::query()->forceCreate(['mailbox_id' => $mailbox->id, 'threshold' => 8, 'action' => 'junk', 'whitelist' => ['@example.org'], 'blacklist' => []]);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => false, 'email' => true, 'databases' => false])
            ->assertSessionHasNoErrors();

        $settings = Task::query()->where('action', 'backup.create')->sole()->payload['settings'];
        Task::query()->update(['status' => TaskStatus::Success]);
        app(MailRulesService::class)->apply($mailbox, null);
        $before = Task::query()->where('action', 'mail.sieve_apply')->sole();
        $withoutIds = fn (string $script): string => (string) preg_replace('/^# Filter \d+$/m', '# Filter', $script);
        $script = $withoutIds($before->payload['script']);
        $before->delete();
        $this->assertStringContainsString('invoice', $script);
        $this->assertStringContainsString('Back on Monday.', $script);
        $mailbox->delete();
        $this->assertSame([0, 0, 0], [MailAutoreply::query()->count(), MailFilter::query()->count(), MailSpamSetting::query()->count()]);

        // What is not valid any more never reaches the mailbox's script.
        $settings['mailboxes'][0]['rules']['filters'][] = ['field' => 'subject', 'operator' => 'contains', 'value' => "x\"; discard; #\n", 'action' => 'discard', 'target' => null];
        $settings['mailboxes'][] = ['domain' => 'tokobudi.com', 'local_part' => 'sales', 'password_hash' => $settings['mailboxes'][0]['password_hash'], 'quota_mb' => null, 'rules' => ['autoreply' => 'x', 'filters' => ['x', ['action' => []]], 'spam' => ['threshold' => 999]]];
        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta([], $settings));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => false, 'email' => true, 'databases' => []])
            ->assertSessionHasNoErrors();

        $restored = Mailbox::query()->where('local_part', 'info')->sole();
        $this->assertSame(['invoice', 'spam@example.net'], $restored->filters()->orderBy('id')->pluck('value')->all());
        // The script is the one it had, written before the emails come back.
        $applied = Task::query()->where('action', 'mail.sieve_apply')->sole()->payload;
        $this->assertSame(['budi', 'tokobudi.com', 'info'], [$applied['username'], $applied['domain'], $applied['local_part']]);
        $this->assertSame($script, $withoutIds($applied['script']));
        $this->assertSame('backup.restore', Task::query()->latest('id')->first()->action);
        $this->assertSame(1, MailAutoreply::query()->count());
        $this->assertTrue(Mailbox::query()->where('local_part', 'sales')->exists());
    }

    public function test_the_rules_of_a_mailbox_that_still_exists_stay_as_they_are()
    {
        $mailDomain = MailDomain::factory()->for($this->domain)->create();
        $mailbox = Mailbox::factory()->for($mailDomain, 'mailDomain')->create(['local_part' => 'info']);
        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta([], [
            'mailboxes' => [['domain' => 'tokobudi.com', 'local_part' => 'info', 'password_hash' => $mailbox->password_hash, 'quota_mb' => null, 'rules' => [
                'autoreply' => null,
                'filters' => [['field' => 'from', 'operator' => 'contains', 'value' => '@', 'action' => 'forward', 'target' => 'old@example.net']],
                'spam' => null,
            ]]],
        ]));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => false, 'email' => true, 'databases' => []])
            ->assertSessionHasNoErrors();

        $this->assertSame(0, $mailbox->filters()->count());
        $this->assertSame(['backup.restore'], Task::query()->pluck('action')->all());
    }

    public function test_a_backup_holds_each_node_app_and_the_folder_a_subdomain_is_served_from()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create(['document_root' => 'domains/tokobudi.com/blog']);
        $this->nodeApp($this->domain, '.output/server/index.mjs', ['APP_KEY' => 'secret', 'DATABASE_URL' => 'mysql://u:p@127.0.0.1/db']);
        $this->nodeApp($blog, 'server.mjs', null);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => true, 'email' => false, 'databases' => false])
            ->assertSessionHasNoErrors();

        $settings = Task::query()->sole()->payload['settings'];
        $this->assertSame([
            ['domain' => 'tokobudi.com', 'entry' => '.output/server/index.mjs', 'env' => [
                ['name' => 'APP_KEY', 'value' => 'secret'],
                ['name' => 'DATABASE_URL', 'value' => 'mysql://u:p@127.0.0.1/db'],
            ]],
            ['domain' => 'blog.tokobudi.com', 'entry' => 'server.mjs', 'env' => []],
        ], $settings['node_apps']);
        $this->assertSame(
            ['tokobudi.com' => null, 'blog.tokobudi.com' => 'domains/tokobudi.com/blog'],
            collect($settings['domains'])->pluck('document_root', 'name')->all(),
        );
    }

    public function test_restoring_files_brings_back_a_node_app_turned_off_since_once_its_files_are_back()
    {
        $second = Domain::factory()->for($this->account, 'account')->create(['name' => 'second.com']);
        $running = $this->nodeApp($second, 'current.mjs', null);
        $third = Domain::factory()->for($this->account, 'account')->create(['name' => 'third.com']);
        $this->pythonApp($third, PythonAppType::Wsgi, 'app:app', null);
        $blog = Domain::factory()->for($this->account, 'account')->create(['name' => 'blog.com']);
        WordpressSite::factory()->for($blog)->create();
        $shop = Domain::factory()->for($this->account, 'account')->create(['name' => 'shop.com']);
        AppInstallation::factory()->for($shop)->create();

        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta([], [
            'node_apps' => [
                ['domain' => 'tokobudi.com', 'entry' => 'index.mjs', 'env' => [['name' => 'APP_KEY', 'value' => 'secret']]],
                // The app the domain runs now stays as it is.
                ['domain' => 'second.com', 'entry' => 'old.mjs', 'env' => []],
                // A domain that runs a Python app, has a WordPress site or
                // serves another app now keeps it.
                ['domain' => 'third.com', 'entry' => 'index.mjs', 'env' => []],
                ['domain' => 'blog.com', 'entry' => 'index.mjs', 'env' => []],
                ['domain' => 'shop.com', 'entry' => 'index.mjs', 'env' => []],
                // Gone, or not what the panel would accept: left out.
                ['domain' => 'gone.example', 'entry' => 'index.mjs', 'env' => []],
                ['domain' => 'tokobudi.com', 'entry' => '../../etc/passwd', 'env' => []],
            ],
        ]));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => true, 'email' => false, 'databases' => []])
            ->assertSessionHasNoErrors();

        // The app is back but off: started before its files, it would fail.
        $app = $this->domain->nodeApp()->sole();
        $this->assertSame([false, NodeAppStatus::Restoring, 'index.mjs', ['APP_KEY' => 'secret']], [$app->enabled, $app->status, $app->entry, $app->env]);
        $this->assertSame([true, 'current.mjs'], [$running->fresh()->enabled, $running->fresh()->entry]);
        $this->assertSame([null, null, null], [$third->nodeApp()->first(), $blog->nodeApp()->first(), $shop->nodeApp()->first()]);
        $this->assertSame(2, NodeApp::query()->count());
        $this->assertSame(['backup.restore'], Task::query()->pluck('action')->all());

        $restore = Task::query()->sole();
        $restore->markSucceeded([]);
        event(new AgentTaskFinished($restore));

        $app->refresh();
        $this->assertSame([true, NodeAppStatus::Pending], [$app->enabled, $app->status]);
        $this->assertSame(
            ['username' => 'budi', 'domain' => 'tokobudi.com', 'entry' => 'index.mjs', 'env' => ['APP_KEY' => 'secret']],
            Task::query()->where('action', 'nodeapp.provision')->sole()->payload,
        );
        $this->assertTrue(Task::query()->where('action', 'web.apply_domain')->sole()->payload['node_app']);
    }

    public function test_a_restore_of_the_files_names_the_websites_whose_default_page_may_go()
    {
        Domain::factory()->subdomainOf($this->domain)->create(['document_root' => 'domains/tokobudi.com/blog']);
        Domain::factory()->pointerOf($this->domain)->create(['name' => 'toko-budi.com']);
        Domain::factory()->for($this->account, 'account')->deleting()->create(['name' => 'gone.com']);
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta(['budi_shop'], []));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => true, 'email' => false, 'databases' => []])
            ->assertSessionHasNoErrors();

        // The agent deletes a website's default page where the files bring
        // its own index.php or index.htm; a pointer has no folder of its own.
        $this->assertSame([
            ['domain' => 'tokobudi.com', 'folder' => 'domains/tokobudi.com/public_html'],
            ['domain' => 'blog.tokobudi.com', 'folder' => 'domains/tokobudi.com/blog'],
        ], Task::query()->where('action', 'backup.restore')->sole()->payload['default_pages']);

        // Without the files, no website comes back.
        Task::query()->delete();

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => false, 'email' => false, 'databases' => ['budi_shop']])
            ->assertSessionHasNoErrors();

        $this->assertArrayNotHasKey('default_pages', Task::query()->where('action', 'backup.restore')->sole()->payload);
    }

    public function test_restoring_without_files_brings_back_no_node_app()
    {
        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta(['budi_shop'], [
            'node_apps' => [['domain' => 'tokobudi.com', 'entry' => 'index.mjs', 'env' => []]],
        ]));
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => false, 'email' => false, 'databases' => ['budi_shop']])
            ->assertSessionHasNoErrors();

        $this->assertSame(0, NodeApp::query()->count());
    }

    public function test_a_backup_holds_each_python_app()
    {
        $blog = Domain::factory()->subdomainOf($this->domain)->create(['document_root' => 'domains/tokobudi.com/blog']);
        $this->pythonApp($this->domain, PythonAppType::Asgi, 'main:app', ['SECRET_KEY' => 'secret']);
        $this->pythonApp($blog, PythonAppType::Wsgi, 'app:app', null);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => true, 'email' => false, 'databases' => false])
            ->assertSessionHasNoErrors();

        $this->assertSame([
            ['domain' => 'tokobudi.com', 'type' => 'asgi', 'module' => 'main:app', 'env' => [['name' => 'SECRET_KEY', 'value' => 'secret']]],
            ['domain' => 'blog.tokobudi.com', 'type' => 'wsgi', 'module' => 'app:app', 'env' => []],
        ], Task::query()->sole()->payload['settings']['python_apps']);
    }

    public function test_restoring_files_brings_back_a_python_app_and_sets_it_up_once_its_files_are_back()
    {
        $second = Domain::factory()->for($this->account, 'account')->create(['name' => 'second.com']);
        $running = $this->pythonApp($second, PythonAppType::Wsgi, 'current:app', null);
        $third = Domain::factory()->for($this->account, 'account')->create(['name' => 'third.com']);
        $this->nodeApp($third, 'index.mjs', null);
        $blog = Domain::factory()->for($this->account, 'account')->create(['name' => 'blog.com']);
        WordpressSite::factory()->for($blog)->create();
        $shop = Domain::factory()->for($this->account, 'account')->create(['name' => 'shop.com']);
        AppInstallation::factory()->for($shop)->create();

        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta([], [
            'python_apps' => [
                ['domain' => 'tokobudi.com', 'type' => 'asgi', 'module' => 'main:app', 'env' => [['name' => 'SECRET_KEY', 'value' => 'secret']]],
                // The app the domain runs now stays as it is.
                ['domain' => 'second.com', 'type' => 'wsgi', 'module' => 'old:app', 'env' => []],
                // A domain that runs a Node.js app, has a WordPress site or
                // serves another app now keeps it.
                ['domain' => 'third.com', 'type' => 'wsgi', 'module' => 'app:app', 'env' => []],
                ['domain' => 'blog.com', 'type' => 'wsgi', 'module' => 'app:app', 'env' => []],
                ['domain' => 'shop.com', 'type' => 'wsgi', 'module' => 'app:app', 'env' => []],
                // Gone, or not what the panel would accept: left out.
                ['domain' => 'gone.example', 'type' => 'wsgi', 'module' => 'app:app', 'env' => []],
                ['domain' => 'tokobudi.com', 'type' => 'wsgi', 'module' => 'app:app --reload', 'env' => []],
            ],
        ]));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => true, 'email' => false, 'databases' => []])
            ->assertSessionHasNoErrors();

        // The app is back but off: set up before its files, it would fail.
        $app = $this->domain->pythonApp()->sole();
        $this->assertSame([false, PythonAppStatus::Restoring, PythonAppType::Asgi, 'main:app', ['SECRET_KEY' => 'secret']], [$app->enabled, $app->status, $app->type, $app->module, $app->env]);
        $this->assertSame('current:app', $running->fresh()->module);
        $this->assertSame([null, null, null], [$third->pythonApp()->first(), $blog->pythonApp()->first(), $shop->pythonApp()->first()]);
        $this->assertSame(2, PythonApp::query()->count());
        $this->assertSame(['backup.restore'], Task::query()->pluck('action')->all());

        $restore = Task::query()->sole();
        $restore->markSucceeded([]);
        event(new AgentTaskFinished($restore));

        // Set up and started as when it is turned on; its domain follows once
        // it answers.
        $this->assertSame([false, PythonAppStatus::Preparing], [$app->fresh()->enabled, $app->fresh()->status]);
        $this->assertSame(
            ['username' => 'budi', 'domain' => 'tokobudi.com', 'type' => 'asgi'],
            Task::query()->where('action', 'pyapp.venv')->sole()->payload,
        );
    }

    public function test_a_backup_of_another_account_or_a_database_it_does_not_hold_is_not_restored()
    {
        $this->mock(AgentClient::class, function (MockInterface $mock) {
            $mock->shouldReceive('call')->with('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'])
                ->andReturn(['manifest' => json_encode(['format' => 1, 'username' => 'sari', 'files' => true]), 'settings' => '{}']);
            $mock->shouldReceive('call')->with('backup.inspect', ['username' => 'budi', 'name' => 'c.tar.gz'])
                ->andReturn($this->meta(['budi_shop'], []));
        });

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => true])
            ->assertSessionHasErrors(['backup' => 'This backup belongs to another account.']);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'c.tar.gz'), ['databases' => ['budi_other']])
            ->assertSessionHasErrors(['databases' => 'The backup does not hold database budi_other.']);

        $this->assertSame(0, Task::query()->count());
    }

    public function test_a_damaged_password_in_the_backup_restores_nothing()
    {
        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta(['budi_old'], [
            'database_users' => [['name' => 'budi_x', 'password_hash' => "*' OR 1=1", 'databases' => ['budi_old']]],
        ]));

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['databases' => ['budi_old']])
            ->assertSessionHasErrors(['backup' => 'The password of database user budi_x in the backup is damaged.']);

        $this->assertSame(0, Task::query()->count());
        $this->assertDatabaseMissing('databases', ['name' => 'budi_old']);
    }

    public function test_the_restore_dialog_reads_what_a_backup_holds()
    {
        $this->agentAnswers('backup.inspect', ['username' => 'budi', 'name' => 'b.tar.gz'], $this->meta(['budi_shop'], [
            'mailboxes' => [['domain' => 'tokobudi.com', 'local_part' => 'info', 'password_hash' => 'x', 'quota_mb' => null]],
        ]), allowList: true);

        $this->actingAs($this->account)
            ->get(route('backups.index', ['restore' => 'b.tar.gz']))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('inspected', fn (Assert $reload) => $reload
                ->where('inspected.files', true)
                ->where('inspected.databases', ['budi_shop'])
                ->where('inspected.mailboxes', ['info@tokobudi.com'])
                ->missing('inspected.settings')));
    }

    public function test_a_backup_is_deleted_for_good()
    {
        $this->agentAnswers('backup.delete', ['username' => 'budi', 'name' => 'old.tar.gz'], []);

        $this->actingAs($this->account)
            ->delete(route('backups.destroy', 'old.tar.gz'))
            ->assertSessionHasNoErrors();

        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.deleted']);
    }

    public function test_only_hosting_accounts_have_backups_here()
    {
        foreach ([User::factory()->admin()->create(), User::factory()->reseller()->create()] as $other) {
            $this->actingAs($other)->get(route('backups.index'))->assertForbidden();
        }
    }

    /**
     * @param  array<string, string>|null  $env
     */
    private function nodeApp(Domain $domain, string $entry, ?array $env): NodeApp
    {
        $app = new NodeApp;
        $app->domain()->associate($domain);
        $app->forceFill(['entry' => $entry, 'env' => $env, 'enabled' => true, 'status' => NodeAppStatus::Active])->save();

        return $app;
    }

    /**
     * @param  array<string, string>|null  $env
     */
    private function pythonApp(Domain $domain, PythonAppType $type, string $module, ?array $env): PythonApp
    {
        $app = new PythonApp;
        $app->domain()->associate($domain);
        $app->forceFill(['type' => $type, 'module' => $module, 'env' => $env, 'enabled' => true, 'status' => PythonAppStatus::Active])->save();

        return $app;
    }

    /**
     * @param  list<string>  $databases
     * @param  array<string, mixed>  $settings
     * @return array{manifest: string, settings: string}
     */
    private function meta(array $databases, array $settings): array
    {
        return [
            'manifest' => (string) json_encode(['format' => 1, 'username' => 'budi', 'created_at' => '2026-11-13T01:00:00+00:00', 'files' => true, 'email' => true, 'databases' => $databases]),
            'settings' => (string) json_encode(['format' => 1, ...$settings]),
        ];
    }

    /**
     * @param  array<string, mixed>  $params
     * @param  array<string, mixed>  $answer
     */
    private function agentAnswers(string $method, array $params, array $answer, bool $allowList = false): void
    {
        $this->mock(AgentClient::class, function (MockInterface $mock) use ($method, $params, $answer, $allowList) {
            $mock->shouldReceive('call')->with($method, $params)->andReturn($answer);

            if ($allowList) {
                $mock->shouldReceive('call')->with('fs.list', ['username' => 'budi', 'path' => 'backups'])->andReturn(['entries' => []]);
            }
        });
    }
}
