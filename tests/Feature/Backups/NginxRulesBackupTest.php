<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Events\AgentTaskFinished;
use App\Models\AccountRestore;
use App\Models\Domain;
use App\Models\DomainRoute;
use App\Models\ServerBackup;
use App\Models\Task;
use App\Models\User;
use App\Models\WebsiteConfig;
use App\Services\BackupService;
use App\Services\NginxRulesService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Mockery\MockInterface;
use Tests\TestCase;

/**
 * The Nginx rules of the websites in the backup of an account, and in an
 * account made again from one.
 */
class NginxRulesBackupTest extends TestCase
{
    use RefreshDatabase;

    private const RULES = [
        'headers' => [['path' => '/', 'name' => 'X-Frame-Options', 'value' => 'DENY']],
        'static_folders' => [['path' => '/static', 'folder' => 'dist', 'cache_seconds' => 3600]],
        'timeout' => 600,
    ];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
    }

    public function test_a_backup_holds_the_rules_of_every_website()
    {
        $account = User::factory()->create();
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'lama.example']);
        $api = Domain::factory()->subdomainOf($domain, 'api')->create();
        $domain->forceFill(['nginx_rules' => self::RULES])->save();
        DomainRoute::factory()->for($domain)->create(['path' => '/api', 'target_id' => $api]);

        $this->assertEquals([
            ['domain' => 'lama.example', 'rules' => [...self::RULES, 'routes' => [['path' => '/api', 'target' => 'api.lama.example']]]],
        ], app(BackupService::class)->settings($account)['nginx_rules']);
    }

    public function test_rules_that_do_not_fit_are_left_out_so_the_backup_is_still_made()
    {
        $account = User::factory()->create();
        $header = ['path' => '/', 'name' => 'X-Test', 'value' => str_repeat('a', NginxRulesService::MAX_BACKUP_BYTES)];
        Domain::factory()->for($account, 'account')->create()->forceFill(['nginx_rules' => ['headers' => [$header]]])->save();
        Domain::factory()->for($account, 'account')->create()->forceFill(['nginx_rules' => self::RULES])->save();

        $saved = app(BackupService::class)->settings($account)['nginx_rules'];

        $this->assertNull($saved[0]['rules']);
        $this->assertEquals(self::RULES, $saved[1]['rules']);
    }

    public function test_an_account_made_again_has_its_rules_from_the_start()
    {
        $this->makeAgain([
            ['domain' => 'lama.example', 'rules' => [...self::RULES, 'routes' => [
                ['path' => '/api', 'target' => 'api.lama.example'],
                ['path' => '/gone', 'target' => 'gone.example'],
            ]]],
            ['domain' => 'gone.example', 'rules' => self::RULES],
            'nonsense',
        ]);

        $applied = Task::query()->where('action', 'web.apply_domain')->get()->pluck('payload', 'payload.domain');

        $this->assertEquals(self::RULES['headers'], $applied['lama.example']['headers']);
        $this->assertEquals(self::RULES['static_folders'], $applied['lama.example']['static_folders']);
        $this->assertSame(600, $applied['lama.example']['app_timeout']);
        $this->assertSame([['path' => '/api', 'target' => 'api.lama.example']], $applied['lama.example']['routes']);
        $this->assertArrayNotHasKey('headers', $applied['api.lama.example']);
        $this->assertNotContains('The Nginx rules of lama.example', AccountRestore::query()->sole()->skipped);
    }

    // A backup can come from someone else's hands.
    public function test_rules_that_nobody_could_save_on_the_page_do_not_come_back()
    {
        $foreign = Domain::factory()->create(['name' => 'someone.example']);

        foreach ([
            ['headers' => [['path' => '/', 'name' => 'X-Test', 'value' => '"; root /etc; #\\']]],
            ['headers' => 'nonsense'],
            ['headers' => [['path' => '/', 'name' => 'X-Test', 'value' => ' x ']]],
            ['headers' => [['path' => "/api\n", 'name' => 'X-Test', 'value' => 'x']]],
            ['static_folders' => [['path' => '/x', 'folder' => '../../../etc', 'cache_seconds' => 0]]],
            ['static_folders' => [['path' => '/api', 'folder' => 'a', 'cache_seconds' => 0]], 'routes' => [['path' => '/api', 'target' => 'api.lama.example']]],
            ['routes' => [['path' => ['x'], 'target' => 'api.lama.example']]],
            ['timeout' => 999999],
            null,
        ] as $rules) {
            $account = User::factory()->create();
            $domain = Domain::factory()->for($account, 'account')->create(['name' => 'lama.example']);
            Domain::factory()->subdomainOf($domain, 'api')->create();

            $skipped = app(NginxRulesService::class)->bringBack($account, ['nginx_rules' => [['domain' => 'lama.example', 'rules' => $rules]]]);

            $this->assertCount(1, $skipped, (string) json_encode($rules));
            $this->assertStringStartsWith('The Nginx rules of lama.example: ', $skipped[0]);
            $this->assertNull($domain->fresh()->nginx_rules);
            $this->assertDatabaseCount('domain_routes', 0);

            $account->domains()->delete();
        }

        // Nor do they lead to a website of someone else, or touch it.
        $account = User::factory()->create();
        Domain::factory()->for($account, 'account')->create(['name' => 'lama.example']);

        app(NginxRulesService::class)->bringBack($account, ['nginx_rules' => [
            ['domain' => 'lama.example', 'rules' => ['routes' => [['path' => '/x', 'target' => 'someone.example']]]],
            ['domain' => 'someone.example', 'rules' => self::RULES],
        ]]);

        $this->assertDatabaseCount('domain_routes', 0);
        $this->assertNull($foreign->fresh()->nginx_rules);
    }

    public function test_a_backup_cannot_bring_in_configuration()
    {
        $this->makeAgain([['domain' => 'lama.example', 'rules' => [
            ...self::RULES,
            'custom_nginx' => 'root /etc;',
            'nginx' => 'root /etc;',
        ]]]);

        $this->assertSame(0, WebsiteConfig::query()->count());
        $this->assertStringNotContainsString('root /etc', (string) json_encode(Task::query()->get()->pluck('payload')));
        $this->assertEqualsCanonicalizing(array_keys(self::RULES), array_keys(Domain::query()->where('name', 'lama.example')->sole()->nginx_rules));
    }

    /**
     * Make the deleted account lama, with lama.example and its subdomain
     * api, again from a backup with these rules.
     *
     * @param  list<mixed>  $rules
     */
    private function makeAgain(array $rules): void
    {
        $answers = [
            'php.versions' => ['versions' => ['8.4']],
            'backup.server_inspect' => [
                'manifest' => (string) json_encode(['format' => 1, 'username' => 'lama', 'files' => true, 'email' => false, 'databases' => []]),
                'settings' => (string) json_encode([
                    'format' => 1,
                    'account' => ['name' => 'Pak Lama', 'email' => 'lama@example.com', 'password_hash' => Hash::make('Old-Password-123'), 'package' => null, 'owner' => null],
                    'domains' => [
                        ['name' => 'lama.example', 'type' => 'domain', 'parent' => null, 'php_version' => '8.4', 'is_primary' => true],
                        ['name' => 'api.lama.example', 'type' => 'subdomain', 'parent' => 'lama.example', 'php_version' => '8.4', 'is_primary' => false],
                    ],
                    'dns' => null,
                    'nginx_rules' => $rules,
                ]),
            ],
        ];
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(fn (string $method): array => $answers[$method] ?? []));

        $admin = User::factory()->admin()->create();
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $admin->id, 'username' => 'lama']);

        $this->actingAs($admin)->post(route('admin.backups.restore-account', $backup))->assertSessionHasNoErrors();

        $created = Task::query()->where('action', 'account.create')->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));
    }
}
