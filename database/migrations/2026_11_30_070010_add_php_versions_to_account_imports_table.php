<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * The PHP version behind each PHP option of the DirectAdmin server an
     * account is imported from, as the administrator named them: its
     * backup names the option a website ran, not the version.
     */
    public function up(): void
    {
        Schema::table('account_imports', function (Blueprint $table) {
            $table->json('php_versions')->nullable()->after('package_id');
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('account_imports', function (Blueprint $table) {
            $table->dropColumn('php_versions');
        });
    }
};
