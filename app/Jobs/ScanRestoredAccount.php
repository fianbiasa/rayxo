<?php

namespace App\Jobs;

use App\Agent\AgentException;
use App\Models\User;
use App\Services\SecurityToolsService;
use App\Services\ServerBackupService;
use App\Services\ServerSettingsService;
use Illuminate\Contracts\Queue\ShouldBeUniqueUntilProcessing;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

/**
 * Look for malware and viruses in an account whose files were just imported or
 * restored, instead of the next night, as far as the administrator has the
 * nightly checks on. On the backups queue, as a scan can take many minutes.
 *
 * What they find is on the Antivirus page, and administrators are alerted as
 * after a nightly check. One that fails is only logged: the nightly ones look
 * at the same files.
 */
class ScanRestoredAccount implements ShouldBeUniqueUntilProcessing, ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public int $timeout = ServerSettingsService::SCAN_SECONDS + 300;

    public int $uniqueFor = 86400;

    public bool $deleteWhenMissingModels = true;

    public function __construct(public User $account)
    {
        $this->onQueue(ServerBackupService::QUEUE);
    }

    public function uniqueId(): int
    {
        return $this->account->id;
    }

    public function handle(SecurityToolsService $tools, ServerSettingsService $settings): void
    {
        try {
            $tools->checkChangedFiles();
        } catch (AgentException $exception) {
            report($exception);
        }

        try {
            $settings->scanRestored($this->account);
        } catch (AgentException $exception) {
            report($exception);
        }
    }
}
