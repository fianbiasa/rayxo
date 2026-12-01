<?php

namespace App\Console\Commands;

use App\Services\WordpressService;
use Illuminate\Console\Command;

/**
 * Update, at night, the WordPress sites whose account asked for automatic
 * updates: minor core releases only, or the core, plugins and themes. A
 * failure is told to the account through its notification channels.
 */
class UpdateWordpressCommand extends Command
{
    protected $signature = 'rayxo:update-wordpress';

    protected $description = 'Update the WordPress sites that are set to update themselves.';

    public function handle(WordpressService $wordpress): int
    {
        $queued = $wordpress->autoUpdateAll();

        $this->info("Queued {$queued} WordPress site(s) for an update.");

        return self::SUCCESS;
    }
}
