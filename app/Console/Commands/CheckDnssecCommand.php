<?php

namespace App\Console\Commands;

use App\Services\DnssecService;
use Illuminate\Console\Command;

/**
 * Looks from the internet at every zone that is signed (DNSSEC), and alerts
 * the owner and the administrators when resolvers refuse a domain because its
 * signatures and its DS record do not fit. With --waiting it only looks at the
 * zones whose DS record cannot go to the registrar yet.
 */
class CheckDnssecCommand extends Command
{
    protected $signature = 'rayxo:check-dnssec {--waiting : Only the zones that are not ready for their DS record yet}';

    protected $description = 'Check the signatures and DS records of the domains with DNSSEC and alert when they do not fit';

    public function handle(DnssecService $dnssec): int
    {
        $this->info("Checked {$dnssec->checkAll((bool) $this->option('waiting'))} zones.");

        return self::SUCCESS;
    }
}
