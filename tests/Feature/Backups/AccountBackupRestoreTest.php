<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Enums\AccountStatus;
use App\Enums\DomainType;
use App\Enums\NodeAppStatus;
use App\Enums\PythonAppStatus;
use App\Enums\ServerBackupStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\CreateServerBackup;
use App\Jobs\DeliverAlert;
use App\Jobs\RunAgentTask;
use App\Models\AccountRestore;
use App\Models\AuditLog;
use App\Models\Database;
use App\Models\Domain;
use App\Models\NodeApp;
use App\Models\NotificationChannel;
use App\Models\Package;
use App\Models\PostgresDatabase;
use App\Models\PostgresUser;
use App\Models\PythonApp;
use App\Models\ServerBackup;
use App\Models\Setting;
use App\Models\Task;
use App\Models\User;
use App\Services\ServerBackupService;
use App\Services\ServerSettingsService;
use App\Support\DnssecKey;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

/**
 * Backups of single accounts made by hand, what a reseller sees of the
 * backups, and deleted accounts made again from a backup.
 */
class AccountBackupRestoreTest extends TestCase
{
    use RefreshDatabase;

    private User $admin;

    private User $reseller;

    /**
     * @var list<array{0: string, 1: array<string, mixed>}>
     */
    private array $agentCalls = [];

    /**
     * @var array<string, mixed>
     */
    private array $answers = [];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        $this->travelTo('2026-11-14 10:00:00');

