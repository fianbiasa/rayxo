<?php

namespace App\Console\Commands;

use App\Agent\AgentException;
use App\Services\MailTraceService;
use Illuminate\Console\Command;

/**
 * Reads what became of email since the last time from the mail server's
 * log, for the Email Delivery pages, and forgets what is too old. The
 * scheduler runs it every minute.
 */
class CollectMailTraceCommand extends Command
{
    /**
     * @var string
     */
    protected $signature = 'rayxo:collect-mail-trace';

    /**
     * @var string
     */
    protected $description = 'Read what became of email from the log of the mail server';

    public function handle(MailTraceService $trace): int
    {
        try {
            $messages = $trace->collect();
        } catch (AgentException $exception) {
            report($exception);

            $this->components->error('The server agent could not read the log of the mail server: '.$exception->getMessage());

            return self::FAILURE;
        }

        $trace->prune();

        $this->components->info("Emails read from the log: {$messages}.");

        return self::SUCCESS;
    }
}
