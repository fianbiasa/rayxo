<?php

namespace Database\Factories;

use App\Enums\MailDeliveryStatus;
use App\Models\MailDelivery;
use App\Models\MailMessage;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<MailDelivery>
 */
class MailDeliveryFactory extends Factory
{
    /**
     * Define the model's default state: delivered to another server.
     *
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'mail_message_id' => MailMessage::factory(),
            'recipient' => fake()->userName().'@example.org',
            'status' => MailDeliveryStatus::Sent,
            'code' => '2.0.0',
            'relay' => 'mx.example.org[192.0.2.1]:25',
            'answer' => '250 OK',
            'last_at' => now(),
        ];
    }
}
