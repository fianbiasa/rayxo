<?php

namespace Tests\Feature\Api;

use App\Enums\AccountStatus;
use App\Models\Domain;
use App\Models\IpAddress;
use App\Models\LoginKey;
use App\Models\Package;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;
use PHPUnit\Framework\Attributes\TestWith;
use Tests\TestCase;
use WhmcsStandIn;

/**
 * The WHMCS module against the panel's own API: a change of the API that
 * breaks the module fails here.
 */
class WhmcsModuleTest extends TestCase
{
    use RefreshDatabase;

    private const KEY = 'rxk_whmcs6789abcdefghijABCDEFGHIJ0123456789';

    private const PERMISSIONS = ['accounts:read', 'accounts:write', 'accounts:login', 'packages:read'];

    private User $reseller;

    private Package $package;

    private string $password;

    protected function setUp(): void
    {
        parent::setUp();

        require_once base_path('tests/Support/whmcs.php');
        require_once base_path('whmcs/modules/servers/rayxo/rayxo.php');

        Queue::fake();
        $this->password = Str::password(20);
        // A notice of PHP in the module fails the test.
        $this->withoutDeprecationHandling();

        $this->reseller = User::factory()->reseller()->create();
        $this->package = Package::factory()->for($this->reseller, 'owner')->create(['name' => 'Starter']);
        LoginKey::factory()->for($this->reseller)->withSecret(self::KEY)->create(['permissions' => self::PERMISSIONS]);

        WhmcsStandIn::$log = [];
        WhmcsStandIn::$send = function (string $method, string $url, array $headers, ?string $body): array {
            $this->assertStringStartsWith('https://panel.example:2222/api/v1/', $url);

            $server = [];

            foreach ($headers as $header) {
                [$name, $value] = explode(': ', $header, 2);
                $server[$name] = $value;
            }

            // The panel keeps its own time zone, whatever the one of WHMCS is.
            $zone = date_default_timezone_get();
            date_default_timezone_set(config('app.timezone'));

            try {
                $response = $this->call($method, $url, server: $this->transformHeadersToServerVars($server), content: $body);
            } finally {
                date_default_timezone_set($zone);
            }

            return [$response->getStatusCode(), $response->getContent(), ''];
        };
    }

    protected function tearDown(): void
    {
        WhmcsStandIn::$send = null;

        parent::tearDown();
    }

    public function test_the_connection_test_tells_what_is_wrong_with_the_key()
    {
        $this->assertSame(['success' => true, 'error' => ''], rayxo_TestConnection($this->params()));

        LoginKey::query()->update(['permissions' => json_encode(['accounts:read', 'packages:read'])]);
        $this->assertSame(['success' => false, 'error' => 'The login key lacks: accounts:write, accounts:login'], rayxo_TestConnection($this->params()));

        $budi = User::factory()->create(['username' => 'budi']);
        LoginKey::query()->update(['user_id' => $budi->id]);
        $this->assertStringContainsString('belongs to the hosting account "budi"', rayxo_TestConnection($this->params())['error']);

        $this->assertSame(['success' => false, 'error' => 'RAYXO: Unauthenticated.'], rayxo_TestConnection($this->params(['serveraccesshash' => 'rxk_wrong'])));
    }

    public function test_the_key_is_never_sent_over_plain_http()
    {
        WhmcsStandIn::$send = fn () => $this->fail('The login key was sent.');

        $this->assertStringStartsWith('Turn on SSL Mode', rayxo_TestConnection($this->params(['serversecure' => '']))['error']);
        $this->assertStringStartsWith('The server has no login key', rayxo_TestConnection($this->params(['serveraccesshash' => '']))['error']);
    }

    public function test_an_order_becomes_an_account_on_the_products_package()
    {
        $this->assertSame(['Starter' => 'Starter'], rayxo_PackageLoader($this->params()));
        $this->assertSame('success', rayxo_CreateAccount($this->params()));

        $account = User::query()->where('username', 'budi')->sole();
        $this->assertSame('Budi Santoso', $account->name);
        $this->assertSame('budi@example.com', $account->email);
        $this->assertSame($this->reseller->id, $account->owner_id);
        $this->assertSame($this->package->id, $account->package_id);
        $this->assertSame('budi.example', $account->primaryDomain->name);
        $this->assertTrue(Hash::check($this->password, $account->password));

        $this->assertSame('RAYXO: The username has already been taken.', rayxo_CreateAccount($this->params()));
        $this->assertSame('RAYXO has no package named Gold.', rayxo_CreateAccount($this->params(['username' => 'sari', 'configoption1' => 'Gold'])));
    }

