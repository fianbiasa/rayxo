<?php

namespace App\Agent;

use App\Enums\AccountStatus;
use App\Enums\DatabaseStatus;
use App\Enums\Role;
use App\Models\Database;
use App\Models\DnsNode;
use App\Models\DnsSource;
use App\Models\DnsZone;
use App\Models\Domain;
use App\Models\PostgresDatabase;
use App\Models\User;
use App\Services\FileManagerService;

/**
 * Simulated agent for developing the panel on macOS (Herd), where the real
 * Linux agent cannot run. Every response carries `simulated: true`.
 */
final class FakeAgentClient implements AgentClient
{
    /**
     * @var list<array{method: string, params: array<string, mixed>}>
     */
    private array $calls = [];

    public function call(string $method, array $params = [], ?int $timeoutSeconds = null): array
    {
        $this->calls[] = ['method' => $method, 'params' => $params];

        return match ($method) {
            'system.info' => $this->systemInfo(),
            'system.settings' => $this->serverSettings(),
            'system.set_timezone' => ['timezone' => $params['timezone'] ?? 'UTC', 'simulated' => true],
            'ssl.issue_hostname' => $this->serverSettings()['certificate'],
            'system.change_hostname' => ['hostname' => $params['hostname'] ?? '', 'simulated' => true],
            'system.update' => ['version' => $params['version'] ?? '', 'setup_url' => $params['setup_url'] ?? '', 'simulated' => true],
            'panel.port_trial' => ['port' => $params['port'] ?? 0, 'previous' => 2222, 'expires_at' => now()->addMinutes(5)->startOfSecond()->toIso8601ZuluString(), 'confirmed' => false, 'simulated' => true],
            'panel.port_confirm' => ['confirmed' => true, 'simulated' => true],
            'panel.port_cancel' => ['closed' => true, 'simulated' => true],
            'ssl.issue' => $this->issuedCertificate((string) ($params['domain'] ?? '')),
            'ssl.expiry' => ['expires_at' => [], 'simulated' => true],
            'account.set_quota' => ['applied' => true, 'simulated' => true],
            'quota.report' => $this->quotaReport(),
            'db.report' => $this->databaseReport(),
            'pg.report' => $this->postgresReport(),
            'ftp.ensure_dir' => $this->ftpFolder((string) ($params['username'] ?? '')),
            'php.versions' => ['versions' => ['7.4', '8.0', '8.1', '8.2', '8.3', '8.4', '8.5'], 'simulated' => true],
            'php.ioncube' => ($params['enabled'] ?? false) === true
                ? ['enabled' => true, 'versions' => ['7.4', '8.1', '8.2', '8.3', '8.4', '8.5'], 'missing' => ['8.0'], 'loader' => '15.5.1', 'simulated' => true]
                : ['enabled' => false, 'versions' => [], 'missing' => [], 'loader' => '', 'simulated' => true],
            'software.status' => $this->softwareReport(),
            'software.job' => ['job' => null, 'simulated' => true],
            'software.start' => [...$params, 'simulated' => true],
            'service.status' => $this->serviceReport(),
            'mail.usage' => ['mailboxes' => [], 'simulated' => true],
            'usage.bandwidth' => ['web' => [], 'mail' => [], 'mail_user' => [], 'ftp' => [], 'cursor' => [], 'complete' => true, 'simulated' => true],
            'usage.resources' => $this->resourceReport(),
            'backup.inspect' => $this->backupMeta((string) ($params['username'] ?? '')),
            'backup.delete' => ['simulated' => true],
            'backup.server_create' => ['name' => $params['name'] ?? '', 'size' => 1_048_576 + crc32((string) ($params['name'] ?? '')) % 200_000_000, 'skipped' => 0, 'simulated' => true],
            'backup.server_inspect' => $this->backupMeta((string) strstr((string) ($params['name'] ?? ''), '-', true)),
            'backup.server_delete' => ['deleted' => $params['names'] ?? [], 'simulated' => true],
            'backup.system_create' => ['name' => $params['name'] ?? '', 'size' => 3_145_728, 'simulated' => true],
            'backup.system_delete' => ['deleted' => $params['names'] ?? [], 'simulated' => true],
            'backup.system_download' => $this->simulatedDownload((string) ($params['transfer'] ?? ''), (string) ($params['name'] ?? 'rayxo-system.tar.gz')),
            'backup.server_space' => ['total' => 160 * 1024 ** 3, 'free' => 112 * 1024 ** 3, 'reserve' => 8 * 1024 ** 3, 'simulated' => true],
            'mail.queue_list' => $this->mailQueue(),
            'mail.trace' => $this->mailTrace($params),
            'mail.queue_retry' => ['id' => $params['id'] ?? '', 'simulated' => true],
            'mail.queue_delete' => ['done' => $params['ids'] ?? [], 'failed' => [], 'simulated' => true],
            'service.action' => ['unit' => $params['unit'] ?? '', 'action' => $params['action'] ?? '', 'simulated' => true],
            'bfm.status' => $this->bruteForceReport(),
            'bfm.unban' => ['ip' => $params['ip'] ?? '', 'simulated' => true],
            'bfm.whitelist' => ['ips' => $params['ips'] ?? [], 'simulated' => true],
            'firewall.status' => $this->firewallReport(null),
            'firewall.apply' => ($params['enabled'] ?? false) === true
                ? $this->firewallReport($params)
                : $this->firewallReport(['enabled' => false]),
            'firewall.confirm', 'firewall.cancel' => $this->firewallReport(null),
            'clamav.status' => ['enabled' => false, 'running' => false, 'database' => true, 'email' => false, 'on_access' => false, 'scheduled' => false, 'scan' => ['state' => 'never', 'started_at' => 0, 'finished_at' => 0, 'infected' => -1, 'accounts' => 0, 'done' => 0, 'failed' => [], 'error' => ''], 'simulated' => true],
            'clamav.apply' => [
                'enabled' => ($params['enabled'] ?? false) === true,
                'running' => ($params['enabled'] ?? false) === true,
                'database' => true,
                'email' => ($params['email'] ?? false) === true,
                'on_access' => ($params['on_access'] ?? false) === true,
                'scheduled' => ($params['scheduled'] ?? false) === true,
                'simulated' => true,
            ],
            'clamav.scan' => ['started' => ($params['path'] ?? '') === '/home', 'clean' => true, 'infected' => [], 'simulated' => true],
            'clamav.quarantine.list' => ['entries' => [], 'simulated' => true],
            'clamav.quarantine.restore', 'clamav.quarantine.delete' => ['simulated' => true],
            'security.job' => ['job' => null, 'simulated' => true],
            'security.start' => [...$params, 'simulated' => true],
            'crowdsec.status' => [
                'enabled' => true,
                'running' => true,
                'shared' => 14996,
                'blocked' => [['address' => '203.0.113.90', 'scenario' => 'crowdsecurity/http-sensitive-files', 'until' => now()->addHours(3)->startOfSecond()->toIso8601ZuluString()]],
                'simulated' => true,
            ],
            'lynis.status' => [
                'enabled' => true,
                'running' => false,
                'report' => [
                    'score' => 64,
                    'tests' => 292,
                    'finished_at' => now()->subDays(2)->getTimestamp(),
                    'warnings' => [['test' => 'PKGS-7392', 'text' => 'Found one or more vulnerable packages.', 'details' => []]],
                    'suggestions' => [
                        ['test' => 'SSH-7408', 'text' => 'Consider hardening SSH configuration', 'details' => ['MaxAuthTries (set 6 to 3)', 'X11Forwarding (set YES to NO)']],
                        ['test' => 'PHP-2376', 'text' => 'Change the allow_url_fopen line to: allow_url_fopen = Off, to disable downloads via PHP', 'details' => []],
                    ],
                ],
                'simulated' => true,
            ],
            'malware.status' => [
                'enabled' => true,
                'signatures' => '2026122490478',
                'signature_count' => 47759,
                'scan' => ['state' => 'succeeded', 'started_at' => now()->subHours(8)->getTimestamp(), 'finished_at' => now()->subHours(8)->addMinute()->getTimestamp(), 'full' => false, 'files' => 1204, 'error' => ''],
                'findings' => [[
                    'id' => '7514f4878d55f422c5d071b9de622ea1',
                    'path' => '/home/budi/domains/budi.test/public_html/wp-content/uploads/a.php',
                    'owner' => 'budi',
                    'signature' => '{HEX}php.malware.magento.640',
                    'size' => 42,
                    'sha256' => 'e3157cde03e1b151b9d4c9c2411a7901af80cd4d708cc4a31818be609de9afdc',
                    'found_at' => now()->subHours(8)->startOfSecond()->toIso8601ZuluString(),
                ]],
                'total' => 1,
                'more' => [],
                'simulated' => true,
            ],
            'crowdsec.disable', 'lynis.run', 'lynis.disable', 'malware.enable', 'malware.disable', 'malware.scan', 'malware.quarantine', 'malware.ignore' => ['simulated' => true],
            'waf.status' => ['mode' => 'off', 'simulated' => true],
            'waf.apply' => ['mode' => in_array($params['mode'] ?? 'off', ['off', 'detection', 'on'], true) ? $params['mode'] : 'off', 'simulated' => true],
            'dns.cluster_apply', 'dns.sources_apply', 'dns.claim_zone', 'dns.info_page' => ['simulated' => true],
            'dns.cluster_status' => $this->dnsClusterReport(),
            'dns.sources_status' => $this->dnsSourcesReport(),
            'dns.sources_refresh' => ['zones' => [], 'simulated' => true],
            'dns.zone_records' => ['records' => $this->dnsZoneRecords((string) ($params['zone'] ?? '')), 'simulated' => true],
            'dns.check_signatures' => [
                'servers' => array_map(fn (array $server): array => [...$server, 'state' => 'signed'], (array) ($params['servers'] ?? [])),
                'simulated' => true,
            ],
            'dns.query' => [
                'answers' => array_map(fn (array $server): array => ['address' => $server['address'], 'answered' => true, 'values' => [], 'ttl' => 0], (array) ($params['servers'] ?? [])),
                'simulated' => true,
            ],
            'dns.lookup' => [
                'servers' => array_map(fn (array $server): array => [...$server, 'state' => 'synced', 'serial' => 2026122401], (array) ($params['servers'] ?? [])),
                'nameservers' => DnsSource::query()->exists() ? ['ns1.example.test', 'ns2.example.test'] : [],
                'simulated' => true,
            ],
            'web.show_domain' => [
                'nginx' => "server {\n    listen 80;\n    server_name ".($params['domain'] ?? 'example.com').";\n}\n",
                'apache' => "<VirtualHost *:8080>\n    ServerName ".($params['domain'] ?? 'example.com')."\n</VirtualHost>\n",
                'simulated' => true,
            ],
            'web.check_domain', 'dns.check_zone', 'mail.check_sieve', 'waf.check',
            'account.check_slice', 'redis.check', 'nodeapp.check', 'pyapp.check', 'worker.check', 'panel.check_login_domain' => ['targets' => [], 'simulated' => true],
            'nodeapp.provision', 'nodeapp.deprovision', 'nodeapp.restart' => ['simulated' => true],
            'nodeapp.status', 'pyapp.status' => ['running' => true, 'state' => 'running', 'message' => '', 'simulated' => true],
            'pyapp.venv', 'pyapp.provision', 'pyapp.deprovision', 'pyapp.restart' => ['simulated' => true],
            'worker.apply', 'worker.remove', 'worker.restart' => ['simulated' => true],
            'worker.status' => ['workers' => array_map(fn (mixed $id): array => ['id' => (int) $id, 'state' => 'running', 'running' => 1, 'copies' => 1, 'message' => ''], (array) ($params['ids'] ?? [])), 'simulated' => true],
            'worker.output' => ['lines' => [
                ['time' => now()->subMinute()->toIso8601ZuluString(), 'copy' => 1, 'text' => '', 'event' => 'started'],
                ['time' => now()->toIso8601ZuluString(), 'copy' => 1, 'text' => 'INFO  Processing jobs from the [default] queue.'],
            ], 'simulated' => true],
            'git.key' => ['public_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@simulated', 'simulated' => true],
            'git.deploy' => ['commit' => '0000000000000000000000000000000000000000', 'subject' => 'Simulated deploy', 'log' => '==> simulated', 'simulated' => true],
            'git.remove' => ['simulated' => true],
            'terminal.ticket' => ['ticket' => 'simulated', 'simulated' => true],
            'wordpress.install', 'wordpress.info', 'wordpress.update', 'wordpress.clone', 'wordpress.push' => $this->wordpressSite((string) ($params['url'] ?? '')),
            'wordpress.scan' => ['sites' => [], 'simulated' => true],
            'wordpress.maintenance' => ['maintenance' => ($params['enabled'] ?? false) === true, 'simulated' => true],
            'wordpress.reset_password', 'wordpress.delete', 'app.delete' => ['simulated' => true],
            'app.install' => ['version' => '13.2.0', 'simulated' => true],
            'fs.list' => $this->fileListing((string) ($params['username'] ?? ''), (string) ($params['path'] ?? '')),
            'fs.read' => ['content' => "<?php\n\necho 'Hello from RAYXO';\n", 'size' => 33, 'version' => 'simulated-1'],
            'fs.write' => ['size' => strlen((string) ($params['content'] ?? '')), 'version' => 'simulated-'.now()->getTimestamp()],
            'fs.copy', 'fs.move', 'fs.delete', 'fs.chmod' => ['done' => $params['paths'] ?? [], 'failed' => [], 'simulated' => true],
            'fs.trash_restore', 'fs.trash_delete' => ['done' => $params['ids'] ?? [], 'failed' => [], 'simulated' => true],
            'fs.trash_empty' => ['done' => [], 'failed' => [], 'simulated' => true],
            'fs.trash_list' => ['items' => [], 'simulated' => true],
            'fs.upload' => $this->fileEntry(basename((string) ($params['path'] ?? 'upload')), 'file', 0),
            'fs.download' => $this->simulatedDownload((string) ($params['transfer'] ?? ''), (string) ($params['path'] ?? '')),
            'fs.compress' => $this->fileEntry(basename((string) ($params['destination'] ?? 'archive.zip')), 'file', 48_213),
            'fs.extract' => ['destination' => $params['destination'] ?? '', 'files' => 12, 'folders' => 3, 'links' => 0, 'skipped' => 0, 'refused' => 0, 'simulated' => true],
            'fs.search' => $this->searchHits((string) ($params['path'] ?? ''), (string) ($params['query'] ?? '')),
            'fs.disk_usage' => [
                'usage' => array_map(fn (string $path): array => ['path' => $path, 'size' => 1_048_576 + crc32($path) % 50_000_000, 'files' => 42, 'folders' => 7, 'truncated' => false], (array) ($params['paths'] ?? [])),
                'failed' => [],
                'simulated' => true,
            ],
            default => ['simulated' => true],
        };
    }

