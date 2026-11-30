<?php

namespace App\Console\Commands;

use App\Services\WordpressService;
use Illuminate\Console\Command;

/**
 * Have the agent read every ready WordPress site once a day, so the panel
 * shows the core, plugin and theme updates on offer without the account
 * asking.
 */
class CheckWordpressCommand extends Command
{
    protected $signature = 'rayxo:check-wordpress';

    protected $description = 'Read every WordPress site again for the updates on offer.';

    public function handle(WordpressService $wordpress): int
    {
        $queued = $wordpress->checkAll();

        $this->info("Queued {$queued} WordPress site(s) for a check.");

        return self::SUCCESS;
    }
}
