<?php

namespace Tests\Feature\Dns;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\TaskStatus;
use App\Jobs\DeliverAlert;
use App\Models\AuditLog;
use App\Models\DnsNode;
use App\Models\NotificationChannel;
use App\Models\Task;
use App\Models\User;
use App\Support\DnsJoinCode;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

/**
 * The hosting server's side of a DNS cluster.
 */
class DnsClusterTest extends TestCase
{
    use RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();

        Cache::flush();
        config(['app.url' => 'https://web1.example.net:2222', 'hosting.public_ip' => '198.51.100.10']);
    }

    private function admin(): User
    {
        return User::factory()->admin()->create();
    }

    private function code(string $node = 'ns1.example.org', string $address = '192.0.2.1', string $server = 'web1.example.net', string $key = 'rayxo-aaaaaaaaaaaaaaaa'): string
    {
        return (new DnsJoinCode($server, $node, $address, $key, base64_encode(str_repeat('k', 32))))->encode();
    }

    /**
     * An agent that reports the DNS servers of $status, which a test can
     * change along the way.
     *
     * @param  array<string, array<string, mixed>>  $nodes
     */
    private function agent(array $nodes): object
    {
        $agent = new class($nodes)
        {
            public bool $silent = false;

            /** @param array<string, array<string, mixed>> $nodes */
            public function __construct(public array $nodes) {}
        };

        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andReturnUsing(function (string $method) use ($agent): array {
            if ($agent->silent) {
                throw new AgentException('no answer');
            }

            return $method === 'dns.cluster_status' ? ['zones' => 3, 'nodes' => array_map(
                fn (string $name, array $node): array => ['name' => $name, 'reachable' => true, 'synced' => 3, 'problems' => [], 'problem_count' => 0, ...$node],
                array_keys($agent->nodes),
                $agent->nodes,
            )] : [];
        }));

        return $agent;
    }

    private function wrong(string ...$zones): array
    {
        return ['synced' => 3 - count($zones), 'problem_count' => count($zones), 'problems' => array_map(fn (string $zone): array => ['zone' => $zone, 'state' => 'behind', 'serial' => 2, 'node_serial' => 1], $zones)];
    }

    public function test_only_the_administrator_reaches_the_dns_cluster()
    {
        $node = DnsNode::factory()->create();

        foreach ([User::factory()->create(), User::factory()->reseller()->create()] as $user) {
            $this->actingAs($user)->get(route('admin.dns-cluster.index'))->assertForbidden();
            $this->actingAs($user)->post(route('admin.dns-cluster.nodes.store'), ['code' => $this->code()])->assertForbidden();
            $this->actingAs($user)->delete(route('admin.dns-cluster.nodes.destroy', $node))->assertForbidden();
        }

        $this->assertSame(1, DnsNode::query()->count());
    }

    public function test_a_server_without_a_cluster_only_learns_how_to_make_one()
    {
        Queue::fake();
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldNotReceive('call'));

        $this->actingAs($this->admin())->get(route('admin.dns-cluster.index'))->assertOk()->assertInertia(fn (Assert $page) => $page
            ->component('admin/dns-cluster/index')
            ->where('server_name', 'web1.example.net')
            ->where('public_ip', '198.51.100.10')
            ->where('nodes', [])
            ->where('change', null)
            ->loadDeferredProps(fn (Assert $page) => $page->where('status', null)));

        $this->artisan('rayxo:check-dns-cluster')->assertSuccessful();
        $this->artisan('rayxo:sync-dns-cluster')->assertSuccessful();

        $this->assertSame(0, Task::query()->count());
        Queue::assertNothingPushed();
    }

    public function test_the_code_of_a_dns_server_joins_it()
    {
        Queue::fake();
        $admin = $this->admin();

        $this->actingAs($admin)->post(route('admin.dns-cluster.nodes.store'), ['code' => $this->code()])->assertSessionHasNoErrors();
        $this->actingAs($admin)->post(route('admin.dns-cluster.nodes.store'), ['code' => $this->code('ns2.example.org', '192.0.2.2', key: 'rayxo-bbbbbbbbbbbbbbbb')])->assertSessionHasNoErrors();

        $task = Task::query()->where('action', 'dns.cluster_apply')->get()->last();
        $secret = base64_encode(str_repeat('k', 32));

        $this->assertSame(2, Task::query()->count());
        $this->assertSame([
            'server' => 'web1.example.net',
            'nodes' => [
                ['name' => 'ns1.example.org', 'address' => '192.0.2.1', 'key_name' => 'rayxo-aaaaaaaaaaaaaaaa', 'secret' => $secret],
                ['name' => 'ns2.example.org', 'address' => '192.0.2.2', 'key_name' => 'rayxo-bbbbbbbbbbbbbbbb', 'secret' => $secret],
            ],
        ], $task->payload);
        $this->assertSame(['dns.cluster_joined', 'dns.cluster_joined'], AuditLog::query()->pluck('action')->all());

        // The key is a secret: encrypted at rest, and never on the page.
        $this->assertStringNotContainsString($secret, (string) DB::table('dns_nodes')->value('secret'));
        $this->assertStringNotContainsString($secret, (string) json_encode(AuditLog::query()->get()));
        $this->actingAs($admin)->get(route('admin.dns-cluster.index'))->assertDontSee($secret)->assertDontSee('rayxo-aaaaaaaaaaaaaaaa')
            ->assertInertia(fn (Assert $page) => $page
                ->has('nodes', 2)
                ->where('nodes.0.name', 'ns1.example.org')
                ->where('nodes.0.address', '192.0.2.1')
                ->missing('nodes.0.secret')
                ->where('change', ['status' => 'queued', 'error' => null]));
    }

    public function test_a_new_code_replaces_the_key_of_a_joined_dns_server()
    {
        Queue::fake();
        $node = DnsNode::factory()->create(['name' => 'ns1.example.org', 'address' => '192.0.2.1']);

        $this->actingAs($this->admin())->post(route('admin.dns-cluster.nodes.store'), ['code' => $this->code(address: '192.0.2.99')])->assertSessionHasNoErrors();

        $this->assertSame(1, DnsNode::query()->count());
        $this->assertSame('rayxo-aaaaaaaaaaaaaaaa', $node->refresh()->key_name);
        $this->assertSame('192.0.2.99', $node->address);
    }

    public function test_a_code_that_does_not_fit_is_refused()
    {
        Queue::fake();
        DnsNode::factory()->create(['name' => 'ns1.example.org', 'address' => '192.0.2.1']);

        $refused = [
            'cut off' => substr($this->code(), 0, -3),
            'for another server' => $this->code('ns2.example.org', '192.0.2.2', 'web2.example.net'),
            'made here' => $this->code('ns2.example.org', '198.51.100.10'),
            'an address in use' => $this->code('ns2.example.org', '192.0.2.1'),
            'empty' => '',
        ];

        foreach ($refused as $code) {
            $this->actingAs($this->admin())->from(route('admin.dns-cluster.index'))->post(route('admin.dns-cluster.nodes.store'), ['code' => $code])
                ->assertSessionHasErrors('code')
                ->assertSessionMissing('_old_input.code');
        }

        $this->assertSame(1, DnsNode::query()->count());
        Queue::assertNothingPushed();
    }

    public function test_a_server_has_at_most_eight_dns_servers()
    {
        Queue::fake();
        DnsNode::factory()->count(8)->create();

        $this->actingAs($this->admin())->post(route('admin.dns-cluster.nodes.store'), ['code' => $this->code('ns9.example.org', '203.0.113.9')])->assertSessionHasErrors('code');

        $this->assertSame(8, DnsNode::query()->count());
    }

    public function test_a_server_with_a_new_hostname_keeps_the_name_its_dns_servers_know()
    {
        Queue::fake();
        DnsNode::factory()->create(['server' => 'web1.example.net']);
        config(['app.url' => 'https://new-name.example.net:2222']);

        $this->actingAs($this->admin())->get(route('admin.dns-cluster.index'))->assertInertia(fn (Assert $page) => $page->where('server_name', 'web1.example.net'));
        $this->actingAs($this->admin())->post(route('admin.dns-cluster.nodes.store'), ['code' => $this->code('ns2.example.org', '203.0.113.2')])->assertSessionHasNoErrors();

        $this->assertSame('web1.example.net', Task::query()->firstOrFail()->payload['server']);
    }

    public function test_removing_the_last_dns_server_ends_the_cluster()
    {
        Queue::fake();
        $node = DnsNode::factory()->create(['server' => 'web1.example.net']);

        $this->actingAs($this->admin())->delete(route('admin.dns-cluster.nodes.destroy', $node))->assertSessionHasNoErrors();

        $this->assertSame(0, DnsNode::query()->count());
        $this->assertSame(['server' => 'web1.example.net', 'nodes' => []], Task::query()->firstOrFail()->payload);
        $this->assertSame('dns.cluster_left', AuditLog::query()->firstOrFail()->action);
    }

    public function test_the_page_shows_what_the_dns_servers_answer_and_why_a_change_failed()
    {
        DnsNode::factory()->create(['name' => 'ns1.example.org']);
        Task::create(['action' => 'dns.cluster_apply', 'payload' => [], 'status' => TaskStatus::Queued])->markFailed('PowerDNS is down');
        $agent = $this->agent(['ns1.example.org' => $this->wrong('shop.example')]);

        $this->actingAs($this->admin())->get(route('admin.dns-cluster.index'))->assertInertia(fn (Assert $page) => $page
            ->where('change', ['status' => 'failed', 'error' => 'PowerDNS is down'])
            ->loadDeferredProps(fn (Assert $page) => $page
                ->where('status.zones', 3)
                ->where('status.nodes.0.synced', 2)
                ->where('status.nodes.0.problems.0.zone', 'shop.example')));

        $agent->silent = true;

        $this->actingAs($this->admin())->get(route('admin.dns-cluster.index'))->assertInertia(fn (Assert $page) => $page
            ->loadDeferredProps(fn (Assert $page) => $page->where('status', null)));
    }

    public function test_a_change_that_failed_can_be_tried_again()
    {
        Queue::fake();
        DnsNode::factory()->create(['name' => 'ns1.example.org']);
        $task = Task::create(['action' => 'dns.cluster_apply', 'payload' => [], 'status' => TaskStatus::Queued]);
        $retry = fn (User $user) => $this->actingAs($user)->from(route('admin.dns-cluster.index'))->post(route('admin.dns-cluster.retry'));

        // Still under way: there is nothing to try again.
        $retry($this->admin())->assertRedirect(route('admin.dns-cluster.index'));
        $this->assertSame(1, Task::query()->count());

        $task->markFailed('PowerDNS is down');
        $retry(User::factory()->create())->assertForbidden();
        $retry($this->admin())->assertRedirect(route('admin.dns-cluster.index'));

        $again = Task::query()->whereKeyNot($task->id)->sole();
        $this->assertSame('dns.cluster_apply', $again->action);
        $this->assertSame('ns1.example.org', $again->payload['nodes'][0]['name']);
    }

    public function test_an_upgrade_sets_the_cluster_up_again()
    {
        Queue::fake();
        DnsNode::factory()->create(['name' => 'ns1.example.org']);

        $this->artisan('rayxo:sync-dns-cluster')->assertSuccessful();

        $this->assertSame('ns1.example.org', Task::query()->firstOrFail()->payload['nodes'][0]['name']);
    }

    public function test_only_what_stays_wrong_raises_an_alert_and_once()
    {
        Queue::fake();
        NotificationChannel::factory()->create(['user_id' => $this->admin()->id]);
        DnsNode::factory()->create(['name' => 'ns1.example.org']);
        $agent = $this->agent(['ns1.example.org' => $this->wrong('shop.example')]);
        $check = fn () => $this->artisan('rayxo:check-dns-cluster')->assertSuccessful();

        // Lagging once is normal, and so is another domain the next time.
        $check();
        $agent->nodes['ns1.example.org'] = $this->wrong('blog.example');
        $check();
        Queue::assertNothingPushed();

        $check();
        $check();
        Queue::assertPushed(DeliverAlert::class, 1);
        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $alert): bool => str_contains($alert->subject, 'ns1.example.org') && str_contains($alert->body, 'blog.example'));

        // Once it was fine, the next time is news again.
        $agent->nodes['ns1.example.org'] = [];
        $check();
        $agent->nodes['ns1.example.org'] = $this->wrong('blog.example');
        $check();
        $check();
        Queue::assertPushed(DeliverAlert::class, 2);
    }

    public function test_a_dns_server_that_stays_away_raises_an_alert()
    {
        Queue::fake();
        NotificationChannel::factory()->create(['user_id' => $this->admin()->id]);
        DnsNode::factory()->create(['name' => 'ns1.example.org']);
        $agent = $this->agent(['ns1.example.org' => ['reachable' => false]]);

        $this->artisan('rayxo:check-dns-cluster')->assertSuccessful();
        Queue::assertNothingPushed();

        // An agent that restarts does not count as a check.
        $agent->silent = true;
        $this->artisan('rayxo:check-dns-cluster')->assertSuccessful();
        Queue::assertNothingPushed();

        $agent->silent = false;
        $this->artisan('rayxo:check-dns-cluster')->assertSuccessful();
        Queue::assertPushed(DeliverAlert::class, 1);
    }

    public function test_the_server_settings_name_the_dns_servers()
    {
        DnsNode::factory()->create(['name' => 'ns1.example.org']);

        $this->actingAs($this->admin())->get(route('admin.server-settings.index'))->assertInertia(fn (Assert $page) => $page
            ->where('server_mode', 'hosting')
            ->where('dns_servers', ['ns1.example.org']));
    }

    public function test_a_hosting_server_does_not_have_the_pages_of_a_dns_server()
    {
        $this->actingAs($this->admin());

        foreach (['admin.dns-server.servers.index', 'admin.dns-server.domains.index', 'admin.dns-server.check'] as $route) {
            $this->get(route($route))->assertNotFound();
        }

        $this->post(route('admin.dns-server.servers.store'), ['name' => 'web2.example.net', 'address' => '192.0.2.5'])->assertNotFound();
    }
}