    /**
     * Every joined DNS server answers like this server.
     *
     * @return array<string, mixed>
     */
    private function dnsClusterReport(): array
    {
        $zones = DnsZone::query()->count();

        return [
            'server' => (string) DnsNode::query()->value('server'),
            'zones' => $zones,
            'nodes' => DnsNode::query()->orderBy('id')->get()->map(fn (DnsNode $node): array => [
                'name' => $node->name,
                'address' => $node->address,
                'reachable' => true,
                'synced' => $zones,
                'problems' => [],
                'problem_count' => 0,
            ])->all(),
            'simulated' => true,
        ];
    }

    /**
     * Every server has joined, each with two domains of its own.
     *
     * @return array<string, mixed>
     */
    private function dnsSourcesReport(): array
    {
        $sources = DnsSource::query()->orderBy('id')->get();

        return [
            'sources' => $sources->map(fn (DnsSource $source): array => ['name' => $source->name, 'reachable' => true, 'joined' => true, 'copied_at' => now()->getTimestamp(), 'zones' => 2])->all(),
            'zones' => $sources->flatMap(fn (DnsSource $source): array => array_map(
                fn (string $name): array => ['name' => $name.'-'.$source->id.'.example', 'source' => $source->name, 'serial' => 2026122401, 'checked_at' => now()->subMinutes(5)->getTimestamp()],
                ['shop', 'blog'],
            ))->values()->all(),
            // The second server has a domain of the first one too.
            'clashes' => $sources->slice(1, 1)->map(fn (DnsSource $source): array => [
                'zone' => 'shop-'.$sources[0]->id.'.example',
                'owner' => $sources[0]->name,
                'source' => $source->name,
            ])->values()->all(),
            'simulated' => true,
        ];
    }

