<?php

namespace App\Console\Commands;

use App\Models\Setting;
use App\Services\NotificationService;
use App\Services\ServerSettingsService;
use App\Support\NotificationEvents;
use Illuminate\Console\Command;
use Throwable;

/**
 * Alert administrators when ClamAV quarantines a new infected file, or when the
 * scheduled scan stopped with an error on its retry too. Files that were
 * already reported are not alerted again, and restoring or deleting a file does
 * not raise a new alert; a failed scan is reported once.
 */
class CheckVirusCommand extends Command
{
    protected $signature = 'rayxo:check-virus';

    protected $description = 'Alert administrators when ClamAV quarantines a new infected file or the scheduled scan fails.';

    /** The quarantine ids administrators have already been told about. */
    public const KNOWN = 'notifications.virus_known_ids';

    public function handle(ServerSettingsService $settings, NotificationService $notifications): int
    {
        // Only meaningful while ClamAV is on; forget the state otherwise.
        if (! $settings->clamav()['enabled']) {
            Setting::query()->where('key', self::KNOWN)->delete();

            return self::SUCCESS;
        }

        try {
            $entries = $settings->quarantineList();
        } catch (Throwable) {
            // The agent is unreachable or busy; try again on the next run.
            return self::SUCCESS;
        }

        $currentIds = array_map(fn (array $entry): string => $entry['id'], $entries);

        $row = Setting::query()->firstWhere('key', self::KNOWN);
        $known = is_array($row?->value) ? $row->value : [];

        // What an administrator moved there from the malware check is no news.
        $moved = array_column(array_filter($entries, fn (array $entry): bool => $entry['source'] === 'malware-check'), 'id');
        $newIds = array_values(array_diff($currentIds, $known, $moved));

        if ($newIds !== []) {
            $count = count($newIds);

            $notifications->toAdmins(
                NotificationEvents::VIRUS_FOUND,
                fn (): array => [
                    __('ClamAV quarantined an infected file'),
                    __(':count file(s) were found infected and moved to quarantine. Review them on the Antivirus page.', ['count' => $count]),
                ],
                'virus:'.md5(implode("\n", $newIds)),
            );
        }

        Setting::query()->updateOrCreate(['key' => self::KNOWN], ['value' => $currentIds]);

        if ($settings->clamav()['scheduled']) {
            $this->reportFailedScan($settings, $notifications);
        }

        return self::SUCCESS;
    }

    /**
     * Tell administrators about a scheduled scan that stopped with an error on
     * its retry too, once per run. A run that waits for its retry is not
     * reported yet: the retry often finishes.
     */
    private function reportFailedScan(ServerSettingsService $settings, NotificationService $notifications): void
    {
        $scan = $settings->clamavStatus()['scan'];

        if ($scan['state'] !== 'failed' || $scan['finished_at'] === 0) {
            return;
        }

        $notifications->toAdmins(
            NotificationEvents::VIRUS_FOUND,
            fn (): array => [
                __('The scheduled virus scan failed'),
                $scan['error'] === ''
                    ? __('The scheduled scan of /home stopped with an error, also on its second try. Files it did not reach are scanned on the next nightly run; see the Antivirus page.')
                    : __('The scheduled scan of /home stopped with an error, also on its second try: :error. Files it did not reach are scanned on the next nightly run; see the Antivirus page.', ['error' => $scan['error']]),
            ],
            'virus-scan:'.$scan['finished_at'],
            48,
        );
    }
}
