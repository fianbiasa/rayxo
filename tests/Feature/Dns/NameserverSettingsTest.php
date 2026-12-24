<?php

namespace Tests\Feature\Dns;

use App\Agent\AgentClient;
use App\Models\AuditLog;
use App\Models\DnsNode;
use App\Models\Setting;
use App\Models\Task;
use App\Models\User;
use App\Services\DnsService;
use App\Services\DomainService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\Concerns\AnswersPublicDns;
use Tests\TestCase;

class NameserverSettingsTest extends TestCase
{
    use AnswersPublicDns, RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        config(['app.url' => 'https://server.example.net:2222', 'hosting.public_ip' => '203.0.113.10']);
        $this->publicDns(array_fill_keys(['ns1.hosting.test', 'ns2.hosting.test', 'ns.hosting.test'], ['203.0.113.10']));
    }

    /**
     * What the settings page says about where the saved nameservers lead.
     *
     * @return list<array{name: string, status: string, addresses: list<string>, servers: list<string>}>
     */
    private function checked(): array
    {
        $checked = [];

        $this->actingAs(User::factory()->admin()->create())
            ->get(route('admin.server-settings.index'))
            ->assertInertia(function (Assert $page) use (&$checked): void {
                $page->missing('nameserver_check')->loadDeferredProps('nameservers', function (Assert $page) use (&$checked): void {
                    $checked = $page->toArray()['props']['nameserver_check'];
                });
            });

        return $checked;
    }

    public function test_nameservers_default_to_the_domain_of_the_hostname()
    {
        $this->assertSame(['ns1.example.net', 'ns2.example.net'], $this->app->make(DnsService::class)->nameservers());

        config(['app.url' => 'https://example.net']);

        $this->assertSame(['ns1.example.net', 'ns2.example.net'], DnsService::defaultNameservers());
    }

    public function test_an_admin_changes_the_nameservers_and_every_zone_follows()
    {
        $admin = User::factory()->admin()->create();
        $account = User::factory()->create();
        $this->app->make(DomainService::class)->create($account, 'example.com', $account);
        Task::query()->delete();

        $this->actingAs($admin)
            ->from(route('admin.server-settings.index'))
            ->put(route('admin.server-settings.nameservers'), ['ns1' => ' NS1.Hosting.TEST ', 'ns2' => 'ns2.hosting.test'])
            ->assertSessionHasNoErrors()
            ->assertInertiaFlash('toast.message', 'The nameservers are saved; 1 DNS zones are being rewritten.');

        $this->assertSame(['ns1.hosting.test', 'ns2.hosting.test'], Setting::query()->where('key', DnsService::NAMESERVERS)->value('value'));
        $this->assertSame(['ns1.hosting.test', 'ns2.hosting.test'], Task::query()->where('action', 'dns.sync_zone')->sole()->payload['nameservers']);
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'server.nameservers_changed', 'actor_id' => $admin->id]);

        $this->actingAs($admin)
            ->put(route('admin.server-settings.nameservers'), ['ns1' => 'ns.hosting.test', 'ns2' => ''])
            ->assertSessionHasNoErrors();

        $this->assertSame(['ns.hosting.test'], $this->app->make(DnsService::class)->nameservers());
    }

    /**
     * @return array<string, array{array<string, string>, string}>
     */
    public static function invalidNameservers(): array
    {
        return [
            'missing first' => [['ns1' => '', 'ns2' => 'ns2.hosting.test'], 'ns1'],
            'not a host name' => [['ns1' => 'ns 1.hosting.test'], 'ns1'],
            'single label' => [['ns1' => 'localhost'], 'ns1'],
            'the same twice' => [['ns1' => 'ns1.hosting.test', 'ns2' => 'NS1.hosting.test'], 'ns2'],
        ];
    }

    /**
     * @param  array<string, string>  $data
     */
    #[DataProvider('invalidNameservers')]
    public function test_invalid_nameservers_are_refused(array $data, string $error)
    {
        $this->actingAs(User::factory()->admin()->create())
            ->put(route('admin.server-settings.nameservers'), $data)
            ->assertSessionHasErrors($error);

        $this->assertDatabaseMissing('settings', ['key' => DnsService::NAMESERVERS]);
        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_nameservers_that_lead_elsewhere_are_not_saved_unless_the_admin_insists()
    {
        $this->publicDns(['ns1.hosting.test' => ['198.51.100.99']]);
        $this->actingAs(User::factory()->admin()->create());
        $nameservers = ['ns1' => 'ns1.hosting.test', 'ns2' => 'ns2.hosting.test'];

        $this->put(route('admin.server-settings.nameservers'), $nameservers)->assertSessionHasErrors([
            'ns1' => 'ns1.hosting.test points to 198.51.100.99. It must point to server.example.net (203.0.113.10).',
            'ns2' => 'ns2.hosting.test has no A record. It must point to server.example.net (203.0.113.10).',
            'save_anyway',
        ]);
        $this->assertDatabaseMissing('settings', ['key' => DnsService::NAMESERVERS]);

        $this->put(route('admin.server-settings.nameservers'), [...$nameservers, 'save_anyway' => '1'])->assertSessionHasNoErrors();
        $this->assertSame(['ns1.hosting.test', 'ns2.hosting.test'], $this->app->make(DnsService::class)->nameservers());
    }

    public function test_nameservers_are_saved_when_public_dns_does_not_answer()
    {
        $this->publicDns(['ns1.hosting.test' => null]);

        $this->actingAs(User::factory()->admin()->create())
            ->put(route('admin.server-settings.nameservers'), ['ns1' => 'ns1.hosting.test'])
            ->assertSessionHasNoErrors();

        $this->assertSame(['ns1.hosting.test'], $this->app->make(DnsService::class)->nameservers());
    }

    public function test_the_settings_page_tells_where_the_nameservers_lead()
    {
        $this->publicDns(['ns1.example.net' => ['203.0.113.10']]);

        $this->assertSame([
            ['name' => 'ns1.example.net', 'status' => 'ok', 'addresses' => ['203.0.113.10'], 'servers' => ['server.example.net']],
            ['name' => 'ns2.example.net', 'status' => 'missing', 'addresses' => [], 'servers' => []],
        ], $this->checked());

        $this->publicDns(['ns1.example.net' => ['203.0.113.10', '198.51.100.99'], 'ns2.example.net' => null]);

        $this->assertSame(['wrong', 'unknown'], array_column($this->checked(), 'status'));
    }

    public function test_every_address_of_the_server_may_be_a_nameserver()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(
            fn (string $method): array => $method === 'network.addresses' ? ['addresses' => [['address' => '203.0.113.11', 'prefix' => 24]]] : [],
        ));
        $this->publicDns(['ns1.example.net' => ['203.0.113.10'], 'ns2.example.net' => ['203.0.113.11']]);

        $this->assertSame(['ok', 'ok'], array_column($this->checked(), 'status'));
    }

    public function test_in_a_cluster_the_nameservers_must_lead_to_the_dns_servers_by_whatever_name()
    {
        DnsNode::factory()->create(['name' => 'ares.example.org', 'address' => '192.0.2.1']);
        DnsNode::factory()->create(['name' => 'hera.example.org', 'address' => '192.0.2.2']);

        $this->publicDns(['ns1.example.net' => ['192.0.2.1'], 'ns2.example.net' => ['192.0.2.2']]);
        $checked = $this->checked();
        $this->assertSame(['ok', 'ok'], array_column($checked, 'status'));
        $this->assertSame([['ares.example.org'], ['hera.example.org']], array_column($checked, 'servers'));

        // This server answers too, but not while it is down.
        $this->publicDns(['ns1.example.net' => ['203.0.113.10'], 'ns2.example.net' => ['198.51.100.99']]);
        $this->assertSame(['self', 'wrong'], array_column($this->checked(), 'status'));

        $this->put(route('admin.server-settings.nameservers'), ['ns1' => 'ns1.example.net'])->assertSessionHasNoErrors();
        $this->put(route('admin.server-settings.nameservers'), ['ns1' => 'ns2.example.net'])->assertSessionHasErrors([
            'ns1' => 'ns2.example.net points to 198.51.100.99. It must point to ares.example.org (192.0.2.1), hera.example.org (192.0.2.2).',
        ]);
    }

    public function test_only_admins_change_the_nameservers()
    {
        $this->actingAs(User::factory()->create())
            ->put(route('admin.server-settings.nameservers'), ['ns1' => 'ns1.hosting.test'])
            ->assertForbidden();

        $this->assertDatabaseMissing('settings', ['key' => DnsService::NAMESERVERS]);
    }
}
