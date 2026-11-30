<?php

namespace Database\Factories;

use App\Enums\WordpressSiteStatus;
use App\Models\Domain;
use App\Models\WordpressSite;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<WordpressSite>
 */
class WordpressSiteFactory extends Factory
{
    /**
     * Define the model's default state.
     *
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'domain_id' => Domain::factory(),
            // The account of the site's domain; after domain_id, which the
            // closure needs as a key.
            'user_id' => fn (array $attributes): mixed => Domain::query()->whereKey($attributes['domain_id'])->value('user_id'),
            'path' => '',
            'status' => WordpressSiteStatus::Active,
            'version' => '6.7.1',
            // The panel works out the address from the domain until WP-CLI
            // reports one.
            'site_url' => null,
            'plugins' => [
                ['name' => 'akismet', 'title' => 'Akismet Anti-spam', 'status' => 'inactive', 'version' => '5.3', 'update' => '5.4'],
            ],
            'themes' => [
                ['name' => 'twentytwentyfive', 'title' => 'Twenty Twenty-Five', 'status' => 'active', 'version' => '1.0', 'update' => ''],
            ],
            'admins' => [
                ['id' => 1, 'login' => 'owner', 'email' => 'owner@example.com'],
            ],
            'maintenance' => false,
            'checked_at' => now(),
        ];
    }

    /**
     * A site WordPress is still being installed in.
     */
    public function installing(): static
    {
        return $this->state(fn (): array => [
            'status' => WordpressSiteStatus::Installing,
            'version' => null,
            'site_url' => null,
            'plugins' => null,
            'themes' => null,
            'admins' => null,
            'checked_at' => null,
        ]);
    }
}