    /**
     * @return list<array{name: string, type: string, ttl: int, content: string}>
     */
    private function dnsZoneRecords(string $zone): array
    {
        return [
            ['name' => '@', 'type' => 'SOA', 'ttl' => 3600, 'content' => "ns1.example.test hostmaster.{$zone} 2026122401 10800 3600 604800 3600"],
            ['name' => '@', 'type' => 'NS', 'ttl' => 3600, 'content' => 'ns1.example.test'],
            ['name' => '@', 'type' => 'A', 'ttl' => 14400, 'content' => '203.0.113.10'],
            ['name' => 'www', 'type' => 'CNAME', 'ttl' => 14400, 'content' => $zone],
        ];
    }

    /**
     * The server's software as software.status reports it: the PHP versions
     * of php.versions, a few on offer, and ionCube off. PHP 8.3 has a newer
     * release, and 7.4 a newer build of one package.
     *
     * @return array<string, mixed>
     */
    private function softwareReport(): array
    {
        $releases = ['7.3' => '7.3.33', '7.4' => '7.4.33', '8.0' => '8.0.30', '8.1' => '8.1.34', '8.2' => '8.2.30', '8.3' => '8.3.37', '8.4' => '8.4.29', '8.5' => '8.5.14', '8.6' => '8.6.1'];
        $updates = ['7.4' => ['7.4.33', 1], '8.3' => ['8.3.38', 17]];
        $extensions = ['apcu', 'gmp', 'imap', 'ldap', 'memcached', 'mongodb', 'ssh2', 'tidy'];
        $php = [];

        foreach ($releases as $version => $release) {
            $installed = ! in_array($version, ['7.3', '8.6'], true);

            $php[] = [
                'version' => $version,
                'release' => $release,
                'installed' => $installed,
                'panel' => $version === '8.4',
                'update_release' => $updates[$version][0] ?? '',
                'update_packages' => $updates[$version][1] ?? 0,
                'extensions' => $installed
                    ? array_map(fn (string $name): array => ['name' => $name, 'installed' => $version === '8.3' && $name === 'memcached'], $extensions)
                    : [],
            ];
        }

        return [
            'php' => $php,
            'command_line' => '8.4',
            'ioncube' => ['enabled' => false, 'versions' => [], 'missing' => [], 'loader' => ''],
            'software' => [
                ['name' => 'MariaDB', 'version' => '10.11.14'],
                ['name' => 'PowerDNS', 'version' => '4.8.3'],
                ['name' => 'Node.js', 'version' => '22.21.1'],
                ['name' => 'Composer', 'version' => '2.11.4'],
                ['name' => 'phpMyAdmin', 'version' => '5.2.3'],
                ['name' => 'Roundcube', 'version' => '1.7.6'],
            ],
            'simulated' => true,
        ];
    }

