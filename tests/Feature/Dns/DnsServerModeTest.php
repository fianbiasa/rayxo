<?php

namespace Tests\Feature\Dns;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Jobs\DeliverAlert;
use App\Models\AuditLog;
use App\Models\DnsSource;
use App\Models\LoginKey;
use App\Models\NotificationChannel;
use App\Models\Setting;
use App\Models\User;
use App\Services\DnsInfoPageService;
use App\Services\DnsSourceService;
use App\Support\DnsJoinCode;
use App\Support\NotificationEvents;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\Concerns\AnswersPublicDns;
use Tests\TestCase;

/**
 * The panel of a server installed with --mode dns-server.
 */
class DnsServerModeTest extends TestCase
{
    use AnswersPublicDns, RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();

        Cache::flush();
        config(['hosting.mode' => 'dns-server', 'app.url' => 'https://ns1.example.org:2222', 'hosting.public_ip' => '192.0.2.1']);
    }

    private function admin(): User
    {
        return User::factory()->admin()->create();
    }

    /**
     * An agent that reports $status and remembers what it is asked; a test
     * can change both along the way.
     *
     * @param  array<string, mixed>  $status
     */
    private function agent(array $status = []): object
    {
        $agent = new class($status)
        {
            /** @var list<array{method: string, params: array<string, mixed>}> */
            public array $calls = [];

            /** @var list<string> A domain's nameservers on the internet. */
            public array $nameservers = ['ns1.example.org'];

            public ?string $failure = null;

            /** The only method that fails, or every one. */
            public ?string $failing = null;

            /** @param array<string, mixed> $status */
            public function __construct(public array $status) {}

            /** @return array<string, mixed>|null */
            public function last(string $method): ?array
            {
                return collect($this->calls)->where('method', $method)->last()['params'] ?? null;
            }
        };

        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params = []) use ($agent): array {
            $agent->calls[] = ['method' => $method, 'params' => $params];

            if ($agent->failure !== null && in_array($agent->failing, [null, $method], true)) {
                throw new AgentException($agent->failure);
            }

            return match ($method) {
                'dns.sources_status' => ['sources' => [], 'zones' => [], 'clashes' => [], ...$agent->status],
                'dns.zone_records' => ['records' => $params['zone'] === 'shop.example' ? [['name' => '@', 'type' => 'A', 'ttl' => 300, 'content' => '198.51.100.10']] : null],
                'dns.lookup' => ['servers' => array_map(fn (array $server): array => [...$server, 'state' => 'synced', 'serial' => 7], $params['servers']), 'nameservers' => $agent->nameservers],
                default => [],
            };
        }));

        return $agent;
    }

    /**
     * @return array{name: string, source: string, serial: int, checked_at: int}
     */
    private function zone(string $name, string $source = 'web1.example.net'): array
    {
        return ['name' => $name, 'source' => $source, 'serial' => 7, 'checked_at' => 1_798_100_000];
    }

    public function test_a_dns_server_has_only_its_own_pages()
    {
        $this->agent();
        $this->actingAs($this->admin());

        foreach (['dashboard', 'admin.dns-server.servers.index', 'admin.dns-server.domains.index', 'admin.dns-server.check', 'admin.server-settings.index', 'admin.audit-logs.index', 'admin.login-history.index', 'profile.edit', 'security.edit', 'notifications.index', 'appearance.edit'] as $route) {
            $response = $this->get(route($route));

            $this->assertContains($response->status(), [200, 302], $route);
        }

        // Anything else is about hosting; a new page has to be let in by
        // name before a DNS server has it.
        $hosting = collect(Route::getRoutes()->getRoutes())
            ->filter(fn ($route): bool => in_array('GET', $route->methods(), true) && str_starts_with((string) $route->getName(), 'admin.') && $route->parameterNames() === [])
            ->map(fn ($route): string => $route->getName())
            ->reject(fn (string $name): bool => str_starts_with($name, 'admin.dns-server.') || in_array($name, ['admin.server-settings.index', 'admin.audit-logs.index', 'admin.login-history.index'], true));

        $this->assertGreaterThan(20, $hosting->count());

        foreach ([...$hosting, 'login-keys.index', 'tickets.index', 'announcements.index'] as $name) {
            $this->get(route($name))->assertNotFound();
        }

        $this->post(route('admin.accounts.store'), ['username' => 'someone'])->assertNotFound();
        $this->put(route('admin.server-settings.nameservers'), ['ns1' => 'ns1.example.com'])->assertNotFound();
        $this->get('/settings')->assertRedirect();
        $this->get('/up')->assertOk();
    }

    /**
     * The settings page is the one page both kinds of server have, each with
     * its own part of the panels. A new setting has to be put on one of the
     * two lists, or its button answers 404 on a DNS server.
     */
    public function test_a_dns_server_changes_every_setting_its_settings_page_shows()
    {
        $this->agent();
        $hosting = ['bandwidth', 'database-remote-access', 'mail-limits', 'nameservers', 'php-uploads', 'waf'];
        $shared = ['custom-smtp', 'custom-smtp.test', 'hostname', 'hostname-certificate', 'locale', 'port', 'port.cancel', 'port.confirm', 'security-policy', 'telegram', 'telegram.destroy', 'timezone', 'update', 'update-channel', 'update-check'];
        $settings = collect(Route::getRoutes()->getRoutes())
            ->filter(fn ($route): bool => str_starts_with((string) $route->getName(), 'admin.server-settings.') && ! in_array('GET', $route->methods(), true))
            ->mapWithKeys(fn ($route): array => [Str::after($route->getName(), 'admin.server-settings.') => $route->methods()[0]]);

        $this->assertEqualsCanonicalizing([...$hosting, ...$shared], $settings->keys()->all());

        // Sent empty, so most are turned down by their own rules.
        Http::fake();
        $this->actingAs($this->admin());

        foreach ($settings as $name => $method) {
            $status = $this->call($method, route('admin.server-settings.'.$name))->status();

            $this->assertSame(in_array($name, $hosting, true), $status === 404, "$name answered $status");
            $this->assertLessThan(500, $status, $name);
        }
    }

    public function test_a_dns_server_looks_for_updates()
    {
        $this->agent();
        Http::fake(['api.github.com/*' => Http::response([])]);

        $this->actingAs($this->admin())
            ->from(route('admin.server-settings.index'))
            ->post(route('admin.server-settings.update-check'))
            ->assertSessionHasNoErrors()
            ->assertRedirect(route('admin.server-settings.index'));

        Http::assertSentCount(1);
    }

    public function test_a_dns_server_has_no_api()
    {
        $this->agent();
        $secret = 'rxk_'.str_repeat('a', 40);
        LoginKey::factory()->withSecret($secret)->create(['user_id' => $this->admin()->id, 'permissions' => ['accounts:read']]);

        foreach (['/api/v1/me', '/api/v1/accounts'] as $path) {
            $this->withToken($secret)->getJson($path)->assertNotFound();
        }

        config(['hosting.mode' => 'hosting']);
        $this->withToken($secret)->getJson('/api/v1/accounts')->assertOk();
    }

    public function test_guests_sign_in_as_on_any_server()
    {
        $this->agent();

        $this->get(route('login'))->assertOk();
        $this->get(route('admin.dns-server.servers.index'))->assertRedirect(route('login'));
    }

    public function test_the_dashboard_sums_up_what_the_server_answers_for()
    {
        $agent = $this->agent([
            'sources' => [
                ['name' => 'web1.example.net', 'reachable' => true, 'joined' => true, 'copied_at' => 1_798_100_000, 'zones' => 2],
                ['name' => 'web2.example.net', 'reachable' => false, 'joined' => true, 'zones' => 1],
                ['name' => 'web3.example.net', 'reachable' => false, 'joined' => false, 'zones' => 0],
            ],
            'zones' => [$this->zone('a.example'), $this->zone('b.example'), $this->zone('c.example', 'web2.example.net')],
            'clashes' => [['zone' => 'a.example', 'owner' => 'web1.example.net', 'source' => 'web2.example.net']],
        ]);
        $admin = $this->admin();

        $this->actingAs($admin)->get(route('dashboard'))->assertInertia(fn (Assert $page) => $page
            ->where('server_mode', 'dns-server')
            ->missing('stats')
            ->loadDeferredProps(fn (Assert $page) => $page->where('dnsServer', ['servers' => 3, 'waiting' => 1, 'silent' => 1, 'domains' => 3, 'clashes' => 1])->etc()));

        $agent->failure = 'no answer';

        $this->actingAs($admin)->get(route('dashboard'))->assertInertia(fn (Assert $page) => $page
            ->loadDeferredProps(fn (Assert $page) => $page->has('dnsServer.error')->etc()));
    }

    public function test_adding_a_server_shows_its_join_code_once()
    {
        $agent = $this->agent();
        $admin = $this->admin();

        $response = $this->actingAs($admin)->from(route('admin.dns-server.servers.index'))
            ->post(route('admin.dns-server.servers.store'), ['name' => ' Web1.Example.NET. ', 'address' => '198.51.100.10'])
            ->assertSessionHasNoErrors()
            ->assertRedirect(route('admin.dns-server.servers.index'));

        $source = DnsSource::query()->sole();
        $flash = $response->getSession()->get('inertia.flash_data')['dns_join_code'];
        $code = DnsJoinCode::decode($flash['code']);

        $this->assertSame('web1.example.net', $source->name);
        $this->assertEquals(new DnsJoinCode('web1.example.net', 'ns1.example.org', '192.0.2.1', $source->key_name, $source->secret), $code);
        $this->assertSame(['sources' => [['name' => 'web1.example.net', 'address' => '198.51.100.10', 'key_name' => $source->key_name, 'secret' => $source->secret]]], $agent->last('dns.sources_apply'));

        $this->assertStringNotContainsString($source->secret, (string) DB::table('dns_sources')->value('secret'));
        $this->assertSame(['dns.source_added', 'dns.source_code_shown'], AuditLog::query()->orderBy('id')->pluck('action')->all());
        $this->assertStringNotContainsString($source->secret, (string) json_encode(AuditLog::query()->get()));

        $this->get(route('admin.dns-server.servers.index'));
        $this->get(route('admin.dns-server.servers.index'))->assertDontSee($source->secret)->assertDontSee($flash['code'])
            ->assertInertia(fn (Assert $page) => $page->has('servers', 1)->missing('servers.0.secret')->missing('servers.0.key_name'));
    }

    public function test_a_server_that_does_not_fit_is_refused()
    {
        $agent = $this->agent();
        DnsSource::factory()->create(['name' => 'web1.example.net', 'address' => '198.51.100.10']);

        $refused = [
            ['name' => 'web1.example.net', 'address' => '198.51.100.11'],
            ['name' => 'ns1.example.org', 'address' => '198.51.100.11'],
            ['name' => 'web2', 'address' => '198.51.100.11'],
            ['name' => 'web2.example.net', 'address' => '198.51.100.10'],
            ['name' => 'web2.example.net', 'address' => '192.0.2.1'],
            ['name' => 'web2.example.net', 'address' => '2001:db8::1'],
            ['name' => 'web2.example.net', 'address' => 'web2.example.net'],
            ['name' => '', 'address' => ''],
        ];

        foreach ($refused as $server) {
            $this->actingAs($this->admin())->post(route('admin.dns-server.servers.store'), $server)->assertSessionHasErrors();
        }

        $this->assertSame(1, DnsSource::query()->count());
        $this->assertNull($agent->last('dns.sources_apply'));
    }

    public function test_the_panel_keeps_what_the_agent_could_not_change()
    {
        $agent = $this->agent();
        $source = DnsSource::factory()->create(['address' => '198.51.100.10']);
        $key = $source->key_name;
        $agent->failure = 'PowerDNS is down';
        $this->actingAs($this->admin());

        $this->post(route('admin.dns-server.servers.store'), ['name' => 'web2.example.net', 'address' => '198.51.100.11'])->assertSessionHasErrors('name');
        $this->put(route('admin.dns-server.servers.update', $source), ['address' => '198.51.100.12'])->assertSessionHasErrors('address');
        $this->post(route('admin.dns-server.servers.renew', $source))->assertSessionHasErrors('code');
        $this->delete(route('admin.dns-server.servers.destroy', $source))->assertSessionHasErrors('server');

        $this->assertSame(1, DnsSource::query()->count());
        $this->assertSame('198.51.100.10', $source->refresh()->address);
        $this->assertSame($key, $source->key_name);
        $this->assertSame(0, AuditLog::query()->count());
    }

    public function test_the_code_can_be_shown_again_and_replaced()
    {
        $agent = $this->agent();
        [$source, $other] = [DnsSource::factory()->create(), DnsSource::factory()->create()];
        $before = [$source->key_name, $source->secret];
        $this->actingAs($this->admin());

        $shown = $this->post(route('admin.dns-server.servers.code', $source))->getSession()->get('inertia.flash_data')['dns_join_code']['code'];
        $this->assertSame($before, [DnsJoinCode::decode($shown)->keyName, DnsJoinCode::decode($shown)->secret]);
        $this->assertNull($agent->last('dns.sources_apply'));

        $new = DnsJoinCode::decode($this->post(route('admin.dns-server.servers.renew', $source))->getSession()->get('inertia.flash_data')['dns_join_code']['code']);
        $source->refresh();

        $this->assertSame([$source->key_name, $source->secret], [$new->keyName, $new->secret]);
        $this->assertNotSame($before[0], $source->key_name);
        $this->assertNotSame($before[1], $source->secret);
        $this->assertEqualsCanonicalizing([$source->key_name, $other->key_name], array_column($agent->last('dns.sources_apply')['sources'], 'key_name'));
    }

    public function test_a_server_with_a_new_code_waits_until_it_uses_that()
    {
        $this->freezeSecond();
        $agent = $this->agent(['sources' => [
            ['name' => 'web1.example.net', 'reachable' => true, 'joined' => true, 'copied_at' => now()->getTimestamp(), 'zones' => 2],
        ]]);
        $source = DnsSource::factory()->create(['name' => 'web1.example.net']);
        $joined = fn (): bool => app(DnsSourceService::class)->status()['sources'][0]['joined'];
        $this->assertTrue($joined());

        $this->travel(1)->minutes();
        $this->actingAs($this->admin())->post(route('admin.dns-server.servers.renew', $source))->assertSessionHasNoErrors();
        $this->assertFalse($joined());

        // The DNS server keeps trying the new key meanwhile.
        $this->artisan('rayxo:refresh-dns-sources')->assertSuccessful();
        $this->assertSame(['sources' => [['name' => 'web1.example.net', 'since' => now()->getTimestamp()]]], $agent->last('dns.sources_refresh'));

        $agent->status['sources'][0]['copied_at'] = now()->getTimestamp();
        $this->assertTrue($joined());
    }

    public function test_a_server_moves_to_another_address_and_goes()
    {
        $agent = $this->agent();
        $source = DnsSource::factory()->create(['name' => 'web1.example.net', 'address' => '198.51.100.10']);
        $this->actingAs($this->admin());

        $this->put(route('admin.dns-server.servers.update', $source), ['address' => '198.51.100.20'])->assertSessionHasNoErrors();
        $this->assertSame('198.51.100.20', $agent->last('dns.sources_apply')['sources'][0]['address']);
        $this->assertSame('198.51.100.20', $source->refresh()->address);

        $this->delete(route('admin.dns-server.servers.destroy', $source))->assertSessionHasNoErrors();
        $this->assertSame(['sources' => []], $agent->last('dns.sources_apply'));
        $this->assertSame(0, DnsSource::query()->count());
        $this->assertSame(['dns.source_moved', 'dns.source_removed'], AuditLog::query()->orderBy('id')->pluck('action')->all());
    }

    public function test_the_domains_can_be_searched_by_name_and_server()
    {
        $zones = array_map(fn (int $number): array => $this->zone(sprintf('site%03d.example', $number)), range(1, 60));
        $agent = $this->agent(['zones' => [...$zones, $this->zone('shop.example', 'web2.example.net')]]);
        $this->actingAs($this->admin());

        $this->get(route('admin.dns-server.domains.index'))->assertInertia(fn (Assert $page) => $page
            ->where('available', true)->where('domains.total', 61)->has('domains.data', 50)->where('domains.data.0.name', 'shop.example'));
        $this->get(route('admin.dns-server.domains.index', ['page' => 2]))->assertInertia(fn (Assert $page) => $page->has('domains.data', 11));
        $this->get(route('admin.dns-server.domains.index', ['search' => 'SITE00']))->assertInertia(fn (Assert $page) => $page->where('domains.total', 9));
        $this->get(route('admin.dns-server.domains.index', ['server' => 'web2.example.net']))->assertInertia(fn (Assert $page) => $page->where('domains.total', 1));

        $agent->failure = 'no answer';
        $this->get(route('admin.dns-server.domains.index'))->assertOk()->assertInertia(fn (Assert $page) => $page->where('available', false)->where('domains.total', 0));
    }

    public function test_the_records_of_a_domain_are_shown()
    {
        $this->agent(['zones' => [$this->zone('shop.example')]]);
        $this->actingAs($this->admin());

        $this->get(route('admin.dns-server.domains.show', 'shop.example'))->assertInertia(fn (Assert $page) => $page
            ->component('admin/dns-server/domain')->where('domain.source', 'web1.example.net')->where('records.0.content', '198.51.100.10'));
        $this->get(route('admin.dns-server.domains.show', 'other.example'))->assertNotFound();
    }

    public function test_the_copy_of_the_other_server_can_be_used()
    {
        $agent = $this->agent();
        DnsSource::factory()->create(['name' => 'web2.example.net']);
        $this->actingAs($this->admin());

        $this->post(route('admin.dns-server.domains.claim', 'shop.example'), ['server' => 'gone.example.net'])->assertSessionHasErrors('server');
        $this->assertNull($agent->last('dns.claim_zone'));

        $this->post(route('admin.dns-server.domains.claim', 'shop.example'), ['server' => 'web2.example.net'])->assertSessionHasNoErrors();
        $this->assertSame(['zone' => 'shop.example', 'source' => 'web2.example.net'], $agent->last('dns.claim_zone'));
        $this->assertSame(['domain' => 'shop.example', 'server' => 'web2.example.net'], AuditLog::query()->sole()->changes);
    }

    public function test_checking_a_domain_asks_this_server_and_the_one_it_comes_from()
    {
        $agent = $this->agent(['zones' => [$this->zone('shop.example')]]);
        DnsSource::factory()->create(['name' => 'web1.example.net', 'address' => '198.51.100.10']);
        $this->actingAs($this->admin());

        $this->get(route('admin.dns-server.check', ['domain' => 'Shop.example.']))->assertInertia(fn (Assert $page) => $page
            ->where('domain', 'shop.example')
            ->where('result.source', 'web1.example.net')
            ->where('result.servers.0.name', 'ns1.example.org')
            ->where('result.servers.1.address', '198.51.100.10')
            ->where('result.nameservers', ['ns1.example.org'])
            ->where('result.asked', true));

        $this->get(route('admin.dns-server.check', ['domain' => 'elsewhere.example']))->assertInertia(fn (Assert $page) => $page->where('result.source', null)->has('result.servers', 1));
        $this->get(route('admin.dns-server.check'))->assertInertia(fn (Assert $page) => $page->where('result', null));

        $agent->calls = [];
        $this->get(route('admin.dns-server.check', ['domain' => 'not a domain']))->assertSessionHasErrors('domain');
        $this->assertNull($agent->last('dns.lookup'));
    }

    public function test_a_domain_uses_this_server_when_its_nameservers_lead_here_by_whatever_name()
    {
        $agent = $this->agent(['zones' => [$this->zone('shop.example')]]);
        $agent->nameservers = ['ns1.hosting.test', 'ns2.hosting.test'];
        $this->actingAs($this->admin());

        $answers = [
            // The hosting company's own name for this server.
            [['ns1.hosting.test' => ['198.51.100.99'], 'ns2.hosting.test' => ['192.0.2.1']], true],
            [['ns1.hosting.test' => ['198.51.100.99'], 'ns2.hosting.test' => ['198.51.100.98']], false],
            [['ns1.hosting.test' => ['198.51.100.99'], 'ns2.hosting.test' => null], null],
        ];

        foreach ($answers as [$names, $asked]) {
            $this->publicDns($names);
            $this->get(route('admin.dns-server.check', ['domain' => 'shop.example']))->assertInertia(fn (Assert $page) => $page->where('result.asked', $asked));
        }
    }

    public function test_a_silent_server_and_a_domain_on_two_servers_raise_an_alert()
    {
        Queue::fake();
        NotificationChannel::factory()->create(['user_id' => $this->admin()->id]);
        $agent = $this->agent(['sources' => [
            ['name' => 'web1.example.net', 'reachable' => false, 'joined' => true, 'zones' => 2],
            ['name' => 'web2.example.net', 'reachable' => false, 'joined' => false, 'zones' => 0],
        ]]);
        $check = fn () => $this->artisan('rayxo:check-dns-cluster')->assertSuccessful();

        $check();
        Queue::assertNothingPushed();

        $check();
        $check();
        Queue::assertPushed(DeliverAlert::class, 1);
        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $alert): bool => str_contains($alert->subject, 'web1.example.net'));

        $agent->status['clashes'] = [['zone' => 'shop.example', 'owner' => 'web1.example.net', 'source' => 'web2.example.net']];
        $check();
        $check();
        Queue::assertPushed(DeliverAlert::class, 2);
    }

    public function test_the_agent_is_set_up_again_and_looks_for_moved_domains()
    {
        $agent = $this->agent();
        $source = DnsSource::factory()->create();

        $this->artisan('rayxo:sync-dns-cluster')->assertSuccessful();
        $this->assertSame($source->name, $agent->last('dns.sources_apply')['sources'][0]['name']);

        $this->artisan('rayxo:refresh-dns-sources')->assertSuccessful();
        $this->assertNotNull($agent->last('dns.sources_refresh'));

        $agent->failure = 'no answer';
        $this->artisan('rayxo:sync-dns-cluster')->assertFailed();
        $this->artisan('rayxo:refresh-dns-sources')->assertSuccessful();
    }

    public function test_the_information_page_shows_the_hosting_business()
    {
        $agent = $this->agent();
        $this->actingAs($this->admin());

        $this->get(route('admin.server-settings.index'))->assertInertia(fn (Assert $page) => $page
            ->where('info_page', ['name' => '', 'website' => '', 'url' => 'https://ns1.example.org/']));

        // A website typed without https:// gets it.
        $this->put(route('admin.dns-server.info-page'), ['name' => '  Contoh   Hosting ', 'website' => 'www.example.org/id'])
            ->assertSessionHasNoErrors()->assertRedirect();

        $this->assertSame([
            'hostname' => 'ns1.example.org',
            'address' => '192.0.2.1',
            'name' => 'Contoh Hosting',
            'website' => 'https://www.example.org/id',
            'locale' => 'en',
        ], $agent->last('dns.info_page'));

        $this->get(route('admin.server-settings.index'))->assertInertia(fn (Assert $page) => $page
            ->where('info_page.name', 'Contoh Hosting')
            ->where('info_page.website', 'https://www.example.org/id'));

        $this->assertSame(['name' => 'Contoh Hosting', 'website' => 'https://www.example.org/id'], AuditLog::query()->where('action', 'dns.info_page_changed')->sole()->changes);

        // Both can be taken off again.
        $this->put(route('admin.dns-server.info-page'), ['name' => '', 'website' => ''])->assertSessionHasNoErrors();
        $this->assertSame(['', ''], [$agent->last('dns.info_page')['name'], $agent->last('dns.info_page')['website']]);
    }

    public function test_what_the_information_page_cannot_show_is_refused()
    {
        $agent = $this->agent();
        $this->actingAs($this->admin());

        foreach ([
            ['name' => str_repeat('a', 81)],
            ['name' => "Contoh\u{202E}Hosting"],
            ['name' => ['Contoh']],
            ['website' => 'javascript:alert(1)'],
            ['website' => 'ftp://example.org'],
            ['website' => 'https://admin:secret@example.org'],
            ['website' => 'https://example.org/'.str_repeat('a', 200)],
            ['website' => 'not a website'],
        ] as $input) {
            $this->put(route('admin.dns-server.info-page'), $input)->assertSessionHasErrors(array_keys($input));
        }

        $this->assertNull($agent->last('dns.info_page'));
    }

    public function test_the_information_page_stays_as_it_is_when_the_agent_cannot_write_it()
    {
        $agent = $this->agent();
        $agent->failure = 'no answer';

        $this->actingAs($this->admin())
            ->put(route('admin.dns-server.info-page'), ['name' => 'Contoh Hosting'])
            ->assertSessionHasErrors('name');

        $this->assertDatabaseMissing('settings', ['key' => DnsInfoPageService::SETTING]);
        $this->assertDatabaseMissing('audit_logs', ['action' => 'dns.info_page_changed']);
    }

    public function test_the_information_page_follows_an_update_and_the_default_language()
    {
        $agent = $this->agent();
        Setting::query()->create(['key' => DnsInfoPageService::SETTING, 'value' => ['name' => 'Contoh Hosting', 'website' => '']]);

        $this->artisan('rayxo:sync-dns-cluster')->assertSuccessful();
        $this->assertSame(['Contoh Hosting', 'en'], [$agent->last('dns.info_page')['name'], $agent->last('dns.info_page')['locale']]);

        $this->actingAs($this->admin())->put(route('admin.server-settings.locale'), ['locale' => 'id'])->assertSessionHasNoErrors();
        $this->assertSame(['Contoh Hosting', 'id'], [$agent->last('dns.info_page')['name'], $agent->last('dns.info_page')['locale']]);

        // The DNS server itself does not need the page.
        $agent->failure = 'no answer';
        $agent->failing = 'dns.info_page';
        $this->artisan('rayxo:sync-dns-cluster')->assertSuccessful();
        $this->put(route('admin.server-settings.locale'), ['locale' => 'en'])->assertSessionHasNoErrors()->assertRedirect();
    }

    public function test_a_hosting_server_has_no_information_page()
    {
        config(['hosting.mode' => 'hosting']);
        $agent = $this->agent();
        $this->actingAs($this->admin());

        $this->put(route('admin.dns-server.info-page'), ['name' => 'Contoh Hosting'])->assertNotFound();
        $this->put(route('admin.server-settings.locale'), ['locale' => 'id'])->assertSessionHasNoErrors();
        $this->artisan('rayxo:sync-dns-cluster')->assertSuccessful();

        $this->assertNull($agent->last('dns.info_page'));
    }

    public function test_only_alerts_that_can_happen_are_offered()
    {
        $events = NotificationEvents::for($this->admin()->role);

        $this->assertContains(NotificationEvents::DNS_CLUSTER, $events);
        $this->assertContains(NotificationEvents::UPDATE_AVAILABLE, $events);
        $this->assertNotContains(NotificationEvents::BACKUP, $events);
        $this->assertNotContains(NotificationEvents::VIRUS_FOUND, $events);
    }

    public function test_nothing_about_hosting_is_scheduled()
    {
        $commands = fn (): array => collect($this->app->make(Schedule::class)->events())
            ->map(fn ($event): string => preg_match('/(rayxo:[a-z-]+|model:prune)/', (string) $event->command, $match) === 1 ? $match[1] : (string) $event->command)
            ->sort()->values()->all();

        $hosting = $commands();
        $this->assertContains('rayxo:run-backups', $hosting);
        $this->assertContains('rayxo:check-dns-cluster', $hosting);
        $this->assertNotContains('rayxo:refresh-dns-sources', $hosting);

        $_ENV['RAYXO_MODE'] = $_SERVER['RAYXO_MODE'] = 'dns-server';

        try {
            $this->refreshApplication();

            $this->assertSame(['rayxo:check-alerts', 'rayxo:check-dns-cluster', 'rayxo:check-updates', 'rayxo:refresh-dns-sources'], $commands());
        } finally {
            unset($_ENV['RAYXO_MODE'], $_SERVER['RAYXO_MODE']);
        }
    }
}
