<?php

namespace Tests\Feature\Dns;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\DnsRecord;
use App\Models\DnsZone;
use App\Models\User;
use App\Services\DnsPropagationService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\Concerns\AnswersPublicDns;
use Tests\TestCase;

class DnsPropagationTest extends TestCase
{
    use AnswersPublicDns, RefreshDatabase;

    private User $account;

    private DnsZone $zone;

    /**
     * What each address answers, as the agent reports it.
     *
     * @var array<string, array<string, mixed>>
     */
    private array $answers = [];

    /**
     * @var array<string, mixed>
     */
    private array $asked = [];

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        config(['hosting.public_ip' => '203.0.113.10', 'app.url' => 'https://server.example.net:2222']);
        $this->publicDns(['ns1.example.net' => ['203.0.113.10'], 'ns2.example.net' => null]);

        $this->account = User::factory()->create();
        $this->zone = DnsZone::factory()->for($this->account, 'account')->create(['name' => 'example.com']);

        $this->mock(AgentClient::class, function (MockInterface $mock): void {
            $mock->shouldReceive('call')->with('dns.query', \Mockery::any())->andReturnUsing(function (string $method, array $params): array {
                $this->asked = $params;

                return ['answers' => array_map(fn (array $server): array => [
                    'address' => $server['address'], 'answered' => true, 'values' => [], 'ttl' => 0, ...$this->answers[$server['address']] ?? [],
                ], $params['servers'])];
            });
        });
    }

    private function record(string $type, string $content, ?int $priority = null): DnsRecord
    {
        return $this->zone->records()->create(['name' => 'example.com', 'type' => $type, 'content' => $content, 'ttl' => 3600, 'priority' => $priority]);
    }

    public function test_every_server_is_compared_with_the_panel()
    {
        $first = $this->record('MX', 'mail.example.com', 10);
        $this->record('MX', 'backup.example.org', 20);
        $this->record('A', '203.0.113.10');

        $this->answers = [
            '203.0.113.10' => ['values' => ['20 backup.example.org', '10 mail.example.com'], 'ttl' => 3600],
            '1.1.1.1' => ['values' => ['10 old.example.org'], 'ttl' => 1200],
            '8.8.8.8' => ['answered' => false],
        ];

        $response = $this->actingAs($this->account)
            ->getJson(route('dns.propagation.record', $first))
            ->assertOk()
            ->assertJsonPath('name', 'example.com')
            ->assertJsonPath('type', 'MX')
            ->assertJsonPath('expected', ['10 mail.example.com', '20 backup.example.org'])
            ->assertJsonPath('servers.0', ['name' => 'ns1.example.net', 'address' => '203.0.113.10', 'own' => true, 'state' => 'same', 'values' => ['20 backup.example.org', '10 mail.example.com'], 'ttl' => 3600])
            ->assertJsonPath('servers.1', ['name' => 'Cloudflare', 'address' => '1.1.1.1', 'own' => false, 'state' => 'different', 'values' => ['10 old.example.org'], 'ttl' => 1200]);

        $this->assertSame(['silent', 'missing'], array_column(array_slice($response->json('servers'), 2, 2), 'state'));
        // A nameserver that public DNS gives no address of.
        $this->assertSame(['name' => 'ns2.example.net', 'address' => null, 'own' => true, 'state' => 'silent', 'values' => [], 'ttl' => 0], last($response->json('servers')));
        $this->assertCount(2 + count(DnsPropagationService::RESOLVERS), $response->json('servers'));

        $this->assertSame(['example.com', 'MX'], [$this->asked['name'], $this->asked['type']]);
        $this->assertSame([['address' => '203.0.113.10', 'recurse' => false], ['address' => '1.1.1.1', 'recurse' => true]], array_slice($this->asked['servers'], 0, 2));
    }

    public function test_the_nameservers_of_a_domain_are_asked_for_without_a_record()
    {
        $this->answers = ['1.1.1.1' => ['values' => ['NS2.example.net', 'ns1.example.net.'], 'ttl' => 300], '8.8.8.8' => ['values' => ['ns1.other.test'], 'ttl' => 300]];

        $this->actingAs($this->account)
            ->getJson(route('dns.propagation.zone', $this->zone))
            ->assertOk()
            ->assertJsonPath('type', 'NS')
            ->assertJsonPath('expected', ['ns1.example.net', 'ns2.example.net'])
            ->assertJsonPath('servers.1.state', 'same')
            ->assertJsonPath('servers.2.state', 'different');
    }

    #[DataProvider('writings')]
    public function test_another_way_of_writing_a_value_is_no_difference(string $type, string $content, ?int $priority, string $answer, string $state)
    {
        $this->answers = ['1.1.1.1' => ['values' => [$answer]]];

        $this->actingAs($this->account)
            ->getJson(route('dns.propagation.record', $this->record($type, $content, $priority)))
            ->assertJsonPath('servers.1.state', $state);
    }

    /**
     * @return array<string, array{string, string, int|null, string, string}>
     */
    public static function writings(): array
    {
        return [
            'an IPv6 address' => ['AAAA', '2001:db8:0:0::10', null, '2001:db8::10', 'same'],
            'another IPv6 address' => ['AAAA', '2001:db8::10', null, '2001:db8::11', 'different'],
            'an SRV record' => ['SRV', '5 5060 sip.example.com', 1, '1 5 5060 SIP.example.com', 'same'],
            'a CAA record' => ['CAA', '0 issue letsencrypt.org', null, '0 issue letsencrypt.org', 'same'],
            'text in capitals' => ['TXT', 'v=spf1 -all', null, 'V=SPF1 -all', 'different'],
        ];
    }

    public function test_only_the_owner_and_administrators_may_ask()
    {
        $record = $this->record('A', '203.0.113.10');

        $this->actingAs(User::factory()->create())->getJson(route('dns.propagation.record', $record))->assertNotFound();
        $this->actingAs(User::factory()->create())->getJson(route('dns.propagation.zone', $this->zone))->assertNotFound();
        $this->assertSame([], $this->asked);

        $this->actingAs(User::factory()->admin()->create())->getJson(route('admin.dns.propagation.record', $record))->assertOk();
    }

    public function test_a_server_without_its_agent_says_so()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andThrow(new AgentException('down')));

        $this->actingAs($this->account)
            ->getJson(route('dns.propagation.zone', $this->zone))
            ->assertStatus(503)
            ->assertJsonPath('message', 'The check did not finish. Try again in a moment.');
    }
}