    /**
     * A WordPress site as wordpress.info reports one: an update on offer for
     * the core, a plugin and the theme, and one admin. Only an install knows
     * the site's address; otherwise the panel works it out itself.
     *
     * @return array<string, mixed>
     */
    private function wordpressSite(string $url): array
    {
        return [
            'version' => '6.7.1',
            'site_url' => $url,
            'core_update' => '6.8.1',
            'plugins' => [
                ['name' => 'akismet', 'title' => 'Akismet Anti-spam', 'status' => 'inactive', 'version' => '5.3', 'update' => '5.4'],
                ['name' => 'hello', 'title' => 'Hello Dolly', 'status' => 'inactive', 'version' => '1.7.2', 'update' => ''],
            ],
            'themes' => [
                ['name' => 'twentytwentyfive', 'title' => 'Twenty Twenty-Five', 'status' => 'active', 'version' => '1.0', 'update' => '1.1'],
            ],
            'admins' => [['id' => 1, 'login' => 'owner', 'email' => 'owner@example.com']],
            'maintenance' => false,
            'simulated' => true,
        ];
    }

    /**
     * A mail queue as the agent reports it: one message held back by the
     * daily send limit and one waiting for a server that does not answer.
     *
     * @return array<string, mixed>
     */
    private function mailQueue(): array
    {
        return [
            'total' => 2,
            'messages' => [
                [
                    'queue' => 'deferred',
                    'id' => '4C2E520ABA',
                    'arrived_at' => now()->subMinutes(42)->getTimestamp(),
                    'size' => 1830,
                    'sender' => 'news@example.com',
                    'recipients' => [['address' => 'someone@example.org', 'reason' => 'connect to mx.example.org[192.0.2.1]:25: Connection timed out']],
                ],
                [
                    'queue' => 'maildrop',
                    'id' => 'D659820AD2',
                    'arrived_at' => now()->subHours(3)->getTimestamp(),
                    'size' => 229,
                    'sender' => 'info@example.com',
                    'recipients' => [['address' => 'other@example.net']],
                ],
            ],
            'simulated' => true,
        ];
    }

