<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Enums\MailDomainMode;
use App\Enums\MailProvider;
use App\Events\AgentTaskFinished;
use App\Models\AccountRestore;
use App\Models\DnsRecord;
use App\Models\DnsZone;
use App\Models\Domain;
use App\Models\IpAddress;
use App\Models\MailDomain;
use App\Models\ServerBackup;
use App\Models\Task;
use App\Models\User;
use App\Services\BackupService;
use App\Services\DnsBackupService;
use App\Services\DnsService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

/**
 * The DNS records and mail settings of the domains in the backup of an
 * account, and in an account made again from one, here or on another server.
 */
class DnsRecordBackupTest extends TestCase
{
    use RefreshDatabase;

    /**
     * The server the backups were made on.
     */
    private const OLD = ['address' => '203.0.113.10', 'ipv4' => null, 'ipv6' => null, 'hostname' => 'old.example.net'];

    private User $admin;

    /**
     * @var array<string, mixed>
     */
    private array $answers = [];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        config(['hosting.public_ip' => '198.51.100.20', 'app.url' => 'https://new.example.net:2222']);

        $this->admin = User::factory()->admin()->create();
        $this->answers = ['php.versions' => ['versions' => ['8.4']]];

        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(fn (string $method): array => $this->answers[$method] ?? []);
        });
    }

    public function test_a_backup_holds_the_records_of_every_zone_but_not_the_panels_dkim_key()
    {
        $account = User::factory()->create([
            'ipv4_address_id' => IpAddress::factory()->create(['address' => '198.51.100.77']),
            'ipv6_address_id' => IpAddress::factory()->ipv6()->create(['address' => '2001:db8::77']),
        ]);
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'lama.example']);
        MailDomain::factory()->for($domain)->create(['mode' => MailDomainMode::External, 'provider' => MailProvider::Google]);
        $zone = DnsZone::factory()->for($account, 'account')->create(['name' => 'lama.example', 'domain_id' => $domain->id]);
        $this->record($zone, 'lama.example', 'MX', 'smtp.google.com', 1);
        $this->record($zone, 'rayxo._domainkey.lama.example', 'TXT', 'v=DKIM1; k=rsa; p=here');
        $this->record($zone, 'google._domainkey.lama.example', 'TXT', 'v=DKIM1; k=rsa; p=google');
        DnsZone::factory()->for($account, 'account')->create(['name' => 'empty.example']);
        DnsRecord::factory()->create();

        $settings = app(BackupService::class)->settings($account);

        $this->assertSame([
            'address' => '198.51.100.20',
            'ipv4' => '198.51.100.77',
            'ipv6' => '2001:db8::77',
            'hostname' => 'new.example.net',
            'zones' => [
                ['name' => 'lama.example', 'records' => [
                    ['name' => 'lama.example', 'type' => 'MX', 'content' => 'smtp.google.com', 'ttl' => 3600, 'priority' => 1],
                    ['name' => 'google._domainkey.lama.example', 'type' => 'TXT', 'content' => 'v=DKIM1; k=rsa; p=google', 'ttl' => 3600, 'priority' => null],
                ]],
                ['name' => 'empty.example', 'records' => []],
            ],
        ], $settings['dns']);
        $this->assertSame([['domain' => 'lama.example', 'mode' => 'external', 'provider' => 'google', 'catchall_target' => null]], $settings['mail_domains']);
    }

    public function test_the_records_of_a_zone_that_does_not_fit_are_left_out_so_the_backup_is_still_made()
    {
        $account = User::factory()->create();

        foreach (['big.example', 'second.example', 'small.example'] as $name) {
            $zone = DnsZone::factory()->for($account, 'account')->create(['name' => $name]);
            $count = $name === 'small.example' ? 1 : 1000;

            foreach (array_chunk(range(1, $count), 100) as $numbers) {
                DnsRecord::query()->insert(array_map(fn (int $number): array => ['dns_zone_id' => $zone->id, 'name' => "t{$number}.{$name}", 'type' => 'TXT', 'content' => str_repeat('x', 2500), 'ttl' => 3600], $numbers));
            }
        }

        $settings = app(BackupService::class)->settings($account);

        $this->assertSame([1000, null, 1], array_map(fn (array $zone): ?int => $zone['records'] === null ? null : count($zone['records']), $settings['dns']['zones']));
        $this->assertLessThan(DnsBackupService::MAX_BYTES * 1.1, strlen((string) json_encode($settings)));
    }

    public function test_an_account_made_again_on_the_same_server_has_exactly_the_records_it_had()
    {
        $account = User::factory()->create(['username' => 'lama']);
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'lama.example', 'is_primary' => true]);
        app(DnsService::class)->addDomain($domain, null);
        $zone = $domain->dnsZone()->sole();

        // The owner deleted a record of the template, changed one and added
        // some.
        $zone->records()->where('name', 'ftp.lama.example')->delete();
        $zone->records()->where('name', 'www.lama.example')->update(['content' => '192.0.2.8', 'ttl' => 300]);
        $this->record($zone, '*.lama.example', 'CNAME', 'shops.example.org');
        $this->record($zone, '_sip._tcp.lama.example', 'SRV', '5 5060 sip.example.org', 10);
        $this->record($zone, 'lama.example', 'CAA', '0 issue letsencrypt.org');
        $this->record($zone, 'lama.example', 'TXT', 'site-verification=Ab"c\\d é');
        $this->record($zone, 'team.lama.example', 'NS', 'ns1.example.org');
        $this->record($zone, 'v6.lama.example', 'AAAA', '2001:db8::1');
        $before = $this->recordsOf('lama.example');

        $settings = app(BackupService::class)->settings($account);
        $account->delete();
        $this->makeAgain($settings);

        $this->assertSame($before, $this->recordsOf('lama.example'));
        $this->assertSame([], AccountRestore::query()->sole()->skipped);
        $this->assertSame($before, collect($this->sentZone('lama.example')['records'])
            ->map(fn (array $record): array => [$record['name'], $record['type'], $record['content'], $record['ttl'], $record['priority'] ?: null])
            ->sort()->values()->all());
    }

    public function test_records_that_pointed_at_the_old_server_point_at_this_one_and_the_others_stay()
    {
        $this->makeAgain($this->settings([
            ['lama.example', 'A', '203.0.113.44'],
            ['www.lama.example', 'A', '203.0.113.44'],
            ['lama.example', 'AAAA', '2001:0db8:0::44'],
            ['mail.lama.example', 'A', '203.0.113.10'],
            // Both of its addresses, which are one here.
            ['both.lama.example', 'A', '203.0.113.10'],
            ['both.lama.example', 'A', '203.0.113.44'],
            ['shop.lama.example', 'A', '192.0.2.8'],
            ['shop.lama.example', 'AAAA', '2001:db8::8'],
            ['lama.example', 'MX', 'old.example.net', 10],
            ['lama.example', 'MX', 'mx.example.org', 20],
            ['panel.lama.example', 'CNAME', 'old.example.net'],
            ['docs.lama.example', 'CNAME', 'docs.example.org'],
            ['_autodiscover._tcp.lama.example', 'SRV', '0 443 old.example.net', 0],
            ['_sip._tcp.lama.example', 'SRV', '0 5060 sip.example.org', 0],
            ['lama.example', 'TXT', 'v=spf1 a mx ip4:203.0.113.10 +ip4:203.0.113.44/32 ip4:203.0.113.44 ip4:192.0.2.8 a:old.example.net include:_spf.example.org ~all'],
            ['news.lama.example', 'TXT', 'v=spf1  ip4:192.0.2.8  -all'],
            ['note.lama.example', 'TXT', 'moved from 203.0.113.10'],
        ], ['ipv4' => '203.0.113.44', 'ipv6' => '2001:db8::44']));

        $this->assertSame([], AccountRestore::query()->sole()->skipped);
        $this->assertSame([
            ['_autodiscover._tcp.lama.example', 'SRV', '0 443 new.example.net', 3600, null],
            ['_sip._tcp.lama.example', 'SRV', '0 5060 sip.example.org', 3600, null],
            ['both.lama.example', 'A', '198.51.100.20', 3600, null],
            ['docs.lama.example', 'CNAME', 'docs.example.org', 3600, null],
            ['lama.example', 'A', '198.51.100.20', 3600, null],
            ['lama.example', 'MX', 'mx.example.org', 3600, 20],
            ['lama.example', 'MX', 'new.example.net', 3600, 10],
            ['lama.example', 'TXT', 'v=spf1 a mx ip4:198.51.100.20 +ip4:198.51.100.20 ip4:192.0.2.8 a:new.example.net include:_spf.example.org ~all', 3600, null],
            ['mail.lama.example', 'A', '198.51.100.20', 3600, null],
            ['news.lama.example', 'TXT', 'v=spf1  ip4:192.0.2.8  -all', 3600, null],
            ['note.lama.example', 'TXT', 'moved from 203.0.113.10', 3600, null],
            ['panel.lama.example', 'CNAME', 'new.example.net', 3600, null],
            ['shop.lama.example', 'A', '192.0.2.8', 3600, null],
            ['shop.lama.example', 'AAAA', '2001:db8::8', 3600, null],
            ['www.lama.example', 'A', '198.51.100.20', 3600, null],
        ], $this->recordsOf('lama.example'));
    }

    public function test_records_that_may_not_be_in_a_zone_are_left_out_and_reported()
    {
        $settings = $this->settings([
            ['www.lama.example', 'A', '192.0.2.8'],
            ['www.lama.example', 'CNAME', 'elsewhere.example.org'],
            ['www.other.example', 'A', '192.0.2.8'],
            ['lama.example', 'NS', 'ns1.example.org'],
            ['bad.lama.example', 'A', 'not an address'],
            ['line.lama.example', 'TXT', "two\nlines"],
            ['lama.example', 'MX', 'mx.example.org'],
        ]);
        $settings['dns']['zones'][0]['records'] = [
            ...$settings['dns']['zones'][0]['records'],
            'nonsense',
            ['name' => 'lama.example', 'type' => 'SOA', 'content' => 'x', 'ttl' => 3600, 'priority' => null],
            ['name' => 'lama.example', 'type' => 'A', 'content' => '192.0.2.8', 'ttl' => 1, 'priority' => null],
            ['name' => ['lama.example'], 'type' => 'A', 'content' => '192.0.2.8', 'ttl' => 3600, 'priority' => null],
        ];
        $settings['dns']['zones'][] = ['name' => 'taken.example', 'records' => []];
        $taken = DnsZone::factory()->has(DnsRecord::factory(), 'records')->create(['name' => 'taken.example']);

        $this->makeAgain($settings);

        $this->assertSame([['www.lama.example', 'A', '192.0.2.8', 3600, null]], $this->recordsOf('lama.example'));
        $this->assertSame([
            'DNS record www.lama.example (CNAME) of lama.example: www already has other records, so it cannot be a CNAME.',
            'DNS record www.other.example (A) of lama.example: The name must be a name in lama.example.',
            "DNS record lama.example (NS) of lama.example: The domain's own nameservers are the server's; NS records are for subdomains.",
            'DNS record bad.lama.example (A) of lama.example: Enter an IPv4 address, such as 203.0.113.10.',
            'DNS record line.lama.example (TXT) of lama.example: The text must be on one line, without control characters.',
            'DNS record lama.example (MX) of lama.example: The priority must be a number from 0 to 65535.',
            ...array_fill(0, 4, 'A DNS record of lama.example: It is not a record this panel can read.'),
        ], AccountRestore::query()->sole()->skipped);

        // The zone of another account is not touched.
        $this->assertSame(1, $taken->records()->count());
    }

    public function test_a_zone_without_one_usable_record_keeps_the_default_ones_and_the_report_stays_short()
    {
        $this->makeAgain($this->settings(array_fill(0, DnsBackupService::MAX_NOTES + 5, ['www.lama.example', 'A', 'broken'])));

        $this->assertContains(['www.lama.example', 'A', '198.51.100.20', 300, null], $this->recordsOf('lama.example'));

        $skipped = AccountRestore::query()->sole()->skipped;
        $this->assertCount(DnsBackupService::MAX_NOTES + 1, $skipped);
        $this->assertSame('More DNS records left out: 5.', end($skipped));
    }

    public function test_a_zone_comes_back_with_as_many_records_as_a_zone_may_have()
    {
        $this->makeAgain($this->settings(array_map(fn (int $number): array => ["h{$number}.lama.example", 'A', '192.0.2.8'], range(1, 1002))));

        $this->assertSame(1000, DnsZone::query()->where('name', 'lama.example')->sole()->records()->count());
        $this->assertSame(['DNS records of lama.example: only the first 1000 came back.'], AccountRestore::query()->sole()->skipped);
    }

    public function test_a_backup_without_the_records_brings_back_the_default_ones_and_says_so()
    {
        $older = $this->settings([]);
        unset($older['dns']);
        $backup = $this->backup($older);

        $this->actingAs($this->admin)
            ->get(route('admin.backups.index', ['restore' => $backup->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('inspected', fn (Assert $reload) => $reload->where('inspected.account.dns_records', false)));

        $this->restoreAccount($backup);

        $this->assertContains(['www.lama.example', 'A', '198.51.100.20', 300, null], $this->recordsOf('lama.example'));
        $this->assertSame(['DNS records: the backup was made before backups held them, so the domains have the default ones. Add your own records again.'], AccountRestore::query()->sole()->skipped);
    }

    public function test_the_records_of_a_zone_that_did_not_fit_are_reported()
    {
        $settings = $this->settings([]);
        $settings['dns']['zones'][0]['records'] = null;
        $backup = $this->backup($settings);

        $this->actingAs($this->admin)
            ->get(route('admin.backups.index', ['restore' => $backup->id]))
            ->assertInertia(fn (Assert $page) => $page->reloadOnly('inspected', fn (Assert $reload) => $reload->where('inspected.account.dns_records', true)));

        $this->restoreAccount($backup);

        $this->assertContains(['www.lama.example', 'A', '198.51.100.20', 300, null], $this->recordsOf('lama.example'));
        $this->assertSame(['DNS records of lama.example: there were too many to keep in the backup, so it has the default ones.'], AccountRestore::query()->sole()->skipped);
    }

    public function test_a_converted_backup_of_another_panel_brings_back_the_default_records_without_a_second_note()
    {
        $this->makeAgain([...$this->settings([]), 'dns' => null]);

        $this->assertContains(['www.lama.example', 'A', '198.51.100.20', 300, null], $this->recordsOf('lama.example'));
        $this->assertSame([], AccountRestore::query()->sole()->skipped);
    }

    public function test_a_domain_whose_mail_another_service_takes_leaves_it_to_that_service_again()
    {
        $this->makeAgain([
            ...$this->settings([
                ['lama.example', 'MX', 'smtp.google.com', 1],
                ['lama.example', 'TXT', 'v=spf1 include:_spf.google.com -all'],
            ]),
            'mail_domains' => [
                ['domain' => 'lama.example', 'mode' => 'external', 'provider' => 'google'],
                ['domain' => 'gone.example', 'mode' => 'external', 'provider' => 'google'],
                'nonsense',
            ],
        ]);

        $mailDomain = MailDomain::query()->sole();
        $this->assertSame([MailDomainMode::External, MailProvider::Google], [$mailDomain->mode, $mailDomain->provider]);

        // Its records stay as the owner had them once this server has a new
        // DKIM key for the domain.
        $applied = Task::query()->where('action', 'mail.domain_apply')->sole();
        $applied->markSucceeded(['dkim_public_key' => 'bmV3']);
        event(new AgentTaskFinished($applied));

        $this->assertSame([
            ['_dmarc.lama.example', 'TXT', 'v=DMARC1; p=none', 300, null],
            ['lama.example', 'MX', 'smtp.google.com', 3600, 1],
            ['lama.example', 'TXT', 'v=spf1 include:_spf.google.com -all', 3600, null],
            ['rayxo._domainkey.lama.example', 'TXT', 'v=DKIM1; k=rsa; p=bmV3', 300, null],
        ], $this->recordsOf('lama.example'));
    }

    public function test_a_restore_into_an_account_that_still_exists_leaves_its_records_alone()
    {
        $account = User::factory()->create(['username' => 'lama']);
        $domain = Domain::factory()->for($account, 'account')->create(['name' => 'lama.example']);
        $zone = DnsZone::factory()->for($account, 'account')->create(['name' => 'lama.example', 'domain_id' => $domain->id]);
        $this->record($zone, 'now.lama.example', 'A', '192.0.2.9');
        $backup = $this->backup($this->settings([['www.lama.example', 'A', '192.0.2.8']]), $account);

        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore', $backup), ['files' => true])
            ->assertSessionHasNoErrors();

        $this->assertSame(1, Task::query()->where('action', 'backup.server_restore')->count());
        $this->assertSame([['now.lama.example', 'A', '192.0.2.9', 3600, null]], $this->recordsOf('lama.example'));
    }

    private function record(DnsZone $zone, string $name, string $type, string $content, ?int $priority = null): void
    {
        DnsRecord::factory()->for($zone, 'zone')->create(['name' => $name, 'type' => $type, 'content' => $content, 'priority' => $priority]);
    }

    /**
     * The settings of a backup, made on another server, of the deleted
     * account lama with the domain lama.example.
     *
     * @param  list<array{0: string, 1: string, 2: string, 3?: int}>  $records
     * @param  array<string, string>  $server
     * @return array<string, mixed>
     */
    private function settings(array $records, array $server = []): array
    {
        return [
            'format' => 1,
            'account' => ['name' => 'Pak Lama', 'email' => 'lama@example.com', 'password_hash' => Hash::make('Old-Password-123'), 'package' => null, 'owner' => null],
            'domains' => [['name' => 'lama.example', 'type' => 'domain', 'parent' => null, 'php_version' => '8.4', 'is_primary' => true]],
            'web_settings' => [],
            'dns' => [
                ...self::OLD,
                ...$server,
                'zones' => [['name' => 'lama.example', 'records' => array_map(fn (array $record): array => ['name' => $record[0], 'type' => $record[1], 'content' => $record[2], 'ttl' => 3600, 'priority' => $record[3] ?? null], $records)]],
            ],
        ];
    }

    /**
     * @param  array<string, mixed>  $settings
     */
    private function backup(array $settings, ?User $account = null): ServerBackup
    {
        $this->answers['backup.server_inspect'] = [
            'manifest' => (string) json_encode(['format' => 1, 'username' => 'lama', 'files' => true, 'email' => false, 'databases' => []]),
            'settings' => (string) json_encode($settings),
        ];

        return ServerBackup::factory()->create(['user_id' => $account?->id, 'owner_id' => $this->admin->id, 'username' => 'lama']);
    }

    /**
     * @param  array<string, mixed>  $settings
     */
    private function makeAgain(array $settings): void
    {
        $this->restoreAccount($this->backup($settings));
    }

    /**
     * Make the deleted account of the backup again, until the agent has
     * created it.
     */
    private function restoreAccount(ServerBackup $backup): void
    {
        $this->actingAs($this->admin)
            ->post(route('admin.backups.restore-account', $backup))
            ->assertSessionHasNoErrors();

        $created = Task::query()->where('action', 'account.create')->sole();
        $created->markSucceeded(['uid' => 1500, 'gid' => 1500]);
        event(new AgentTaskFinished($created));
    }

    /**
     * The records of a zone in the panel, sorted.
     *
     * @return list<array{0: string, 1: string, 2: string, 3: int, 4: int|null}>
     */
    private function recordsOf(string $zone): array
    {
        return array_values(DnsZone::query()->where('name', $zone)->sole()->records()->get()
            ->map(fn (DnsRecord $record): array => [$record->name, $record->type, $record->content, $record->ttl, $record->priority ?: null])
            ->sort()
            ->all());
    }

    /**
     * What the agent was last told about a zone.
     *
     * @return array<string, mixed>
     */
    private function sentZone(string $zone): array
    {
        return Task::query()->where('action', 'dns.sync_zone')->latest('id')->get()->firstOrFail(fn (Task $task): bool => $task->payload['zone'] === $zone)->payload;
    }
}
