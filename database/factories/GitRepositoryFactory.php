<?php

namespace Database\Factories;

use App\Enums\GitRepositoryStatus;
use App\Models\GitRepository;
use App\Models\User;
use Illuminate\Database\Eloquent\Factories\Factory;
use Illuminate\Support\Str;

/**
 * @extends Factory<GitRepository>
 */
class GitRepositoryFactory extends Factory
{
    /**
     * Define the model's default state.
     *
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'user_id' => User::factory(),
            'key_id' => Str::lower(Str::random(16)),
            'url' => 'https://github.com/budi/site.git',
            'branch' => 'main',
            'folder' => 'domains/example.com/public_html',
            'post_deploy_command' => null,
            'webhook_token' => Str::random(40),
            'webhook_secret' => Str::random(40),
            'status' => GitRepositoryStatus::Active,
        ];
    }

    /**
     * A repository fetched over SSH with its deploy key made.
     */
    public function ssh(): static
    {
        return $this->state(fn (): array => [
            'url' => 'git@github.com:budi/site.git',
            'public_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@host',
        ]);
    }
}