    /**
     * What became of a few emails of example.com, once.
     *
     * @param  array<string, mixed>  $params
     * @return array<string, mixed>
     */
    private function mailTrace(array $params): array
    {
        $cursor = 's=00000000000000000000000000000001;i=1;b=00000000000000000000000000000001;m=1;t=1;x=1';
        $at = now()->subMinutes(20)->getTimestamp();
        $delivery = fn (string $recipient, string $status, string $code, string $relay, string $answer): array => [
            'recipient' => $recipient, 'original' => '', 'status' => $status, 'code' => $code, 'relay' => $relay,
            'answer' => $answer, 'folder' => '', 'discarded' => false, 'at' => $at, 'attempts' => 1,
        ];
        $message = fn (string $id, array $delivery): array => [
            'queue_id' => $id, 'at' => $at, 'started' => true, 'finished' => true, 'expired' => false, 'deleted' => false,
            'client' => 'unknown[203.0.113.7]', 'login' => 'info@example.com', 'user' => '',
            'message_id' => "<{$id}@example.com>", 'sender' => 'info@example.com', 'size' => 4096, 'deliveries' => [$delivery],
        ];

        return [
            'messages' => ($params['cursor'] ?? '') === $cursor ? [] : [
                $message('4C2E520ABA', $delivery('someone@example.org', 'sent', '2.0.0', 'mx.example.org[192.0.2.1]:25', '250 2.0.0 OK')),
                $message('4C2E520ABB', $delivery('nobody@example.org', 'bounced', '5.1.1', 'mx.example.org[192.0.2.1]:25', 'host mx.example.org[192.0.2.1] said: 550 5.1.1 User unknown (in reply to RCPT TO command)')),
            ],
            'cursor' => $cursor,
            'complete' => true,
            'simulated' => true,
        ];
    }

