<?php

namespace Tests\Feature;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\SslStatus;
use App\Models\AccountUsage;
use App\Models\Domain;
use App\Models\IpAddress;
use App\Models\Package;
use App\Models\ResellerPackage;
use App\Models\ResellerSetting;
use App\Models\Setting;
use App\Models\User;
use App\Services\AuditLogger;
use App\Services\DnsService;
use App\Services\ImpersonationService;
use App\Services\QuotaService;
use Carbon\CarbonInterface;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

class DashboardTest extends TestCase
{
    use RefreshDatabase;

    public function test_guests_are_redirected_to_the_login_page()
    {
        $response = $this->get(route('dashboard'));
        $response->assertRedirect(route('login'));
    }

    public function test_users_and_resellers_do_not_receive_server_information()
    {
        foreach ([User::factory()->create(), User::factory()->reseller()->create()] as $account) {
            $this->actingAs($account)
                ->get(route('dashboard'))
                ->assertOk()
                ->assertInertia(fn (Assert $page) => $page
                    ->component('dashboard')
                    ->missing('systemInfo'));
        }
    }

    public function test_admins_receive_server_information_as_a_deferred_prop()
    {
        $this->actingAs(User::factory()->admin()->create());

        $this->get(route('dashboard'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('dashboard')
                ->missing('systemInfo')
                ->loadDeferredProps(fn (Assert $reload) => $reload
                    ->where('systemInfo.data.hostname', 'server.rayxo.test')
                    ->where('systemInfo.data.software.0', ['name' => 'Nginx', 'version' => '1.24.0'])
                    ->where('systemInfo.error', null)));
    }

    public function test_admins_see_counts_for_the_whole_server_and_recent_activity()
    {
        $admin = User::factory()->admin()->create();
        $active = User::factory()->create();
        User::factory()->suspended()->create();
        Domain::factory()->for($active, 'account')->create();
        Domain::factory()->for($active, 'account')->pending()->create();
        app(AuditLogger::class)->record('account.created', $active, [], $admin);

        $this->actingAs($admin)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('stats.accounts.total', 2)
                ->where('stats.accounts.active', 1)
                ->where('stats.accounts.suspended', 1)
                ->where('stats.domains.total', 2)
                ->where('stats.domains.pending', 1)
                ->where('stats.tasks.active', 0)
                ->where('serverAddress', config('hosting.public_ip'))
                ->has('recentActivity', 1)
                ->where('recentActivity.0.action', 'account.created')
                ->where('recentActivity.0.actor', $admin->username));
    }

