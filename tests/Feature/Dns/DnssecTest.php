<?php

namespace Tests\Feature\Dns;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Enums\DnssecState;
use App\Jobs\DeliverAlert;
use App\Models\AuditLog;
use App\Models\DnsNode;
use App\Models\DnsZone;
use App\Models\Domain;
use App\Models\NotificationChannel;
use App\Models\Task;
use App\Models\User;
use App\Services\BackupService;
use App\Services\DnssecService;
use App\Services\DnsService;
use App\Services\DomainService;
use App\Support\DnssecKey;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Illuminate\Validation\ValidationException;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\Concerns\AnswersPublicDns;
use Tests\TestCase;

class DnssecTest extends TestCase
{
    use AnswersPublicDns, RefreshDatabase;

    private const OTHER_DS = '2371 13 2 32996839A6D808AFE3EB4A795A0E6A7A39A76FC52FF228B22B76F6D63826F2B9';

    private User $account;

    private DnsZone $zone;

    /**
     * What each nameserver address answers; "signed" when it is not here.
     *
     * @var array<string, string>
     */
    private array $signatures = [];

    /**
     * @var list<array{0: string, 1: array<string, mixed>}>
     */
    private array $agentCalls = [];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        $this->travelTo('2026-12-24 12:00:00');
        config(['hosting.public_ip' => '203.0.113.10', 'app.url' => 'https://server.example.net:2222']);

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->zone = DnsZone::factory()->for($this->account, 'account')->create(['name' => 'example.com']);

        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params = []): array {
                $this->agentCalls[] = [$method, $params];

                if ($method !== 'dns.check_signatures') {
                    return [];
                }

                if ($this->signatures === ['agent' => 'down']) {
                    throw new AgentException('The agent does not answer.');
                }

                return ['servers' => array_map(fn (array $server): array => [...$server, 'state' => $this->signatures[$server['address']] ?? 'signed'], $params['servers'])];
            });
        });
    }

    /**
     * Let the registrar have these nameservers and DS records of example.com;
     * ns1 and ns2.example.net are this server's.
     *
     * @param  list<string>|null  $ds
     * @param  list<string>|null  $nameservers
     */
    private function registrar(?array $ds = [], ?array $nameservers = ['NS1.example.net.', 'ns2.example.net.']): void
    {
        $this->publicDns(
            ['ns1.example.net' => ['203.0.113.10'], 'ns2.example.net' => ['203.0.113.11'], 'ns.other.test' => ['198.51.100.7']],
            ['NS example.com' => $nameservers, 'DS example.com' => $ds],
        );
    }

    /**
     * The DS record for the registrar.
     */
    private function ownDs(): string
    {
        return app(DnssecService::class)->describe($this->zone->refresh())['ds']['record'];
    }

    /**
     * Sign the zone, so long ago that no resolver has an answer from before.
     */
    private function sign(): void
    {
        $this->zone->forceFill(['dnssec_enabled' => true, 'dnssec_key' => DnssecKey::generate()->private(), 'dnssec_settled_at' => now()->subDays(30)])->save();
    }

    private function state(): string
    {
        return app(DnssecService::class)->status($this->zone->refresh(), true)['state'];
    }

    /**
     * @return array<string, mixed>
     */
    private function lastSync(string $zone): array
    {
        return Task::query()->where('action', 'dns.sync_zone')->orderByDesc('id')->get()->first(fn (Task $task): bool => $task->payload['zone'] === $zone)->payload;
    }

    public function test_the_owner_turns_dnssec_on_and_the_zone_is_sent_with_its_key()
    {
        $this->actingAs($this->account)
            ->post(route('dns.dnssec.store', $this->zone))
            ->assertSessionHasNoErrors()
            ->assertRedirect();

        $this->zone->refresh();
        $this->assertTrue($this->zone->dnssec_enabled);
        $this->assertNotNull(DnssecKey::fromPrivate($this->zone->dnssec_key));
        $this->assertSame($this->zone->dnssec_key, $this->lastSync('example.com')['dnssec_key']);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'dns.dnssec_enabled', 'actor_id' => $this->account->id]);

        // The key is a secret: encrypted in the database, and never on the page.
        $this->assertStringNotContainsString($this->zone->dnssec_key, (string) DB::table('dns_zones')->value('dnssec_key'));
        $this->assertArrayNotHasKey('dnssec_key', $this->zone->toArray());

        $this->actingAs($this->account)
            ->get(route('dns.index'))
            ->assertDontSee(trim($this->zone->dnssec_key, '='))
            ->assertInertia(fn (Assert $page) => $page
                ->where('dnssec.enabled', true)
                ->where('dnssec.ds.algorithm', 13)
                ->where('dnssec.ds.digest_type', 2)
                ->where('dnssec.ds.flags', 257)
                ->where('dnssec.ds.record', fn (string $record): bool => DnssecKey::fromPrivate($this->zone->dnssec_key)->matches('example.com', $record))
                ->missing('dnssec_status'));

        // A second click changes nothing.
        $key = $this->zone->dnssec_key;
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone))->assertSessionHasNoErrors();
        $this->assertSame($key, $this->zone->refresh()->dnssec_key);
        $this->assertSame(1, Task::query()->count());
    }

    public function test_an_unsigned_zone_is_sent_without_a_key()
    {
        app(DnsService::class)->syncZone($this->zone, null);

        $this->assertSame(['username', 'zone', 'nameservers', 'records'], array_keys($this->lastSync('example.com')));
    }

    public function test_turning_it_off_and_on_again_keeps_the_ds_record()
    {
        $this->registrar();
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone));
        $ds = $this->ownDs();

        $this->actingAs($this->account)->delete(route('dns.dnssec.destroy', $this->zone))->assertSessionHasNoErrors();

        $this->assertFalse($this->zone->refresh()->dnssec_enabled);
        $this->assertArrayNotHasKey('dnssec_key', $this->lastSync('example.com'));
        $this->assertNull(app(DnssecService::class)->describe($this->zone)['ds']);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'dns.dnssec_disabled', 'actor_id' => $this->account->id]);

        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone));
        $this->assertSame($ds, $this->ownDs());
    }

    public function test_only_the_owner_and_administrators_may_change_it()
    {
        $this->registrar();

        foreach ([User::factory()->create(), User::factory()->reseller()->create()] as $other) {
            $this->actingAs($other)->post(route('dns.dnssec.store', $this->zone))->assertStatus($other->isReseller() ? 403 : 404);
            $this->actingAs($other)->post(route('admin.dns.dnssec.store', $this->zone))->assertForbidden();
        }

        $this->assertFalse($this->zone->refresh()->dnssec_enabled);

        $admin = User::factory()->admin()->create();
        $this->actingAs($admin)->post(route('admin.dns.dnssec.store', $this->zone))->assertSessionHasNoErrors();
        $this->assertTrue($this->zone->refresh()->dnssec_enabled);

        $this->actingAs(User::factory()->create())->delete(route('dns.dnssec.destroy', $this->zone))->assertNotFound();
        $this->assertTrue($this->zone->refresh()->dnssec_enabled);
        $this->actingAs($admin)->delete(route('admin.dns.dnssec.destroy', $this->zone))->assertSessionHasNoErrors();
        $this->assertFalse($this->zone->refresh()->dnssec_enabled);
    }

    public function test_a_suspended_account_cannot_change_it_but_an_administrator_can()
    {
        $this->account->forceFill(['status' => AccountStatus::Suspended])->save();
        $service = app(DnssecService::class);

        $service->enable($this->zone->refresh(), User::factory()->admin()->create());
        $this->assertTrue($this->zone->refresh()->dnssec_enabled);

        $this->expectException(ValidationException::class);
        $service->disable($this->zone, true, $this->account);
    }

    public function test_it_is_not_turned_off_while_resolvers_may_expect_signatures()
    {
        $this->sign();
        $off = fn (array $data = []) => $this->actingAs($this->account)->delete(route('dns.dnssec.destroy', $this->zone), $data);

        $this->registrar([$this->ownDs()]);
        $off()->assertSessionHasErrors(['dnssec' => 'The DS record of example.com is still at the registrar.']);

        // Gone from the registrar, but resolvers remember it for a while.
        $this->registrar();
        $off()->assertSessionHasErrors(['dnssec' => 'The DS record of example.com was at the registrar until less than a day ago, and resolvers may still remember it.']);

        $this->travel(25)->hours();
        $this->registrar(null);
        $off()->assertSessionHasErrors(['dnssec' => 'Public DNS gave no answer, so it is not known whether the DS record is still at the registrar.']);
        $this->assertTrue($this->zone->refresh()->dnssec_enabled);

        // The DS record of another key is no reason to keep these signatures.
        $this->registrar([self::OTHER_DS]);
        $off()->assertSessionHasNoErrors();
        $this->assertFalse($this->zone->refresh()->dnssec_enabled);
    }

    public function test_it_can_be_turned_off_all_the_same()
    {
        $this->sign();
        $this->registrar([$this->ownDs()]);

        $this->actingAs($this->account)
            ->delete(route('dns.dnssec.destroy', $this->zone), ['anyway' => '1'])
            ->assertSessionHasNoErrors();

        $this->assertFalse($this->zone->refresh()->dnssec_enabled);
        $this->assertSame(['zone' => 'example.com', 'anyway' => true], AuditLog::query()->where('action', 'dns.dnssec_disabled')->sole()->changes);
        $this->assertSame('stray', $this->state());
    }

    /**
     * @param  list<string>|null  $ds  "own" is the DS record of the zone's key.
     * @param  list<string>|null  $nameservers
     * @param  array<string, string>  $signatures
     */
    #[DataProvider('situations')]
    public function test_the_state_is_what_a_resolver_would_make_of_it(string $state, ?array $ds, ?array $nameservers = ['ns1.example.net.', 'ns2.example.net.'], array $signatures = [])
    {
        $this->sign();
        $this->signatures = $signatures;
        $this->registrar($ds === null ? null : array_map(fn (string $record): string => $record === 'own' ? strtolower($this->ownDs()) : $record, $ds), $nameservers);

        $this->assertSame($state, $this->state());
        $this->assertSame($state, $this->zone->refresh()->dnssec_state->value);
        $this->assertSame(in_array('own', $ds ?? [], true), $this->zone->dnssec_ds_seen_at !== null);
    }

    /**
     * @return array<string, array<int, mixed>>
     */
    public static function situations(): array
    {
        $own = ['ns1.example.net.', 'ns2.example.net.'];

        return [
            'signed, no DS yet' => ['ready', []],
            'signed, with its DS' => ['active', ['own']],
            'its DS next to an old one' => ['active', [self::OTHER_DS, 'own']],
            'the DS of another key only' => ['mismatch', [self::OTHER_DS]],
            'one nameserver is not signed yet' => ['signing', [], $own, ['203.0.113.11' => 'unsigned']],
            'one nameserver cannot be reached yet' => ['signing', [], $own, ['203.0.113.11' => 'silent']],
            'its DS, but a nameserver is not signed' => ['broken', ['own'], $own, ['203.0.113.11' => 'unsigned']],
            'its DS, but the signatures do not hold' => ['broken', ['own'], $own, ['203.0.113.10' => 'broken']],
            'its DS, but another key' => ['broken', ['own'], $own, ['203.0.113.10' => 'other_key']],
            'its DS, one nameserver is down' => ['active', ['own'], $own, ['203.0.113.11' => 'silent']],
            'its DS, both are down' => ['unknown', ['own'], $own, ['203.0.113.10' => 'silent', '203.0.113.11' => 'missing']],
            'a nameserver of another company answers unsigned' => ['broken', ['own'], ['ns1.example.net.', 'ns.other.test.'], ['198.51.100.7' => 'unsigned']],
            'nameservers of another company' => ['elsewhere', [], ['ns.other.test.']],
            'no nameservers' => ['unregistered', [], []],
            'nobody knows its nameservers' => ['unknown', [], null],
            'nobody knows its DS' => ['unknown', null],
            'the agent is down' => ['unknown', [], $own, ['agent' => 'down']],
        ];
    }

    public function test_the_ds_record_waits_until_resolvers_forgot_the_answers_without_signatures()
    {
        $this->zone->records()->createMany([
            ['name' => 'example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 300],
            ['name' => 'www.example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600],
            // Resolvers follow these without looking at signatures.
            ['name' => 'shop.example.com', 'type' => 'NS', 'content' => 'ns1.example.org', 'ttl' => 86400],
        ]);
        $this->registrar();
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone))->assertSessionHasNoErrors();

        // It counts from when the last nameserver signs, not from the click.
        $this->signatures = ['203.0.113.11' => 'unsigned'];
        $this->assertSame('signing', $this->state());
        $this->travelTo('2026-12-24 12:10:00');
        $this->signatures = [];
        $this->assertSame('settling', $this->state());
        $this->assertSame('2026-12-24T13:10:00Z', app(DnssecService::class)->status($this->zone)['ready_at']);

        $this->travelTo('2026-12-24 13:09:59');
        $this->assertSame('settling', $this->state());

        // The page does not keep that answer longer than the wait takes.
        $this->travelTo('2026-12-24 13:10:01');
        $status = app(DnssecService::class)->status($this->zone->refresh());
        $this->assertSame(['ready', null], [$status['state'], $status['ready_at']]);

        // A nameserver that forgets the signatures starts it again.
        $this->signatures = ['203.0.113.10' => 'unsigned'];
        $this->travelTo('2026-12-24 14:00:00');
        $this->assertSame('signing', $this->state());
        $this->signatures = ['203.0.113.10' => 'silent'];
        $this->travelTo('2026-12-24 14:01:00');
        $this->assertSame('signing', $this->state());
        $this->signatures = [];
        $this->travelTo('2026-12-24 14:02:00');
        $this->assertSame('settling', $this->state());

        // One that is only silent for a moment does not.
        $this->signatures = ['203.0.113.10' => 'silent'];
        $this->travelTo('2026-12-24 14:30:00');
        $this->assertSame('signing', $this->state());
        $this->signatures = [];
        $this->travelTo('2026-12-24 15:02:01');
        $this->assertSame('ready', $this->state());
    }

    public function test_the_wait_is_at_least_as_long_as_resolvers_remember_a_missing_name()
    {
        $this->zone->records()->create(['name' => 'example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 60]);
        $this->registrar();
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone));

        $this->assertSame('settling', $this->state());
        $this->assertSame('2026-12-24T12:05:00Z', app(DnssecService::class)->status($this->zone)['ready_at']);
    }

    public function test_a_ttl_made_shorter_just_before_does_not_shorten_the_wait()
    {
        $record = $this->zone->records()->create(['name' => 'example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600]);
        app(DnsService::class)->syncZone($this->zone, null);
        $change = fn (int $ttl) => $this->actingAs($this->account)
            ->put(route('dns.records.update', $record), ['type' => 'A', 'name' => '@', 'content' => '203.0.113.10', 'ttl' => $ttl])
            ->assertSessionHasNoErrors();

        // At 12:00, while resolvers may have it for an hour.
        $change(600);
        $this->travelTo('2026-12-24 12:05:00');
        $this->registrar();
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone))->assertSessionHasNoErrors();
        $this->assertSame('settling', $this->state());
        $this->assertSame('2026-12-24T13:00:00Z', app(DnssecService::class)->status($this->zone)['ready_at']);

        // Every answer after that has signatures, so another TTL leaves the
        // wait as it is, and does not bring it back once it is over.
        foreach ([300, 86400] as $minute => $ttl) {
            $this->travelTo("2026-12-24 12:1{$minute}:00");
            $change($ttl);
            $this->assertSame('settling', $this->state());
            $this->assertSame('2026-12-24T13:00:00Z', app(DnssecService::class)->status($this->zone)['ready_at']);
        }

        $this->travelTo('2026-12-24 13:00:01');
        $this->assertSame('ready', $this->state());

        foreach ([60, 86400] as $minute => $ttl) {
            $this->travelTo("2026-12-24 13:1{$minute}:00");
            $change($ttl);
            $this->assertSame('ready', $this->state());
        }
    }

    public function test_the_shorter_ttl_of_an_update_does_not_shorten_the_wait()
    {
        // As the update leaves a zone from before it.
        $this->zone->forceFill(['longest_ttl' => 3600])->save();
        $this->zone->records()->createMany([
            ['name' => 'example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600],
            ['name' => 'example.com', 'type' => 'TXT', 'content' => 'chosen', 'ttl' => 1440],
            ['name' => 'shop.example.com', 'type' => 'NS', 'content' => 'ns1.example.org', 'ttl' => 3600],
        ]);
        (require database_path('migrations/2026_12_25_000300_shorten_ttl_of_dns_records.php'))->up();
        $this->artisan('rayxo:sync-dns')->assertSuccessful();

        $this->assertSame(['A 300', 'TXT 1440', 'NS 3600'], array_map(fn (array $record): string => "{$record['type']} {$record['ttl']}", $this->lastSync('example.com')['records']));
        $this->travelTo('2026-12-24 12:10:00');
        $this->registrar();
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone))->assertSessionHasNoErrors();
        $this->assertSame('settling', $this->state());
        $this->assertSame('2026-12-24T13:00:00Z', app(DnssecService::class)->status($this->zone)['ready_at']);
    }

    public function test_the_wait_starts_again_when_the_domain_comes_back_from_other_nameservers()
    {
        $this->sign();
        $this->registrar([], ['ns.other.test.']);
        $this->assertSame('elsewhere', $this->state());

        $this->registrar();
        $this->travel(1)->minutes();
        $this->assertSame('settling', $this->state());
    }

    public function test_a_ds_record_that_is_there_already_is_not_waited_for()
    {
        $this->registrar();
        $this->actingAs($this->account)->post(route('dns.dnssec.store', $this->zone));
        $this->registrar([$this->ownDs()]);

        $this->assertSame('active', $this->state());
    }

    public function test_the_zones_that_wait_are_looked_at_more_often()
    {
        $this->sign();
        $waiting = ['--waiting' => true];
        $this->registrar();

        // One that was never looked at, one that waits, and then none.
        $this->artisan('rayxo:check-dnssec', $waiting)->expectsOutput('Checked 1 zones.');
        $this->assertSame(DnssecState::Ready, $this->zone->refresh()->dnssec_state);
        $this->artisan('rayxo:check-dnssec', $waiting)->expectsOutput('Checked 0 zones.');

        foreach ([DnssecState::Signing, DnssecState::Settling, DnssecState::Unknown] as $state) {
            $this->travel(1)->minutes();
            $this->zone->forceFill(['dnssec_state' => $state])->save();
            $this->artisan('rayxo:check-dnssec', $waiting)->expectsOutput('Checked 1 zones.');
        }
    }

    public function test_the_dns_servers_of_a_cluster_are_its_nameservers_whatever_their_names()
    {
        $this->sign();
        DnsNode::factory()->create(['name' => 'dns1.example.org', 'address' => '198.51.100.7']);
        $this->registrar([], ['ns.other.test.']);

        $this->assertSame('ready', $this->state());
        $this->assertSame([
            'zone' => 'example.com',
            'public_key' => DnssecKey::fromPrivate($this->zone->dnssec_key)->public(),
            'servers' => [['name' => 'ns.other.test', 'address' => '198.51.100.7']],
        ], collect($this->agentCalls)->firstWhere(0, 'dns.check_signatures')[1]);
    }

    public function test_an_unsigned_domain_that_came_with_a_ds_record_is_pointed_out()
    {
        $this->registrar([self::OTHER_DS]);
        $this->assertSame('stray', $this->state());

        // Not when its nameservers are still elsewhere, nor without one.
        $this->registrar([self::OTHER_DS], ['ns.other.test.']);
        $this->travel(1)->minutes();
        $this->assertSame('off', $this->state());

        $this->registrar();
        $this->travel(1)->minutes();
        $this->assertSame('off', $this->state());
        $this->assertNull($this->zone->refresh()->dnssec_state);
    }

    public function test_the_page_keeps_an_answer_until_it_is_asked_to_look_again()
    {
        $this->sign();
        $this->registrar();
        $look = fn (array $query, string $state) => $this->actingAs($this->account)
            ->get(route('dns.index', $query))
            ->assertInertia(fn (Assert $page) => $page->loadDeferredProps(fn (Assert $reload) => $reload->where('dnssec_status.state', $state)));

        $look([], 'ready');
        $this->registrar([$this->ownDs()]);
        $look([], 'ready');
        // Not twice within seconds.
        $look(['fresh' => 1], 'ready');
        $this->travel(10)->seconds();
        $look(['fresh' => 1], 'active');
        $look([], 'active');
    }

    public function test_a_zone_under_a_signed_one_is_named_by_it()
    {
        $this->sign();
        $domains = $this->app->make(DomainService::class);
        $this->zone->records()->createMany([
            ['name' => 'www.example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600],
            ['name' => 'blog.example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600],
            ['name' => 'www.blog.example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600],
            ['name' => 'myblog.example.com', 'type' => 'A', 'content' => '203.0.113.10', 'ttl' => 3600],
        ]);

        $blog = $domains->create($this->account, 'blog.example.com', $this->account);
        $domains->create($this->account, 'deep.blog.example.com', $this->account);

        $delegation = fn (string $nameserver): array => ['name' => 'blog.example.com', 'type' => 'NS', 'content' => $nameserver, 'ttl' => 3600, 'priority' => 0];
        $records = $this->lastSync('example.com')['records'];
        $this->assertSame(['myblog.example.com', 'www.example.com', 'blog.example.com', 'blog.example.com'], array_column($records, 'name'));
        $this->assertSame([$delegation('ns1.example.net'), $delegation('ns2.example.net')], array_slice($records, 2));
        // The records stay in the panel for when the domain goes again.
        $this->assertSame(4, $this->zone->records()->count());

        $domains->completeRemoval($blog, $this->account);
        $this->assertSame(['blog.example.com', 'myblog.example.com', 'www.blog.example.com', 'www.example.com', 'deep.blog.example.com', 'deep.blog.example.com'], array_column($this->lastSync('example.com')['records'], 'name'));
    }

    public function test_an_unsigned_zone_does_not_name_the_zones_under_it()
    {
        $this->app->make(DomainService::class)->create($this->account, 'blog.example.com', $this->account);
        $this->assertFalse(Task::query()->where('action', 'dns.sync_zone')->get()->contains(fn (Task $task): bool => $task->payload['zone'] === 'example.com'));

        app(DnsService::class)->syncZone($this->zone, null);
        $this->assertSame([], $this->lastSync('example.com')['records']);
    }

    public function test_a_zone_under_another_one_of_this_server_cannot_be_signed()
    {
        $below = DnsZone::factory()->for($this->account, 'account')->create(['name' => 'shop.blog.example.com']);

        $this->actingAs($this->account)
            ->post(route('dns.dnssec.store', $below))
            ->assertSessionHasErrors(['dnssec' => 'shop.blog.example.com is under example.com, which is on this server too. DNSSEC can only be turned on for example.com.']);

        $this->assertFalse($below->refresh()->dnssec_enabled);
        $this->actingAs($this->account)
            ->get(route('dns.index', ['zone' => $below->id]))
            ->assertInertia(fn (Assert $page) => $page->where('dnssec.above', 'example.com'));
    }

    public function test_the_owner_hears_of_a_domain_that_stays_broken_once()
    {
        $this->sign();
        NotificationChannel::factory()->for($this->account)->create(['events' => ['dnssec']]);
        $other = DnsZone::factory()->for($this->account, 'account')->create(['name' => 'off.example.org']);
        $check = function (): void {
            $this->travel(1)->hours();
            $this->artisan('rayxo:check-dnssec')->expectsOutput('Checked 1 zones.')->assertSuccessful();
        };

        $this->registrar([self::OTHER_DS]);
        $check();
        Queue::assertNotPushed(DeliverAlert::class);

        $check();
        $check();
        Queue::assertPushed(DeliverAlert::class, 1);
        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $alert): bool => $alert->subject === 'DNSSEC of example.com is broken');
        $this->assertNull($other->refresh()->dnssec_checked_at);

        // Again after it was right for a while.
        $this->registrar([$this->ownDs()]);
        $check();
        $this->assertSame(DnssecState::Active, $this->zone->refresh()->dnssec_state);
        $this->registrar([self::OTHER_DS]);
        $check();
        $check();
        Queue::assertPushed(DeliverAlert::class, 2);
    }

    public function test_a_backup_holds_the_keys()
    {
        $this->sign();
        $off = DnsZone::factory()->for($this->account, 'account')->create(['name' => 'off.example.org']);
        $off->forceFill(['dnssec_key' => DnssecKey::generate()->private()])->save();
        DnsZone::factory()->for($this->account, 'account')->create(['name' => 'never.example.org']);
        DnsZone::factory()->create(['name' => 'other.example.org'])->forceFill(['dnssec_key' => DnssecKey::generate()->private()])->save();

        $this->assertSame([
            ['name' => 'example.com', 'key' => $this->zone->dnssec_key, 'enabled' => true],
            ['name' => 'off.example.org', 'key' => $off->dnssec_key, 'enabled' => false],
        ], app(BackupService::class)->settings($this->account)['dnssec']);
    }

    public function test_the_administrator_sees_which_zones_are_signed()
    {
        $this->sign();
        DnsZone::factory()->create(['name' => 'plain.example.org']);
        $admin = User::factory()->admin()->create();
        $states = fn (): array => $this->actingAs($admin)->get(route('admin.dns.index'))->viewData('page')['props']['zones']['data'];

        $this->assertSame(['example.com' => 'on', 'plain.example.org' => null], array_column($states(), 'dnssec', 'name'));

        $this->registrar();
        $this->state();
        $this->assertSame('ready', array_column($states(), 'dnssec', 'name')['example.com']);

        $this->actingAs($admin)
            ->get(route('admin.dns.zones.show', $this->zone))
            ->assertInertia(fn (Assert $page) => $page
                ->where('dnssec.enabled', true)
                ->loadDeferredProps(fn (Assert $reload) => $reload->where('dnssec_status.state', 'ready')));
    }
}
