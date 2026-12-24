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
        // On a hosting server: the DNS servers it shares its zones with.
        // Empty on a server without a cluster.
        Schema::create('dns_nodes', function (Blueprint $table) {
            $table->id();
            $table->string('name')->unique();
            $table->string('address', 45)->unique();
            // The name this DNS server knows this server by; the same in
            // every row.
            $table->string('server');
            // The key it copies the zones with; the secret is encrypted in
            // the model.
            $table->string('key_name', 63)->unique();
            $table->text('secret');
            $table->timestamps();
        });

        // On a DNS server: the hosting servers whose zones it answers for.
        Schema::create('dns_sources', function (Blueprint $table) {
            $table->id();
            $table->string('name')->unique();
            $table->string('address', 45)->unique();
            $table->string('key_name', 63)->unique();
            $table->text('secret');
            $table->timestamps();
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('dns_sources');
        Schema::dropIfExists('dns_nodes');
    }
};
