<?php

namespace Database\Factories;

use App\Enums\WorkerKind;
use App\Enums\WorkerStatus;
use App\Models\Domain;
use App\Models\Worker;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<Worker>
 */
class WorkerFactory extends Factory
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
            'user_id' => fn (array $attributes) => Domain::query()->whereKey($attributes['domain_id'])->value('user_id'),
            'name' => 'Queue worker',
            'kind' => WorkerKind::Command,
            'command' => 'php artisan queue:work',
            'folder' => fn (array $attributes) => 'domains/'.Domain::query()->whereKey($attributes['domain_id'])->value('name').'/public_html',
            'path' => null,
            'copies' => 1,
            'enabled' => true,
            'status' => WorkerStatus::Active,
        ];
    }

    /**
     * Indicate that it is Laravel Reverb.
     */
    public function reverb(?string $path = null): static
    {
        return $this->state(fn (array $attributes) => [
            'name' => 'Reverb',
            'kind' => WorkerKind::Reverb,
            'command' => null,
            'path' => $path,
        ]);
    }

    /**
     * Indicate that its owner paused it.
     */
    public function paused(): static
    {
        return $this->state(fn (array $attributes) => ['enabled' => false]);
    }
}
