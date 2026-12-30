<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Run the migrations: the background processes of hosting accounts, and
     * how many of them a package (or a reseller's package) allows; null is
     * unlimited. Packages start with none, so nothing changes until an
     * administrator allows them. Adding columns never rebuilds the tables,
     * so the views on them stay.
     */
    public function up(): void
    {
        Schema::create('workers', function (Blueprint $table) {
            $table->id();
            $table->foreignId('user_id')->constrained()->cascadeOnDelete();
            $table->foreignId('domain_id')->constrained()->cascadeOnDelete();
            $table->string('name', 60);
            $table->string('kind');
            $table->text('command')->nullable();
            $table->string('folder', 200);
            $table->string('path', 100)->nullable();
            $table->unsignedTinyInteger('copies')->default(1);
            $table->boolean('enabled')->default(true);
            $table->string('status');
            $table->foreignUuid('task_id')->nullable()->constrained()->nullOnDelete();
            $table->timestamps();
        });

        Schema::table('packages', function (Blueprint $table) {
            $table->unsignedInteger('workers')->nullable()->default(0);
        });

        Schema::table('reseller_packages', function (Blueprint $table) {
            $table->unsignedInteger('workers')->nullable()->default(0);
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::table('reseller_packages', function (Blueprint $table) {
            $table->dropColumn('workers');
        });

        Schema::table('packages', function (Blueprint $table) {
            $table->dropColumn('workers');
        });

        Schema::dropIfExists('workers');
    }
};
