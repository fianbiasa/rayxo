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
        Schema::create('app_installations', function (Blueprint $table) {
            $table->id();
            $table->foreignId('user_id')->constrained()->cascadeOnDelete();
            // The domain the app serves; one app per domain, since it takes
            // over the domain's website folder.
            $table->foreignId('domain_id')->unique()->constrained()->cascadeOnDelete();
            // How the app was made, such as laravel.
            $table->string('recipe', 30);
            // Its folder inside domains/<domain>/, such as laravel.
            $table->string('folder', 64);
            $table->string('php_version', 10);
            // The MySQL database and user made for it, if any.
            $table->foreignId('database_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('database_user_id')->nullable()->constrained('database_users')->nullOnDelete();
            // installing, active, failed (the install did not finish) or
            // deleting.
            $table->string('status')->default('installing');
            // The agent task now working on the app, if any.
            $table->foreignUuid('task_id')->nullable()->constrained()->nullOnDelete();
            // The framework's version, as installed.
            $table->string('version', 40)->nullable();
            // The domain's website folder before the app took it over, given
            // back when the app is deleted.
            $table->string('previous_root')->nullable();
            // The error of the last task that failed on the app.
            $table->text('error')->nullable();
            $table->timestamps();
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('app_installations');
    }
};
