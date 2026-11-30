<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Run the migrations.
     *
     * Node.js apps listen on a per-account unix socket since v0.8.31, so the
     * loopback port each app was given is no longer bound or used by anyone.
     */
    public function up(): void
    {
        Schema::table('node_apps', function (Blueprint $table) {
            // SQLite cannot drop a column with a unique index on it.
            $table->dropUnique(['port']);
            $table->dropColumn('port');
        });
    }

    /**
     * Reverse the migrations.
     *
     * The code before this migration gives every app a distinct port in
     * 40000-49999 and its agent refuses an app without one, so each app gets
     * one back.
     */
    public function down(): void
    {
        Schema::table('node_apps', function (Blueprint $table) {
            $table->unsignedInteger('port')->nullable()->after('env');
        });

        $port = 40000;

        foreach (DB::table('node_apps')->orderBy('id')->pluck('id') as $id) {
            DB::table('node_apps')->where('id', $id)->update(['port' => $port++]);
        }

        Schema::table('node_apps', function (Blueprint $table) {
            $table->unsignedInteger('port')->nullable(false)->change();
            $table->unique('port');
        });
    }
};