    public function test_a_service_is_suspended_changed_and_terminated()
    {
        $larger = Package::factory()->for($this->reseller, 'owner')->create(['name' => 'Large']);
        $budi = $this->account('budi');

        $this->assertSame('success', rayxo_SuspendAccount($this->params(['suspendreason' => 'Overdue on Payment'])));
        $this->assertSame([AccountStatus::Suspended, 'Overdue on Payment'], [$budi->refresh()->status, $budi->suspend_reason]);

        $this->assertSame('success', rayxo_UnsuspendAccount($this->params()));
        $this->assertSame(AccountStatus::Active, $budi->refresh()->status);

        // The name of a package counts in any case, as an administrator may type it.
        $this->assertSame('success', rayxo_ChangePackage($this->params(['configoption1' => 'large'])));
        $this->assertSame($larger->id, $budi->refresh()->package_id);

        $this->assertSame('success', rayxo_ChangePassword($this->params()));
        $this->assertTrue(Hash::check($this->password, $budi->refresh()->password));

        $this->assertSame('success', rayxo_TerminateAccount($this->params()));
        $this->assertSame(AccountStatus::Deleting, $budi->refresh()->status);
    }

    #[TestWith(['rayxo_SuspendAccount'])]
    #[TestWith(['rayxo_UnsuspendAccount'])]
    #[TestWith(['rayxo_ChangePackage'])]
    #[TestWith(['rayxo_ChangePassword'])]
    #[TestWith(['rayxo_TerminateAccount'])]
    public function test_an_account_the_key_does_not_manage_is_an_error_that_says_what_to_do(string $action)
    {
        $gone = $action($this->params());
        $this->assertStringStartsWith('RAYXO has no hosting account "budi" on panel.example that this login key manages.', $gone);

        // The account of another reseller looks the same, so a service is
        // never taken for terminated while its account lives on.
        $other = User::factory()->create(['username' => 'budi', 'status' => AccountStatus::Active]);
        $this->assertSame($gone, $action($this->params()));
        $this->assertSame(AccountStatus::Active, $other->refresh()->status);
    }

    public function test_the_customer_signs_in_with_a_one_time_link()
    {
        $budi = $this->account('budi');

        $link = rayxo_ServiceSingleSignOn($this->params());
        $this->assertTrue($link['success']);
        $this->get($link['redirectTo'])->assertRedirect(route('dashboard'));
        $this->assertAuthenticatedAs($budi, 'web');

        $missing = rayxo_ServiceSingleSignOn($this->params(['username' => 'nobody']));
        $this->assertFalse($missing['success']);
        $this->assertStringStartsWith('RAYXO has no hosting account "nobody"', $missing['errorMsg']);

        $button = rayxo_ClientArea($this->params(['status' => 'Active']));
        $this->assertFileExists(base_path('whmcs/modules/servers/rayxo/'.$button['templatefile'].'.tpl'));
        $this->assertSame('', rayxo_ClientArea($this->params(['status' => 'Suspended'])));
    }

    public function test_usage_goes_to_the_services_of_this_server()
    {
        Schema::create('tblhosting', function ($table): void {
            $table->integer('server');
            $table->string('username');
            foreach (['diskusage', 'disklimit', 'bwusage', 'bwlimit'] as $column) {
                $table->integer($column)->default(-1);
            }
            $table->string('lastupdate')->nullable();
        });
        DB::table('tblhosting')->insert([['server' => 7, 'username' => 'budi'], ['server' => 8, 'username' => 'budi']]);

        $this->package->forceFill(['disk_mb' => 1000, 'bandwidth_mb' => null])->save();
        $this->account('budi', ['package_id' => $this->package->id])->diskUsage()->create(['disk_kb' => 300 * 1024, 'inodes' => 10, 'measured_at' => now()]);

        $this->assertSame('success', rayxo_UsageUpdate($this->params()));

        $services = DB::table('tblhosting')->orderBy('server')->get();
        $this->assertSame([300, 1000, 0, 0], [$services[0]->diskusage, $services[0]->disklimit, $services[0]->bwusage, $services[0]->bwlimit]);
        $this->assertNotNull($services[0]->lastupdate);
        $this->assertSame(-1, $services[1]->diskusage);
    }

