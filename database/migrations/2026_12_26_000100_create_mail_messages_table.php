<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Run the migrations: the emails that passed through the server and
     * what became of them for each recipient, from the mail server's log.
     * The *_user_id columns say whose email it was when it passed; without
     * the account it stays for the administrator until it is too old.
     */
    public function up(): void
    {
        Schema::create('mail_messages', function (Blueprint $table) {
            $table->id();
            $table->string('queue_id', 32)->nullable()->index();
            $table->timestamp('sent_at')->index();
            $table->string('client')->nullable();
            $table->string('login', 320)->nullable();
            $table->string('username', 64)->nullable();
            $table->string('message_id')->nullable();
            $table->string('sender', 320)->nullable();
            $table->unsignedBigInteger('size')->default(0);
            $table->boolean('finished')->default(false);
        });

        Schema::create('mail_deliveries', function (Blueprint $table) {
            $table->id();
            $table->foreignId('mail_message_id')->constrained()->cascadeOnDelete();
            $table->foreignId('sender_user_id')->nullable()->constrained('users')->nullOnDelete();
            $table->foreignId('recipient_user_id')->nullable()->constrained('users')->nullOnDelete();
            $table->foreignId('forwarder_user_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('recipient', 320);
            $table->string('original', 320)->nullable();
            $table->string('status', 16);
            $table->string('code', 16)->nullable();
            $table->string('relay')->nullable();
            $table->string('answer', 1000)->nullable();
            $table->string('folder')->nullable();
            $table->boolean('discarded')->default(false);
            $table->unsignedInteger('attempts')->default(1);
            // The same for refusals that say the same of the same email.
            $table->char('refusal_key', 40)->nullable();
            $table->timestamp('last_at')->index();
            // One index for all that is looked up within an email: of two that
            // look alike, MariaDB takes the wrong one (MailTraceView).
            $table->index(['mail_message_id', 'original', 'recipient']);
            $table->index(['sender_user_id', 'last_at']);
            $table->index(['recipient_user_id', 'last_at']);
            $table->index(['forwarder_user_id', 'last_at']);
            $table->index(['refusal_key', 'last_at']);
            $table->index(['status', 'last_at']);
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        Schema::dropIfExists('mail_deliveries');
        Schema::dropIfExists('mail_messages');
    }
};
