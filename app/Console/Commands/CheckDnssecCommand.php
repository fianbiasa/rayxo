<?php

namespace App\Console\Commands;

use App\Services\DnssecService;
use Illuminate\Console\Command;

/**
 * Looks from the internet at every zone that is signed (DNSSEC), and alerts
 * the owner and the administrators when resolvers refuse a domain because its
 * signatures and its DS record do not fit.
 */
class CheckDnssecCommand extends Command
{
    protected $signature = 'rayxo:check-dnssec';

    protected $description = 'Check the signatures and DS records of the domains with DNSSEC and alert when they do not fit';

    public function handle(DnssecService $dnssec): int
    {
        $this->info("Checked {$dnssec->checkAll()} zones.");

        return self::SUCCESS;
    }
}
