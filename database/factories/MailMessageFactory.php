<?php

namespace Database\Factories;

use App\Models\MailMessage;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<MailMessage>
 */
class MailMessageFactory extends Factory
{
    /**
     * Define the model's default state: an email from another server.
     *
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'queue_id' => strtoupper(fake()->unique()->regexify('[0-9A-F]{10}')),
            'sent_at' => now(),
            'client' => 'mail.example.net[198.51.100.4]',
            'message_id' => '<'.fake()->uuid().'@example.net>',
            'sender' => fake()->userName().'@example.net',
            'size' => 2048,
            'finished' => true,
        ];
    }
}
