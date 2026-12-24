<?php

namespace App\Console\Commands;

use App\Agent\AgentException;
use App\Services\DnsSourceService;
use Illuminate\Console\Command;

/**
 * On a DNS server: takes a domain that moved to another server from its new
 * one. PowerDNS skips it as long as the old server still has it, and does
 * not look again by itself.
 */
class RefreshDnsSourcesCommand extends Command
{
    protected $signature = 'rayxo:refresh-dns-sources';

    protected $description = 'Take domains that moved between servers from their new server';

    public function handle(DnsSourceService $sources): int
    {
        try {
            $sources->refresh();
        } catch (AgentException $exception) {
            // Tried again within a minute; the alerts of rayxo:check-dns-cluster
            // cover a server that stays away.
            $this->components->warn($exception->getMessage());
        }

        return self::SUCCESS;
    }
}
