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
        Schema::create('wordpress_sites', function (Blueprint $table) {
            $table->id();
            $table->foreignId('user_id')->constrained()->cascadeOnDelete();
            // The domain whose website folder holds the site. The record goes
            // with the domain: its files go with the domain's folder.
            $table->foreignId('domain_id')->constrained()->cascadeOnDelete();
            // The folder inside the domain's website folder, '' for the
            // folder itself.
            $table->string('path', 200)->default('');
            // The database and user the installer made for the site (or the
            // database a found site's wp-config.php names), so deleting the
            // site can delete them too.
            $table->foreignId('database_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('database_user_id')->nullable()->constrained('database_users')->nullOnDelete();
            // installing, active, failed (the install did not finish) or
            // deleting.
            $table->string('status')->default('installing');
            // The agent task now working on the site, if any.
            $table->foreignUuid('task_id')->nullable()->constrained()->nullOnDelete();
            // What WP-CLI last reported about the site.
            $table->string('version', 40)->nullable();
            $table->string('site_url', 300)->nullable();
            $table->string('core_update', 40)->nullable();
            $table->json('plugins')->nullable();
            $table->json('themes')->nullable();
            $table->json('admins')->nullable();
            $table->boolean('maintenance')->default(false);
            $table->timestamp('checked_at')->nullable();
            // The error of the last task that failed on the site.
            $table->text('error')->nullable();
            $table->timestamps();

            $table->unique(['domain_id', 'path']);
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('wordpress_sites');
    }
};
