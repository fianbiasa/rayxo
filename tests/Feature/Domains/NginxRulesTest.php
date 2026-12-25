<?php

namespace Tests\Feature\Domains;

use App\Enums\DomainStatus;
use App\Enums\NodeAppStatus;
use App\Enums\PointerMode;
use App\Events\AgentTaskFinished;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\DomainRoute;
use App\Models\Task;
use App\Models\User;
use App\Models\WebsiteConfig;
use App\Services\DomainService;
use App\Services\ServerSettingsService;
use App\Support\NginxRules;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class NginxRulesTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    private Domain $api;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com']);
        $this->api = Domain::factory()->subdomainOf($this->domain, 'api')->create();
    }

    public function test_the_page_shows_the_rules_and_the_websites_a_path_may_lead_to()
    {
        $this->domain->forceFill(['nginx_rules' => ['headers' => [['path' => '/', 'name' => 'X-Test', 'value' => '1']], 'timeout' => 900]])->save();
        DomainRoute::factory()->for($this->domain)->create(['path' => '/api', 'target_id' => $this->api]);
        Domain::factory()->pointerOf($this->domain)->create();
        Domain::factory()->for($this->account, 'account')->create(['status' => DomainStatus::Deleting]);
        Domain::factory()->create();

        $this->actingAs($this->account)
            ->get(route('domains.nginx.show', $this->domain))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('domains/nginx')
                ->where('domain.app', null)
                ->where('headers', [['path' => '/', 'name' => 'X-Test', 'value' => '1']])
                ->where('routes', [['path' => '/api', 'target_id' => $this->api->id]])
                ->where('targets', [['id' => $this->api->id, 'name' => 'api.example.com']])
                ->where('static_folders', [])
                ->where('limits', ['max_body_mb' => null, 'timeout' => 900, 'streaming' => false])
                ->where('has_admin_config', false));
    }

    public function test_the_owner_sees_that_the_administrator_added_something_but_not_what()
    {
        WebsiteConfig::factory()->for($this->domain)->create(['nginx' => 'set $secret "hunter2";']);

        $this->actingAs($this->account)
            ->get(route('domains.nginx.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page->where('has_admin_config', true))
            ->assertDontSee('hunter2');

        // The version that took it out again adds nothing.
        WebsiteConfig::factory()->for($this->domain)->create(['nginx' => null]);

        $this->get(route('domains.nginx.show', $this->domain))
            ->assertInertia(fn (Assert $page) => $page->where('has_admin_config', false));
    }

    public function test_pointers_and_other_accounts_websites_have_no_page()
    {
        $pointer = Domain::factory()->pointerOf($this->domain)->create();

        $this->actingAs($this->account)->get(route('domains.nginx.show', $pointer))->assertNotFound();
        $this->actingAs(User::factory()->create())->get(route('domains.nginx.show', $this->domain))->assertNotFound();
    }

    /**
     * @param  array<string, mixed>  $data
     */
    #[DataProvider('changes')]
    public function test_other_accounts_cannot_change_the_rules(string $route, array $data, string $field)
    {
        $this->actingAs(User::factory()->create())->put(route($route, $this->domain), $data)->assertNotFound()->assertSessionDoesntHaveErrors($field);

        $this->assertDatabaseCount('tasks', 0);
        $this->assertNull($this->domain->fresh()->nginx_rules);
    }

    /**
     * @param  array<string, mixed>  $data
     */
    #[DataProvider('changes')]
    public function test_a_pointer_has_no_rules_of_its_own(string $route, array $data, string $field)
    {
        $pointer = Domain::factory()->pointerOf($this->domain)->create();

        $this->actingAs($this->account)->put(route($route, $pointer), $data)->assertSessionHasErrors($field);

        $this->assertDatabaseCount('tasks', 0);
    }

    /**
     * @return array<string, array{string, array<string, mixed>, string}>
     */
    public static function changes(): array
    {
        return [
            'headers' => ['domains.nginx.headers.update', ['headers' => [['path' => '/', 'name' => 'X-A', 'value' => '1']]], 'headers'],
            'routes' => ['domains.nginx.routes.update', ['routes' => []], 'routes'],
            'static folders' => ['domains.nginx.static-folders.update', ['static_folders' => [['path' => '/a', 'folder' => 'a', 'cache_seconds' => 0]]], 'static_folders'],
            'limits' => ['domains.nginx.limits.update', ['max_body_mb' => null, 'timeout' => 600, 'streaming' => false], 'app'],
        ];
    }

    public function test_headers_are_stored_and_applied_with_the_aliases_that_show_the_website()
    {
        $alias = Domain::factory()->pointerOf($this->domain)->create();
        Domain::factory()->pointerOf($this->domain, PointerMode::Redirect)->create();

        $this->actingAs($this->account)
            ->put(route('domains.nginx.headers.update', $this->domain), ['headers' => [
                ['path' => 'fonts/', 'name' => ' Access-Control-Allow-Origin ', 'value' => '*'],
                ['path' => '/', 'name' => 'X-Powered-By', 'value' => null],
                ['path' => '', 'name' => 'Permissions-Policy', 'value' => 'geolocation=(self "https://maps.example.com")'],
            ]])
            ->assertSessionHasNoErrors();

        $headers = [
            ['path' => '/fonts', 'name' => 'Access-Control-Allow-Origin', 'value' => '*'],
            ['path' => '/', 'name' => 'X-Powered-By', 'value' => ''],
            ['path' => '/', 'name' => 'Permissions-Policy', 'value' => 'geolocation=(self "https://maps.example.com")'],
        ];

        $tasks = Task::query()->where('action', 'web.apply_domain')->orderBy('id')->get();
        $this->assertSame(['example.com', $alias->name], $tasks->pluck('payload.domain')->all());
        $this->assertSame([$headers, $headers], $tasks->pluck('payload.headers')->all());
        $this->assertSame(DomainStatus::Pending, $this->domain->fresh()->status);

        $log = AuditLog::query()->where('action', 'domain.nginx_headers_changed')->sole();
        $this->assertSame(['Access-Control-Allow-Origin /fonts', 'X-Powered-By /', 'Permissions-Policy /'], $log->changes['headers']['to']);
    }

    /**
     * @param  array<string, mixed>  $header
     */
    #[DataProvider('invalidHeaders')]
    public function test_a_header_that_would_break_the_answer_or_the_configuration_is_refused(array $header, string $field)
    {
        $this->actingAs($this->account)
            ->put(route('domains.nginx.headers.update', $this->domain), ['headers' => [['path' => '/', 'name' => 'X-Test', 'value' => 'a', ...$header]]])
            ->assertSessionHasErrors($field);

        $this->assertDatabaseCount('tasks', 0);
    }

    /**
     * @return array<string, array{array<string, mixed>, string}>
     */
    public static function invalidHeaders(): array
    {
        return [
            'a variable of Nginx' => [['value' => '$http_cookie'], 'headers.0.value'],
            'a backslash before the quote' => [['value' => 'a\\"; root /etc; #'], 'headers.0.value'],
            'a second line' => [['value' => "a\nroot /etc;"], 'headers.0.value'],
            'an accent' => [['value' => 'é'], 'headers.0.value'],
            'a value that is too long' => [['value' => str_repeat('a', 1999)], 'headers.0.value'],
            'quotes that make it too long' => [['value' => str_repeat('"', 1000)], 'headers.0.value'],
            'a name with a semicolon' => [['name' => 'X;Y'], 'headers.0.name'],
            'a name on two lines' => [['name' => "X-Test\nroot"], 'headers.0.name'],
            'a name longer than Nginx takes' => [['name' => 'X-'.str_repeat('a', 45)], 'headers.0.name'],
            'no name' => [['name' => ''], 'headers.0.name'],
            'cookies' => [['name' => 'Set-Cookie'], 'headers.0.name'],
            'the length' => [['name' => 'CONTENT-length'], 'headers.0.name'],
            'a redirect inside Nginx' => [['name' => 'X-Accel-Redirect'], 'headers.0.name'],
            'a hidden path' => [['path' => '/.git'], 'headers.0.path'],
            'a path that is configuration' => [['path' => '/a { deny all; }'], 'headers.0.path'],
            'a field nobody asked for' => [['raw' => 'x'], 'headers.0'],
        ];
    }

    public function test_the_same_header_twice_or_too_many_of_them_are_refused()
    {
        $this->actingAs($this->account)
            ->put(route('domains.nginx.headers.update', $this->domain), ['headers' => [
                ['path' => '/a', 'name' => 'X-Test', 'value' => '1'],
                ['path' => 'a/', 'name' => 'x-test', 'value' => '2'],
            ]])
            ->assertSessionHasErrors(['headers' => 'The header x-test is set twice for /a.']);

        $this->put(route('domains.nginx.headers.update', $this->domain), ['headers' => array_map(fn (int $number): array => ['path' => '/', 'name' => "X-{$number}", 'value' => 'a'], range(0, NginxRules::MAX_HEADERS))])
            ->assertSessionHasErrors('headers');
    }

    public function test_a_change_that_changes_nothing_does_nothing()
    {
        $this->domain->forceFill(['nginx_rules' => ['headers' => [['value' => '10', 'path' => '/', 'name' => 'X-Test']]]])->save();

        $this->actingAs($this->account)
            ->put(route('domains.nginx.headers.update', $this->domain), ['headers' => [['path' => '/', 'name' => 'X-Test', 'value' => '10']]])
            ->assertSessionHasNoErrors();

        $this->assertDatabaseCount('tasks', 0);

        // Equal as numbers, but not as text.
        $this->put(route('domains.nginx.headers.update', $this->domain), ['headers' => [['path' => '/', 'name' => 'X-Test', 'value' => '1e1']]]);

        $this->assertSame('1e1', Task::query()->sole()->payload['headers'][0]['value']);
    }

    public function test_a_path_leads_to_another_website_of_the_account()
    {
        $this->actingAs($this->account)
            ->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => 'api/', 'target_id' => $this->api->id]]])
            ->assertSessionHasNoErrors();

        $this->assertSame([['path' => '/api', 'target' => 'api.example.com']], Task::query()->sole()->payload['routes']);
        $this->assertSame(['from' => [], 'to' => ['/api → api.example.com']], AuditLog::query()->where('action', 'domain.routes_changed')->sole()->changes['routes']);

        // The same again changes nothing, and none takes it away.
        $this->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => '/api', 'target_id' => $this->api->id]]]);
        $this->assertDatabaseCount('tasks', 1);

        $this->put(route('domains.nginx.routes.update', $this->domain), ['routes' => []])->assertSessionHasNoErrors();
        $this->assertDatabaseCount('domain_routes', 0);
        $this->assertArrayNotHasKey('routes', Task::query()->latest('id')->first()->payload);
    }

    public function test_a_path_never_leads_out_of_the_account_or_back_to_the_website()
    {
        $foreign = Domain::factory()->create();
        $pointer = Domain::factory()->pointerOf($this->domain)->create();
        $leaving = Domain::factory()->for($this->account, 'account')->create(['status' => DomainStatus::Deleting]);

        foreach ([$foreign, $pointer, $leaving, $this->domain] as $target) {
            $this->actingAs($this->account)
                ->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => '/api', 'target_id' => $target->id]]])
                ->assertSessionHasErrors(['routes.0.target_id' => 'Choose another website of this account.']);
        }

        foreach (['/', '', '/.well-known', '/a.*(b)'] as $path) {
            $this->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => $path, 'target_id' => $this->api->id]]])
                ->assertSessionHasErrors('routes.0.path');
        }

        $this->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => '/a', 'target_id' => $this->api->id], ['path' => 'a', 'target_id' => $this->api->id]]])
            ->assertSessionHasErrors('routes.0.path');

        $this->assertDatabaseCount('domain_routes', 0);
        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_static_folders_are_stored_and_applied()
    {
        $this->actingAs($this->account)
            ->put(route('domains.nginx.static-folders.update', $this->domain), ['static_folders' => [
                ['path' => '_next/static', 'folder' => './.next/static/', 'cache_seconds' => '31536000'],
            ]])
            ->assertSessionHasNoErrors();

        $this->assertSame([['path' => '/_next/static', 'folder' => '.next/static', 'cache_seconds' => 31536000]], Task::query()->sole()->payload['static_folders']);
    }

    #[DataProvider('invalidFolders')]
    public function test_a_static_folder_stays_inside_the_website(string $folder)
    {
        $this->actingAs($this->account)
            ->put(route('domains.nginx.static-folders.update', $this->domain), ['static_folders' => [['path' => '/a', 'folder' => $folder, 'cache_seconds' => 0]]])
            ->assertSessionHasErrors('static_folders.0.folder');

        $this->assertDatabaseCount('tasks', 0);
    }

    /**
     * @return array<string, array{string}>
     */
    public static function invalidFolders(): array
    {
        return [
            'the website itself' => ['.'],
            'nothing' => ['/'],
            'above it' => ['../other'],
            'above it, further on' => ['a/../../b'],
            'the history of the code' => ['app/.git'],
            'the same in capitals' => ['.GIT/objects'],
            'configuration' => ['a; root /etc'],
            'a second line' => ["a\nb"],
            'a name with nothing' => ['a//b'],
        ];
    }

    public function test_a_path_is_answered_in_one_way()
    {
        $this->actingAs($this->account)->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => '/api', 'target_id' => $this->api->id]]]);

        $this->put(route('domains.nginx.static-folders.update', $this->domain), ['static_folders' => [['path' => '/api', 'folder' => 'a', 'cache_seconds' => 0]]])
            ->assertSessionHasErrors('static_folders.0.path');

        $this->put(route('domains.nginx.static-folders.update', $this->domain), ['static_folders' => [['path' => '/static', 'folder' => 'a', 'cache_seconds' => 0]]])
            ->assertSessionHasNoErrors();

        $this->put(route('domains.nginx.routes.update', $this->domain), ['routes' => [['path' => '/static', 'target_id' => $this->api->id]]])
            ->assertSessionHasErrors('routes.0.path');

        // The refused change left the paths as they were.
        $this->assertSame(['/api'], $this->domain->routes()->pluck('path')->all());
    }

    public function test_the_limits_of_an_app_are_applied_and_never_above_those_of_the_server()
    {
        $this->domain->nodeApp()->make(['entry' => 'server.js'])->forceFill(['enabled' => true, 'status' => NodeAppStatus::Active])->save();

        $this->actingAs($this->account)
            ->put(route('domains.nginx.limits.update', $this->domain), ['max_body_mb' => 1024, 'timeout' => 1800, 'streaming' => true])
            ->assertSessionHasNoErrors();

        $payload = Task::query()->sole()->payload;
        $this->assertSame([1024, 1800, true], [$payload['app_max_body_mb'], $payload['app_timeout'], $payload['app_streaming']]);

        $this->partialMock(ServerSettingsService::class)->shouldReceive('phpUploadLimit')->andReturn('128M');
        Domain::query()->update(['status' => DomainStatus::Active]);
        app(DomainService::class)->reapplyAll();

        $this->assertSame(128, Task::query()->latest('id')->get()->firstWhere('payload.domain', 'example.com')->payload['app_max_body_mb']);

        foreach ([['max_body_mb' => 3], ['timeout' => 5], ['timeout' => 3601], ['streaming' => 'maybe']] as $wrong) {
            $this->put(route('domains.nginx.limits.update', $this->domain), ['max_body_mb' => null, 'timeout' => null, 'streaming' => false, ...$wrong])
                ->assertSessionHasErrors(array_key_first($wrong));
        }

        $this->put(route('domains.nginx.limits.update', $this->domain), ['max_body_mb' => null, 'timeout' => null, 'streaming' => false])->assertSessionHasNoErrors();
        $this->assertNull($this->domain->fresh()->nginx_rules);
    }

    public function test_a_website_without_rules_is_sent_as_before()
    {
        app(DomainService::class)->reapplyAll();

        $this->assertSame(['username', 'domain', 'php_version', 'ssl', 'force_https'], array_keys(Task::query()->first()->payload));
    }

    public function test_deleting_a_website_says_which_paths_it_answers_and_applies_the_websites_they_belong_to()
    {
        $shop = Domain::factory()->for($this->account, 'account')->create(['name' => 'shop.example']);
        DomainRoute::factory()->for($shop)->create(['path' => '/blog', 'target_id' => $this->api]);
        DomainRoute::factory()->for($this->domain)->create(['path' => '/api', 'target_id' => $this->api]);

        $this->actingAs($this->account)
            ->get(route('domains.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('domains.0.name', 'example.com')
                // Its own path to its subdomain goes with both of them.
                ->where('domains.0.deleted_with.routes', ['shop.example/blog'])
                ->where('domains.1.name', 'api.example.com')
                ->where('domains.1.deleted_with.routes', ['example.com/api', 'shop.example/blog'])
                ->where('domains.2.deleted_with.routes', []));

        $this->delete(route('domains.destroy', $this->api))->assertSessionHasNoErrors();
        $removal = Task::query()->where('action', 'web.remove_domain')->sole();
        $removal->markSucceeded([]);
        event(new AgentTaskFinished($removal));

        $this->assertModelMissing($this->api);
        $this->assertDatabaseCount('domain_routes', 0);

        $applied = Task::query()->where('action', 'web.apply_domain')->get();
        $this->assertSame(['example.com', 'shop.example'], $applied->pluck('payload.domain')->sort()->values()->all());
        $this->assertSame([], $applied->pluck('payload.routes')->filter()->all());
    }
}
