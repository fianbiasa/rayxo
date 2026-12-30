<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Enums\DatabaseStatus;
use App\Enums\TaskStatus;
use App\Jobs\RunAgentTask;
use App\Models\Database;
use App\Models\Domain;
use App\Models\Package;
use App\Models\PostgresDatabase;
use App\Models\PostgresUser;
use App\Models\ServerBackup;
use App\Models\Task;
use App\Models\User;
use App\Services\ServerBackupService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

/**
 * The PostgreSQL databases of an account ride along with its backups (its
 * own, the server's and a transfer's, which is one of the server's), with
 * their roles and passwords, and come back on a restore, loaded as the role
 * that owns each database.
 */
class PostgresBackupTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    /**
     * The password a role has in the backup, and a newer one it was given
     * since: made fresh for each test, as only where each ends up matters.
     */
    private string $backupPassword;

    private string $newerPassword;

    /**
     * @var list<array{0: string, 1: array<string, mixed>}>
     */
    private array $agentCalls = [];

    /**
     * What the agent answers, by method.
     *
     * @var array<string, mixed>
     */
    private array $answers = [];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        $this->travelTo('2026-12-17 10:20:30');

        $this->backupPassword = PostgresUser::newPassword();
        $this->newerPassword = PostgresUser::newPassword();

        $this->account = User::factory()->create(['username' => 'budi', 'package_id' => Package::factory()->create(['databases' => 5])->id]);
        Domain::factory()->for($this->account, 'account')->create(['name' => 'tokobudi.com']);

        $this->answers = [
            'system.settings' => ['timezone' => 'UTC'],
            'fs.list' => ['entries' => []],
        ];

        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params = []): array {
                $this->agentCalls[] = [$method, $params];
                $answer = $this->answers[$method] ?? [];

                return is_callable($answer) ? $answer($params) : $answer;
            });
        });
    }

    public function test_a_backup_holds_the_postgres_databases_and_their_roles_with_their_passwords()
    {
        $app = PostgresDatabase::factory()->for($this->account, 'account')->create(['name' => 'budi_app']);
        PostgresDatabase::factory()->for($this->account, 'account')->pending()->create(['name' => 'budi_new']);
        $role = PostgresUser::factory()->for($this->account, 'account')->create(['name' => 'budi_approle', 'password' => $this->backupPassword]);
        $role->databases()->attach($app);
        PostgresUser::factory()->for($this->account, 'account')->create(['name' => 'budi_going', 'status' => DatabaseStatus::Deleting]);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => true, 'email' => false, 'databases' => true])
            ->assertSessionHasNoErrors();

        $payload = Task::query()->sole()->payload;
        $this->assertSame(['budi_app'], $payload['postgres_databases']);
        $this->assertSame(['budi_app'], $payload['manifest']['postgres_databases']);
        $this->assertSame(['budi_app'], $payload['settings']['postgres_databases']);
        $this->assertSame([['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']]], $payload['settings']['postgres_users']);
    }

    public function test_a_backup_of_an_account_without_postgres_databases_sends_the_agent_no_postgres_param()
    {
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);

        $this->actingAs($this->account)
            ->post(route('backups.store'), ['files' => false, 'email' => false, 'databases' => true])
            ->assertSessionHasNoErrors();

        // An agent from before PostgreSQL was backed up refuses params it
        // does not know.
        $payload = Task::query()->sole()->payload;
        $this->assertArrayNotHasKey('postgres_databases', $payload);
        $this->assertSame([], $payload['manifest']['postgres_databases']);
    }

    public function test_an_account_cannot_go_over_its_package_by_restoring_a_database_it_deleted()
    {
        $this->account->package->forceFill(['databases' => 1])->save();
        Database::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        $this->backupHolds(['budi_app'], [['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']]]);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['budi_app']])
            ->assertSessionHasErrors(['name' => 'Your package allows 1 databases, MariaDB and PostgreSQL together. Remove a database or ask your provider for a bigger package.']);

        $this->assertSame(0, Task::query()->count());
    }

    public function test_restoring_makes_a_postgres_database_and_its_role_again_and_loads_it_as_that_role()
    {
        $this->backupHolds(['budi_app'], [['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app', 'budi_other']]]);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['budi_app']])
            ->assertSessionHasNoErrors()
            ->assertRedirect(route('backups.index'));

        $this->assertSame(['pg.create_database', 'pg.apply_user', 'backup.restore'], Task::query()->orderBy('id')->pluck('action')->all());
        $this->assertSame(['username' => 'budi', 'user' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']], Task::query()->where('action', 'pg.apply_user')->sole()->payload);

        $role = PostgresUser::query()->where('name', 'budi_approle')->sole();
        $this->assertSame($this->backupPassword, $role->password);
        $this->assertSame(['budi_app'], $role->databases()->pluck('name')->all());

        $this->assertSame([
            'username' => 'budi', 'name' => 'b.tar.gz', 'files' => false, 'email' => false, 'databases' => [],
            'postgres_databases' => ['budi_app'],
            'postgres_owners' => [['name' => 'budi_approle', 'password' => $this->backupPassword]],
        ], Task::query()->where('action', 'backup.restore')->sole()->payload);
    }

    public function test_a_postgres_database_that_lost_its_role_gets_back_the_role_the_account_still_has()
    {
        // The database was deleted; its role stayed, with a password changed since.
        PostgresUser::factory()->for($this->account, 'account')->create(['name' => 'budi_approle', 'password' => $this->newerPassword]);
        $this->backupHolds(['budi_app'], [['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']]]);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['budi_app']])
            ->assertSessionHasNoErrors();

        $role = PostgresUser::query()->where('name', 'budi_approle')->sole();
        $this->assertSame($this->newerPassword, $role->password);
        $this->assertSame(['budi_app'], $role->databases()->pluck('name')->all());
        $this->assertSame([['name' => 'budi_approle', 'password' => $this->newerPassword]], Task::query()->where('action', 'backup.restore')->sole()->payload['postgres_owners']);
    }

    public function test_restoring_into_a_postgres_database_that_has_its_role_loads_it_as_that_role()
    {
        $app = PostgresDatabase::factory()->for($this->account, 'account')->create(['name' => 'budi_app']);
        $role = PostgresUser::factory()->for($this->account, 'account')->create(['name' => 'budi_approle', 'password' => $this->newerPassword]);
        $role->databases()->attach($app);
        $this->backupHolds(['budi_app'], [
            ['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']],
            ['name' => 'budi_gone', 'password' => $this->backupPassword, 'databases' => ['budi_app']],
        ]);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['budi_app']])
            ->assertSessionHasNoErrors();

        // A role brought back would take the database over from the role
        // its app logs in as, so a role the account deleted since stays gone.
        $this->assertSame(['backup.restore'], Task::query()->pluck('action')->all());
        $this->assertFalse(PostgresUser::query()->where('name', 'budi_gone')->exists());
        $this->assertSame($this->newerPassword, $role->fresh()->password);
        $this->assertSame([['name' => 'budi_approle', 'password' => $this->newerPassword]], Task::query()->where('action', 'backup.restore')->sole()->payload['postgres_owners']);
    }

    public function test_a_role_brought_back_is_given_only_the_restored_databases_that_have_no_role()
    {
        // budi_shop has its own role now; budi_app was deleted with its roles.
        $shop = PostgresDatabase::factory()->for($this->account, 'account')->create(['name' => 'budi_shop']);
        PostgresUser::factory()->for($this->account, 'account')->create(['name' => 'budi_shoprole'])->databases()->attach($shop);
        $this->backupHolds(['budi_app', 'budi_shop'], [['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app', 'budi_shop']]]);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['budi_app', 'budi_shop']])
            ->assertSessionHasNoErrors();

        $this->assertSame(['budi_app'], PostgresUser::query()->where('name', 'budi_approle')->sole()->databases()->pluck('name')->all());
        $this->assertSame(['budi_app'], Task::query()->where('action', 'pg.apply_user')->sole()->payload['databases']);
        $this->assertSame(['budi_approle', 'budi_shoprole'], array_column(Task::query()->where('action', 'backup.restore')->sole()->payload['postgres_owners'], 'name'));
    }

    public function test_a_postgres_database_with_no_role_to_load_it_as_is_refused_before_anything_changes()
    {
        $this->backupHolds(['budi_app'], []);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['files' => true, 'postgres_databases' => ['budi_app']])
            ->assertSessionHasErrors(['postgres_databases' => 'PostgreSQL database budi_app has no role to restore its data with. Give it a role first (create the database again if it was deleted), then restore it.']);

        $this->assertSame(0, Task::query()->count());
        $this->assertDatabaseMissing(PostgresDatabase::class, ['name' => 'budi_app']);
    }

    public function test_a_damaged_password_or_a_database_of_another_account_restores_nothing()
    {
        $this->backupHolds(['budi_app', 'sari_app'], [['name' => 'budi_approle', 'password' => "x' OR '1'='1", 'databases' => ['budi_app']]]);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['budi_app']])
            ->assertSessionHasErrors(['backup' => 'The password of PostgreSQL role budi_approle in the backup is damaged.']);

        $this->actingAs($this->account)
            ->post(route('backups.restore', 'b.tar.gz'), ['postgres_databases' => ['sari_app']])
            ->assertSessionHasErrors(['postgres_databases' => 'The backup does not hold PostgreSQL database sari_app.']);

        $this->assertSame(0, Task::query()->count());
        $this->assertSame(0, PostgresDatabase::query()->count());
    }

    public function test_the_restore_dialog_lists_the_postgres_databases_of_the_account_a_backup_holds()
    {
        $this->backupHolds(['budi_app', 'budi_app', 'sari_app', 'budi_App', 'budi_'.str_repeat('x', 63)], []);

        $this->actingAs($this->account)
            ->get(route('backups.index', ['restore' => 'b.tar.gz']))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('inspected', fn (Assert $reload) => $reload
                ->where('inspected.databases', [])
                ->where('inspected.postgres_databases', ['budi_app'])));
    }

    public function test_a_restore_of_an_accounts_own_backup_waits_for_the_tasks_queued_before_it()
    {
        $earlier = Task::create(['user_id' => $this->account->id, 'action' => 'pg.apply_user', 'payload' => [], 'status' => TaskStatus::Queued]);
        $restore = Task::create(['user_id' => $this->account->id, 'action' => 'backup.restore', 'payload' => ['username' => 'budi'], 'status' => TaskStatus::Queued]);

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

    public function test_a_server_backup_dumps_the_postgres_databases_and_remembers_them()
    {
        PostgresDatabase::factory()->for($this->account, 'account')->create(['name' => 'budi_app']);
        $backup = ServerBackup::factory()->for($this->account, 'account')->create(['status' => 'queued', 'databases' => [], 'size_bytes' => null]);
        $this->answers['backup.server_create'] = ['name' => $backup->name, 'size' => 4096, 'skipped' => 0];

        app(ServerBackupService::class)->create($backup, true);

        [, $params] = collect($this->agentCalls)->firstWhere(0, 'backup.server_create');
        $this->assertSame([['budi_app'], ['budi_app']], [$params['postgres_databases'], $params['manifest']['postgres_databases']]);
        $this->assertSame(['budi_app'], $backup->fresh()->postgres_databases);
    }

    public function test_an_admin_restores_the_postgres_databases_of_a_server_backup()
    {
        $admin = User::factory()->admin()->create();
        $backup = ServerBackup::factory()->for($this->account, 'account')->create();
        $this->answers['backup.server_inspect'] = $this->meta(['budi_app'], [['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']]]);

        $this->actingAs($admin)
            ->post(route('admin.backups.restore', $backup), ['postgres_databases' => ['budi_app']])
            ->assertSessionHasNoErrors();

        $payload = Task::query()->where('action', 'backup.server_restore')->sole()->payload;
        $this->assertSame([['budi_app'], [['name' => 'budi_approle', 'password' => $this->backupPassword]]], [$payload['postgres_databases'], $payload['postgres_owners']]);
    }

    public function test_a_backup_from_another_server_is_registered_with_its_postgres_databases()
    {
        $backup = app(ServerBackupService::class)->register('budi-2026-12-17-transfer.tar.gz', 4096, $this->meta(['budi_app', 'sari_app'], []), User::factory()->admin()->create());

        $this->assertSame(['budi_app'], $backup->postgres_databases);
    }

    public function test_restoring_every_account_brings_back_their_postgres_databases_too()
    {
        $dir = storage_path('framework/testing/backups-'.uniqid());
        config(['hosting.backups.dir' => $dir]);
        File::ensureDirectoryExists($dir);

        // The panel came back from its own backup, with the database and its role.
        $app = PostgresDatabase::factory()->for($this->account, 'account')->create(['name' => 'budi_app']);
        PostgresUser::factory()->for($this->account, 'account')->create(['name' => 'budi_approle', 'password' => $this->backupPassword])->databases()->attach($app);
        $backup = ServerBackup::factory()->for($this->account, 'account')->create(['databases' => [], 'postgres_databases' => ['budi_app']]);
        File::put($backup->path(), 'backup');
        $this->answers['backup.server_inspect'] = $this->meta(['budi_app'], [['name' => 'budi_approle', 'password' => $this->backupPassword, 'databases' => ['budi_app']]]);

        try {
            $this->actingAs(User::factory()->admin()->create())
                ->post(route('admin.backups.restore-all'))
                ->assertSessionHasNoErrors();
        } finally {
            File::deleteDirectory($dir);
        }

        $this->assertSame(['budi_app'], Task::query()->where('action', 'backup.server_restore')->sole()->payload['postgres_databases']);
    }

    /**
     * Have the agent read backup b.tar.gz of budi as holding the PostgreSQL
     * databases and roles given.
     *
     * @param  list<string>  $databases
     * @param  list<array<string, mixed>>  $roles
     */
    private function backupHolds(array $databases, array $roles): void
    {
        $this->answers['backup.inspect'] = $this->meta($databases, $roles);
    }

    /**
     * @param  list<string>  $databases
     * @param  list<array<string, mixed>>  $roles
     * @return array{manifest: string, settings: string}
     */
    private function meta(array $databases, array $roles): array
    {
        return [
            'manifest' => (string) json_encode(['format' => 1, 'username' => 'budi', 'created_at' => '2026-12-16T01:00:00+00:00', 'files' => true, 'email' => true, 'databases' => [], 'postgres_databases' => $databases]),
            'settings' => (string) json_encode(['format' => 1, 'database_users' => [], 'mailboxes' => [], 'postgres_databases' => $databases, 'postgres_users' => $roles]),
        ];
    }
}
