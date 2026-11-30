<?php

namespace Tests\Feature\Admin;

use App\Models\AuditLog;
use App\Models\Setting;
use App\Models\User;
use App\Services\ServerSettingsService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia as Assert;
use Tests\TestCase;

class DefaultLanguageTest extends TestCase
{
    use RefreshDatabase;

    public function test_an_admin_sets_the_servers_default_language()
    {
        $admin = User::factory()->admin()->create();

        $this->actingAs($admin)
            ->from(route('admin.server-settings.index'))
            ->put(route('admin.server-settings.locale'), ['locale' => 'id'])
            ->assertRedirect(route('admin.server-settings.index'));

        $this->assertDatabaseHas(Setting::class, ['key' => ServerSettingsService::DEFAULT_LOCALE]);
        $this->assertSame('id', app(ServerSettingsService::class)->defaultLocale());
        $this->assertDatabaseHas(AuditLog::class, ['action' => 'server.locale_changed', 'actor_id' => $admin->id]);
    }

    public function test_accounts_without_a_language_follow_the_new_default()
    {
        $this->actingAs(User::factory()->admin()->create())
            ->put(route('admin.server-settings.locale'), ['locale' => 'id']);

        $this->actingAs(User::factory()->create())
            ->get(route('appearance.edit'))
            ->assertInertia(fn (Assert $page) => $page->where('locale', 'id'));
    }

    public function test_hosting_accounts_cannot_change_the_default_language()
    {
        $this->actingAs(User::factory()->create())
            ->put(route('admin.server-settings.locale'), ['locale' => 'id'])
            ->assertForbidden();

        $this->assertDatabaseMissing(Setting::class, ['key' => ServerSettingsService::DEFAULT_LOCALE]);
    }

    public function test_a_default_language_the_panel_does_not_have_is_refused()
    {
        $this->actingAs(User::factory()->admin()->create())
            ->put(route('admin.server-settings.locale'), ['locale' => 'fr'])
            ->assertSessionHasErrors('locale');

        $this->assertDatabaseMissing(Setting::class, ['key' => ServerSettingsService::DEFAULT_LOCALE]);
    }

    public function test_without_a_saved_default_the_installers_language_is_the_default()
    {
        config(['app.locale' => 'id']);

        $this->assertSame('id', app(ServerSettingsService::class)->defaultLocale());
    }
}
