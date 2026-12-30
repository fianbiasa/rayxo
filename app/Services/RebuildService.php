<?php

namespace App\Services;

use App\Models\User;

/**
 * Writes the server's configuration again from the panel's database, like
 * DirectAdmin's rewrite_confs: every website (Nginx, Apache and its PHP
 * pool), every account's disk quota and crontab, every FTP login's folder
 * every DNS zone, every mail domain and the daily send limits. Each task renders the full state, so a rebuild changes nothing
 * on a server that matches the database, however often it runs.
 */
class RebuildService
{
    public function __construct(
        private DomainService $domains,
        private QuotaService $quotas,
        private CronJobService $cronJobs,
        private FtpService $ftp,
        private PhpVersionService $phpVersions,
        private DnsService $dns,
        private MailService $mail,
        private MailRulesService $mailRules,
        private MailSendLimitService $sendLimits,
        private NodeAppService $nodeApps,
        private PythonAppService $pythonApps,
        private WorkerService $workers,
    ) {}

    /**
     * Queue the whole rebuild; the queue worker and the agent do the rest.
     * The websites of the accounts withoutDefaultPages (their ids) get no
     * default page in a folder made for them (see DomainService::reapplyAll()).
     *
     * @param  list<int>  $withoutDefaultPages
     * @return array{node_apps: int, python_apps: int, workers: int, websites: int, quotas: int, crontabs: int, ftp_folders: int, dns_zones: int, mail_domains: int}
     */
    public function queueAll(?User $actor = null, array $withoutDefaultPages = []): array
    {
        $this->phpVersions->forget();

        // Node.js and Python apps and background processes first, so each
        // one's unit is re-rendered and its socket recreated before the website rebuild re-points Nginx at
        // that socket.
        $nodeApps = $this->nodeApps->reapplyAll($actor);
        $pythonApps = $this->pythonApps->reapplyAll($actor);
        $workers = $this->workers->reapplyAll($actor);

        // Mailbox filters and automatic replies follow their mail domains.
        $mailDomains = $this->mail->reapplyAll($actor);
        $this->mailRules->reapplyAll($actor);
        $this->sendLimits->sync($actor, force: true);

        return [
            'node_apps' => $nodeApps,
            'python_apps' => $pythonApps,
            'workers' => $workers,
            'websites' => $this->domains->reapplyAll($actor, $withoutDefaultPages),
            'quotas' => $this->quotas->applyAll($actor),
            'crontabs' => $this->cronJobs->reapplyAll($actor),
            'ftp_folders' => $this->ftp->reapplyAll($actor),
            'dns_zones' => $this->dns->syncAll($actor),
            'mail_domains' => $mailDomains,
        ];
    }
}
