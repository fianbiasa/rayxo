<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\User;
use Illuminate\Validation\ValidationException;

/**
 * The security tools an administrator can turn on next to fail2ban and
 * ClamAV: CrowdSec, the malware check with Maldet's signatures, and the
 * security audit by Lynis. The agent holds all of their settings; the first
 * and the last have to be installed, which it does in the background.
 */
class SecurityToolsService
{
    public const CROWDSEC = 'crowdsec';

    public const LYNIS = 'lynis';

    public function __construct(
        private AgentClient $agent,
        private AuditLogger $audit,
    ) {}

    /**
     * The latest installation of tool, under way or done, with the end of
     * its log; null when there was none.
     *
     * @return array<string, mixed>|null
     *
     * @throws AgentException
     */
    public function job(string $tool): ?array
    {
        $job = $this->agent->call('security.job')['job'] ?? null;

        return is_array($job) && ($job['tool'] ?? null) === $tool ? $job : null;
    }

    /**
     * Whether CrowdSec is on, and what it blocks.
     *
     * @return array{enabled: bool, running: bool, shared: int, blocked: list<array{address: string, scenario: string, until: string}>}
     *
     * @throws AgentException
     */
    public function crowdSec(): array
    {
        $status = $this->agent->call('crowdsec.status', [], 30);

        return [
            'enabled' => ($status['enabled'] ?? false) === true,
            'running' => ($status['running'] ?? false) === true,
            'shared' => (int) ($status['shared'] ?? -1),
            'blocked' => array_map(fn (array $block): array => [
                'address' => (string) ($block['address'] ?? ''),
                'scenario' => (string) ($block['scenario'] ?? ''),
                'until' => (string) ($block['until'] ?? ''),
            ], $this->lists($status['blocked'] ?? [])),
        ];
    }

    /**
     * Turn CrowdSec on, which installs it in the background, or off.
     *
     * @throws ValidationException
     */
    public function setCrowdSec(bool $enabled, User $actor): void
    {
        $enabled ? $this->start(self::CROWDSEC) : $this->change('crowdsec.disable', [], 60);

        $this->audit->record($enabled ? 'server.crowdsec_enabled' : 'server.crowdsec_disabled', null, [], $actor);
    }

    /**
     * Whether the weekly audit is on, and the last report; null before the
     * first one.
     *
     * @return array{enabled: bool, running: bool, report: array{score: int, tests: int, finished_at: int, warnings: list<array{test: string, text: string, details: list<string>}>, suggestions: list<array{test: string, text: string, details: list<string>}>}|null}
     *
     * @throws AgentException
     */
    public function audit(): array
    {
        $status = $this->agent->call('lynis.status', [], 30);
        $report = $status['report'] ?? null;

        return [
            'enabled' => ($status['enabled'] ?? false) === true,
            'running' => ($status['running'] ?? false) === true,
            'report' => is_array($report) ? [
                'score' => (int) ($report['score'] ?? 0),
                'tests' => (int) ($report['tests'] ?? 0),
                'finished_at' => (int) ($report['finished_at'] ?? 0),
                'warnings' => $this->auditFindings($report['warnings'] ?? []),
                'suggestions' => $this->auditFindings($report['suggestions'] ?? []),
            ] : null,
        ];
    }

    /**
     * Turn the weekly audit on, which installs Lynis in the background and
     * runs the first one, or off.
     *
     * @throws ValidationException
     */
    public function setAudit(bool $enabled, User $actor): void
    {
        $enabled ? $this->start(self::LYNIS) : $this->change('lynis.disable', [], 60);

        $this->audit->record($enabled ? 'server.security_audit_enabled' : 'server.security_audit_disabled', null, [], $actor);
    }

    /**
     * Start an audit in the background.
     *
     * @throws ValidationException
     */
    public function runAudit(User $actor): void
    {
        $this->change('lynis.run', [], 60);

        $this->audit->record('server.security_audit_started', null, [], $actor);
    }