    public function test_hosting_accounts_see_the_facts_of_their_own_hosting()
    {
        config(['hosting.public_ip' => '203.0.113.10']);
        Setting::query()->create(['key' => DnsService::NAMESERVERS, 'value' => ['ns1.host.example', 'ns2.host.example']]);
        $account = User::factory()->create(['username' => 'budi']);
        Domain::factory()->for($account, 'account')->create(['name' => 'other.example', 'is_primary' => false]);
        Domain::factory()->for($account, 'account')->create(['name' => 'mine.example', 'is_primary' => true, 'ssl_status' => SslStatus::Active]);
        Domain::factory()->for(User::factory()->create(), 'account')->create(['name' => 'theirs.example', 'is_primary' => true]);

        $this->actingAs($account)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('stats.domains.total', 2)
                ->where('account', [
                    'home' => '/home/budi',
                    'ip_address' => '203.0.113.10',
                    'nameservers' => ['ns1.host.example', 'ns2.host.example'],
                    'main_domain' => ['display_name' => 'mine.example', 'ssl_active' => true],
                    'previous_login' => null,
                ])
                ->missing('recentActivity')
                ->missing('serverAddress'));
    }

    public function test_a_hosting_account_with_its_own_address_and_a_resellers_nameservers_sees_those()
    {
        config(['hosting.public_ip' => '203.0.113.10']);
        $reseller = User::factory()->reseller()->create();
        ResellerSetting::factory()->for($reseller)->create(['nameservers' => ['ns1.reseller.example', 'ns2.reseller.example']]);
        $account = User::factory()->for($reseller, 'owner')->create();
        $account->forceFill(['ipv4_address_id' => IpAddress::factory()->create(['address' => '203.0.113.20'])->id])->save();

        $this->actingAs($account)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('account.ip_address', '203.0.113.20')
                ->where('account.nameservers', ['ns1.reseller.example', 'ns2.reseller.example'])
                ->where('account.main_domain', null));

        $this->actingAs($reseller)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('account', ['nameservers' => ['ns1.reseller.example', 'ns2.reseller.example'], 'previous_login' => null]));
    }

    public function test_accounts_see_their_login_before_the_current_one()
    {
        $this->freezeSecond();
        $account = User::factory()->create();
        $this->recordLogin($account, '198.51.100.1', now()->subDays(3));
        $this->recordLogin($account, '198.51.100.2', now()->subDay());
        $this->recordLogin($account, '198.51.100.3', now());
        $this->recordLogin(User::factory()->create(), '198.51.100.4', now()->subHour());
        $this->recordLogin($account, '198.51.100.5', now()->subHour(), 'auth.failed');

        $this->actingAs($account)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('account.previous_login', ['ip_address' => '198.51.100.2', 'created_at' => now()->subDay()->toIso8601String()]));
    }

    public function test_an_admin_who_signed_in_as_the_account_sees_its_last_login()
    {
        $account = User::factory()->create();
        $this->recordLogin($account, '198.51.100.2', now()->subDay());
        $this->recordLogin($account, '198.51.100.3', now()->subHour());

        $this->actingAs($account)
            ->withSession([ImpersonationService::SESSION_KEY => User::factory()->admin()->create()->id])
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page->where('account.previous_login.ip_address', '198.51.100.3'));
    }

    public function test_hosting_accounts_see_what_their_package_allows_and_uses()
    {
        $package = Package::factory()->create(['name' => 'Basic', 'domains' => 3, 'email_accounts' => 10, 'ssl' => false]);
        $account = User::factory()->create(['package_id' => $package->id]);
        Domain::factory()->for($account, 'account')->create();

        $this->actingAs($account)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('limits.package', 'Basic')
                ->where('limits.ssl', false)
                ->where('limits.quotas.domains', ['limit' => 3, 'used' => 1])
                ->where('limits.quotas.email_accounts', ['limit' => 10, 'used' => 0]));
    }

    public function test_hosting_accounts_see_their_disk_usage_as_last_measured()
    {
        $this->freezeSecond();
        Cache::forever(QuotaService::ENABLED_CACHE_KEY, true);

        $package = Package::factory()->create(['disk_mb' => 1024, 'inodes' => 50000]);
        $account = User::factory()->create(['package_id' => $package->id]);
        AccountUsage::factory()->for($account, 'account')->create([
            'disk_kb' => 120 * 1024 + 1,
            'inodes' => 1234,
            'measured_at' => now()->subMinutes(5),
        ]);

        $this->actingAs($account)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('limits.quotas.disk_mb', ['limit' => 1024, 'used' => 121])
                ->where('limits.quotas.inodes', ['limit' => 50000, 'used' => 1234])
                ->where('limits.measured_at', now()->subMinutes(5)->toIso8601String())
                ->where('limits.quota_enabled', true));
    }

    public function test_disk_usage_is_unknown_until_the_server_measured_it()
    {
        $this->actingAs(User::factory()->create(['package_id' => Package::factory()->create(['disk_mb' => 1024])->id]))
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('limits.quotas.disk_mb', ['limit' => 1024, 'used' => null])
                ->where('limits.quotas.inodes.used', null)
                ->where('limits.measured_at', null)
                ->where('limits.quota_enabled', null));
    }

    public function test_hosting_accounts_learn_when_the_server_does_not_enforce_quotas()
    {
        Cache::forever(QuotaService::ENABLED_CACHE_KEY, false);

        $this->actingAs(User::factory()->create())
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page->where('limits.quota_enabled', false));
    }

    public function test_resellers_see_what_their_accounts_use_and_get_against_their_reseller_package()
    {
        $reseller = User::factory()->reseller()->create([
            'reseller_package_id' => ResellerPackage::factory()->create(['name' => 'Reseller 10', 'accounts' => 10, 'disk_mb' => 5000, 'domains' => 30])->id,
        ]);
        $package = Package::factory()->for($reseller, 'owner')->create(['disk_mb' => 1000, 'domains' => 3]);
        $accounts = User::factory()->count(2)->for($reseller, 'owner')->create(['package_id' => $package->id]);
        Domain::factory()->for($accounts[0], 'account')->create();
        AccountUsage::factory()->for($accounts[0], 'account')->create(['disk_kb' => 300 * 1024]);
        AccountUsage::factory()->for($accounts[1], 'account')->create(['disk_kb' => 200 * 1024]);
        User::factory()->for(User::factory()->reseller(), 'owner')->create();

        $this->actingAs($reseller)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('stats.accounts.total', 2)
                ->where('resellerLimits.package', 'Reseller 10')
                ->where('resellerLimits.quotas.accounts', ['limit' => 10, 'used' => 2, 'allocated' => 2])
                ->where('resellerLimits.quotas.disk_mb', ['limit' => 5000, 'used' => 500, 'allocated' => 2000])
                ->where('resellerLimits.quotas.domains', ['limit' => 30, 'used' => 1, 'allocated' => 6])
                ->missing('limits')
                ->missing('systemInfo'));
    }

    public function test_admins_do_not_receive_package_limits()
    {
        $this->actingAs(User::factory()->admin()->create())
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page->missing('limits'));
    }

    public function test_admins_see_an_error_when_the_agent_is_unreachable()
    {
        $this->mock(AgentClient::class, function (MockInterface $mock) {
            $mock->shouldReceive('call')
                ->with('system.info')
                ->andThrow(new AgentException('Connection refused'));
        });

        $this->actingAs(User::factory()->admin()->create());

        $this->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->loadDeferredProps(fn (Assert $reload) => $reload
                    ->where('systemInfo.data', null)
                    ->where('systemInfo.error', 'The server agent could not be reached.')));
    }

    /**
     * Put a login of the account from the address in the audit log.
     */
    private function recordLogin(User $account, string $address, CarbonInterface $at, string $action = 'auth.login'): void
    {
        DB::table('audit_logs')->insert([
            'actor_id' => $account->id,
            'action' => $action,
            'subject_type' => $account->getMorphClass(),
            'subject_id' => $account->id,
            'ip_address' => $address,
            'created_at' => $at,
        ]);
    }
}
