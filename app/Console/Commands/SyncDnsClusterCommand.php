<?php

namespace App\Console\Commands;

use App\Agent\AgentException;
use App\Services\DnsClusterService;
use App\Services\DnsSourceService;
use App\Support\ServerMode;
use Illuminate\Console\Command;

/**
 * Has the agent set up this server's side of the DNS cluster again as the
 * panel knows it. setup.sh runs it after each install or upgrade. A server
 * without a cluster stays as it is.
 */
class SyncDnsClusterCommand extends Command
{
    protected $signature = 'rayxo:sync-dns-cluster';

    protected $description = 'Set up the DNS cluster on this server again as the panel knows it';

    public function handle(DnsClusterService $cluster, DnsSourceService $sources): int
    {
        if (! ServerMode::isDnsServer()) {
            if ($cluster->enabled()) {
                $cluster->apply();
                $this->components->info('The DNS cluster is queued; the queue worker applies it in the background.');
            }

            return self::SUCCESS;
        }

        try {
            $sources->apply();
        } catch (AgentException $exception) {
            $this->components->error('The DNS server could not be set up: '.$exception->getMessage());

            return self::FAILURE;
        }

        $this->components->info('This DNS server answers for the servers of the panel.');

        return self::SUCCESS;
    }
}
