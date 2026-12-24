<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;

return new class extends Migration
{
    /**
     * New zones start with records of 5 minutes instead of an hour. Only the
     * templates change (the admin's and the resellers' own); the records of
     * the zones that exist stay as they are.
     */
    public function up(): void
    {
        DB::table('dns_template_records')->where('ttl', 3600)->where('type', '!=', 'NS')->update(['ttl' => 300]);
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        DB::table('dns_template_records')->where('ttl', 300)->where('type', '!=', 'NS')->update(['ttl' => 3600]);
    }
};
