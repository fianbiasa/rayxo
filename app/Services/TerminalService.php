<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\User;
use Illuminate\Support\Facades\Log;
use Illuminate\Validation\ValidationException;

/**
 * The web terminal: the account's SSH shell in the panel. The panel only
 * asks the agent for a ticket; the browser then opens a WebSocket that nginx
 * passes to the agent, and shows the ticket there. A ticket opens one
 * terminal, within 30 seconds, from the panel's own address.
 */
class TerminalService
{
    /**
     * Where nginx takes the browser's WebSocket.
     */
    public const PATH = '/terminal/ws';

    /**
     * The agent's code for "as many terminals are open as may be".
     */
    private const AGENT_BUSY = -32004;

    public function __construct(
        private AgentClient $agent,
        private SshService $ssh,
        private AuditLogger $audit,
    ) {}

    /**
     * Get a ticket that opens one terminal of the account from the panel's
     * page at $origin, such as https://panel.example.com:2222.
     *
     * @throws ValidationException
     */
    public function open(User $account, string $origin, User $actor): string
    {
        if (! $this->ssh->isActive($account)) {
            throw ValidationException::withMessages(['terminal' => __('Turn on SSH first: the terminal is your SSH shell.')]);
        }

        try {
            $ticket = $this->agent->call('terminal.ticket', [
                'username' => $account->username,
                'origin' => $origin,
            ], 15)['ticket'] ?? null;
        } catch (AgentException $exception) {
            if ($exception->getCode() === self::AGENT_BUSY) {
                throw ValidationException::withMessages(['terminal' => __('Too many terminals are open. Close one, then try again.')]);
            }

            Log::warning('Could not open a web terminal', ['username' => $account->username, 'error' => $exception->getMessage()]);

            $ticket = null;
        }

        if (! is_string($ticket)) {
            throw ValidationException::withMessages(['terminal' => __('The terminal could not be opened. Try again in a moment.')]);
        }

        $this->audit->record('terminal.opened', $account, ['username' => $account->username], $actor);

        return $ticket;
    }
}