    /**
     * The services of a healthy server, one of them stopped, with an event
     * of the watchdog.
     *
     * @return array<string, mixed>
     */
    private function serviceReport(): array
    {
        $services = [
            ['nginx.service', 'Nginx', false, true],
            ['apache2.service', 'Apache', true, true],
            ['php8.4-fpm.service', 'PHP-FPM (panel & phpMyAdmin)', false, true],
            ['mariadb.service', 'MariaDB', false, true],
            ['postfix.service', 'Postfix', true, true],
            ['opendkim.service', 'OpenDKIM', true, true],
            ['rayxo-srs.service', 'SRS (forwarded email)', true, true],
            ['pure-ftpd-mysql.service', 'Pure-FTPd', true, true],
            ['cron.service', 'Cron', true, true],
            ['rayxo-queue.service', 'Panel queue worker', false, true],
            ['rayxo-backup-queue.service', 'Backup worker', false, true],
            ['rayxod.service', 'RAYXO agent (rayxod)', false, false],
        ];

        return [
            'services' => array_map(fn (array $service): array => [
                'unit' => $service[0],
                'label' => $service[1],
                'can_stop' => $service[2],
                'can_control' => $service[3],
                'active' => $service[0] === 'opendkim.service' ? 'inactive' : 'active',
                'sub' => $service[0] === 'opendkim.service' ? 'dead' : 'running',
                'enabled' => $service[0] !== 'opendkim.service',
                'since' => now()->subDays(3)->getTimestamp(),
                'memory' => 20_000_000 + crc32($service[0]) % 200_000_000,
                'main_pid' => 1000 + crc32($service[0]) % 30_000,
            ], $services),
            'pools' => ['total' => 3, 'running' => 3, 'failed' => []],
            'events' => [[
                'time' => now()->subHours(5)->toRfc3339String(),
                'unit' => 'pure-ftpd-mysql.service',
                'label' => 'Pure-FTPd',
                'outcome' => 'restarted',
                'message' => 'was not running; started again',
            ]],
            'simulated' => true,
        ];
    }

    /**
     * fail2ban's jails and bans like a quiet server with one SSH offender,
     * for local development on macOS.
     *
     * @return array<string, mixed>
     */
    private function bruteForceReport(): array
    {
        return [
            'jails' => [
                ['name' => 'sshd', 'currently_failed' => 1, 'total_failed' => 14, 'currently_banned' => 1, 'total_banned' => 3, 'banned_ips' => ['203.0.113.7']],
                ['name' => 'dovecot', 'currently_failed' => 0, 'total_failed' => 2, 'currently_banned' => 0, 'total_banned' => 0, 'banned_ips' => []],
                ['name' => 'postfix-sasl', 'currently_failed' => 0, 'total_failed' => 0, 'currently_banned' => 0, 'total_banned' => 0, 'banned_ips' => []],
                ['name' => 'pure-ftpd', 'currently_failed' => 0, 'total_failed' => 0, 'currently_banned' => 0, 'total_banned' => 0, 'banned_ips' => []],
                ['name' => 'rayxo-panel', 'currently_failed' => 0, 'total_failed' => 5, 'currently_banned' => 0, 'total_banned' => 1, 'banned_ips' => []],
            ],
            'whitelist' => ['198.51.100.4'],
            'simulated' => true,
        ];
    }

    /**
     * The firewall's state for local development: off by default, or a pending
     * trial right after an enabling apply.
     *
     * @param  array<string, mixed>|null  $config
     * @return array<string, mixed>
     */
    private function firewallReport(?array $config): array
    {
        $pending = null;
        if ($config !== null && ($config['enabled'] ?? false) === true) {
            $pending = [
                'config' => [
                    'enabled' => true,
                    'tcp_ports' => array_values(array_map('intval', $config['tcp_ports'] ?? [])),
                    'udp_ports' => array_values(array_map('intval', $config['udp_ports'] ?? [])),
                    'allow_ips' => array_values($config['allow_ips'] ?? []),
                    'deny_ips' => array_values($config['deny_ips'] ?? []),
                ],
                'expires_at' => now()->addMinutes(5)->startOfSecond()->toIso8601ZuluString(),
            ];
        }

        return [
            'active' => ['enabled' => false, 'tcp_ports' => [], 'udp_ports' => [], 'allow_ips' => [], 'deny_ips' => []],
            'pending' => $pending,
            'always_open_tcp' => [21, 22, 25, 53, 80, 110, 143, 443, 465, 587, 993, 995, 2222],
            'always_open_udp' => [53],
            'ftp_passive' => '35000-35999',
            'simulated' => true,
        ];
    }

