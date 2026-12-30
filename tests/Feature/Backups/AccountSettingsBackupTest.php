<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Enums\MailboxStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Models\AccountRestore;
use App\Models\DatabaseRemoteHost;
use App\Models\Domain;
use App\Models\FtpAccount;
use App\Models\Mailbox;
use App\Models\MailDomain;
use App\Models\Package;
use App\Models\ProtectedDirectory;
use App\Models\ProtectedDirectoryUser;
use App\Models\RedisInstance;
use App\Models\ServerBackup;
use App\Models\SshKey;
use App\Models\Task;
use App\Models\UrlRedirect;
use App\Models\User;
use App\Services\BackupService;
use App\Services\ServerSettingsService;
use App\Services\WebSettingsBackupService;
use App\Support\CryptPassword;
use Database\Factories\SshKeyFactory;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\TestWith;
use Tests\TestCase;

/**
 * What an account set up for itself, in its backup and in the account made
 * again from one: its web settings, redirects, protected folders, FTP
 * accounts, SSH keys, Redis cache, remote database access and mail.
 */
class AccountSettingsBackupTest extends TestCase
{
    use RefreshDatabase;

    /**
     * What a backup holds of the account besides what other tests cover.
     */
    private const PARTS = ['account', 'web_settings', 'ftp_accounts', 'ssh', 'redis', 'database_remote_hosts', 'mail_domains', 'mailboxes'];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
    }

    public function test_an_account_made_again_is_set_up_as_it_was()
    {
        $account = $this->configuredAccount();
        $settings = $this->backupOf($account);
        $account->delete();
        $this->assertDatabaseCount('domains', 0);

        $made = $this->makeAgain($settings);

        $this->assertSame(
            ['Its own certificate', 'The SFTP password'],
            array_map(fn (string $note): string => str_contains($note, 'Its own certificate is not in the backup') ? 'Its own certificate' : substr($note, 0, 17), AccountRestore::query()->sole()->skipped),
        );

        $again = $this->backupOf($made);

        // The certificate and the SFTP password are what does not come back.
        $settings['web_settings'][0]['settings'] = array_diff_key($settings['web_settings'][0]['settings'], ['custom_certificate' => true]);
        $settings['ssh']['sftp_password'] = false;
        // It belongs to whoever made it again.
        $settings['account']['owner'] = $made->owner->username;

        foreach (self::PARTS as $part) {
            $this->assertEquals($settings[$part], $again[$part], $part);
        }
    }

    public function test_its_websites_are_set_up_with_their_settings_from_the_start()
    {
        $account = $this->configuredAccount();
        $hash = ProtectedDirectoryUser::query()->sole()->password_hash;
        $settings = $this->backupOf($account);
        $account->delete();

        $this->makeAgain($settings);

        $applied = Task::query()->where('action', 'web.apply_domain')->orderBy('id')->get()->unique('payload.domain')->pluck('payload', 'payload.domain');
        $website = $applied['lama.example'];

        // Closed before a file of the backup is in it.
        $this->assertSame([['path' => '/admin', 'realm' => 'Staff only', 'users' => [['name' => 'siti', 'hash' => $hash]]]], $website['protected_directories']);
        $this->assertSame([['path' => '/promo', 'destination' => 'https://example.net/sale', 'status' => 302, 'wildcard' => true]], $website['redirects']);
        $this->assertSame(['bare', [404, 500], '512M', ['html']], [$website['www'], $website['error_pages'], $website['php_settings']['memory_limit'], $website['php_extensions']]);
        $this->assertSame([true, true, 'off'], [$website['cgi'], $website['proc_open'], $website['modsecurity']]);

        // HTTPS is forced once there is a certificate again.
        $this->assertSame([false, false], [$website['ssl'], $website['force_https']]);
        $this->assertTrue(Domain::query()->where('name', 'lama.example')->sole()->force_https);

        $this->assertTrue($applied['api.lama.example']['no_php']);
        $this->assertArrayNotHasKey('protected_directories', $applied['api.lama.example']);

        // A pointer has redirects of its own, and the rest from its domain.
        $this->assertSame('www', $applied['lama-alias.example']['www']);
        $this->assertSame('/old', $applied['lama-alias.example']['redirects'][0]['path']);
    }

    public function test_the_server_gets_the_logins_keys_and_cache_before_the_files()
    {
        $account = $this->configuredAccount();
        $settings = $this->backupOf($account);
        $account->delete();

        $this->makeAgain($settings);

        $tasks = Task::query()->orderBy('id')->get();
        $restore = $tasks->firstWhere('action', 'backup.server_restore');
        $payload = fn (string $action): array => $tasks->where('id', '<', $restore->id)->where('action', $action)->sole()->payload;

        $this->assertSame(['username' => 'lama', 'directory' => 'domains/lama.example/public_html', 'quota' => true], $payload('ftp.ensure_dir'));
        $this->assertSame(['username' => 'lama', 'keys' => [$settings['ssh']['keys'][0]['public_key']]], $payload('account.ssh_keys'));
        $this->assertSame(['username' => 'lama', 'enabled' => true], $payload('account.set_ssh'));
        $this->assertSame(['username' => 'lama', 'password' => 'RedisPassword12345', 'max_memory_mb' => 128], $payload('redis.provision'));
    }

    public function test_what_the_package_does_not_include_stays_off()
    {
        $account = $this->configuredAccount();
        $settings = $this->backupOf($account);
        $account->delete();
        $package = Package::factory()->create(['cgi' => false, 'proc_open' => false, 'ssh' => false, 'ftp_accounts' => 0]);

        $made = $this->makeAgain($settings, $package);

        $website = Task::query()->where('action', 'web.apply_domain')->orderBy('id')->get()->pluck('payload')->firstWhere('domain', 'lama.example');
        $this->assertArrayNotHasKey('cgi', $website);
        $this->assertArrayNotHasKey('proc_open', $website);
        $this->assertFalse(Task::query()->where('action', 'account.set_ssh')->sole()->payload['enabled']);
        $this->assertSame(0, $made->ftpAccounts()->count());
        $this->assertContains("The FTP account web@lama.example: This account's package allows 0 FTP accounts.", AccountRestore::query()->sole()->skipped);
    }

    public function test_a_backup_from_before_backups_held_the_settings_says_so_once()
    {
        $this->makeAgain(['account' => $this->accountSettings(), 'domains' => $this->domainSettings(), 'dns' => null]);

        $this->assertSame(
            ['FTP accounts, SSH keys, redirects, protected folders and other web settings: the backup was made before backups held them. Set them up again.'],
            AccountRestore::query()->sole()->skipped,
        );
    }

    /**
     * @param  array<string, mixed>  $held
     */
    #[TestWith([[], false])]
    #[TestWith([['web_settings' => null], false])]
    #[TestWith([['web_settings' => []], true])]
    public function test_the_page_knows_whether_a_backup_holds_the_settings(array $held, bool $expected)
    {
        $admin = User::factory()->admin()->create();
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $admin->id, 'username' => 'lama']);
        $this->agentHolds(['account' => $this->accountSettings(), 'domains' => $this->domainSettings(), 'dns' => null, ...$held]);

        $this->actingAs($admin)
            ->get(route('admin.backups.index', ['restore' => $backup->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('inspected', fn (Assert $reload) => $reload->where('inspected.account.web_settings', $expected)));
    }

    // A backup can come from someone else's hands.
    public function test_settings_that_nobody_could_save_on_the_page_do_not_come_back()
    {
        $hash = CryptPassword::hash('password');

        foreach ([
            ['www_mode' => 'nonsense'],
            ['modsecurity_mode' => ['off']],
            ['error_pages' => [404, 200]],
            ['error_pages' => 'x'],
            ['mime_types' => [['extension' => 'x', 'type' => "text/html;\n}"]]],
            ['mime_types' => [['extension' => "x\n", 'type' => 'text/html']]],
            ['php_extensions' => ['jpg']],
            ['php_extensions' => ["html\n"]],
            ['bandwidth_limit_mb' => -1],
            ['disk_limit_mb' => 'much'],
            ['force_https' => 'x'],
            ['cgi_enabled' => []],
            ['hotlink' => 'x'],
            ['hotlink' => ['extensions' => ['php'], 'domains' => [], 'allow_direct' => true, 'redirect_to' => null]],
            ['hotlink' => ['extensions' => ['jpg'], 'domains' => ['a b'], 'allow_direct' => true, 'redirect_to' => null]],
            ['hotlink' => ['extensions' => ['jpg'], 'domains' => [], 'allow_direct' => true, 'redirect_to' => 'https://www.lama.example/x']],
            ['php_settings' => ['memory_limit' => '99999M']],
            ['php_settings' => ['display_errors' => "on\nauto_prepend_file=/etc/passwd"]],
            ['php_settings' => ['max_execution_time' => '100000']],
            ['php_settings' => ['date.timezone' => 'Mars/Base']],
            ['php_settings' => ['upload_max_filesize' => '64M', 'post_max_size' => '8M']],
            ['protected_directories' => [['path' => '/../etc', 'realm' => 'x', 'logins' => []]]],
            ['protected_directories' => [['path' => '/x', 'realm' => "a\"\nb", 'logins' => []]]],
            ['protected_directories' => ['x']],
            ['redirects' => [['path' => "/a\n", 'destination' => 'https://example.net', 'status_code' => 301, 'wildcard' => false]]],
            ['redirects' => [['path' => '/a', 'destination' => 'javascript:alert(1)', 'status_code' => 301, 'wildcard' => false]]],
            ['redirects' => [['path' => '/a', 'destination' => 'https://example.net', 'status_code' => 200, 'wildcard' => false]]],
            ['redirects' => [['path' => '/a', 'destination' => 'https://example.net/?x', 'status_code' => 301, 'wildcard' => true]]],
        ] as $settings) {
            $domain = Domain::factory()->create(['name' => 'lama.example']);
            $before = $domain->fresh()->getAttributes();

            $skipped = $this->bringBack($domain, $settings);

            $what = (string) json_encode($settings);
            $this->assertCount(1, $skipped, $what);
            $this->assertStringStartsWith('lama.example, ', $skipped[0]);
            $this->assertSame($before, $domain->fresh()->getAttributes(), $what);
            $this->assertDatabaseCount('protected_directories', 0);
            $this->assertDatabaseCount('url_redirects', 0);

            $domain->delete();
        }

        // A folder whose login is damaged stays closed, and what is right
        // beside something wrong comes back.
        $domain = Domain::factory()->create(['name' => 'lama.example']);
        $skipped = $this->bringBack($domain, [
            'www_mode' => 'nonsense',
            'php_disabled' => true,
            'protected_directories' => [['path' => '/admin', 'realm' => 'Staff', 'logins' => [
                ['username' => 'budi', 'password_hash' => 'plain'],
                ['username' => 'siti', 'password_hash' => $hash."\n"],
                ['username' => 'a:b', 'password_hash' => $hash],
                ['username' => 'wati', 'password_hash' => $hash],
                ['username' => 'Wati', 'password_hash' => $hash],
            ]]],
            'error_pages' => ['500', 404],
        ]);

        $this->assertCount(5, $skipped);
        // The agent takes numbers only.
        $this->assertSame([404, 500], $domain->fresh()->error_pages);
        $this->assertFalse($domain->fresh()->php_enabled);
        $this->assertSame(['wati'], ProtectedDirectory::query()->sole()->logins()->pluck('username')->all());
    }

    public function test_a_backup_does_not_touch_the_websites_of_others()
    {
        $foreign = Domain::factory()->create(['name' => 'someone.example']);
        $account = User::factory()->create();

        app(WebSettingsBackupService::class)->bringBack($account, ['web_settings' => [
            ['domain' => 'someone.example', 'settings' => ['php_disabled' => true, 'redirects' => [['path' => '/', 'destination' => 'https://example.net', 'status_code' => 301, 'wildcard' => false]]]],
            'nonsense',
        ]]);

        $this->assertTrue($foreign->fresh()->php_enabled);
        $this->assertDatabaseCount('url_redirects', 0);
    }

    public function test_more_than_a_website_may_have_does_not_come_back()
    {
        $domain = Domain::factory()->create(['name' => 'lama.example']);
        $redirect = fn (int $number): array => ['path' => "/r{$number}", 'destination' => 'https://example.net', 'status_code' => 301, 'wildcard' => false];
        $folder = fn (int $number): array => ['path' => "/f{$number}", 'realm' => 'Staff', 'logins' => []];

        $skipped = $this->bringBack($domain, [
            // The database does not tell capitals apart.
            'redirects' => [...array_map($redirect, range(0, UrlRedirect::MAX_PER_DOMAIN)), [...$redirect(0), 'path' => '/R0']],
            'protected_directories' => [...array_map($folder, range(0, 20)), [...$folder(0), 'path' => '/F0']],
        ]);

        $this->assertSame([
            'lama.example, Protected folders /f20: A website can have at most 20 protected folders.',
            'lama.example, Protected folders /F0: This folder is protected already.',
            'lama.example, Redirects /r100: A website can have at most 100 redirects.',
            'lama.example, Redirects /R0: This website already has a redirect for this path.',
        ], $skipped);
        $this->assertSame([100, 20], [$domain->urlRedirects()->count(), $domain->protectedDirectories()->count()]);
    }

    public function test_settings_that_do_not_fit_are_left_out_so_the_backup_is_still_made()
    {
        $account = User::factory()->create();
        $large = Domain::factory()->for($account, 'account')->create(['name' => 'large.example']);
        $large->forceFill(['mime_types' => [['extension' => 'x', 'type' => str_repeat('a', WebSettingsBackupService::MAX_BACKUP_BYTES)]]])->save();
        Domain::factory()->for($account, 'account')->create(['name' => 'plain.example']);
        Domain::factory()->for($account, 'account')->create(['name' => 'small.example', 'php_enabled' => false]);

        $saved = app(BackupService::class)->settings($account)['web_settings'];

        $this->assertSame([['domain' => 'large.example', 'settings' => null], ['domain' => 'small.example', 'settings' => ['php_disabled' => true]]], $saved);
        $this->assertSame(['The web settings of large.example: They were too large to keep in the backup.'], app(WebSettingsBackupService::class)->bringBack($account, ['web_settings' => $saved]));
    }

    public function test_uploads_are_no_larger_than_this_server_allows()
    {
        $limit = app(ServerSettingsService::class)->phpUploadLimit();
        $domain = Domain::factory()->create(['name' => 'lama.example']);

        $this->assertSame([], $this->bringBack($domain, ['php_settings' => ['upload_max_filesize' => '1024M', 'post_max_size' => '1024M', 'max_input_vars' => '5000', 'auto_prepend_file' => '/etc/passwd']]));

        $settings = $domain->fresh()->php_settings;
        $this->assertSame([$limit, $limit, '5000'], [$settings['upload_max_filesize'], $settings['post_max_size'], $settings['max_input_vars']]);
        $this->assertArrayNotHasKey('auto_prepend_file', $settings);
    }

    public function test_damaged_logins_keys_and_passwords_are_left_out_and_reported()
    {
        $hash = CryptPassword::hash('password');
        $key = SshKeyFactory::ed25519Line('laptop');

        $made = $this->makeAgain([
            'account' => [...$this->accountSettings(), 'cron_email' => "x@example.com\nBcc: y@example.com", 'locale' => 'xx'],
            'domains' => $this->domainSettings(),
            'dns' => null,
            'web_settings' => [],
            'ftp_accounts' => [
                'nonsense',
                ['name' => '../x', 'domain' => 'lama.example', 'directory' => '', 'password_hash' => $hash, 'quota_mb' => null],
                ['name' => 'up', 'domain' => 'lama.example', 'directory' => '../../etc', 'password_hash' => $hash, 'quota_mb' => null],
                ['name' => 'plain', 'domain' => 'lama.example', 'directory' => '', 'password_hash' => 'password', 'quota_mb' => null],
                ['name' => 'gone', 'domain' => 'gone.example', 'directory' => '', 'password_hash' => $hash, 'quota_mb' => null],
                ['name' => 'good', 'domain' => 'lama.example', 'directory' => '', 'password_hash' => $hash, 'quota_mb' => null],
            ],
            'ssh' => ['enabled' => 'yes', 'sftp_password' => false, 'keys' => [
                ['name' => 'forced', 'public_key' => 'command="/bin/sh" '.$key],
                ['name' => 'good', 'public_key' => $key],
                ['name' => 'twice', 'public_key' => $key],
            ]],
            'redis' => ['password' => "x\nrequirepass y", 'max_memory_mb' => 128],
            'database_remote_hosts' => ['203.0.113.7', 'evil host', ['x']],
        ]);

        $skipped = AccountRestore::query()->sole()->skipped;
        $starts = ['Remote database access from evil host: ', 'The FTP account ../x@lama.example: ', 'The FTP account up@lama.example: ', 'The FTP account plain@lama.example: ', 'The FTP account gone@gone.example: ', 'The SSH key “forced”: ', 'Redis: '];
        $this->assertCount(count($starts), $skipped, (string) json_encode($skipped));

        foreach ($starts as $index => $start) {
            $this->assertStringStartsWith($start, $skipped[$index]);
        }

        $this->assertSame(['good@lama.example'], $made->ftpAccounts()->pluck('login')->all());
        $this->assertSame(['good'], $made->sshKeys()->pluck('name')->all());
        $this->assertSame(['203.0.113.7'], $made->databaseRemoteHosts()->pluck('host')->all());
        $this->assertSame([false, null, null, null], [$made->ssh_enabled, $made->cron_email, $made->locale, $made->redisInstance]);
    }

    public function test_an_email_account_does_not_send_more_than_the_accounts_here()
    {
        $limit = app(ServerSettingsService::class)->mailSendLimits()['account'];
        $account = $this->configuredAccount();
        $settings = $this->backupOf($account);
        $account->delete();
        $settings['mailboxes'][0]['daily_send_limit'] = $limit + 1000;

        $this->makeAgain($settings);

        $this->assertSame($limit, Mailbox::query()->where('local_part', 'info')->sole()->daily_send_limit);
    }

    public function test_restored_files_do_not_bring_back_a_key_that_was_removed()
    {
        $account = User::factory()->create();
        $key = SshKey::factory()->for($account, 'account')->create();

        foreach (['backup.restore', 'backup.server_restore'] as $action) {
            foreach ([[true, TaskStatus::Success, 1], [true, TaskStatus::Failed, 1], [false, TaskStatus::Success, 0]] as [$files, $status, $written]) {
                Task::query()->where('action', 'account.ssh_keys')->delete();
                $this->finish($account, $action, ['name' => 'b.tar.gz', 'files' => $files], $status);

                $this->assertSame($written, Task::query()->where('action', 'account.ssh_keys')->count());
            }
        }

        $this->finish($account, 'backup.restore', ['name' => 'b.tar.gz', 'files' => true]);
        $this->assertSame(['username' => $account->username, 'keys' => [$key->public_key]], Task::query()->where('action', 'account.ssh_keys')->latest('id')->first()->payload);

        // Also when it has no key at all anymore.
        $key->delete();
        $this->finish($account, 'backup.restore', ['name' => 'b.tar.gz', 'files' => true]);
        $this->assertSame([], Task::query()->where('action', 'account.ssh_keys')->latest('id')->first()->payload['keys']);
    }

    public function test_the_keys_in_the_files_of_an_older_backup_keep_working()
    {
        $made = $this->makeAgain(['account' => $this->accountSettings(), 'domains' => $this->domainSettings(), 'dns' => null]);

        $task = Task::query()->where('action', 'backup.server_restore')->sole();
        $task->markSucceeded([]);
        event(new AgentTaskFinished($task));

        $this->assertSame(0, Task::query()->where('action', 'account.ssh_keys')->count());

        // A later restore of another backup is not that one.
        $this->finish($made, 'backup.server_restore', ['name' => 'other.tar.gz', 'files' => true]);
        $this->assertSame(1, Task::query()->where('action', 'account.ssh_keys')->count());
    }

    /**
     * The account lama with everything set up that a backup holds.
     */
    private function configuredAccount(): User
    {
        $account = User::factory()->create(['username' => 'lama', 'name' => 'Pak Lama', 'email' => 'lama@example.com']);
        $account->forceFill(['cron_email' => 'cron@example.com', 'locale' => 'en', 'ssh_enabled' => true, 'sftp_password_set_at' => now()])->save();

        $domain = Domain::factory()->for($account, 'account')->sslActive()->create(['name' => 'lama.example', 'php_version' => '8.4', 'is_primary' => true]);
        $domain->forceFill([
            'ssl_source' => 'custom',
            'www_mode' => 'bare',
            'force_https' => true,
            'php_settings' => ['memory_limit' => '512M', 'date.timezone' => 'Asia/Jakarta'],
            'php_extensions' => ['html'],
            'error_pages' => [404, 500],
            'hotlink' => ['extensions' => ['jpg', 'png'], 'domains' => ['friend.example'], 'allow_direct' => true, 'redirect_to' => 'https://example.net/no.png'],
            'mime_types' => [['extension' => 'foo', 'type' => 'application/x-foo']],
            'cgi_enabled' => true,
            'proc_open_enabled' => true,
            'modsecurity_mode' => 'off',
            'bandwidth_limit_mb' => 5000,
            'disk_limit_mb' => 1000,
        ])->save();

        $folder = ProtectedDirectory::factory()->for($domain)->create(['path' => '/admin', 'realm' => 'Staff only']);
        ProtectedDirectoryUser::factory()->for($folder)->create(['username' => 'siti']);
        UrlRedirect::factory()->for($domain)->create(['path' => '/promo', 'destination' => 'https://example.net/sale', 'status_code' => 302, 'wildcard' => true]);

        Domain::factory()->subdomainOf($domain, 'api')->create(['php_enabled' => false]);
        $alias = Domain::factory()->pointerOf($domain)->create(['name' => 'lama-alias.example', 'www_mode' => 'www']);
        UrlRedirect::factory()->for($alias)->create(['path' => '/old']);

        FtpAccount::factory()->for($account, 'account')->for($domain)->create(['login' => 'web@lama.example', 'directory' => 'domains/lama.example/public_html', 'quota_mb' => 200]);
        SshKey::factory()->for($account, 'account')->create(['name' => 'Laptop']);
        DatabaseRemoteHost::factory()->for($account, 'account')->create(['host' => '192.168.1.0/255.255.255.0']);

        $redis = new RedisInstance(['max_memory_mb' => 128]);
        $redis->account()->associate($account);
        $redis->forceFill(['password' => 'RedisPassword12345', 'enabled' => true])->save();

        $mail = MailDomain::factory()->for($domain)->create(['catchall_target' => 'info@lama.example']);
        Mailbox::factory()->for($mail, 'mailDomain')->create(['local_part' => 'info', 'daily_send_limit' => 50]);
        Mailbox::factory()->for($mail, 'mailDomain')->create(['local_part' => 'hacked', 'status' => MailboxStatus::Suspended]);

        return $account->fresh();
    }

    /**
     * The settings of a backup of the account, as they are read back.
     *
     * @return array<string, mixed>
     */
    private function backupOf(User $account): array
    {
        return json_decode((string) json_encode(app(BackupService::class)->settings($account->fresh())), true);
    }

    /**
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    private function bringBack(Domain $domain, array $settings): array
    {
        return app(WebSettingsBackupService::class)->bringBack($domain->account, ['web_settings' => [['domain' => $domain->name, 'settings' => $settings]]]);
    }

    /**
     * @return array<string, mixed>
     */
    private function accountSettings(): array
    {
        return ['name' => 'Pak Lama', 'email' => 'lama@example.com', 'password_hash' => Hash::make('Old-Password-123'), 'package' => null, 'owner' => null];
    }

    /**
     * @return list<array<string, mixed>>
     */
    private function domainSettings(): array
    {
        return [['name' => 'lama.example', 'type' => 'domain', 'parent' => null, 'php_version' => '8.4', 'is_primary' => true]];
    }

    /**
     * The agent has a backup of the account lama with these settings.
     *
     * @param  array<string, mixed>  $settings
     */
    private function agentHolds(array $settings): void
    {
        $answers = [
            'php.versions' => ['versions' => ['8.4']],
            'backup.server_inspect' => [
                'manifest' => (string) json_encode(['format' => 1, 'username' => 'lama', 'files' => true, 'email' => true, 'databases' => []]),
                'settings' => (string) json_encode(['format' => 1, ...$settings]),
            ],
        ];
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(fn (string $method): array => $answers[$method] ?? []));
    }

    /**
     * Make the deleted account lama again from a backup with these settings.
     *
     * @param  array<string, mixed>  $settings
     */
    private function makeAgain(array $settings, ?Package $package = null): User
    {
        $this->agentHolds($settings);

        $admin = $package->owner ?? User::factory()->admin()->create();
        $backup = ServerBackup::factory()->create(['user_id' => null, 'owner_id' => $admin->id, 'username' => 'lama']);

        $this->actingAs($admin)->post(route('admin.backups.restore-account', $backup), ['package_id' => $package?->id])->assertSessionHasNoErrors();

        $created = Task::query()->where('action', 'account.create')->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        $this->assertSame(AccountRestore::STATUS_RESTORING, AccountRestore::query()->sole()->status, (string) AccountRestore::query()->sole()->error);

        return User::query()->where('username', 'lama')->sole();
    }

    /**
     * @param  array<string, mixed>  $payload
     */
    private function finish(User $account, string $action, array $payload, TaskStatus $status = TaskStatus::Success): void
    {
        $task = Task::create(['user_id' => $account->id, 'action' => $action, 'status' => TaskStatus::Running, 'payload' => ['username' => $account->username, 'email' => false, ...$payload]]);
        $status === TaskStatus::Success ? $task->markSucceeded([]) : $task->markFailed('no');

        event(new AgentTaskFinished($task));
    }
}