    /**
     * Whether the malware check is on, how the last one went, and the files
     * that look like malware. There can be more of them than are listed.
     *
     * @return array{enabled: bool, signatures: string, signature_count: int, scan: array{state: string, started_at: int, finished_at: int, full: bool, files: int, error: string}, findings: list<array{id: string, path: string, owner: string, signature: string, size: int, found_at: string}>, total: int}
     *
     * @throws AgentException
     */
    public function malware(): array
    {
        $status = $this->agent->call('malware.status', [], 30);
        $scan = (array) ($status['scan'] ?? []);

        return [
            'enabled' => ($status['enabled'] ?? false) === true,
            'signatures' => (string) ($status['signatures'] ?? ''),
            'signature_count' => (int) ($status['signature_count'] ?? 0),
            'scan' => [
                'state' => (string) ($scan['state'] ?? 'never'),
                'started_at' => (int) ($scan['started_at'] ?? 0),
                'finished_at' => (int) ($scan['finished_at'] ?? 0),
                'full' => ($scan['full'] ?? false) === true,
                'files' => (int) ($scan['files'] ?? 0),
                'error' => (string) ($scan['error'] ?? ''),
            ],
            'findings' => array_map(fn (array $finding): array => [
                'id' => (string) ($finding['id'] ?? ''),
                'path' => (string) ($finding['path'] ?? ''),
                'owner' => (string) ($finding['owner'] ?? ''),
                'signature' => (string) ($finding['signature'] ?? ''),
                'size' => (int) ($finding['size'] ?? 0),
                'found_at' => (string) ($finding['found_at'] ?? ''),
            ], $this->lists($status['findings'] ?? [])),
            'total' => (int) ($status['total'] ?? 0),
        ];
    }

    /**
     * Turn the nightly malware check on, which fetches the signatures and
     * checks every website once, or off.
     *
     * @throws ValidationException
     */
    public function setMalwareCheck(bool $enabled, User $actor): void
    {
        $this->change($enabled ? 'malware.enable' : 'malware.disable', [], $enabled ? 660 : 60);

        $this->audit->record($enabled ? 'server.malware_check_enabled' : 'server.malware_check_disabled', null, [], $actor);
    }

    /**
     * Check every website in the background.
     *
     * @throws ValidationException
     */
    public function runMalwareCheck(User $actor): void
    {
        $this->change('malware.scan', [], 60);

        $this->audit->record('server.malware_check_started', null, [], $actor);
    }

    /**
     * Check the files that are new or changed since the last check in the
     * background, such as those of an account that was just restored. The
     * agent does nothing while the nightly check is off.
     *
     * @throws AgentException
     */
    public function checkChangedFiles(): void
    {
        $this->agent->call('malware.scan', ['changed' => true], 60);
    }

    /**
     * Move a file the malware check found to the quarantine of ClamAV.
     *
     * @throws ValidationException
     */
    public function quarantineFinding(string $id, User $actor): void
    {
        $this->change('malware.quarantine', ['id' => $id], 120);

        $this->audit->record('server.malware_quarantined', null, ['id' => $id], $actor);
    }

    /**
     * Mark the content of a file as safe: it is not reported again, in any
     * account.
     *
     * @throws ValidationException
     */
    public function ignoreFinding(string $id, User $actor): void
    {
        $this->change('malware.ignore', ['id' => $id], 60);

        $this->audit->record('server.malware_marked_safe', null, ['id' => $id], $actor);
    }

    /**
     * @throws ValidationException
     */
    private function start(string $tool): void
    {
        $this->change('security.start', ['tool' => $tool], 60);
    }

    /**
     * @param  array<string, mixed>  $params
     *
     * @throws ValidationException
     */
    private function change(string $method, array $params, int $timeout): void
    {
        try {
            $this->agent->call($method, $params, $timeout);
        } catch (AgentException $exception) {
            throw ValidationException::withMessages(['security' => match ($exception->reason) {
                AgentException::BUSY => SoftwareService::busyMessage(),
                'not_found' => __('The file is no longer there, so there is nothing to do.'),
                'changed' => __('The file has changed since it was found, so it was left alone. Run the check again to look at its new content.'),
                default => __('The change could not be made: :message', ['message' => $exception->getMessage()]),
            }]);
        }
    }

    /**
     * @return list<array{test: string, text: string, details: list<string>}>
     */
    private function auditFindings(mixed $findings): array
    {
        return array_map(fn (array $finding): array => [
            'test' => (string) ($finding['test'] ?? ''),
            'text' => (string) ($finding['text'] ?? ''),
            'details' => array_values(array_filter((array) ($finding['details'] ?? []), is_string(...))),
        ], $this->lists($findings));
    }

    /**
     * The arrays in a list the agent sent.
     *
     * @return list<array<string, mixed>>
     */
    private function lists(mixed $items): array
    {
        return array_values(array_filter((array) $items, is_array(...)));
    }
}
