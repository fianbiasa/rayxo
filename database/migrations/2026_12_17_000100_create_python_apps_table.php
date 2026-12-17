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
        Schema::create('python_apps', function (Blueprint $table) {
            $table->id();
            // One Python app per domain; it goes when the domain goes.
            $table->foreignId('domain_id')->unique()->constrained()->cascadeOnDelete();
            // wsgi (gunicorn's own workers) or asgi (uvicorn's worker).
            $table->string('type');
            // The module:object gunicorn serves, such as app:app.
            $table->string('module');
            // The app's own environment variables, encrypted at rest (cast in
            // the model), sent to the agent to write as the app's EnvironmentFile.
            $table->text('env')->nullable();
            // Whether the domain is pointed at the app: only once it started.
            $table->boolean('enabled')->default(false);
            // preparing while the agent sets up the virtualenv, pending while
            // it starts the app, active once it runs, failed when a step
            // failed, restoring until a restore has put its files back.
            $table->string('status')->default('preparing');
            $table->timestamps();
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('python_apps');
    }
};
