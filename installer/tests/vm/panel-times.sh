#!/usr/bin/env bash
#
# The panel's times stay the same when the server's time zone changes, as
# root on a server with RAYXO (installer/test-in-vm.sh runs it):
#
# 1. MariaDB starts again in another time zone: the panel shows the times it
#    showed before;
# 2. the times of a panel up to 1.12.1, stored in the zone MariaDB had, are
#    moved to UTC by the update, also when MariaDB started again in between.
#
# The server gets its time zone back at the end.

set -Eeuo pipefail

ZONE=Asia/Jakarta
MINUTES=420
MIGRATIONS="'2026_12_25_000400_store_panel_times_in_utc', '2026_12_25_000500_compare_webmail_sessions_in_the_readers_time_zone'"

zone="$(timedatectl show --property Timezone --value)"

use_zone() {
    timedatectl set-timezone "$1"
    systemctl restart mariadb
}
trap 'use_zone "$zone"' EXIT

fail() {
    echo "$*"
    exit 1
}

artisan() {
    (cd /usr/local/rayxo/current/panel && runuser -u rayxo -- env HOME=/tmp php8.4 artisan "$@")
}

# Times that nothing changes meanwhile, as the panel shows them.
shown() {
    artisan tinker --execute='
        echo App\Models\User::orderBy("id")->first()->created_at, "\n";
        foreach (App\Models\AuditLog::orderBy("id")->take(5)->get() as $log) echo $log->created_at, "\n";
        foreach (App\Models\Task::orderBy("created_at")->orderBy("id")->take(5)->get() as $task) echo $task->created_at, " ", $task->finished_at, "\n";'
}

before="$(shown)"
[[ "$before" == 20* ]] || fail "the panel shows no times: $before"

use_zone "$ZONE"
[[ "$(mariadb -N -e 'SELECT TIMESTAMPDIFF(MINUTE, UTC_TIMESTAMP(), NOW())')" == "$MINUTES" ]] || fail "MariaDB is not in $ZONE"
[[ "$(shown)" == "$before" ]] || fail "the panel's times moved with the server's time zone: $(shown)"

# As a panel up to 1.12.1 would have stored them in that zone.
{
    echo 'START TRANSACTION;'
    mariadb -N rayxo -e "
        SELECT CONCAT('UPDATE \`', c.table_name, '\` SET ', GROUP_CONCAT(CONCAT('\`', c.column_name, '\` = \`', c.column_name, '\` - INTERVAL $MINUTES MINUTE') SEPARATOR ', '), ';')
        FROM information_schema.columns c JOIN information_schema.tables t USING (table_schema, table_name)
        WHERE c.table_schema = 'rayxo' AND c.data_type = 'timestamp' AND t.table_type = 'BASE TABLE' GROUP BY c.table_name"
    echo "DELETE FROM migrations WHERE migration IN ($MIGRATIONS); COMMIT;"
} | mariadb rayxo
[[ "$(shown)" != "$before" ]] || fail "the times were not moved for the test"

use_zone Etc/UTC
export PANEL_TIMES_OFFSET="$MINUTES"
artisan migrate --force >/dev/null
[[ "$(shown)" == "$before" ]] || fail "the update did not bring the panel's times back: $(shown)"
[[ "$(mariadb -N rayxo -e "SELECT COUNT(*) FROM migrations WHERE migration IN ($MIGRATIONS)")" == 2 ]] || fail "the migrations did not run"

echo "    the panel's times stay, and those of an older panel are moved to UTC"
