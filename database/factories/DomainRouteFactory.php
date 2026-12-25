<?php

namespace Database\Factories;

use App\Models\Domain;
use App\Models\DomainRoute;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<DomainRoute>
 */
class DomainRouteFactory extends Factory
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
            'path' => '/'.fake()->unique()->slug(2),
            'target_id' => Domain::factory(),
        ];
    }
}
