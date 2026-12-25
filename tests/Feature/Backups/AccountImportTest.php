<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\ImportAccount;
use App\Models\AccountImport;
use App\Models\AccountRestore;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\Package;
use App\Models\ServerBackup;
use App\Models\Setting;
use App\Models\Task;
use App\Models\User;
use App\Services\AccountImportService;
use App\Services\ServerSettingsService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

/**
 * Hosting accounts imported from a backup of cPanel or DirectAdmin copied
 * into the backups folder: choosing the file, and the import the job runs,
 * which turns what the panel kept into a RAYXO backup the account is made
 * again from.
 */
class AccountImportTest extends TestCase
{
    use RefreshDatabase;

    private const FILE = 'cpmove-cptest1.tar.gz';

    private User $admin;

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
        $this->answers['php.versions'] = ['versions' => ['8.1', '8.2', '8.3']];
        $this->answers['backup.server_list'] = ['backups' => [['name' => self::FILE, 'size' => 43873, 'modified' => 1794659300]]];
        $this->answers['backup.import_inspect'] = $this->inspection();
        $this->answers['backup.import_convert'] = fn (array $params): array => [
            'name' => $params['name'],
            'size' => 52000,
            'manifest' => (string) json_encode($params['manifest']),
            'settings' => (string) json_encode($params['settings']),
        ];
        // The backup made is read again when the account is made from it.
        $this->answers['backup.server_inspect'] = function (): array {
            [, $converted] = collect($this->agentCalls)->last(fn (array $call): bool => $call[0] === 'backup.import_convert');

            return ['manifest' => (string) json_encode($converted['manifest']), 'settings' => (string) json_encode($converted['settings'])];
        };

        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params = []): array {
                $this->agentCalls[] = [$method, $params];
                $answer = $this->answers[$method] ?? [];

                if ($answer instanceof AgentException) {
                    throw $answer;
                }

                return is_callable($answer) ? $answer($params) : $answer;
            });
        });
    }

    public function test_the_page_offers_the_files_the_panel_does_not_know_and_shows_the_imports()
    {
        $known = ServerBackup::factory()->create(['name' => 'budi-2026-11-13-020000.tar.gz']);
        $this->answers['backup.server_list'] = ['backups' => [
            ['name' => $known->name, 'size' => 10, 'modified' => 1794600000],
            ['name' => 'cpmove-old.tar.gz', 'size' => 20, 'modified' => 1794500000],
            ['name' => self::FILE, 'size' => 43873, 'modified' => 1794659300],
        ]];
        AccountImport::factory()->create(['file' => 'cpmove-old.tar.gz', 'status' => AccountImport::STATUS_FAILED, 'error' => 'File ini bukan backup cPanel.']);

        $this->actingAs($this->admin)->get(route('admin.transfers.imports.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->component('admin/transfers/imports')
                ->has('files.items', 2)
                ->where('files.items.0.name', self::FILE)
                ->where('files.items.1.name', 'cpmove-old.tar.gz')
                ->where('imports.0.status', AccountImport::STATUS_FAILED)
                ->where('going', false)
                ->where('folder', config('hosting.backups.dir')));

        $reseller = User::factory()->reseller()->create();
        $this->actingAs($reseller)->get(route('admin.transfers.imports.index'))->assertForbidden();
    }

    public function test_an_import_shows_how_the_restore_of_its_account_went()
    {
        $done = AccountRestore::factory()->create(['status' => AccountRestore::STATUS_RESTORING, 'skipped' => ['shop.cptest1.example: Its domain did not come back.']]);
        Task::create(['user_id' => $done->user_id, 'action' => 'backup.server_restore', 'payload' => [], 'status' => TaskStatus::Success])
            ->forceFill(['output' => ['files' => ['files' => 10, 'skipped' => 2, 'refused' => 1], 'databases' => []]])->save();
        AccountImport::factory()->create(['status' => AccountImport::STATUS_RESTORING, 'server_backup_id' => $done->server_backup_id, 'user_id' => $done->user_id, 'notes' => ['DNS zones are made new here.']]);

        $broken = AccountRestore::factory()->create(['status' => AccountRestore::STATUS_RESTORING]);
        Task::create(['user_id' => $broken->user_id, 'action' => 'backup.server_restore', 'payload' => [], 'status' => TaskStatus::Failed])->forceFill(['error' => 'disk full'])->save();
        AccountImport::factory()->create(['status' => AccountImport::STATUS_RESTORING, 'server_backup_id' => $broken->server_backup_id, 'user_id' => $broken->user_id]);

        $this->actingAs($this->admin)->get(route('admin.transfers.imports.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('imports.0.status', 'failed')
                ->where('imports.0.error', 'disk full')
                ->where('imports.1.status', 'completed')
                ->where('imports.1.notes', [
                    'DNS zones are made new here.',
                    'shop.cptest1.example: Its domain did not come back.',
                    'Files and folders of the backup not restored because something of another kind was already in their place: 2.',
                    'Entries of the backup not restored because they are not files, folders or links, or their names cannot be used here: 1.',
                ])
                ->where('going', false));

        // A restore still running keeps the page refreshing itself.
        Task::query()->where('user_id', $done->user_id)->update(['status' => TaskStatus::Running]);

        $this->actingAs($this->admin)->get(route('admin.transfers.imports.index'))
            ->assertInertia(fn (Assert $page) => $page->where('imports.1.status', 'restoring')->where('going', true));
    }

    public function test_an_import_is_queued_for_a_file_in_the_folder_only()
    {
        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => 'cpmove-gone.tar.gz', 'password' => 'Kata-Sandi-Baru-2026'])
            ->assertSessionHasErrors(['file' => 'This file is not in the backups folder.']);

        // The minimum the administrator set for accounts counts here too.
        Setting::query()->create(['key' => ServerSettingsService::PASSWORD_MIN_LENGTH, 'value' => ['user' => 20]]);
        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => self::FILE, 'username' => 'baru', 'password' => 'Kata-Sandi-Baru-26'])
            ->assertSessionHasErrors('password');

        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => self::FILE, 'username' => 'baru', 'password' => 'Kata-Sandi-Baru-2026'])
            ->assertSessionHasNoErrors();

        $import = AccountImport::query()->sole();
        $this->assertSame([self::FILE, 'baru', AccountImport::STATUS_QUEUED, $this->admin->id], [$import->file, $import->username, $import->status, $import->actor_id]);
        $this->assertTrue(Hash::check('Kata-Sandi-Baru-2026', (string) $import->password_hash));
        Queue::assertPushed(ImportAccount::class, fn (ImportAccount $job): bool => $job->import->is($import));
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.import_started', 'actor_id' => $this->admin->id]);

        // The same file is not imported twice at once.
        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => self::FILE, 'username' => 'lain', 'password' => 'Kata-Sandi-Baru-2026'])
            ->assertSessionHasErrors(['file' => 'This file is being imported already.']);
    }

    public function test_an_import_turns_the_cpanel_account_into_one_here()
    {
        $package = Package::factory()->for($this->admin, 'owner')->create();
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id, 'package_id' => $package->id]);

        app(AccountImportService::class)->run($import);

        $import->refresh();
        $this->assertSame([AccountImport::STATUS_RESTORING, null, 'cpanel', 'cptest1'], [$import->status, $import->password_hash, $import->source, $import->source_user], (string) $import->error);

        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        $this->assertSame(['cpanel', self::FILE, 'cpmove-cptest1', 'cPanel'], [$converted['kind'], $converted['source'], $converted['top'], $converted['manifest']['source']]);
        $this->assertMatchesRegularExpression('/^cptest1-2026-11-14-\d{6}-cpanel\.tar\.gz$/', $converted['name']);
        $this->assertSame(['format' => 1, 'username' => 'cptest1', 'files' => true, 'email' => true, 'databases' => ['cptest1_shop']], array_intersect_key($converted['manifest'], array_flip(['format', 'username', 'files', 'email', 'databases'])));

        $settings = $converted['settings'];
        $this->assertSame([
            ['name' => 'cptest1.example', 'type' => 'domain', 'parent' => null, 'pointer_mode' => null, 'php_version' => '8.2', 'document_root' => null, 'is_primary' => true],
            ['name' => 'addon.example', 'type' => 'domain', 'parent' => null, 'pointer_mode' => null, 'php_version' => null, 'document_root' => null, 'is_primary' => false],
            ['name' => 'blog.cptest1.example', 'type' => 'subdomain', 'parent' => 'cptest1.example', 'pointer_mode' => null, 'php_version' => '8.2', 'document_root' => null, 'is_primary' => false],
            ['name' => 'alias.example', 'type' => 'pointer', 'parent' => 'cptest1.example', 'pointer_mode' => 'alias', 'php_version' => null, 'document_root' => null, 'is_primary' => false],
        ], $settings['domains']);
        $this->assertSame([['from' => 'cptest1_shop', 'to' => 'cptest1_shop']], $converted['databases']);
        $this->assertSame([['name' => 'cptest1_wp', 'password_hash' => $this->databaseHash('wp-secret'), 'databases' => ['cptest1_shop']]], $settings['database_users']);
        $this->assertSame([
            ['domain' => 'cptest1.example', 'local_part' => 'info', 'password_hash' => $this->mailboxHash('info'), 'quota_mb' => 500],
            ['domain' => 'addon.example', 'local_part' => 'sales', 'password_hash' => $this->mailboxHash('sales'), 'quota_mb' => null],
        ], $settings['mailboxes']);
        $this->assertSame([
            ['domain' => 'cptest1.example', 'local_part' => 'billing', 'destinations' => ['owner@example.net']],
            ['domain' => 'cptest1.example', 'local_part' => 'hook', 'destinations' => ['boss@example.net']],
        ], $settings['forwarders']);
        $this->assertSame([
            ['schedule' => '*/30 * * * *', 'command' => 'php /home/cptest1/domains/addon.example/public_html/cron.php', 'description' => 'cPanel', 'enabled' => true],
            ['schedule' => '@daily', 'command' => '/home/cptest1/bin/report.sh > /dev/null', 'description' => 'cPanel', 'enabled' => true],
        ], $settings['cron_jobs']);
        $this->assertSame([
            ['from' => 'public_html', 'to' => 'domains/cptest1.example/public_html', 'mail' => false],
            ['from' => 'public_html/addon.example', 'to' => 'domains/addon.example/public_html', 'mail' => false],
            ['from' => 'public_html/blog.cptest1.example', 'to' => 'domains/blog.cptest1.example/public_html', 'mail' => false],
            ['from' => 'mail/cptest1.example/info', 'to' => 'imap/cptest1.example/info/Maildir', 'mail' => true],
            ['from' => 'mail/addon.example/sales', 'to' => 'imap/addon.example/sales/Maildir', 'mail' => true],
            // cPanel's own files and what the panel here keeps are left out
            // on purpose, so the conversion can tell them from files lost.
            ['from' => '.cpanel', 'to' => '', 'mail' => false],
            ['from' => '.ssh', 'to' => '', 'mail' => false],
            ['from' => 'bin', 'to' => 'bin', 'mail' => false],
            ['from' => 'domains', 'to' => '', 'mail' => false],
            ['from' => 'etc', 'to' => '', 'mail' => false],
            ['from' => 'mail', 'to' => '', 'mail' => false],
            ['from' => 'www', 'to' => '', 'mail' => false],
        ], $converted['rules']);

        $this->assertSame([
            'addon.example used PHP 7.4, which this server does not have: it gets the default version.',
            'Mailbox team@blog.cptest1.example is left out: mail here is for domains, not subdomains or parked domains.',
            'SSH keys (.ssh) are left out: add them again in the panel.',
            'The folder domains of the old home is left out: the panel uses that name.',
            'Database user cptest1_new is left out: its password cannot be moved; make it again.',
            'The cPanel login cptest1 to MySQL is not moved: websites that sign in with it need another database user.',
            'Forwarder hook@cptest1.example loses |/usr/local/bin/php /home/cptest1/hook.php: only forwarding to addresses comes along.',
            'The catch-all of addon.example is left out: set it again in the panel.',
            'Forwarder news@blog.cptest1.example is left out: mail here is for domains, not subdomains or parked domains.',
            'Cron job "echo up" is left out: its schedule @reboot does not exist here.',
            'Cron jobs changed to use the folders here: 1.',
            'DNS zones are made new here: records added by hand in the old panel (such as MX or TXT) must be added again.',
        ], $import->notes);

        $account = User::query()->where('username', 'cptest1')->sole();
        $this->assertSame([AccountStatus::Pending, 'cptest1@example.net', $package->id, $this->admin->id, $import->user_id], [$account->status, $account->email, $account->package_id, $account->owner_id, $account->id]);
        $this->assertTrue(Hash::check('Kata-Sandi-Baru-2026', $account->password));
        $this->assertSame('cptest1.example', $account->domains()->where('is_primary', true)->value('name'));
        $this->assertSame(AccountRestore::STATUS_WAITING, AccountRestore::query()->sole()->status);
        $backup = ServerBackup::query()->findOrFail($import->server_backup_id);
        $this->assertSame(['cptest1', $converted['name']], [$backup->username, $backup->name]);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'backup.imported', 'actor_id' => $this->admin->id]);
    }

    public function test_an_account_imported_under_another_username_gets_its_names()
    {
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id, 'username' => 'baru', 'email' => 'baru@example.com']);

        app(AccountImportService::class)->run($import);

        $this->assertSame(AccountImport::STATUS_RESTORING, $import->refresh()->status, (string) $import->error);
        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');

        $this->assertSame([['from' => 'cptest1_shop', 'to' => 'baru_shop']], $converted['databases']);
        $this->assertSame(['baru_shop'], $converted['manifest']['databases']);
        $this->assertSame(['baru_wp'], array_column($converted['settings']['database_users'], 'name'));
        $this->assertSame(['baru_shop'], $converted['settings']['database_users'][0]['databases']);
        $this->assertSame([
            'php /home/baru/domains/addon.example/public_html/cron.php',
            '/home/baru/bin/report.sh > /dev/null',
        ], array_column($converted['settings']['cron_jobs'], 'command'));
        $this->assertContains('Database cptest1_shop is now baru_shop.', $import->notes);
        $this->assertContains('Database user cptest1_wp is now baru_wp.', $import->notes);
        $this->assertSame('baru@example.com', User::query()->where('username', 'baru')->sole()->email);
    }

    public function test_an_import_notes_the_entries_the_agent_left_out_by_name()
    {
        // The agent reports the names it dropped (quoted, so odd bytes such as
        // a non-UTF-8 byte are safe to show) in the convert result; the import
        // turns them into a note for the administrator.
        $this->answers['backup.import_convert'] = fn (array $params): array => [
            'name' => $params['name'],
            'size' => 52000,
            'manifest' => (string) json_encode($params['manifest']),
            'settings' => (string) json_encode($params['settings']),
            'refused' => 2,
            'refused_names' => ['"caf\xe9.txt"', '"/etc/evil"'],
        ];
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        $this->assertSame(AccountImport::STATUS_RESTORING, $import->refresh()->status, (string) $import->error);
        $this->assertContains(
            'Some files of the home were left out because their names cannot be used here: "caf\xe9.txt", "/etc/evil".',
            $import->notes
        );
    }

    public function test_the_main_website_keeps_its_files_without_its_userdata()
    {
        $inspection = $this->inspection();
        unset($inspection['files']['userdata/cptest1.example']);
        $this->answers['backup.import_inspect'] = $inspection;
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        $this->assertSame(['from' => 'public_html', 'to' => 'domains/cptest1.example/public_html', 'mail' => false], $converted['rules'][0]);
        $this->assertNull($converted['settings']['domains'][0]['php_version']);
    }

    public function test_an_import_turns_the_directadmin_account_into_one_here()
    {
        $this->answers['backup.import_inspect'] = $this->directAdminInspection();
        $import = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id]);
        $this->answers['backup.server_list'] = ['backups' => [['name' => 'user.admin.datest1.tar.zst', 'size' => 11833, 'modified' => 1794728100]]];

        app(AccountImportService::class)->run($import);

        $import->refresh();
        $this->assertSame([AccountImport::STATUS_RESTORING, 'directadmin', 'datest1'], [$import->status, $import->source, $import->source_user], (string) $import->error);

        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        $this->assertSame(['directadmin', '', 'DirectAdmin'], [$converted['kind'], $converted['top'], $converted['manifest']['source']]);
        $this->assertMatchesRegularExpression('/^datest1-2026-11-14-\d{6}-directadmin\.tar\.gz$/', $converted['name']);

        // A subdomain in the folder of its domain stays there, and is served
        // from it, as DirectAdmin did.
        $settings = $converted['settings'];
        $this->assertSame([
            ['name' => 'datest1.example', 'type' => 'domain', 'parent' => null, 'pointer_mode' => null, 'php_version' => null, 'document_root' => null, 'is_primary' => true],
            ['name' => 'datest2.example', 'type' => 'domain', 'parent' => null, 'pointer_mode' => null, 'php_version' => null, 'document_root' => null, 'is_primary' => false],
            ['name' => 'blog.datest1.example', 'type' => 'subdomain', 'parent' => 'datest1.example', 'pointer_mode' => null, 'php_version' => null, 'document_root' => null, 'is_primary' => false],
            ['name' => 'old.datest1.example', 'type' => 'subdomain', 'parent' => 'datest1.example', 'pointer_mode' => null, 'php_version' => null, 'document_root' => 'domains/datest1.example/public_html/old', 'is_primary' => false],
            ['name' => 'alias.example', 'type' => 'pointer', 'parent' => 'datest1.example', 'pointer_mode' => 'alias', 'php_version' => null, 'document_root' => null, 'is_primary' => false],
            ['name' => 'moved.example', 'type' => 'pointer', 'parent' => 'datest1.example', 'pointer_mode' => 'redirect', 'php_version' => null, 'document_root' => null, 'is_primary' => false],
        ], $settings['domains']);
        $this->assertSame([['from' => 'datest1_shop', 'to' => 'datest1_shop']], $converted['databases']);
        $this->assertSame([['name' => 'datest1_wp', 'password_hash' => $this->databaseHash('wp-secret'), 'databases' => ['datest1_shop']]], $settings['database_users']);
        $this->assertSame([
            ['domain' => 'datest1.example', 'local_part' => 'info', 'password_hash' => $this->mailboxHash('info'), 'quota_mb' => 500],
            ['domain' => 'datest2.example', 'local_part' => 'sales', 'password_hash' => $this->mailboxHash('sales'), 'quota_mb' => null],
        ], $settings['mailboxes']);
        $this->assertSame([['domain' => 'datest1.example', 'local_part' => 'billing', 'destinations' => ['owner@example.net']]], $settings['forwarders']);
        $this->assertSame([['schedule' => '*/15 * * * *', 'command' => 'php /home/datest1/domains/datest1.example/public_html/cron.php', 'description' => 'DirectAdmin', 'enabled' => true]], $settings['cron_jobs']);
        // domains/ comes as it is, with what each website keeps beside its
        // public_html.
        $this->assertSame([
            ['from' => 'domains', 'to' => 'domains', 'mail' => false],
            ['from' => 'imap/datest1.example/info', 'to' => 'imap/datest1.example/info', 'mail' => true],
            ['from' => 'imap/datest2.example/sales', 'to' => 'imap/datest2.example/sales', 'mail' => true],
            ['from' => '.bashrc', 'to' => '.bashrc', 'mail' => false],
            ['from' => '.ssh', 'to' => '', 'mail' => false],
            ['from' => 'Maildir', 'to' => '', 'mail' => false],
            ['from' => 'imap', 'to' => '', 'mail' => false],
            ['from' => 'private', 'to' => 'private', 'mail' => false],
        ], $converted['rules']);

        $this->assertSame([
            'datest2.example used PHP option 4 of DirectAdmin, whose version the backup does not name: it gets the default version. Name the versions of the DirectAdmin options when importing, or choose its version again.',
            'SSH keys (.ssh) are left out: add them again in the panel.',
            'The automatic replies of datest2.example are left out: set them again in the panel.',
            'The catch-all of datest2.example is left out: set it again in the panel.',
            'Cron job "echo up" is left out: its schedule @reboot does not exist here.',
            'Cron jobs changed to use the folders here: 1.',
            'DNS zones are made new here: records added by hand in the old panel (such as MX or TXT) must be added again.',
        ], $import->notes);

        $account = User::query()->where('username', 'datest1')->sole();
        $this->assertSame(['owner@example.net', 'datest1.example'], [$account->email, $account->domains()->where('is_primary', true)->value('name')]);
        $this->assertSame('domains/datest1.example/public_html/old', $account->domains()->where('name', 'old.datest1.example')->value('document_root'));
    }

    public function test_a_directadmin_domain_without_public_html_is_served_from_its_app()
    {
        // DirectAdmin served datest1.example from the public folder of the
        // app beside it, through its custom httpd configuration, which the
        // backup does not carry: the backup has no public_html for it.
        $inspection = $this->directAdminInspection();
        $inspection['folders'] = [
            ['name' => 'domains/blog.datest1.example', 'type' => 'directory', 'bytes' => 30],
            ['name' => 'domains/blog.datest1.example/public_html', 'type' => 'directory', 'bytes' => 30],
            ['name' => 'domains/datest1.example', 'type' => 'directory', 'bytes' => 9000],
            ['name' => 'domains/datest1.example/logs', 'type' => 'directory', 'bytes' => 1500],
            ['name' => 'domains/datest1.example/private_html', 'type' => 'directory', 'bytes' => 300],
            ['name' => 'domains/datest1.example/shop', 'type' => 'directory', 'bytes' => 7000],
            ['name' => 'domains/datest1.example/stats', 'type' => 'directory', 'bytes' => 200],
            ['name' => 'domains/datest2.example', 'type' => 'directory', 'bytes' => 100],
            ['name' => 'domains/datest2.example/public_html', 'type' => 'directory', 'bytes' => 100],
            ['name' => 'domains/datest2.example/stats', 'type' => 'link', 'bytes' => 0],
        ];
        $inspection['web_folders'] = [
            'domains/blog.datest1.example/public_html',
            'domains/datest1.example/shop/public',
            'domains/datest1.example/shop/vendor/someone/demo',
            'domains/datest1.example/stats/2026',
            'domains/datest2.example/public_html',
        ];
        $this->answers['backup.import_inspect'] = $inspection;
        $this->answers['backup.server_list'] = ['backups' => [['name' => 'user.admin.datest1.tar.zst', 'size' => 11833, 'modified' => 1794728100]]];
        $import = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        $import->refresh();
        $this->assertSame(AccountImport::STATUS_RESTORING, $import->status, (string) $import->error);

        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        $this->assertSame('domains/datest1.example/shop/public', $converted['settings']['domains'][0]['document_root']);
        $this->assertSame([
            ['from' => 'domains', 'to' => 'domains', 'mail' => false],
            ['from' => 'domains/datest1.example/logs', 'to' => '', 'mail' => false],
            ['from' => 'domains/datest1.example/stats', 'to' => '', 'mail' => false],
        ], array_slice($converted['rules'], 0, 3));

        $this->assertContains('datest1.example has no public_html in the backup, so DirectAdmin served it from another folder: it is served from domains/datest1.example/shop/public, its folder with a home page. Check that this is the right one.', $import->notes);
        $this->assertContains('datest1.example had a folder of its own for HTTPS, private_html: here HTTPS serves the same folder as HTTP, so private_html is kept but not served.', $import->notes);

        // The restore serves the domain from there.
        $account = User::query()->where('username', 'datest1')->sole();
        $this->assertSame('domains/datest1.example/shop/public', $account->domains()->where('is_primary', true)->value('document_root'));

        // With two apps, the importer does not guess.
        $inspection['web_folders'][] = 'domains/datest1.example/landing';
        $inspection['web_folders'][] = 'domains/datest1.example/api/public';
        $this->answers['backup.import_inspect'] = $inspection;
        $again = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id, 'username' => 'datest9']);
        Domain::query()->where('user_id', $account->id)->delete();

        app(AccountImportService::class)->run($again);

        [, $converted] = collect($this->agentCalls)->last(fn (array $call): bool => $call[0] === 'backup.import_convert');
        $this->assertNull($converted['settings']['domains'][0]['document_root']);
        $this->assertContains('datest1.example has no public_html in the backup, so DirectAdmin served it from another folder: choose its website folder in Domains, such as domains/datest1.example/api/public, domains/datest1.example/landing, domains/datest1.example/shop/public.', $again->refresh()->notes);
    }

    public function test_an_imported_website_waits_for_its_files_without_a_default_page()
    {
        // DirectAdmin served datest1.example from its app's public folder,
        // whose index.php comes with the restore: a default page made there
        // before it would stay beside it.
        $inspection = $this->directAdminInspection();
        $inspection['folders'] = [
            ['name' => 'domains/blog.datest1.example', 'type' => 'directory', 'bytes' => 30],
            ['name' => 'domains/blog.datest1.example/public_html', 'type' => 'directory', 'bytes' => 30],
            ['name' => 'domains/datest1.example', 'type' => 'directory', 'bytes' => 9000],
            ['name' => 'domains/datest1.example/shop', 'type' => 'directory', 'bytes' => 7000],
            ['name' => 'domains/datest2.example', 'type' => 'directory', 'bytes' => 100],
            ['name' => 'domains/datest2.example/public_html', 'type' => 'directory', 'bytes' => 100],
        ];
        $inspection['web_folders'] = ['domains/blog.datest1.example/public_html', 'domains/datest1.example/shop/public', 'domains/datest2.example/public_html'];
        $this->answers['backup.import_inspect'] = $inspection;
        $this->answers['backup.server_list'] = ['backups' => [['name' => 'user.admin.datest1.tar.zst', 'size' => 11833, 'modified' => 1794728100]]];
        $import = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        $account = User::query()->where('username', 'datest1')->sole();
        $created = Task::query()->where('user_id', $account->id)->where('action', 'account.create')->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));

        $websites = Task::query()->where('action', 'web.apply_domain')->get()->keyBy('payload.domain');
        $this->assertSame(['domains/datest1.example/shop/public', true], [$websites['datest1.example']->payload['root'], $websites['datest1.example']->payload['no_default_page'] ?? null]);
        $this->assertTrue($websites['datest2.example']->payload['no_default_page'] ?? null);
        $this->assertTrue($websites['old.datest1.example']->payload['no_default_page'] ?? null);
        $this->assertArrayNotHasKey('no_default_page', $websites['alias.example']->payload);
        $this->assertGreaterThan($websites->max('id'), Task::query()->where('action', 'backup.server_restore')->sole()->id);
    }

    public function test_a_directadmin_public_html_that_links_elsewhere_is_served_from_its_folder()
    {
        // A link in the place of public_html would stop the panel from
        // setting the website up, so the website is served from the folder
        // the link leads to, or, without one it may serve, gets its own.
        $inspection = $this->directAdminInspection();
        $inspection['folders'] = [
            ['name' => 'domains/datest1.example', 'type' => 'directory', 'bytes' => 9000],
            ['name' => 'domains/datest1.example/public_html', 'type' => 'link', 'bytes' => 0, 'target' => 'shop/public'],
            ['name' => 'domains/datest2.example', 'type' => 'directory', 'bytes' => 100],
            ['name' => 'domains/datest2.example/public_html', 'type' => 'link', 'bytes' => 0, 'target' => '../../../etc'],
        ];
        $this->answers['backup.import_inspect'] = $inspection;
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        $this->assertSame(['domains/datest1.example/shop/public', null], array_column(array_slice($converted['settings']['domains'], 0, 2), 'document_root'));
        $this->assertContains(['from' => 'domains/datest2.example/public_html', 'to' => '', 'mail' => false], $converted['rules']);
        $this->assertContains('datest1.example had its public_html link to domains/datest1.example/shop/public: it is served from that folder.', $import->refresh()->notes);
        $this->assertContains('datest2.example had its public_html link to ../../../etc, which cannot be a website folder here: the link is left out, and the domain gets an empty public_html.', $import->notes);
    }

    public function test_directadmin_php_options_get_the_versions_the_administrator_named()
    {
        $this->answers['backup.import_inspect'] = $this->directAdminInspection();
        $this->answers['backup.server_list'] = ['backups' => [['name' => 'user.admin.datest1.tar.zst', 'size' => 11833, 'modified' => 1794728100]]];

        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => 'user.admin.datest1.tar.zst', 'password' => 'Kata-Sandi-Baru-2026', 'php_versions' => ['1' => '8.3', '4' => '7.4']])
            ->assertSessionHasErrors('php_versions.4');
        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => 'user.admin.datest1.tar.zst', 'password' => 'Kata-Sandi-Baru-2026', 'php_versions' => ['5' => '8.3']])
            ->assertSessionHasErrors('php_versions');
        $this->actingAs($this->admin)->post(route('admin.transfers.imports.store'), ['file' => 'user.admin.datest1.tar.zst', 'password' => 'Kata-Sandi-Baru-2026', 'php_versions' => ['1' => '8.3', '2' => '', '4' => '8.1']])
            ->assertSessionHasNoErrors();

        $import = AccountImport::query()->sole();
        $this->assertSame(['1' => '8.3', '4' => '8.1'], $import->php_versions);

        app(AccountImportService::class)->run($import);

        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        // datest2 ran option 4; the subdomains run their domain's, unless
        // their own override names one.
        $this->assertSame([
            'datest1.example' => '8.3', 'datest2.example' => '8.1', 'blog.datest1.example' => '8.3', 'old.datest1.example' => '8.3', 'alias.example' => null, 'moved.example' => null,
        ], array_column($converted['settings']['domains'], 'php_version', 'name'));
        $this->assertEmpty(array_filter($import->refresh()->notes ?? [], fn (string $note): bool => str_contains($note, 'PHP')));
    }

    public function test_a_package_too_small_for_the_account_is_refused_before_the_restore()
    {
        $inspection = $this->directAdminInspection();
        $inspection['disk'] = 6 * 1048576;
        $inspection['files']['backup/user.usage'] = "quota=700.5\ninode=90\n";
        $this->answers['backup.import_inspect'] = $inspection;
        $this->answers['backup.server_list'] = ['backups' => [['name' => 'user.admin.datest1.tar.zst', 'size' => 11833, 'modified' => 1794728100]]];

        // Too little disk space: refused before hours of converting.
        $tiny = Package::factory()->for($this->admin, 'owner')->create(['name' => 'Tiny', 'disk_mb' => 2, 'inodes' => null]);
        $import = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id, 'package_id' => $tiny->id]);

        app(AccountImportService::class)->run($import);

        $this->assertSame([AccountImport::STATUS_FAILED, 'The account needs about 6 MB of disk space here, but the package Tiny allows 2 MB. Choose a larger package and import again.'], [$import->refresh()->status, $import->error]);
        $this->assertNull(collect($this->agentCalls)->firstWhere(0, 'backup.import_convert'));

        // Too few files and folders, which only the conversion counts: the
        // converted backup stays for a restore on a larger package.
        $this->answers['backup.import_convert'] = fn (array $params): array => [
            'name' => $params['name'],
            'size' => 52000,
            'manifest' => (string) json_encode($params['manifest']),
            'settings' => (string) json_encode($params['settings']),
            'read' => 80, 'read_bytes' => 12735, 'entries' => 70, 'created' => 1, 'disk' => 5 * 1048576,
        ];
        $few = Package::factory()->for($this->admin, 'owner')->create(['name' => 'Few', 'disk_mb' => 100, 'inodes' => 50]);
        $import = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id, 'package_id' => $few->id]);

        app(AccountImportService::class)->run($import);

        $import->refresh();
        $backup = ServerBackup::query()->sole();
        $this->assertSame(AccountImport::STATUS_FAILED, $import->status);
        $this->assertSame("The account has 72 files and folders, but the package Few allows 50. The converted backup {$backup->name} is kept: restore it on a larger package in Backups, or import again.", $import->error);
        $this->assertSame($backup->id, $import->server_backup_id);
        $this->assertContains('DirectAdmin counted 700.5 MB and 90 files for the account, more than the package Few allows; the files the import brings take less, and are checked again before the restore.', $import->notes);
        $this->assertFalse(User::query()->where('username', 'datest1')->exists());

        // A package that fits lets it through.
        $roomy = Package::factory()->for($this->admin, 'owner')->create(['name' => 'Roomy', 'disk_mb' => 1000, 'inodes' => 1000]);
        $import = AccountImport::factory()->create(['file' => 'user.admin.datest1.tar.zst', 'actor_id' => $this->admin->id, 'package_id' => $roomy->id]);
        ServerBackup::query()->delete();

        app(AccountImportService::class)->run($import);

        $this->assertSame(AccountImport::STATUS_RESTORING, $import->refresh()->status, (string) $import->error);
    }

    public function test_a_conversion_that_reads_the_backup_differently_fails_and_leaves_nothing()
    {
        $this->answers['backup.import_convert'] = fn (array $params): array => [
            'name' => $params['name'],
            'size' => 26000,
            'manifest' => (string) json_encode($params['manifest']),
            'settings' => (string) json_encode($params['settings']),
            'read' => 61, 'read_bytes' => 6000, 'entries' => 61,
        ];
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        $import->refresh();
        $this->assertSame(AccountImport::STATUS_FAILED, $import->status);
        $this->assertSame('The backup read differently the second time: 120 files and folders (12.6 KB) at first, 61 (5.9 KB) now. It may be damaged, or it changed during the import: copy it here again and import it again.', $import->error);
        [, $converted] = collect($this->agentCalls)->firstWhere(0, 'backup.import_convert');
        [, $deleted] = collect($this->agentCalls)->firstWhere(0, 'backup.server_delete');
        $this->assertSame([$converted['name']], $deleted['names']);
        $this->assertSame(0, ServerBackup::query()->count());
        $this->assertFalse(User::query()->where('username', 'cptest1')->exists());
    }

    public function test_an_import_notes_everything_the_conversion_left_out_or_changed()
    {
        $this->answers['backup.import_convert'] = fn (array $params): array => [
            'name' => $params['name'],
            'size' => 52000,
            'manifest' => (string) json_encode($params['manifest']),
            'settings' => (string) json_encode($params['settings']),
            'read' => 120, 'read_bytes' => 12860, 'entries' => 100, 'dropped' => 20, 'disk' => 400000, 'created' => 1,
            'left_out' => [
                ['path' => 'laravel', 'reason' => 'unclaimed', 'entries' => 9, 'bytes' => 5242880],
                ['path' => 'mail', 'reason' => 'omitted', 'entries' => 6, 'bytes' => 1200],
                ['path' => '.cpanel', 'reason' => 'omitted', 'entries' => 2, 'bytes' => 300],
                ['path' => 'public_html/fifo', 'reason' => 'type', 'entries' => 1, 'bytes' => 0],
                ['path' => 'public_html/img', 'reason' => 'link', 'entries' => 1, 'bytes' => 0],
                ['path' => 'public_html/node_modules', 'reason' => 'link-limit', 'entries' => 3, 'bytes' => 0],
                ['path' => 'imap/cptest1.example/info', 'reason' => 'cache', 'entries' => 1, 'bytes' => 20],
            ],
            'links' => 2, 'link_bytes' => 2048,
            'htaccess' => [
                ['path' => 'domains/cptest1.example/public_html/.htaccess', 'moved' => ['memory_limit', 'upload_max_filesize'], 'guarded' => ['include_path'], 'php_off' => false],
                ['path' => 'domains/cptest1.example/public_html/uploads/.htaccess', 'moved' => [], 'guarded' => [], 'php_off' => true],
                ['path' => 'domains/cptest1.example/.htaccess', 'moved' => ['max_input_vars'], 'guarded' => [], 'php_off' => false],
            ],
            'htaccess_count' => 3,
        ];
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        $this->assertSame(AccountImport::STATUS_RESTORING, $import->refresh()->status, (string) $import->error);
        $notes = array_slice($import->notes, -10);
        $this->assertSame([
            'laravel is left out (5 MB in 9 files): no website, mailbox or folder of the import takes it.',
            'public_html/fifo: 1 entries are left out because they are not files, folders or links (such as devices or pipes).',
            'public_html/img: 1 hard links are left out because the files they link to are not in the backup.',
            'public_html/node_modules: 3 hard links are left out because the backup holds more hard links than one import copies: copy these files again by hand.',
            "Left out on purpose, as the old panel's own files or the mail of what is not made here: mail, .cpanel (1.5 KB in 8 files).",
            'Hard links copied as files of their own: 2 (2 KB).',
            'PHP settings of domains/cptest1.example/public_html/.htaccess moved to .user.ini in its folder, because PHP-FPM ignores php_value and php_flag in .htaccess: memory_limit, upload_max_filesize.',
            'PHP settings of domains/cptest1.example/public_html/.htaccess that cannot move to .user.ini now only apply with mod_php, which this server does not run: include_path. Set them again in the PHP settings of the website.',
            'domains/cptest1.example/public_html/uploads/.htaccess turned PHP off in its folder (engine off), which PHP-FPM cannot do for a folder: PHP files there are refused instead.',
            'PHP settings of domains/cptest1.example/.htaccess moved to .user.ini in its folder, but that folder is above every website folder, where PHP-FPM does not read it: set them again in the PHP settings of the website: max_input_vars.',
        ], $notes);
    }

    public function test_an_import_stops_before_converting_what_cannot_be_made_here()
    {
        User::factory()->create(['username' => 'cptest1']);
        $taken = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($taken);

        $this->assertSame([AccountImport::STATUS_FAILED, 'The username cptest1 is taken; enter another username.', null], [$taken->refresh()->status, $taken->error, $taken->password_hash]);

        $staff = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id, 'username' => 'lain', 'email' => $this->admin->email]);

        app(AccountImportService::class)->run($staff);

        $this->assertSame("An administrator or reseller uses the email address {$this->admin->email}; enter another one.", $staff->refresh()->error);

        Domain::factory()->create(['name' => 'cptest1.example']);
        $domain = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id, 'username' => 'baru']);

        app(AccountImportService::class)->run($domain);

        $this->assertSame('The domain cptest1.example is on this server already.', $domain->refresh()->error);
        $this->assertNull(collect($this->agentCalls)->firstWhere(0, 'backup.import_convert'));
        $this->assertFalse(User::query()->where('username', 'baru')->exists());
    }

    public function test_a_file_that_is_not_a_backup_of_either_panel_fails_the_import()
    {
        $this->answers['backup.import_inspect'] = new AgentException('the file is not a cPanel or DirectAdmin backup', reason: 'invalid');
        $import = AccountImport::factory()->create(['file' => self::FILE, 'actor_id' => $this->admin->id]);

        app(AccountImportService::class)->run($import);

        $this->assertSame([AccountImport::STATUS_FAILED, 'the file is not a cPanel or DirectAdmin backup'], [$import->refresh()->status, $import->error]);
    }

    public function test_an_import_whose_job_died_fails_after_a_while()
    {
        $import = AccountImport::factory()->create(['status' => AccountImport::STATUS_CONVERTING]);
        $this->travel(14)->hours();

        app(AccountImportService::class)->closeStale();

        $this->assertSame([AccountImport::STATUS_FAILED, 'The import did not finish.'], [$import->refresh()->status, $import->error]);
    }

    /**
     * What the agent reads in a cPanel backup of cptest1: a main domain,
     * an addon domain, a subdomain and a parked domain, a database with
     * its users, mailboxes, forwarders and cron jobs.
     *
     * @return array<string, mixed>
     */
    private function inspection(): array
    {
        $auth = [
            'cptest1_wp' => ['localhost' => ['auth_plugin' => 'mysql_native_password', 'pass_hash' => bin2hex($this->databaseHash('wp-secret'))]],
            'cptest1_new' => ['localhost' => ['auth_plugin' => 'caching_sha2_password', 'pass_hash' => bin2hex('$A$005$salt')]],
        ];

        return [
            'kind' => 'cpanel',
            'top' => 'cpmove-cptest1',
            'files' => [
                'cp/cptest1' => "USER=cptest1\nDNS=cptest1.example\nCONTACTEMAIL=cptest1@example.net\nIP=203.0.113.10\n",
                'userdata/main' => "---\naddon_domains:\n  addon.example: addon.cptest1.example\nmain_domain: cptest1.example\nparked_domains:\n  - alias.example\nsub_domains:\n  - blog.cptest1.example\n  - addon.cptest1.example\n",
                'userdata/cptest1.example' => "---\ncustomlog:\n  -\n    format: combined\n    target: /etc/apache2/logs/domlogs/cptest1.example\ndocumentroot: /home/cptest1/public_html\nhomedir: /home/cptest1\nphpversion: ea-php82\nservername: cptest1.example\n",
                'userdata/addon.cptest1.example' => "---\ndocumentroot: /home/cptest1/public_html/addon.example\nhomedir: /home/cptest1\nphpversion: ea-php74\n",
                'userdata/blog.cptest1.example' => "---\ndocumentroot: /home/cptest1/public_html/blog.cptest1.example\nhomedir: /home/cptest1\nphpversion: ea-php82\n",
                'va/cptest1.example' => "billing@cptest1.example: owner@example.net\nhook@cptest1.example: \"|/usr/local/bin/php /home/cptest1/hook.php\",boss@example.net\n*: cptest1\n",
                'va/addon.example' => "*: someone@example.org\n",
                'va/blog.cptest1.example' => "news@blog.cptest1.example: owner@example.net\n",
                'cron/cptest1' => "# DO NOT EDIT THIS FILE\nSHELL=\"/usr/local/cpanel/bin/jailshell\"\nMAILTO=\"\"\n*/30 * * * * /usr/local/bin/ea-php82 /home/cptest1/public_html/addon.example/cron.php\n@daily /home/cptest1/bin/report.sh > /dev/null\n@reboot echo up\n",
                'mysql.sql' => "-- cPanel mysql backup\n"
                    ."GRANT USAGE ON *.* TO 'cptest1'@'localhost' IDENTIFIED BY PASSWORD '".$this->databaseHash('cp-secret')."';\n"
                    ."GRANT ALL PRIVILEGES ON `cptest1\\_shop`.* TO 'cptest1'@'localhost';\n"
                    ."GRANT USAGE ON *.* TO 'cptest1_wp'@'localhost';\n"
                    ."GRANT ALL PRIVILEGES ON `cptest1\\_shop`.* TO 'cptest1_wp'@'localhost';\n"
                    ."GRANT USAGE ON *.* TO 'cptest1_new'@'localhost';\n",
                'mysql.sql-auth.json' => (string) json_encode($auth),
                'homedir/etc/cptest1.example/shadow' => 'info:'.$this->mailboxHash('info').":20771::::::\n",
                'homedir/etc/cptest1.example/quota' => "info:524288000\n",
                'homedir/etc/addon.example/shadow' => 'sales:'.$this->mailboxHash('sales').":20771::::::\n",
                'homedir/etc/blog.cptest1.example/shadow' => 'team:'.$this->mailboxHash('team').":20771::::::\n",
            ],
            'databases' => [['name' => 'cptest1_shop', 'size' => 2145]],
            'home' => [
                ['name' => '.cpanel', 'type' => 'directory', 'bytes' => 100],
                ['name' => '.ssh', 'type' => 'directory', 'bytes' => 400],
                ['name' => 'bin', 'type' => 'directory', 'bytes' => 50],
                ['name' => 'domains', 'type' => 'directory', 'bytes' => 10],
                ['name' => 'etc', 'type' => 'directory', 'bytes' => 300],
                ['name' => 'mail', 'type' => 'directory', 'bytes' => 3000],
                ['name' => 'public_html', 'type' => 'directory', 'bytes' => 9000],
                ['name' => 'www', 'type' => 'link', 'bytes' => 0],
            ],
            'entries' => 120,
            'bytes' => 12860,
        ];
    }

    /**
     * What the agent reads in a DirectAdmin backup of datest1, laid out as
     * Admin Backup writes it: two domains, a subdomain in its own folder
     * and one in its domain's, an alias and a redirect, a database with its
     * user, mailboxes, a forwarder, a catch-all, automatic replies and cron
     * jobs.
     *
     * @return array<string, mixed>
     */
    private function directAdminInspection(): array
    {
        $override = 'blog='.http_build_query(['php1_select' => '1', 'public_html' => '/domains/blog.datest1.example/public_html']);

        return [
            'kind' => 'directadmin',
            'top' => '',
            'files' => [
                'backup/user.conf' => "creator=admin\ndomain=datest1.example\nemail=owner@example.net\nip=203.0.113.20\nusername=datest1\n",
                'backup/crontab.conf' => "000=*/15 * * * * /usr/local/bin/php /home/datest1/domains/datest1.example/public_html/cron.php\n001=@reboot echo up\nMAILTO=\nPATH=/usr/local/php82/bin:/usr/bin\nSHELL=/usr/bin/jailshell\n",
                'backup/datest1_shop.conf' => "accesshosts=0=localhost\ndatest1_wp=accesshosts=localhost&alter_priv=Y&passwd=".urlencode($this->databaseHash('wp-secret'))."&plugin=mysql_native_password&select_priv=Y\ndb_collation=DEFAULT_CHARACTER_SET_NAME=latin1&SCHEMA_NAME=datest1_shop\n",
                'backup/ticket.conf' => "ON=yes\n",
                'backup/datest1.example/domain.conf' => "defaultdomain=yes\ndomain=datest1.example\nphp1_select=1\n",
                'backup/datest1.example/domain.pointers' => "alias.example=type=alias\nmoved.example=type=pointer\n",
                'backup/datest1.example/subdomain.list' => "blog\nold\n",
                'backup/datest1.example/domain.subdomains.docroot.override' => $override."\n",
                'backup/datest1.example/email/passwd' => 'info:'.$this->mailboxHash('info')."\n",
                'backup/datest1.example/email/quota' => "info:524288000\n",
                'backup/datest1.example/email/aliases' => "billing:owner@example.net\ndatest1: datest1\n",
                'backup/datest1.example/email/email.conf' => "catchall=:fail:\nwhere=inbox\n",
                'backup/datest2.example/domain.conf' => "defaultdomain=no\ndomain=datest2.example\nphp1_select=4\n",
                'backup/datest2.example/email/passwd' => 'sales:'.$this->mailboxHash('sales')."\n",
                'backup/datest2.example/email/quota' => "sales:0\n",
                'backup/datest2.example/email/aliases' => "datest1: datest1\n",
                'backup/datest2.example/email/email.conf' => "catchall=someone@example.org\n",
                'backup/datest2.example/email/autoresponder.conf' => "away=1\n",
            ],
            'databases' => [['name' => 'datest1_shop', 'size' => 3000]],
            'home' => [
                ['name' => '.bashrc', 'type' => 'file', 'bytes' => 20],
                ['name' => '.ssh', 'type' => 'directory', 'bytes' => 400],
                ['name' => 'Maildir', 'type' => 'directory', 'bytes' => 300],
                ['name' => 'domains', 'type' => 'directory', 'bytes' => 9000],
                ['name' => 'imap', 'type' => 'directory', 'bytes' => 3000],
                ['name' => 'private', 'type' => 'directory', 'bytes' => 15],
            ],
            'entries' => 80,
            'bytes' => 12735,
        ];
    }

    private function mailboxHash(string $mailbox): string
    {
        return crypt($mailbox.'-secret', '$6$'.substr(md5($mailbox), 0, 16).'$');
    }

    private function databaseHash(string $password): string
    {
        return '*'.strtoupper(sha1(sha1($password, true)));
    }
}
