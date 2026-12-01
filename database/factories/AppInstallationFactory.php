<?php

namespace Database\Factories;

use App\Enums\AppInstallationStatus;
use App\Enums\AppRecipe;
use App\Models\AppInstallation;
use App\Models\Domain;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<AppInstallation>
 */
class AppInstallationFactory extends Factory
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
            // The account of the app's domain; after domain_id, which the
            // closure needs as a key.
            'user_id' => fn (array $attributes): mixed => Domain::query()->whereKey($attributes['domain_id'])->value('user_id'),
            'recipe' => AppRecipe::Laravel,
            'folder' => 'laravel',
            'php_version' => '8.4',
            'status' => AppInstallationStatus::Active,
            'version' => '13.2.0',
        ];
    }

    /**
     * An app the agent is still making.
     */
    public function installing(): static
    {
        return $this->state(fn (): array => [
            'status' => AppInstallationStatus::Installing,
            'version' => null,
        ]);
    }
}
