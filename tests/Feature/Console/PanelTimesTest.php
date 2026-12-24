<?php

namespace Tests\Feature\Console;

use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class PanelTimesTest extends TestCase
{
    /**
     * Without a time zone of its own the connection has MariaDB's, and every
     * time in the panel moves when the server's zone changes. What MariaDB
     * then makes of the times is tested on a server
     * (installer/tests/vm/panel-times.sh); these tests run on SQLite.
     */
    #[DataProvider('connections')]
    public function test_the_panel_reads_and_writes_its_times_in_the_zone_the_app_uses(string $connection)
    {
        $this->assertSame('UTC', config('app.timezone'));
        $this->assertSame('+00:00', config("database.connections.{$connection}.timezone"));
    }

    /**
     * @return array<string, array{string}>
     */
    public static function connections(): array
    {
        return ['mariadb' => ['mariadb'], 'mysql' => ['mysql']];
    }
}
