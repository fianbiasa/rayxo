<?php

namespace App\Console\Commands;

use App\Services\DnsClusterService;
use App\Services\DnsSourceService;
use App\Support\ServerMode;
use Illuminate\Console\Command;

/**
 * Compares the DNS servers of a cluster with the servers they answer for,
 * from either side, and alerts the administrators when they do not agree.
 * A server without a cluster has nothing to compare.
 */
class CheckDnsClusterCommand extends Command
{
    protected $signature = 'rayxo:check-dns-cluster';

    protected $description = 'Check that the DNS servers of the cluster answer like this server and alert administrators';

    public function handle(DnsClusterService $cluster, DnsSourceService $sources): int
    {
        if (ServerMode::isDnsServer()) {
            $sources->check();
        } else {
            $cluster->check();
        }

        return self::SUCCESS;
    }
}
