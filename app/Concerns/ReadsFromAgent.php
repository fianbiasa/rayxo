<?php

namespace App\Concerns;

use App\Agent\AgentException;

/**
 * For pages that show what the agent reports, and say so when it does not
 * answer.
 */
trait ReadsFromAgent
{
    /**
     * What $ask returns, or null when the agent does not answer.
     *
     * @param  callable(): (array<string, mixed>|null)  $ask
     * @return array<string, mixed>|null
     */
    private function fromAgent(callable $ask): ?array
    {
        try {
            return $ask();
        } catch (AgentException $exception) {
            report($exception);

            return null;
        }
    }
}
