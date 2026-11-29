<?php

namespace Tests\Feature\Settings;

use App\Http\Middleware\SetLocale;
use App\Models\LoginKey;
use App\Models\Setting;
use App\Models\User;
use App\Services\ServerSettingsService;
use Illuminate\Auth\Notifications\ResetPassword;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Inertia\Testing\AssertableInertia as Assert;
use Tests\TestCase;

class LanguageTest extends TestCase
{
    use RefreshDatabase;

    private const KEY = 'rxk_budi56789abcdefghijABCDEFGHIJ0123456789';

    private function serverDefault(string $locale): void
    {
        Setting::query()->create(['key' => ServerSettingsService::DEFAULT_LOCALE, 'value' => $locale]);
    }

    public function test_a_guest_sees_the_sign_in_page_in_the_servers_default_language()
    {
        $this->serverDefault('id');

        $this->get(route('login'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page->where('locale', 'id'));
    }

    public function test_a_guest_keeps_the_language_picked_on_the_sign_in_page()
    {
        $this->serverDefault('id');

        $this->from(route('login'))
            ->put(route('locale.update'), ['locale' => 'en'])
            ->assertRedirect(route('login'))
            ->assertCookie(SetLocale::COOKIE, 'en');

        $this->withCookie(SetLocale::COOKIE, 'en')
            ->get(route('login'))
            ->assertInertia(fn (Assert $page) => $page->where('locale', 'en'));
    }

    public function test_an_account_saves_the_language_it_picks()
    {
        $user = User::factory()->create();

        $this->actingAs($user)
            ->from(route('appearance.edit'))
            ->put(route('locale.update'), ['locale' => 'id'])
            ->assertRedirect(route('appearance.edit'))
            ->assertCookie(SetLocale::COOKIE, 'id');

        $this->assertSame('id', $user->fresh()->locale);
    }

    public function test_an_accounts_language_wins_over_the_cookie_and_the_servers_default()
    {
        $this->serverDefault('id');

        $this->actingAs(User::factory()->create(['locale' => 'en']))
            ->withCookie(SetLocale::COOKIE, 'id')
            ->get(route('appearance.edit'))
            ->assertInertia(fn (Assert $page) => $page->where('locale', 'en'));
    }

    public function test_an_account_without_a_language_follows_the_cookie_then_the_servers_default()
    {
        $this->serverDefault('id');
        $user = User::factory()->create();

        $this->actingAs($user)
            ->get(route('appearance.edit'))
            ->assertInertia(fn (Assert $page) => $page->where('locale', 'id'));

        $this->actingAs($user)
            ->withCookie(SetLocale::COOKIE, 'en')
            ->get(route('appearance.edit'))
            ->assertInertia(fn (Assert $page) => $page->where('locale', 'en'));
    }

    public function test_picking_the_servers_default_forgets_the_language()
    {
        $user = User::factory()->create(['locale' => 'en']);

        $this->actingAs($user)
            ->put(route('locale.update'), ['locale' => null])
            ->assertCookieExpired(SetLocale::COOKIE);

        $this->assertNull($user->fresh()->locale);
    }

    public function test_a_language_the_panel_does_not_have_is_refused()
    {
        $user = User::factory()->create(['locale' => 'en']);

        $this->actingAs($user)
            ->put(route('locale.update'), ['locale' => 'fr'])
            ->assertSessionHasErrors('locale')
            ->assertCookieMissing(SetLocale::COOKIE);

        $this->assertSame('en', $user->fresh()->locale);
    }

    public function test_validation_messages_are_in_the_accounts_language()
    {
        $this->serverDefault('en');
        $user = User::factory()->create(['locale' => 'id', 'name' => 'Budi']);

        $this->actingAs($user)
            ->withSession(['auth.password_confirmed_at' => time()])
            ->patch(route('profile.update'), ['name' => '', 'email' => $user->email])
            ->assertSessionHasErrors(['name' => 'Kolom nama wajib diisi.']);

        $this->assertSame('Budi', $user->fresh()->name);
    }

    public function test_an_account_that_must_turn_on_two_factor_can_still_switch_the_language()
    {
        app(ServerSettingsService::class)->setSecurityPolicy(['admin'], [], User::factory()->admin()->create());
        $admin = User::factory()->admin()->create();

        $this->actingAs($admin)
            ->from(route('security.edit'))
            ->put(route('locale.update'), ['locale' => 'en'])
            ->assertRedirect(route('security.edit'));

        $this->assertSame('en', $admin->fresh()->locale);
    }

    public function test_the_api_answers_in_the_servers_default_language_whatever_the_key_owner_picked()
    {
        $this->serverDefault('id');
        $account = User::factory()->create(['locale' => 'en']);
        LoginKey::factory()->for($account)->withSecret(self::KEY)->create(['permissions' => ['domains:write']]);

        $this->withToken(self::KEY)
            ->postJson('/api/v1/domains', ['domain' => ''])
            ->assertUnprocessable()
            ->assertJsonValidationErrors(['domain' => 'wajib diisi']);
    }

    public function test_a_password_reset_email_is_in_the_accounts_language_or_else_the_servers_default()
    {
        Notification::fake();
        $this->serverDefault('id');
        $picked = User::factory()->create(['locale' => 'en']);
        $unpicked = User::factory()->create();

        $this->post(route('password.email'), ['email' => $picked->email]);
        $this->post(route('password.email'), ['email' => $unpicked->email]);

        Notification::assertSentTo($picked, ResetPassword::class, fn ($notification, $channels, $notifiable, ?string $locale): bool => $locale === 'en');
        Notification::assertSentTo($unpicked, ResetPassword::class, fn ($notification, $channels, $notifiable, ?string $locale): bool => $locale === 'id');
    }
}
