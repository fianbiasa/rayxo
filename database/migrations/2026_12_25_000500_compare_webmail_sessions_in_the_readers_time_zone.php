<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;

return new class extends Migration
{
    /**
     * Dovecot reads this view over a connection in MariaDB's own time zone,
     * and gets expires_at in that zone now that the panel stores real UTC:
     * NOW() is in the zone of the connection too, whatever it is.
     */
    public function up(): void
    {
        $this->createView('NOW()');
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        $this->createView('UTC_TIMESTAMP()');
    }

    private function createView(string $now): void
    {
        // SQLite has no time zones; its view stays as it is.
        if (! in_array(DB::getDriverName(), ['mariadb', 'mysql'], true)) {
            return;
        }

        DB::statement(<<<SQL
            CREATE OR REPLACE VIEW v_mail_webmail_sessions AS
            SELECT v.address AS address, s.token_hash AS token_hash
            FROM webmail_sessions s
            JOIN mailboxes m ON m.id = s.mailbox_id
            JOIN mail_domains md ON md.id = m.mail_domain_id
            JOIN domains d ON d.id = md.domain_id
            JOIN v_mail_mailboxes v ON v.address = CONCAT(m.local_part, '@', d.name)
            WHERE s.expires_at > {$now} AND v.can_login = 1
            SQL);
    }
};
