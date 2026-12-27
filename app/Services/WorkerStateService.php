<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\User;
use App\Models\Worker;

/**
 * Asks the agent how the background processes of an account are doing right
 * now, and what one of them printed. The status the panel keeps only says
 * whether the server has them as they are set.
 */
class WorkerStateService
{
    private const STATES = ['running', 'starting', 'restarting', 'stopping', 'stopped'];

    /** How long the page waits for the agent, in seconds. */
    private const TIMEOUT = 10;

    public function __construct(private AgentClient $agent) {}

    /**
     * How each process that is on is doing, by its id: the state of the copy
     * that does worst, how many copies run, and the line that best says why
     * one stopped. A process the agent said nothing of is unknown.
     *
     * @return array<int, array{state: string, running: int, message: string}>
     */
    public function of(User $account): array
    {
        $ids = $account->workers()->where('enabled', true)->orderBy('id')->pluck('id')->all();

        if ($ids === []) {
            return [];
        }

        $states = array_fill_keys($ids, ['state' => 'unknown', 'running' => 0, 'message' => '']);

        try {
            $answer = $this->agent->call('worker.status', ['username' => $account->username, 'ids' => $ids], self::TIMEOUT);
        } catch (AgentException) {
            return $states;
        }

        foreach (is_array($answer['workers'] ?? null) ? $answer['workers'] : [] as $worker) {
            $id = is_array($worker) ? ($worker['id'] ?? null) : null;

            if (! is_int($id) || ! isset($states[$id]) || ! in_array($worker['state'] ?? null, self::STATES, true)) {
                continue;
            }

            $states[$id] = [
                'state' => $worker['state'],
                'running' => (int) ($worker['running'] ?? 0),
                'message' => is_string($worker['message'] ?? null) ? $worker['message'] : '',
            ];
        }

        return $states;
    }

    /**
     * What the process printed last, oldest first, with when each copy
     * started and stopped; null when the agent could not say.
     *
     * @return list<array{time: string, copy: int, text: string, event: string|null, code: string|null}>|null
     */
    public function output(Worker $worker): ?array
    {
        try {
            $answer = $this->agent->call('worker.output', $worker->toIdParams(), self::TIMEOUT);
        } catch (AgentException) {
            return null;
        }

        $lines = [];

        foreach (is_array($answer['lines'] ?? null) ? $answer['lines'] : [] as $line) {
            if (! is_array($line)) {
                continue;
            }

            $lines[] = [
                'time' => (string) ($line['time'] ?? ''),
                'copy' => (int) ($line['copy'] ?? 1),
                'text' => (string) ($line['text'] ?? ''),
                'event' => is_string($line['event'] ?? null) && $line['event'] !== '' ? $line['event'] : null,
                'code' => is_string($line['code'] ?? null) && $line['code'] !== '' ? $line['code'] : null,
            ];
        }

        return $lines;
    }
}
