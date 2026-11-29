<?php

namespace Tests\Feature;

use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia as Assert;
use Tests\TestCase;

class UserAvatarTest extends TestCase
{
    use RefreshDatabase;

    public function test_the_signed_in_user_is_shared_a_gravatar_url_built_from_their_email()
    {
        $user = User::factory()->create(['email' => '  Fian@Example.COM  ']);
        $hash = md5('fian@example.com');

        $this->actingAs($user)
            ->get(route('dashboard'))
            ->assertInertia(fn (Assert $page) => $page
                ->where('auth.user.avatar', "https://www.gravatar.com/avatar/{$hash}?d=404&s=160"));
    }

    public function test_the_gravatar_url_falls_back_to_a_404_so_the_initials_show_without_a_gravatar()
    {
        $avatar = User::factory()->create()->avatar;

        $this->assertStringContainsString('d=404', $avatar);
    }
}
