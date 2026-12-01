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
        Schema::table('wordpress_sites', function (Blueprint $table) {
            // The live site a staging copy was made of. A copy whose site is
            // deleted stays, as a site of its own.
            $table->foreignId('staging_of_id')->nullable()->after('database_user_id')->constrained('wordpress_sites')->nullOnDelete();
            // off, minor (minor core releases only) or all (the core, plugins
            // and themes), updated by the scheduler at night.
            $table->string('auto_update', 10)->default('off')->after('maintenance');
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('wordpress_sites', function (Blueprint $table) {
            $table->dropConstrainedForeignId('staging_of_id');
            $table->dropColumn('auto_update');
        });
    }
};
