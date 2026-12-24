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
        Schema::table('dns_zones', function (Blueprint $table) {
            $table->boolean('dnssec_enabled')->default(false);
            // The key the zone is signed with, encrypted in the model. It
            // stays when DNSSEC is turned off, so turning it on again needs no
            // other DS record at the registrar.
            $table->text('dnssec_key')->nullable();
            // What the last check found, and when public DNS last had the DS
            // record of this key.
            $table->string('dnssec_state', 20)->nullable();
            $table->timestamp('dnssec_checked_at')->nullable();
            $table->timestamp('dnssec_ds_seen_at')->nullable();
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('dns_zones', function (Blueprint $table) {
            $table->dropColumn(['dnssec_enabled', 'dnssec_key', 'dnssec_state', 'dnssec_checked_at', 'dnssec_ds_seen_at']);
        });
    }
};