    /**
     * A home like the agent creates one: the account's websites under
     * domains/, each with a public_html holding a few files.
     *
     * @return array<string, mixed>
     */
    private function fileListing(string $username, string $path): array
    {
        $domains = Domain::query()
            ->whereHas('account', fn ($query) => $query->where('username', $username))
            ->orderBy('name')
            ->pluck('name')
            ->all();

        $segments = $path === '' ? [] : explode('/', $path);

        $entries = match (true) {
            $segments === [] => [
                $this->fileEntry('domains', 'directory'),
                $this->fileEntry('tmp', 'directory'),
                $this->fileEntry('.bash_logout', 'file', 220),
            ],
            $segments === ['domains'] => array_map(fn (string $domain): array => $this->fileEntry($domain, 'directory'), $domains),
            count($segments) === 2 && $segments[0] === 'domains' => [
                $this->fileEntry('public_html', 'directory'),
                [...$this->fileEntry('private_html', 'link'), 'target' => 'public_html', 'target_type' => 'directory'],
            ],
            count($segments) === 3 && $segments[2] === 'public_html' => [
                $this->fileEntry('images', 'directory'),
                $this->fileEntry('.htaccess', 'file', 120),
                $this->fileEntry('index.html', 'file', 629),
                $this->fileEntry('index.php', 'file', 33),
                $this->fileEntry('logo.png', 'file', 18_342),
            ],
            default => [],
        };

        return ['path' => $path, 'entries' => $entries, 'truncated' => false, 'simulated' => true];
    }

    /**
     * Names of the sample home that contain the query.
     *
     * @return array<string, mixed>
     */
    private function searchHits(string $path, string $query): array
    {
        $names = ['index.html', 'index.php', '.htaccess', 'logo.png', 'images'];
        $base = $path === '' ? 'domains/example.test/public_html' : $path;
        $hits = [];

        foreach ($names as $name) {
            if (str_contains(strtolower($name), strtolower($query))) {
                $hits[] = ['path' => $base.'/'.$name, 'type' => $name === 'images' ? 'directory' : 'file', 'size' => 629, 'modified' => now()->getTimestamp()];
            }
        }

        return ['path' => $path, 'query' => $query, 'hits' => $hits, 'truncated' => false, 'simulated' => true];
    }

    /**
     * @return array<string, mixed>
     */
    private function fileEntry(string $name, string $type, int $size = 0): array
    {
        return [
            'name' => $name,
            'type' => $type,
            'size' => $size,
            'mode' => $type === 'directory' ? '0755' : '0644',
            'modified' => now()->subDays(crc32($name) % 30)->getTimestamp(),
        ];
    }

    /**
     * Write a stand-in for the file where the panel expects the download.
     *
     * @return array<string, mixed>
     */
    private function simulatedDownload(string $transfer, string $path): array
    {
        $dir = FileManagerService::transferDir();

        if (! is_dir($dir)) {
            mkdir($dir, 0700, true);
        }

        $content = "Simulated content of {$path}\n";
        file_put_contents($dir.'/'.$transfer.'.download', $content);

        return [...$this->fileEntry(basename($path), 'file', strlen($content)), 'simulated' => true];
    }

    /**
     * The calls made so far, oldest first.
     *
     * @return list<array{method: string, params: array<string, mixed>}>
     */
    public function calls(): array
    {
        return $this->calls;
    }

    /**
     * @return array<string, mixed>
     */
    private function systemInfo(): array
    {
        return [
            'hostname' => 'server.rayxo.test',
            'os' => ['name' => 'Ubuntu', 'version' => '24.04 LTS', 'kernel' => '6.8.0-generic'],
            'cpu' => ['model' => 'Simulated vCPU', 'cores' => 4],
            'load' => [0.42, 0.37, 0.31],
            'memory' => ['total_mb' => 8192, 'used_mb' => 3172],
            'disk' => ['mount' => '/', 'total_gb' => 160, 'used_gb' => 48],
            'uptime_seconds' => 1_036_800,
            'agent_version' => 'dev',
            'software' => [
                ['name' => 'Nginx', 'version' => '1.24.0'],
                ['name' => 'Apache', 'version' => '2.4.58'],
                ['name' => 'MariaDB', 'version' => '10.11.13'],
                ['name' => 'Postfix', 'version' => '3.8.6'],
                ['name' => 'Dovecot', 'version' => '2.3.21'],
                ['name' => 'PHP 8.4', 'version' => '8.4.14'],
            ],
            'simulated' => true,
        ];
    }

    /**
     * The ids and home of the account an FTP folder was prepared for.
     *
     * @return array<string, mixed>
     */
    private function ftpFolder(string $username): array
    {
        $uid = User::query()->where('username', $username)->value('uid') ?? 2000;

        return ['uid' => $uid, 'gid' => $uid, 'home' => '/home/'.$username, 'simulated' => true];
    }

    /**
     * The size of every database the panel knows, derived from its name so
     * the numbers do not jump around between reports.
     *
     * @return array<string, mixed>
     */
    private function databaseReport(): array
    {
        $databases = Database::query()
            ->where('status', '!=', DatabaseStatus::Pending)
            ->orderBy('name')
            ->pluck('name')
            ->map(fn (string $name): array => ['name' => $name, 'size_bytes' => 16_384 + crc32($name) % 50_000_000])
            ->all();

        return ['databases' => $databases, 'simulated' => true];
    }

