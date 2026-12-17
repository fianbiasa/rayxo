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
        Schema::table('server_backups', function (Blueprint $table) {
            // The PostgreSQL databases a backup holds, beside the MariaDB ones
            // in "databases". Null for backups made before they were backed up.
            $table->json('postgres_databases')->nullable()->after('databases');
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('server_backups', function (Blueprint $table) {
            $table->dropColumn('postgres_databases');
        });
    }
};
