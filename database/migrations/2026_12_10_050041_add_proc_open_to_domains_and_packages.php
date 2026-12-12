<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Run the migrations: whether a website's PHP may start programs with
     * proc_open, and whether a package (or a reseller's package) allows it.
     * Packages start without it, so nothing changes until an administrator
     * allows it. Adding columns never rebuilds the tables, so the views on
     * them stay.
     */
    public function up(): void
    {
        Schema::table('domains', function (Blueprint $table) {
            $table->boolean('proc_open_enabled')->default(false);
        });

        Schema::table('packages', function (Blueprint $table) {
            $table->boolean('proc_open')->default(false);
        });

        Schema::table('reseller_packages', function (Blueprint $table) {
            $table->boolean('proc_open')->default(false);
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('reseller_packages', function (Blueprint $table) {
            $table->dropColumn('proc_open');
        });

        Schema::table('packages', function (Blueprint $table) {
            $table->dropColumn('proc_open');
        });

        Schema::table('domains', function (Blueprint $table) {
            $table->dropColumn('proc_open_enabled');
        });
    }
};
