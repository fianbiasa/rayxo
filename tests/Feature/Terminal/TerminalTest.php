<?php

namespace Tests\Feature\Terminal;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Models\AuditLog;
use App\Models\Package;
use App\Models\User;
use App\Services\SshService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class TerminalTest extends TestCase
{
    use RefreshDatabase;

    private User $admin;

    private Package $package;

    private User $account;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->admin = User::factory()->admin()->create();
        $this->package = Package::factory()->for($this->admin, 'owner')->create(['ssh' => true]);
        $this->account = User::factory()->create([
            'username' => 'budi',
            'owner_id' => $this->admin->id,
            'package_id' => $this->package->id,
            'ssh_enabled' => true,
        ]);
    }

    public function test_an_account_with_ssh_gets_a_ticket_for_the_address_it_uses()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')
            ->once()
            ->with('terminal.ticket', ['username' => 'budi', 'origin' => 'https://panel.example.net:2222'], 15)
            ->andReturn(['ticket' => 'one-time-ticket']));

        $this->actingAs($this->account)
            ->postJson('https://panel.example.net:2222/terminal/ticket')
            ->assertOk()
            ->assertExactJson(['ticket' => 'one-time-ticket', 'path' => '/terminal/ws'])
            ->assertHeader('Cache-Control', 'no-store, private');

        $log = AuditLog::query()->where('action', 'terminal.opened')->sole();

        $this->assertSame($this->account->id, $log->actor_id);
        $this->assertNull($log->impersonator_id);
        // The ticket opens a shell, so it is written nowhere.
        $this->assertStringNotContainsString('one-time-ticket', $log->toJson());
    }

    public function test_an_admin_signed_in_as_the_account_is_named_in_the_audit_log()
    {
        $this->actingAs($this->admin)
            ->withSession(['auth.password_confirmed_at' => time()])
            ->post(route('admin.accounts.login-as', $this->account));

        $this->postJson(route('terminal.ticket'))->assertOk();

        $this->assertDatabaseHas(AuditLog::class, [
            'action' => 'terminal.opened',
            'actor_id' => $this->account->id,
            'impersonator_id' => $this->admin->id,
        ]);
    }

    /**
     * @return array<string, array{array<string, mixed>, bool}>
     */
    public static function accountsWithoutAShell(): array
    {
        return [
            'SSH turned off' => [['ssh_enabled' => false], true],
            'a package without SSH' => [[], false],
        ];
    }

    /**
     * @param  array<string, mixed>  $account
     */
    #[DataProvider('accountsWithoutAShell')]
    public function test_an_account_without_a_shell_gets_no_ticket(array $account, bool $packageHasSsh)
    {
        $this->package->update(['ssh' => $packageHasSsh]);
        $this->account->forceFill($account)->save();
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldNotReceive('call'));

        $this->actingAs($this->account->fresh())
            ->postJson(route('terminal.ticket'))
            ->assertUnprocessable()
            ->assertJsonValidationErrors(['terminal' => 'Turn on SSH first']);

        $this->assertDatabaseMissing(AuditLog::class, ['action' => 'terminal.opened']);
    }

    public function test_an_account_that_is_not_active_is_signed_out_instead()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldNotReceive('call'));

        foreach ([AccountStatus::Suspended, AccountStatus::Pending] as $status) {
            $this->account->forceFill(['status' => $status])->save();

            $this->actingAs($this->account->fresh())
                ->postJson(route('terminal.ticket'))
                ->assertRedirect(route('login'));
            $this->assertGuest();
        }

        $this->assertDatabaseMissing(AuditLog::class, ['action' => 'terminal.opened']);
    }

    /**
     * @return array<string, array{AgentException, string}>
     */
    public static function agentRefusals(): array
    {
        return [
            'too many open' => [new AgentException('too many terminals are open', -32004), 'Too many terminals are open.'],
            'the jail is not there' => [new AgentException('account budi has no SSH access', -32000), 'The terminal could not be opened.'],
            'the agent is down' => [new AgentException('The agent is unreachable at /run/rayxo/agent.sock'), 'The terminal could not be opened.'],
        ];
    }

    #[DataProvider('agentRefusals')]
    public function test_what_the_agent_refuses_is_explained_without_its_details(AgentException $refusal, string $message)
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->andThrow($refusal));

        $this->actingAs($this->account)
            ->postJson(route('terminal.ticket'))
            ->assertUnprocessable()
            ->assertJsonValidationErrors(['terminal' => $message])
            ->assertDontSee('agent.sock')
            ->assertDontSee('budi');

        $this->assertDatabaseMissing(AuditLog::class, ['action' => 'terminal.opened']);
    }

    public function test_the_page_and_the_menu_follow_the_accounts_ssh()
    {
        $this->actingAs($this->account)
            ->get(route('terminal.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->component('terminal/index')
                ->where('access', ['allowed' => true, 'active' => true, 'pending' => false])
                ->where('auth.terminal', true));

        app(SshService::class)->sync($this->account, null);

        $this->get(route('terminal.index'))
            ->assertInertia(fn (Assert $page) => $page->where('access.pending', true));

        $this->account->forceFill(['ssh_enabled' => false])->save();

        $this->get(route('terminal.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('access.allowed', true)
                ->where('access.active', false)
                ->where('auth.terminal', false));
    }

    public function test_the_terminal_is_for_hosting_accounts_only()
    {
        $this->postJson(route('terminal.ticket'))->assertUnauthorized();
        $this->get(route('login'))
            ->assertInertia(fn (Assert $page) => $page->where('auth.terminal', false));

        foreach ([$this->admin, User::factory()->reseller()->create()] as $user) {
            $this->actingAs($user)->get(route('terminal.index'))->assertForbidden();
            $this->actingAs($user)->postJson(route('terminal.ticket'))->assertForbidden();
            $this->actingAs($user)
                ->get(route('dashboard'))
                ->assertInertia(fn (Assert $page) => $page->where('auth.terminal', false));
        }
    }

    public function test_tickets_are_rate_limited()
    {
        $this->actingAs($this->account);

        for ($i = 0; $i < 20; $i++) {
            $this->postJson(route('terminal.ticket'))->assertOk();
        }

        $this->postJson(route('terminal.ticket'))->assertTooManyRequests();
    }
}