    public function test_server_sync_gets_the_accounts_as_whmcs_wants_them()
    {
        config(['hosting.public_ip' => '203.0.113.7']);
        $made = now()->setDate(2026, 11, 20)->setTime(20, 30);
        $address = IpAddress::factory()->create(['address' => '198.51.100.9']);

        $budi = $this->account('budi', ['email' => 'budi@example.com', 'package_id' => $this->package->id, 'created_at' => $made]);
        Domain::factory()->for($budi, 'account')->create(['name' => 'budi.example', 'is_primary' => true]);
        $this->account('sari', ['email' => 'sari@example.com', 'status' => AccountStatus::Suspended, 'ipv4_address_id' => $address->id, 'created_at' => $made]);
        $this->account('tono', ['status' => AccountStatus::Pending]);
        $this->account('wati', ['status' => AccountStatus::Deleting]);
        User::factory()->create(['username' => 'other']);

        $zone = date_default_timezone_get();
        date_default_timezone_set('Asia/Jakarta');

        try {
            $list = rayxo_ListAccounts($this->params());
        } finally {
            date_default_timezone_set($zone);
        }

        $this->assertSame(['success' => true, 'accounts' => [
            [
                'email' => 'budi@example.com',
                'username' => 'budi',
                'domain' => 'budi.example',
                'uniqueIdentifier' => 'budi.example',
                'product' => 'Starter',
                'primaryip' => '203.0.113.7',
                'created' => '2026-11-21 03:30:00',
                'status' => 'Active',
            ],
            [
                'email' => 'sari@example.com',
                'username' => 'sari',
                'domain' => '',
                'uniqueIdentifier' => 'sari',
                'product' => '',
                'primaryip' => '198.51.100.9',
                'created' => '2026-11-21 03:30:00',
                'status' => 'Suspended',
            ],
        ]], $list);

        // WHMCS matches by the field the module names, and the package by the
        // product's first setting.
        $this->assertArrayHasKey(rayxo_MetaData()['ListAccountsUniqueIdentifierField'], $list['accounts'][0]);
        $this->assertSame('configoption1', rayxo_MetaData()['ListAccountsProductField']);
        $this->assertSame('package', array_key_first(rayxo_ConfigOptions()));
    }

    public function test_server_sync_reads_every_page()
    {
        User::factory()->count(101)->sequence(fn ($sequence): array => ['username' => sprintf('akun%03d', $sequence->index)])->create(['owner_id' => $this->reseller->id]);

        $usernames = array_column(rayxo_ListAccounts($this->params())['accounts'], 'username');

        $this->assertCount(101, $usernames);
        $this->assertSame(['akun000', 'akun100'], [$usernames[0], $usernames[100]]);
    }

    public function test_server_sync_says_why_it_has_no_accounts()
    {
        $this->assertSame(['success' => true, 'accounts' => []], rayxo_ListAccounts($this->params()));

        WhmcsStandIn::$send = fn (): array => [0, false, 'Connection refused'];
        $this->assertSame(['success' => false, 'error' => 'RAYXO could not be reached: Connection refused'], rayxo_ListAccounts($this->params()));

        // Another program on that port must not look like an empty server.
        WhmcsStandIn::$send = fn (): array => [200, '<html>Welcome</html>', ''];
        $this->assertStringStartsWith('RAYXO did not answer as its API (HTTP 200)', rayxo_ListAccounts($this->params())['error']);
    }

    public function test_the_module_log_holds_no_key_or_password()
    {
        rayxo_CreateAccount($this->params());
        rayxo_ChangePassword($this->params());

        $log = implode("\n", WhmcsStandIn::$log);
        $this->assertStringContainsString('POST /accounts', $log);
        $this->assertStringContainsString('/password', $log);
        $this->assertStringNotContainsString($this->password, $log);
        $this->assertStringNotContainsString(self::KEY, $log);
    }

    /**
     * What WHMCS gives a module: the server, the service and its client.
     *
     * @param  array<string, mixed>  $changes
     * @return array<string, mixed>
     */
    private function params(array $changes = []): array
    {
        return [
            'serverid' => 7,
            'serverhostname' => 'panel.example',
            'serverip' => '',
            'serverport' => '',
            'serversecure' => 'on',
            'serveraccesshash' => self::KEY,
            'username' => 'budi',
            'password' => $this->password,
            'domain' => 'budi.example',
            'configoption1' => 'Starter',
            'suspendreason' => '',
            'clientsdetails' => ['firstname' => 'Budi', 'lastname' => 'Santoso', 'email' => 'budi@example.com'],
            ...$changes,
        ];
    }

    /**
     * @param  array<string, mixed>  $attributes
     */
    private function account(string $username, array $attributes = []): User
    {
        return User::factory()->create(['username' => $username, 'owner_id' => $this->reseller->id, ...$attributes]);
    }
}
