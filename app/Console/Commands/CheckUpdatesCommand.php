<?php

namespace App\Console\Commands;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\Setting;
use App\Services\NotificationService;
use App\Services\SoftwareService;
use App\Services\UpdateService;
use App\Support\NotificationEvents;
use App\Support\ServerMode;
use Illuminate\Console\Command;

/**
 * Tells administrators when a newer RAYXO release is out on the chosen update
 * channel, so they can update from Server Settings, and when an installed PHP
 * version has a newer release, for the Software page. The scheduler runs it
 * daily; each new version is announced once.
 */
class CheckUpdatesCommand extends Command
{
    /**
     * @var string
     */
    protected $signature = 'rayxo:check-updates';

    /**
     * @var string
     */
    protected $description = 'Notify administrators when a newer RAYXO or PHP release is available';

    public function handle(AgentClient $agent, NotificationService $notifications, UpdateService $updates, SoftwareService $software): int
    {
        try {
            $this->announcePanel((string) ($agent->call('system.info', [], 30)['agent_version'] ?? ''), $notifications, $updates);

            // A DNS server runs no websites and has no Software page.
            if (! ServerMode::isDnsServer()) {
                $this->announcePhp($software->newPhpReleases(), $notifications);
            }
        } catch (AgentException $exception) {
            report($exception);
            $this->components->error('The server agent did not answer: '.$exception->getMessage());
        }

        return self::SUCCESS;
    }

    private function announcePanel(string $installed, NotificationService $notifications, UpdateService $updates): void
    {
        $target = $installed === '' ? null : $updates->available($installed, $updates->channel());

        // Announce each version once, even though the check runs daily.
        if ($target === null || Setting::query()->where('key', UpdateService::LAST_NOTIFIED)->value('value') === $target['version']) {
            return;
        }

        $notifications->toAdmins(
            NotificationEvents::UPDATE_AVAILABLE,
            fn (): array => [
                __('RAYXO :version is available', ['version' => $target['version']]),
                __('You are on :installed. Update to :version from Server Settings in the panel.', [
                    'installed' => $installed,
                    'version' => $target['version'],
                ]),
            ],
            'update-available:'.$target['version'],
        );

        Setting::query()->updateOrCreate(['key' => UpdateService::LAST_NOTIFIED], ['value' => $target['version']]);
    }

    /**
     * One alert for all the PHP versions with a newer release, unless every
     * one of those releases was announced before.
     *
     * @param  array<string, array{from: string, to: string}>  $releases
     */
    private function announcePhp(array $releases, NotificationService $notifications): void
    {
        $newest = array_map(fn (array $release): string => $release['to'], $releases);
        $announced = (array) (Setting::query()->where('key', SoftwareService::ANNOUNCED)->value('value') ?? []);

        if (array_diff_assoc($newest, $announced) === []) {
            return;
        }

        $list = implode(', ', array_map(fn (array $release): string => 'PHP '.$release['from'].' → '.$release['to'], $releases));

        $notifications->toAdmins(
            NotificationEvents::UPDATE_AVAILABLE,
            fn (): array => [
                __('PHP update available'),
                __('Newer PHP releases can be installed from the Software page in the panel: :releases.', ['releases' => $list]),
            ],
            'php-update-available:'.implode(',', $newest),
        );

        Setting::query()->updateOrCreate(['key' => SoftwareService::ANNOUNCED], ['value' => [...$announced, ...$newest]]);
    }
}
