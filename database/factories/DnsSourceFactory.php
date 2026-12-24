<?php

namespace Database\Factories;

use App\Models\DnsSource;
use App\Support\DnsJoinCode;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<DnsSource>
 */
class DnsSourceFactory extends Factory
{
    /**
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'name' => 'web'.fake()->unique()->numberBetween(1, 9999).'.example.net',
            'address' => '198.51.100.'.fake()->unique()->numberBetween(1, 254),
            'key_name' => DnsJoinCode::newKeyName(),
            'secret' => DnsJoinCode::newSecret(),
        ];
    }
}
