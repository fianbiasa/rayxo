<?php

namespace Database\Factories;

use App\Models\DnsNode;
use App\Support\DnsJoinCode;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<DnsNode>
 */
class DnsNodeFactory extends Factory
{
    /**
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'name' => 'ns'.fake()->unique()->numberBetween(1, 9999).'.example.net',
            'address' => '192.0.2.'.fake()->unique()->numberBetween(1, 254),
            'server' => 'web1.example.net',
            'key_name' => DnsJoinCode::newKeyName(),
            'secret' => DnsJoinCode::newSecret(),
        ];
    }
}
