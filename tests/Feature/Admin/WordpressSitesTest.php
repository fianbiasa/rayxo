<?php

namespace Tests\Feature\Admin;

use App\Models\Domain;
use App\Models\User;
use App\Models\WordpressSite;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia as Assert;
use Tests\TestCase;

class WordpressSitesTest extends TestCase
{
    use RefreshDatabase;

    public function test_administrators_see_every_accounts_sites_those_behind_first()
    {
        $budi = User::factory()->create(['username' => 'budi']);
        $sari = User::factory()->create(['username' => 'sari']);

        WordpressSite::factory()->for(Domain::factory()->for($budi, 'account')->create(['name' => 'budi.example.com']))->create(['core_update' => null]);
        WordpressSite::factory()->for(Domain::factory()->for($sari, 'account')->create(['name' => 'sari.example.com']))->create(['core_update' => '6.8.1']);

        $this->actingAs(User::factory()->admin()->create())
            ->get(route('admin.wordpress.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('admin/wordpress/index')
                ->has('sites.data', 2)
                ->where('sites.data.0.account', 'sari')
                ->where('sites.data.0.core_update', '6.8.1')
                ->where('sites.data.0.extension_updates', 1)
                ->where('sites.data.1.account', 'budi')
                ->where('outdated', 1)
                ->where('total', 2));
    }

    public function test_administrators_can_list_only_the_sites_behind()
    {
        WordpressSite::factory()->create(['core_update' => null]);
        WordpressSite::factory()->create(['core_update' => '6.8.1']);

        $this->actingAs(User::factory()->admin()->create())
            ->get(route('admin.wordpress.index', ['outdated' => 1]))
            ->assertInertia(fn (Assert $page) => $page
                ->has('sites.data', 1)
                ->where('sites.data.0.core_update', '6.8.1')
                ->where('outdated_only', true));
    }

    public function test_accounts_and_resellers_cannot_see_every_site()
    {
        foreach ([User::factory()->create(), User::factory()->reseller()->create()] as $user) {
            $this->actingAs($user)
                ->get(route('admin.wordpress.index'))
                ->assertForbidden();
        }
    }
}
