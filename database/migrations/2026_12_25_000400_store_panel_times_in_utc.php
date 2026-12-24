<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;

return new class extends Migration
{
    /**
     * Up to 1.12.1 the panel wrote its times, which are in UTC, over a
     * connection in MariaDB's own time zone. MariaDB took them for that zone
     * and keeps timestamps in real UTC, so they came back right only as long
     * as the zone stayed the same. It follows the server's when MariaDB
     * starts: after a change of the server's time zone, every time in the
     * panel moved with it at the next restart.
     *
     * The connection is in UTC now (config/database.php). Every stored time
     * is moved to what the panel showed until now.
     */
    public function up(): void
    {
        if (! in_array(DB::getDriverName(), ['mariadb', 'mysql'], true)) {
            return;
        }

        $columns = DB::table('information_schema.columns as c')
            ->join('information_schema.tables as t', fn ($join) => $join
                ->on('t.table_schema', '=', 'c.table_schema')
                ->on('t.table_name', '=', 'c.table_name'))
            ->where('c.table_schema', DB::getDatabaseName())
            ->where('c.data_type', 'timestamp')
            ->where('t.table_type', 'BASE TABLE')
            ->get(['c.table_name as in_table', 'c.column_name as name'])
            ->groupBy('in_table');

        $grammar = DB::connection()->getQueryGrammar();
        $shown = $this->shown();

        // All or nothing: a time moved twice would be wrong again.
        DB::transaction(function () use ($columns, $grammar, $shown): void {
            foreach ($columns as $table => $itsColumns) {
                DB::update('UPDATE '.$grammar->wrapTable((string) $table).' SET '.$itsColumns
                    ->map(fn (object $column): string => $grammar->wrap($column->name).' = '.$shown($grammar->wrap($column->name)))
                    ->implode(', '));
            }
        });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        // The connection stays in UTC, and the times with it.
    }

    /**
     * The SQL for what the panel showed of a column. setup.sh gives the
     * distance from UTC in minutes the times were written with, as MariaDB
     * may have started again since, or have been another server's
     * (--restore-system). MariaDB's own zone also knows summer time, so it is
     * used while it is still the same one.
     *
     * @return Closure(string): string
     */
    private function shown(): Closure
    {
        $minutes = getenv('PANEL_TIMES_OFFSET');
        $own = (int) DB::scalar("SELECT TIMESTAMPDIFF(MINUTE, UTC_TIMESTAMP(), CONVERT_TZ(UTC_TIMESTAMP(), '+00:00', 'SYSTEM'))");

        if (is_string($minutes) && preg_match('/^-?\d{1,3}$/', $minutes) === 1 && (int) $minutes !== $own) {
            return fn (string $column): string => $column.' + INTERVAL '.(int) $minutes.' MINUTE';
        }

        return fn (string $column): string => "COALESCE(CONVERT_TZ({$column}, '+00:00', 'SYSTEM'), {$column})";
    }
};
