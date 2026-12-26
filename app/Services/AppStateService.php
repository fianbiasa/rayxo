<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\Domain;

/**
 * Asks the agent how the Node.js or Python app of a domain is doing right
 * now. The status the panel keeps of an app only says how its last start
 * went: an app that stops later, or right after it was started, is only
 * known to the server.
 */
class AppStateService
{
    public const RUNNING = 'running';

    public const STARTING = 'starting';

    /** It stopped with an error and is started again, over and over. */
    public const RESTARTING = 'restarting';

    public const STOPPED = 'stopped';

    /** The agent could not say. */
    public const UNKNOWN = 'unknown';

    /** How long the page waits for the agent, in seconds. */
    private const TIMEOUT = 10;

    public function __construct(private AgentClient $agent) {}

    /**
     * How the domain's app is doing, with the line it printed that best says
     * why it stopped; null for a domain without an app that is on.
     *
     * @return array{state: string, message: string}|null
     */
    public function of(Domain $domain): ?array
    {
        $method = $this->method($domain);

        if ($method === null) {
            return null;
        }

        try {
            $answer = $this->agent->call($method, [
                'username' => $domain->account->username,
                'domain' => $domain->name,
            ], self::TIMEOUT);
        } catch (AgentException) {
            return ['state' => self::UNKNOWN, 'message' => ''];
        }

        $state = $answer['state'] ?? null;

        return [
            'state' => in_array($state, [self::RUNNING, self::STARTING, self::RESTARTING, self::STOPPED], true) ? $state : self::UNKNOWN,
            'message' => is_string($answer['message'] ?? null) ? $answer['message'] : '',
        ];
    }

    /**
     * Whether the domain has an app that is on.
     */
    public function has(Domain $domain): bool
    {
        return $this->method($domain) !== null;
    }

    private function method(Domain $domain): ?string
    {
        return match (true) {
            $domain->nodeApp?->enabled === true => 'nodeapp.status',
            $domain->pythonApp?->enabled === true => 'pyapp.status',
            default => null,
        };
    }
}
