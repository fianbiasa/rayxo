<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;

return new class extends Migration
{
    /**
     * The records that still have the hour they started with get the 5 minutes
     * of new ones. NS records, and those with any other TTL, stay as they are.
     * The zones are sent again at the end of the update (rayxo:sync-dns).
     */
    public function up(): void
    {
        DB::table('dns_records')->where('ttl', 3600)->where('type', '!=', 'NS')->update(['ttl' => 300]);
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        // Which of them had an hour is not known any more, and 5 minutes work
        // with every release.
    }
};