        $this->admin = User::factory()->admin()->create();
        $this->reseller = User::factory()->reseller()->create(['username' => 'jual']);
        $this->answers = ['php.versions' => ['versions' => ['8.2', '8.4']]];

        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params = []): array {
                $this->agentCalls[] = [$method, $params];

                return $this->answers[$method] ?? [];
            });
        });
    }

    public function test_an_account_is_backed_up_by_hand_on_the_backups_queue()
    {
        $account = User::factory()->for($this->reseller, 'owner')->create(['username' => 'budi']);

        $this->actingAs($this->reseller)
            ->post(route('reseller.backups.store'), ['username' => 'budi'])
            ->assertSessionHasNoErrors();

        $backup = ServerBackup::query()->sole();
        $this->assertSame(['budi-2026-11-14-100000-manual.tar.gz', ServerBackupStatus::Queued, $account->id, $this->reseller->id, null], [$backup->name, $backup->status, $backup->user_id, $backup->owner_id, $backup->backup_run_id]);
        Queue::assertPushedOn(ServerBackupService::QUEUE, CreateServerBackup::class, fn (CreateServerBackup $job) => $job->withDatabases);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.server_created', 'actor_id' => $this->reseller->id]);

        $this->actingAs($this->reseller)
            ->post(route('reseller.backups.store'), ['username' => 'budi'])
            ->assertSessionHasErrors(['username' => 'A backup of budi is already being made.']);
    }

    public function test_a_reseller_only_backs_up_its_own_accounts()
    {
        User::factory()->create(['username' => 'other']);
        User::factory()->for($this->reseller, 'owner')->create(['username' => 'gone', 'status' => AccountStatus::Deleting]);

        foreach (['other', 'gone', 'jual'] as $username) {
            $this->actingAs($this->reseller)
                ->post(route('reseller.backups.store'), ['username' => $username])
                ->assertSessionHasErrors(['username' => 'Choose one of your hosting accounts.']);
        }

        $this->assertSame(0, ServerBackup::query()->count());
    }

    public function test_an_account_keeps_its_newest_backups_made_by_hand()
    {
        $account = User::factory()->create(['username' => 'budi']);
        $older = ServerBackup::factory()->for($account, 'account')->count(3)->create(['backup_run_id' => null]);
        $automatic = ServerBackup::factory()->for($account, 'account')->create();
        $backup = ServerBackup::factory()->for($account, 'account')->create(['backup_run_id' => null, 'status' => ServerBackupStatus::Queued]);
        $this->answers['backup.server_create'] = ['name' => $backup->name, 'size' => 100];

        app(ServerBackupService::class)->create($backup, true);

        $this->assertSame([['names' => [$older[0]->name]]], collect($this->agentCalls)->where(0, 'backup.server_delete')->pluck(1)->values()->all());
        $this->assertModelMissing($older[0]);

        foreach ([$older[1], $older[2], $automatic, $backup] as $kept) {
            $this->assertModelExists($kept);
        }
    }

    public function test_a_reseller_sees_and_uses_only_the_backups_of_its_accounts()
    {
        $mine = ServerBackup::factory()->for(User::factory()->for($this->reseller, 'owner')->create(), 'account')->create();
        $deleted = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->reseller->id, 'username' => 'lama', 'backup_run_id' => null]);
        ServerBackup::factory()->create();

        $this->actingAs($this->reseller)
            ->get(route('reseller.backups.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->component('reseller/backups/index')
                ->where('scope', 'reseller')
                ->has('backups.data', 2)
                ->where('backups.data.0.id', $deleted->id)
                ->where('backups.data.0.can_delete', true)
                ->where('backups.data.1.id', $mine->id)
                ->where('backups.data.1.can_delete', false)
                ->missing('schedule')
                ->missing('space'));

        // The administrator's automatic backups stay.
        $this->actingAs($this->reseller)
            ->delete(route('reseller.backups.destroy', $mine))
            ->assertForbidden();

        $this->actingAs($this->reseller)->delete(route('reseller.backups.destroy', $deleted))->assertSessionHasNoErrors();
        $this->assertModelMissing($deleted);
        $this->assertModelExists($mine);
    }

    public function test_the_zones_of_an_account_made_again_are_signed_with_the_keys_of_its_backup()
    {
        $key = DnssecKey::generate()->private();
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => null, 'username' => 'lama', 'size_bytes' => 5000]);
        $this->answers['backup.server_inspect'] = $this->meta([
            ...$this->settings(Hash::make('Old-Password-123')),
            'dnssec' => [
                ['name' => 'lama.example', 'key' => $key, 'enabled' => true],
                ['name' => 'www-lama.example', 'key' => $key, 'enabled' => false],
                ['name' => 'shop.example', 'key' => 'no key', 'enabled' => true],
                ['name' => 'elsewhere.example', 'key' => $key, 'enabled' => true],
                'nonsense',
            ],
        ]);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $zones = User::query()->where('username', 'lama')->sole()->dnsZones()->get()->keyBy('name');
        $this->assertSame([true, $key], [$zones['lama.example']->dnssec_enabled, $zones['lama.example']->dnssec_key]);
        $this->assertSame([false, $key], [$zones['www-lama.example']->dnssec_enabled, $zones['www-lama.example']->dnssec_key]);
        $this->assertSame([false, null], [$zones['shop.example']->dnssec_enabled, $zones['shop.example']->dnssec_key]);
        $this->assertContains('DNSSEC of shop.example: The key in the backup is not valid.', AccountRestore::query()->sole()->skipped);

        $created = Task::query()->where('action', 'account.create')->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        $sent = Task::query()->where('action', 'dns.sync_zone')->get()->mapWithKeys(fn (Task $task): array => [$task->payload['zone'] => $task->payload['dnssec_key'] ?? null]);
        $this->assertSame($key, $sent['lama.example']);
        $this->assertNull($sent['shop.example']);
        $this->assertNull($sent['www-lama.example']);
    }

    public function test_a_deleted_account_is_made_again_with_its_websites_then_the_rest_once_it_exists()
    {
        $package = Package::factory()->for($this->reseller, 'owner')->create(['name' => 'Bisnis']);
        Domain::factory()->create(['name' => 'taken.example']);
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->reseller->id, 'username' => 'lama', 'size_bytes' => 5000]);
        $this->answers['backup.server_inspect'] = $this->meta($this->settings(Hash::make('Old-Password-123')));

        $this->actingAs($this->admin)
            ->get(route('admin.backups.index', ['restore' => $backup->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('inspected', fn (Assert $reload) => $reload
                ->where('inspected.account.email', 'lama@example.com')
                ->where('inspected.account.has_password', true)
                ->where('inspected.account.owner', 'jual')
                ->where('inspected.account.package_id', $package->id)
                ->missing('inspected.settings')));

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup), ['package_id' => $package->id])
            ->assertSessionHasNoErrors();

        $account = User::query()->where('username', 'lama')->sole();
        $this->assertSame([AccountStatus::Pending, $this->reseller->id, $package->id, 'Pak Lama', 'lama@example.com'], [$account->status, $account->owner_id, $account->package_id, $account->name, $account->email]);
        $this->assertTrue(Hash::check('Old-Password-123', $account->password));

        $domains = $account->domains()->orderBy('name')->get();
        $this->assertSame(['blog.lama.example', 'lama.example', 'shop.example', 'www-lama.example'], $domains->pluck('name')->all());
        $this->assertSame([DomainType::Subdomain, DomainType::Domain, DomainType::Domain, DomainType::Pointer], $domains->pluck('type')->all());
        $this->assertTrue($domains->firstWhere('name', 'lama.example')->is_primary);
        $this->assertSame('8.2', $domains->firstWhere('name', 'shop.example')->php_version);

        $restore = AccountRestore::query()->sole();
        $this->assertSame(AccountRestore::STATUS_WAITING, $restore->status);
        $this->assertCount(3, $restore->skipped);
        $this->assertStringStartsWith('taken.example: ', $restore->skipped[0]);
        $this->assertStringStartsWith('FTP accounts, SSH keys, redirects, protected folders and other web settings: the backup was made before backups held them', $restore->skipped[1]);
        $this->assertStringStartsWith('DNS records: the backup was made before backups held them', $restore->skipped[2]);
        $this->assertSame(['account.create'], Task::query()->pluck('action')->all());
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.account_restored', 'actor_id' => $this->admin->id]);

        // Once the account exists on the server, the rest comes back.
        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        $this->assertSame(AccountStatus::Active, $account->fresh()->status);
        $this->assertSame(AccountRestore::STATUS_RESTORING, $restore->fresh()->status);
        $this->assertTrue(Database::query()->where('user_id', $account->id)->where('name', 'lama_shop')->exists());
        $this->assertSame(['lama_wp'], $account->databaseUsers()->pluck('name')->all());
        $this->assertSame(['info'], $account->domains()->where('name', 'lama.example')->sole()->mailDomain->mailboxes()->pluck('local_part')->all());
        $this->assertSame(1, $account->cronJobs()->where('enabled', false)->count());
        $this->assertSame(['billing', 'sales'], $account->domains()->where('name', 'lama.example')->sole()->mailDomain->forwarders()->orderBy('local_part')->pluck('local_part')->all());
        $this->assertSame('owner@example.net,boss@example.net', $account->domains()->where('name', 'lama.example')->sole()->mailDomain->forwarders()->where('local_part', 'billing')->value('destinations'));
        $this->assertStringStartsWith('broken@lama.example: ', $restore->fresh()->skipped[3]);

        $restoreTask = Task::query()->where('action', 'backup.server_restore')->sole();
        $this->assertSame(['username' => 'lama', 'name' => $backup->name, 'files' => true, 'email' => true, 'databases' => ['lama_shop']], $restoreTask->payload);
    }

    public function test_a_deleted_account_gets_its_postgres_databases_and_roles_back_and_says_which_came_back_empty()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama', 'size_bytes' => 5000]);
        $settings = $this->settings(Hash::make('Old-Password-123'));
        $settings['postgres_databases'] = ['lama_app', 'lama_logs'];
        $password = PostgresUser::newPassword();
        $settings['postgres_users'] = [['name' => 'lama_approle', 'password' => $password, 'databases' => ['lama_app']]];
        $this->answers['backup.server_inspect'] = $this->meta($settings, postgresDatabases: ['lama_app', 'lama_logs']);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $account = User::query()->where('username', 'lama')->sole();
        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        $this->assertSame(['lama_app', 'lama_logs'], PostgresDatabase::query()->where('user_id', $account->id)->orderBy('name')->pluck('name')->all());
        $role = PostgresUser::query()->where('user_id', $account->id)->sole();
        $this->assertSame('lama_approle', $role->name);
        $this->assertSame($password, $role->password);
        $this->assertSame(['lama_app'], $role->databases()->pluck('name')->all());

        // lama_logs had no role to load its dump as: it is made, empty.
        $restoreTask = Task::query()->where('action', 'backup.server_restore')->sole();
        $this->assertSame([['lama_app'], [['name' => 'lama_approle', 'password' => $password]]], [$restoreTask->payload['postgres_databases'], $restoreTask->payload['postgres_owners']]);
        $this->assertContains('lama_logs: The PostgreSQL database came back empty: it had no role to restore its data with.', AccountRestore::query()->sole()->skipped);
    }

    public function test_the_other_backups_of_a_deleted_account_belong_to_it_again_once_it_is_made_again()
    {
        $mine = ['user_id' => null, 'owner_id' => $this->reseller->id, 'username' => 'lama'];
        $older = ServerBackup::factory()->create($mine);
        $backup = ServerBackup::factory()->create($mine);
        $otherOwner = ServerBackup::factory()->create(['owner_id' => $this->admin->id] + $mine);
        $otherAccount = ServerBackup::factory()->create(['username' => 'baru'] + $mine);
        $this->answers['backup.server_inspect'] = $this->meta($this->settings(Hash::make('Old-Password-123')));

        $this->actingAs($this->reseller)
            ->post(route('reseller.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $account = User::query()->where('username', 'lama')->sole();
        $this->assertSame([$account->id, $account->id, null, null], array_map(fn (ServerBackup $backup): ?int => $backup->fresh()->user_id, [$older, $backup, $otherOwner, $otherAccount]));

        // Now the older one is restored into the account.
        $account->forceFill(['status' => AccountStatus::Active])->save();
        $this->answers['backup.server_inspect'] = $this->meta(['database_users' => [], 'mailboxes' => []] + $this->settings(null));

        $this->actingAs($this->reseller)
            ->post(route('reseller.backups.restore', $older), ['files' => true, 'email' => false])
            ->assertSessionHasNoErrors();

        $this->assertSame($older->name, Task::query()->where('action', 'backup.server_restore')->sole()->payload['name']);
    }

    public function test_a_deleted_account_gets_all_its_databases_back_also_over_the_limit_of_its_package()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama']);
        $settings = $this->settings(Hash::make('Old-Password-123'));
        $settings['postgres_users'] = [['name' => 'lama_approle', 'password' => PostgresUser::newPassword(), 'databases' => ['lama_app', 'lama_logs']]];
        $this->answers['backup.server_inspect'] = $this->meta($settings, postgresDatabases: ['lama_app', 'lama_logs']);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup), ['package_id' => Package::factory()->create(['databases' => 0, 'domains' => 10, 'email_accounts' => 10])->id])
            ->assertSessionHasNoErrors();

        $account = User::query()->where('username', 'lama')->sole();
        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        $this->assertSame([AccountRestore::STATUS_RESTORING, null], [AccountRestore::query()->sole()->status, AccountRestore::query()->sole()->error]);
        $restored = Task::query()->where('action', 'backup.server_restore')->sole()->payload;
        $this->assertSame([['lama_shop'], ['lama_app', 'lama_logs']], [$restored['databases'], $restored['postgres_databases']]);
        $this->assertSame([1, 2], [$account->databases()->count(), $account->postgresDatabases()->count()]);
    }

    public function test_a_deleted_account_gets_its_node_apps_back_once_its_files_are_restored()
    {
        // Another account took this domain meanwhile, so its app cannot come back.
        Domain::factory()->create(['name' => 'taken.example']);
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama', 'size_bytes' => 5000]);
        $settings = $this->settings(Hash::make('Old-Password-123'));
        $settings['domains'][4]['document_root'] = 'domains/lama.example/blog';
        $settings['node_apps'] = [
            ['domain' => 'lama.example', 'entry' => '.output/server/index.mjs', 'env' => [['name' => 'NUXT_SECRET', 'value' => 'secret']]],
            ['domain' => 'blog.lama.example', 'entry' => 'server.mjs', 'env' => []],
            ['domain' => 'taken.example', 'entry' => 'index.mjs', 'env' => []],
        ];
        $this->answers['backup.server_inspect'] = $this->meta($settings);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $account = User::query()->where('username', 'lama')->sole();
        $blog = $account->domains()->where('name', 'blog.lama.example')->sole();
        $this->assertSame('domains/lama.example/blog', $blog->document_root);

        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        // The subdomain is set up in its own folder from the start.
        $this->assertSame('domains/lama.example/blog', Task::query()->where('action', 'web.apply_domain')->get()->firstWhere('payload.domain', 'blog.lama.example')->payload['root']);

        // The apps are back but wait for their files; the one whose domain did
        // not come back is reported.
        $apps = NodeApp::query()->with('domain')->get()->keyBy('domain.name');
        $this->assertSame(['blog.lama.example', 'lama.example'], $apps->keys()->sort()->values()->all());
        $this->assertTrue($apps->every(fn (NodeApp $app): bool => ! $app->enabled && $app->status === NodeAppStatus::Restoring));
        $this->assertContains('The Node.js app of taken.example: Its domain did not come back.', AccountRestore::query()->sole()->skipped);
        $this->assertSame(0, Task::query()->where('action', 'nodeapp.provision')->count());

        $restored = Task::query()->where('action', 'backup.server_restore')->sole();
        $restored->markSucceeded([]);
        event(new AgentTaskFinished($restored));

        $this->assertTrue(NodeApp::query()->get()->every(fn (NodeApp $app): bool => $app->enabled && $app->status === NodeAppStatus::Pending));
        $provisions = Task::query()->where('action', 'nodeapp.provision')->orderBy('id')->pluck('payload')->all();
        $this->assertSame([
            ['username' => 'lama', 'domain' => 'lama.example', 'entry' => '.output/server/index.mjs', 'env' => ['NUXT_SECRET' => 'secret']],
            ['username' => 'lama', 'domain' => 'blog.lama.example', 'entry' => 'server.mjs', 'root' => 'domains/lama.example/blog'],
        ], $provisions);

        // A later restore task of the account starts nothing again.
        event(new AgentTaskFinished($restored));
        $this->assertSame(2, Task::query()->where('action', 'nodeapp.provision')->count());
    }

    public function test_a_deleted_account_gets_its_python_apps_back_once_its_files_are_restored()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama', 'size_bytes' => 5000]);
        $settings = $this->settings(Hash::make('Old-Password-123'));
        $settings['python_apps'] = [
            ['domain' => 'lama.example', 'type' => 'wsgi', 'module' => 'app:app', 'env' => [['name' => 'SECRET_KEY', 'value' => 'secret']]],
            ['domain' => 'gone.example', 'type' => 'wsgi', 'module' => 'app:app', 'env' => []],
        ];
        $this->answers['backup.server_inspect'] = $this->meta($settings);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        // The app is back but waits for its files; the one whose domain did
        // not come back is reported.
        $app = PythonApp::query()->with('domain')->sole();
        $this->assertSame(['lama.example', false, PythonAppStatus::Restoring], [$app->domain->name, $app->enabled, $app->status]);
        $this->assertContains('The Python app of gone.example: Its domain did not come back.', AccountRestore::query()->sole()->skipped);
        $this->assertSame(0, Task::query()->where('action', 'pyapp.venv')->count());

        $restored = Task::query()->where('action', 'backup.server_restore')->sole();
        $restored->markSucceeded([]);
        event(new AgentTaskFinished($restored));

        $this->assertSame(PythonAppStatus::Preparing, $app->fresh()->status);
        $this->assertSame(['username' => 'lama', 'domain' => 'lama.example', 'type' => 'wsgi'], Task::query()->where('action', 'pyapp.venv')->sole()->payload);

        // A later restore task of the account sets nothing up again.
        event(new AgentTaskFinished($restored));
        $this->assertSame(1, Task::query()->where('action', 'pyapp.venv')->count());
    }

    public function test_the_websites_of_a_deleted_account_made_again_get_their_files_without_a_default_page()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama']);
        $this->answers['backup.server_inspect'] = $this->meta($this->settings(Hash::make('Old-Password-123')));

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        // A default page would stay beside the files the restore brings (and
        // be shown instead of an index.htm), so the folders are left for it to
        // fill. A pointer never gets one.
        $websites = Task::query()->where('action', 'web.apply_domain')->orderBy('id')->get();
        $this->assertSame(
            ['lama.example' => true, 'shop.example' => true, 'taken.example' => true, 'blog.lama.example' => true, 'www-lama.example' => false],
            $websites->mapWithKeys(fn (Task $task): array => [$task->payload['domain'] => $task->payload['no_default_page'] ?? false])->all(),
        );

        // The files are restored once the folders are there.
        $this->assertGreaterThan($websites->last()->id, Task::query()->where('action', 'backup.server_restore')->sole()->id);
    }

    public function test_the_websites_of_an_account_made_again_from_a_backup_without_files_get_the_default_page()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama', 'files' => false]);
        $this->answers['backup.server_inspect'] = $this->meta($this->settings(Hash::make('Old-Password-123')), files: false);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $created = Task::query()->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        // Nothing fills their folders, so they get the page a new website gets.
        $websites = Task::query()->where('action', 'web.apply_domain')->get();
        $this->assertCount(5, $websites);
        $this->assertFalse($websites->contains(fn (Task $task): bool => array_key_exists('no_default_page', $task->payload)));
        $this->assertFalse(Task::query()->where('action', 'backup.server_restore')->sole()->payload['files']);
    }

    public function test_a_backup_folder_that_is_not_a_website_folder_is_not_restored()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama']);
        $settings = $this->settings(Hash::make('Old-Password-123'));
        $settings['domains'][4]['document_root'] = '../../etc';
        $this->answers['backup.server_inspect'] = $this->meta($settings);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $this->assertNull(User::query()->where('username', 'lama')->sole()->domains()->where('name', 'blog.lama.example')->sole()->document_root);
    }

    public function test_a_deleted_account_is_only_made_again_when_its_username_is_free_and_it_has_a_password()
    {
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama']);
        $this->answers['backup.server_inspect'] = $this->meta($this->settings(null));

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasErrors(['password' => 'The backup does not hold the account\'s password; enter a new one.']);

        Setting::query()->create(['key' => ServerSettingsService::PASSWORD_MIN_LENGTH, 'value' => ['user' => 18]]);
        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup), ['password' => 'A-New-Password-12'])
            ->assertSessionHasErrors('password');

        User::factory()->create(['username' => 'lama']);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup), ['password' => 'A-New-Password-123'])
            ->assertSessionHasErrors(['backup' => 'The username lama is in use again, so the account cannot be made again.']);

        $existing = ServerBackup::factory()->for(User::factory()->create(), 'account')->create();

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $existing), ['password' => 'A-New-Password-123'])
            ->assertSessionHasErrors(['backup' => 'The account of this backup still exists; restore the backup into it instead.']);

        $this->assertSame(0, AccountRestore::query()->count());
        $this->assertSame(0, Task::query()->count());
    }

    public function test_a_deleted_account_may_come_back_with_an_address_another_hosting_account_uses()
    {
        User::factory()->create(['email' => 'lama@example.com']);
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $this->admin->id, 'username' => 'lama']);
        $this->answers['backup.server_inspect'] = $this->meta($this->settings(Hash::make('Old-Password-123')));

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup), ['email' => $this->reseller->email])
            ->assertSessionHasErrors(['email' => 'An administrator or reseller uses this email address.']);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $this->assertSame(2, User::query()->where('email', 'lama@example.com')->count());
    }

    public function test_a_restore_the_account_could_not_be_created_for_fails_and_tells_the_admins()
    {
        NotificationChannel::factory()->for($this->admin)->create();
        $restore = AccountRestore::factory()->create();
        $task = Task::create(['user_id' => $restore->user_id, 'action' => 'account.create', 'payload' => [], 'status' => TaskStatus::Running]);
        $task->markFailed('useradd: user exists');

        event(new AgentTaskFinished($task));

        $this->assertSame([AccountRestore::STATUS_FAILED, 'The account could not be created on the server.'], [$restore->fresh()->status, $restore->fresh()->error]);
        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job) => str_contains($job->subject, 'could not be restored'));
    }

    public function test_a_restore_waits_for_the_tasks_queued_before_it_for_the_account()
    {
        $account = User::factory()->create(['username' => 'lama']);
        $earlier = Task::create(['user_id' => $account->id, 'action' => 'db.create', 'payload' => [], 'status' => TaskStatus::Queued]);
        $restore = Task::create(['user_id' => $account->id, 'action' => 'backup.server_restore', 'payload' => ['username' => 'lama'], 'status' => TaskStatus::Queued]);

        $job = (new RunAgentTask($restore))->withFakeQueueInteractions();
        $job->handle(app(AgentClient::class));

        $job->assertReleased(10);
        $this->assertSame(TaskStatus::Queued, $restore->fresh()->status);

        $earlier->markSucceeded([]);
        $job = (new RunAgentTask($restore))->withFakeQueueInteractions();
        $job->handle(app(AgentClient::class));

        $job->assertNotReleased();
        $this->assertSame(TaskStatus::Success, $restore->fresh()->status);
    }

    /**
     * @param  array<string, mixed>  $settings
     * @param  list<string>  $postgresDatabases
     * @return array{manifest: string, settings: string}
     */
    private function meta(array $settings, bool $files = true, array $postgresDatabases = []): array
    {
        return [
            'manifest' => (string) json_encode(['format' => 1, 'username' => 'lama', 'created_at' => '2026-11-13T02:00:00+00:00', 'files' => $files, 'email' => true, 'databases' => ['lama_shop'], 'postgres_databases' => $postgresDatabases]),
            'settings' => (string) json_encode(['format' => 1, ...$settings]),
        ];
    }

    /**
     * The settings of a backup of the deleted account lama.
     *
     * @return array<string, mixed>
     */
    private function settings(?string $passwordHash): array
    {
        return [
            'account' => ['name' => 'Pak Lama', 'email' => 'lama@example.com', 'password_hash' => $passwordHash, 'package' => 'Bisnis', 'owner' => 'jual'],
            'domains' => [
                ['name' => 'lama.example', 'type' => 'domain', 'parent' => null, 'php_version' => '8.4', 'is_primary' => true],
                ['name' => 'shop.example', 'type' => 'domain', 'parent' => null, 'php_version' => '8.2', 'is_primary' => false],
                ['name' => 'taken.example', 'type' => 'domain', 'parent' => null, 'php_version' => '8.4', 'is_primary' => false],
                ['name' => 'www-lama.example', 'type' => 'pointer', 'parent' => 'lama.example', 'pointer_mode' => 'alias', 'php_version' => '8.4', 'is_primary' => false],
                ['name' => 'blog.lama.example', 'type' => 'subdomain', 'parent' => 'lama.example', 'php_version' => '8.4', 'is_primary' => false],
            ],
            'databases' => ['lama_shop'],
            'database_users' => [['name' => 'lama_wp', 'password_hash' => '*'.str_repeat('A', 40), 'databases' => ['lama_shop']]],
            'mailboxes' => [['domain' => 'lama.example', 'local_part' => 'info', 'password_hash' => '$6$abcdefgh$'.str_repeat('a', 86), 'quota_mb' => null]],
            'forwarders' => [
                ['domain' => 'lama.example', 'local_part' => 'sales', 'destinations' => ['owner@example.net']],
                // As backups made before the list kept them.
                ['domain' => 'lama.example', 'local_part' => 'billing', 'destinations' => 'owner@example.net,boss@example.net'],
                ['domain' => 'lama.example', 'local_part' => 'broken', 'destinations' => ['not an address']],
            ],
            'cron_jobs' => [['schedule' => '*/5 * * * *', 'command' => 'php artisan schedule:run', 'description' => null, 'enabled' => false]],
        ];
    }
}
