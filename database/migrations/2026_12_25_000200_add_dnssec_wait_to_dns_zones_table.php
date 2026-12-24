<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Run the migrations.
     */
    public function up(): void
    {
        Schema::table('dns_zones', function (Blueprint $table) {
            // Since when every nameserver answers with signatures. Resolvers
            // may keep the answers from before for as long as their TTL.
            $table->timestamp('dnssec_signed_at')->nullable();
            // The longest TTL the zone was last sent with, and until when
            // resolvers may keep answers of a longer one it had before.
            $table->unsignedInteger('longest_ttl')->nullable();
            $table->timestamp('old_answers_until')->nullable();
        });

        // So far resolvers could keep it for an hour that a name does not
        // exist, in every zone.
        DB::table('dns_zones')->update(['longest_ttl' => 3600]);

        DB::table('dns_zones')
            ->where('dnssec_enabled', true)
            ->whereIn('dnssec_state', ['ready', 'active'])
            ->update(['dnssec_signed_at' => DB::raw('dnssec_checked_at')]);
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('dns_zones', function (Blueprint $table) {
            $table->dropColumn(['dnssec_signed_at', 'longest_ttl', 'old_answers_until']);
        });
    }
};