    /**
     * @return array<string, mixed>
     */
    private function postgresReport(): array
    {
        $databases = PostgresDatabase::query()
            ->where('status', '!=', DatabaseStatus::Pending)
            ->orderBy('name')
            ->pluck('name')
            ->map(fn (string $name): array => ['name' => $name, 'size_bytes' => 16_384 + crc32($name) % 50_000_000])
            ->all();

        return ['databases' => $databases, 'simulated' => true];
    }

    /**
     * The manifest and settings of a backup of the account, as if it had
     * just been made with everything in it.
     *
     * @return array<string, mixed>
     */
    private function backupMeta(string $username): array
    {
        $databases = Database::query()
            ->whereHas('account', fn ($query) => $query->where('username', $username))
            ->orderBy('name')
            ->pluck('name')
            ->all();

        $postgresDatabases = PostgresDatabase::query()
            ->whereHas('account', fn ($query) => $query->where('username', $username))
            ->orderBy('name')
            ->pluck('name')
            ->all();

        return [
            'manifest' => (string) json_encode(['format' => 1, 'username' => $username, 'created_at' => now()->toIso8601String(), 'files' => true, 'email' => true, 'databases' => $databases, 'postgres_databases' => $postgresDatabases]),
            'settings' => (string) json_encode(['format' => 1, 'mailboxes' => [], 'database_users' => []]),
            'simulated' => true,
        ];
    }

    /**
     * The CPU time and memory of every active or suspended account: each
     * uses its own steady share of a CPU (0.2 to 2 percent) in one cgroup,
     * and holds from 32 MB to a few hundred, a little more as the day goes on.
     *
     * @return array<string, mixed>
     */
    private function resourceReport(): array
    {
        $accounts = User::query()
            ->where('role', Role::User)
            ->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended])
            ->orderBy('id')
            ->pluck('username')
            ->map(function (string $username): array {
                $seed = crc32($username);

                return [
                    'username' => $username,
                    'memory_bytes' => (32 + $seed % 200 + now()->hour) * 1_048_576,
                    'cpu' => [['id' => $seed, 'usec' => now()->getTimestamp() * (2_000 + $seed % 18_000)]],
                ];
            });

        return ['accounts' => $accounts->values()->all(), 'simulated' => true];
    }

    /**
     * Disk usage of every hosting account on the server: a steady share of
     * its package's limits, derived from its username so the numbers do
     * not jump around between reports.
     *
     * @return array<string, mixed>
     */
    private function quotaReport(): array
    {
        $accounts = User::query()
            ->with('package')
            ->where('role', Role::User)
            ->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended])
            ->orderBy('id')
            ->get()
            ->map(function (User $account): array {
                $diskLimitKb = ($account->package->disk_mb ?? 0) * 1024;
                $inodeLimit = $account->package->inodes ?? 0;
                $seed = crc32($account->username);
                $diskKb = $diskLimitKb > 0
                    ? intdiv($diskLimitKb * (5 + $seed % 90), 100)
                    : 20_480 + $seed % 2_000_000;
                $inodes = 150 + intdiv($diskKb, 64);

                return [
                    'username' => $account->username,
                    'uid' => $account->uid ?? 1000 + $account->id,
                    'disk_kb' => $diskKb,
                    'inodes' => $inodeLimit > 0 ? min($inodes, $inodeLimit) : $inodes,
                    'disk_limit_kb' => $diskLimitKb,
                    'inode_limit' => $inodeLimit,
                ];
            });

        return [
            'enabled' => true,
            'filesystem' => '/',
            'accounts' => $accounts->values()->all(),
            'simulated' => true,
        ];
    }

    /**
     * A server on Jakarta time whose panel serves its hostname's Let's
     * Encrypt certificate.
     *
     * @return array<string, mixed>
     */
    private function serverSettings(): array
    {
        return [
            'hostname' => 'server1.example.test',
            'version' => 'dev',
            'timezone' => 'Asia/Jakarta',
            'certificate' => [
                'hostname' => 'server1.example.test',
                'names' => ['server1.example.test'],
                'issuer' => "Let's Encrypt",
                'expires_at' => now()->addDays(64)->startOfSecond()->toIso8601ZuluString(),
                'lets_encrypt' => true,
            ],
            'reconfigure' => null,
            'update' => null,
            'panel_port' => 2222,
            'port_trial' => null,
            'simulated' => true,
        ];
    }

    /**
     * A Let's Encrypt certificate for the domain and its www name, valid
     * for 90 days.
     *
     * @return array<string, mixed>
     */
    private function issuedCertificate(string $domain): array
    {
        return [
            'names' => [$domain, 'www.'.$domain],
            'expires_at' => now()->addDays(90)->toRfc3339String(),
            'simulated' => true,
        ];
    }
}
