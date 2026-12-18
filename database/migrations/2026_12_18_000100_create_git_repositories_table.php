<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Run the migrations.
     */
    public function up(): void
    {
        Schema::create('git_repositories', function (Blueprint $table) {
            $table->id();
            $table->foreignId('user_id')->constrained()->cascadeOnDelete();
            // The domain whose Node.js or Python app restarts after a deploy;
            // the repository stays when the domain goes.
            $table->foreignId('domain_id')->nullable()->constrained()->nullOnDelete();
            // Names the deploy key in the home (~/.ssh/rayxo-deploy-<key_id>);
            // kept in backups, so a restored repository finds its key again.
            $table->string('key_id', 32);
            $table->string('url', 500);
            $table->string('branch', 100);
            // Relative to the home, inside domains/.
            $table->string('folder', 200);
            $table->text('post_deploy_command')->nullable();
            // The deploy key's public half, for an SSH address, and why it
            // could not be made.
            $table->text('public_key')->nullable();
            $table->text('key_error')->nullable();
            // The webhook's address is /api/git/webhook/<webhook_token>; each
            // delivery is signed with webhook_secret (encrypted in the model).
            $table->string('webhook_token', 64)->unique();
            $table->text('webhook_secret');
            // new until the first deploy, deploying while one runs, then
            // active or failed as the last one went.
            $table->string('status')->default('new');
            // A deploy asked for while one runs: it follows once that one is
            // done, however many were asked for.
            $table->boolean('redeploy')->default(false);
            $table->string('last_commit', 40)->nullable();
            $table->string('last_subject')->nullable();
            $table->timestamp('last_deployed_at')->nullable();
            $table->timestamps();

            $table->unique(['user_id', 'folder']);
            $table->unique(['user_id', 'key_id']);
        });

        Schema::create('git_deployments', function (Blueprint $table) {
            $table->id();
            $table->foreignId('git_repository_id')->constrained()->cascadeOnDelete();
            // The agent task that runs it, which tells the listener which
            // deploy finished.
            $table->uuid('task_id')->nullable()->index();
            $table->foreignId('actor_id')->nullable()->constrained('users')->nullOnDelete();
            // manual (Deploy now, adding the repository) or webhook (a push).
            $table->string('trigger');
            // running, success or failed.
            $table->string('status');
            $table->string('commit', 40)->nullable();
            $table->string('subject')->nullable();
            // The end of what git and the post-deploy command printed, or why
            // the deploy failed.
            $table->text('log')->nullable();
            $table->timestamp('finished_at')->nullable();
            $table->timestamps();
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('git_deployments');
        Schema::dropIfExists('git_repositories');
    }
};
