<?php

namespace Database\Factories;

use App\Models\Domain;
use App\Models\WebsiteConfig;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<WebsiteConfig>
 */
class WebsiteConfigFactory extends Factory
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
            'nginx' => "location = /ws {\n    proxy_pass http://127.0.0.1:6001;\n}",
            'apache' => null,
        ];
    }
}
