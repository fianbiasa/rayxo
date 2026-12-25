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
        Schema::table('domains', function (Blueprint $table) {
            $table->json('nginx_rules')->nullable();
        });

        Schema::create('domain_routes', function (Blueprint $table) {
            $table->id();
            $table->foreignId('domain_id')->constrained()->cascadeOnDelete();
            $table->string('path', 255);
            $table->foreignId('target_id')->constrained('domains')->cascadeOnDelete();
            $table->timestamps();

            $table->unique(['domain_id', 'path']);
        });

        Schema::create('website_configs', function (Blueprint $table) {
            $table->id();
            $table->foreignId('domain_id')->constrained()->cascadeOnDelete();
            $table->foreignId('user_id')->nullable()->constrained()->nullOnDelete();
            $table->mediumText('nginx')->nullable();
            $table->mediumText('apache')->nullable();
            $table->timestamps();
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('website_configs');
        Schema::dropIfExists('domain_routes');

        Schema::table('domains', function (Blueprint $table) {
            $table->dropColumn('nginx_rules');
        });
    }
};
