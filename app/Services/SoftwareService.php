<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\CronJob;
use App\Models\Domain;
use App\Models\GitRepository;
use App\Models\User;
use Illuminate\Support\Collection;
use Illuminate\Validation\ValidationException;

/**
 * The software websites run on: the PHP versions with their extensions, the
 * ionCube Loader, and the versions of everything else. The agent installs
 * and removes PHP with apt in the background, one change at a time and
 * never next to a panel update; the Software page follows it.
 */
class SoftwareService
{
    /** The PHP releases the administrators were already told about. */
    public const ANNOUNCED = 'notifications.php_updates_notified';

    /**
     * The last day php.net fixes security holes in each version. Older
     * versions get none any more; newer ones are not listed yet.
     */
    private const SECURITY_FIXES_UNTIL = [
        '8.1' => '2025-12-31',
        '8.2' => '2026-12-31',
        '8.3' => '2027-12-31',
        '8.4' => '2028-12-31',
        '8.5' => '2029-12-31',
    ];

    public function __construct(
        private AgentClient $agent,
        private AuditLogger $audit,
        private PhpVersionService $phpVersions,
        private UpdateService $updates,
    ) {}

    /**
     * Every PHP version the server has or can get, with what uses it, the
     * ionCube Loader and the other software. Looking the packages up takes
     * the agent a second or two.
     *
     * @return array{php: list<array<string, mixed>>, command_line: string, ioncube: array{enabled: bool, versions: list<string>, missing: list<string>, loader: string|null}, software: list<array{name: string, version: string}>}
     *
     * @throws AgentException
     */
    public function overview(): array
    {
        $server = $this->agent->call('software.status', [], 60);
        $websites = Domain::query()->toBase()->selectRaw('php_version, count(*) as total')->groupBy('php_version')->pluck('total', 'php_version');
        $commands = $this->commandsNamingAVersion();

        $versions = [];

        foreach ((array) ($server['php'] ?? []) as $php) {
            if (! is_array($php) || ! is_string($php['version'] ?? null)) {
                continue;
            }

            $version = $php['version'];

            $versions[] = [
                'version' => $version,
                'release' => (string) ($php['release'] ?? ''),
                'installed' => ($php['installed'] ?? false) === true,
                'update_release' => (string) ($php['update_release'] ?? ''),
                'update_packages' => (int) ($php['update_packages'] ?? 0),
                'panel' => ($php['panel'] ?? false) === true,
                'default' => $version === $this->phpVersions->default(),
                'outdated' => $this->outdated($version),
                'websites' => (int) ($websites[$version] ?? 0),
                'commands' => $commands->filter(fn (string $command): bool => $this->names($command, $version))->count(),
                'extensions' => array_values(array_filter((array) ($php['extensions'] ?? []), is_array(...))),
            ];
        }

        /** @var list<array{name: string, version: string}> $software */
        $software = array_values(array_filter((array) ($server['software'] ?? []), is_array(...)));

        return [
            'php' => $versions,
            'command_line' => (string) ($server['command_line'] ?? ''),
            'ioncube' => $this->ionCubeState((array) ($server['ioncube'] ?? [])),
            'software' => $software,
        ];
    }

    /**
     * The installed PHP versions the package repository has a newer release
     * of. A newer build of the same release is left to the Software page.
     *
     * @return array<string, array{from: string, to: string}>
     *
     * @throws AgentException
     */
    public function newPhpReleases(): array
    {
        $releases = [];

        foreach ($this->overview()['php'] as $php) {
            if ($php['update_release'] !== '' && $php['update_release'] !== $php['release']) {
                $releases[$php['version']] = ['from' => $php['release'], 'to' => $php['update_release']];
            }
        }

        return $releases;
    }

    /**
     * The change under way or the last one, with the end of its log; null
     * when there was none. Once it is done, websites can use the versions
     * the server has now.
     *
     * @return array<string, mixed>|null
     *
     * @throws AgentException
     */
    public function job(): ?array
    {
        $job = $this->agent->call('software.job')['job'] ?? null;

        if (! is_array($job)) {
            return null;
        }

        if (($job['running'] ?? false) !== true) {
            $this->phpVersions->changed();
        }

        return $job;
    }

    /**
     * Install a PHP version of the package repository, with the extensions
     * every version has.
     *
     * @throws ValidationException
     */
    public function install(string $version, User $actor): void
    {
        $this->start('php_install', $version);

        $this->audit->record('server.php_install_started', null, ['version' => $version], $actor);
    }

    /**
     * Bring a PHP version, or every installed one, up to what the package
     * repository has now. Its websites run on, and get the new PHP once the
     * agent has seen it start.
     *
     * @throws ValidationException
     */
    public function update(?string $version, User $actor): void
    {
        $this->start('php_update', $version ?? '');

        $this->audit->record('server.php_update_started', null, ['version' => $version ?? 'all'], $actor);
    }

    /**
     * Have the agent ask the package repository what is new. The server does
     * so once a day by itself.
     *
     * @throws ValidationException
     */
    public function checkForUpdates(): void
    {
        $this->start('php_check', '');
    }

    /**
     * Remove a PHP version no website uses. A backup, restore or import
     * under way could still bring one that does, so it waits for those.
     *
     * @throws ValidationException
     */
    public function remove(string $version, User $actor): void
    {
        if ($version === $this->phpVersions->default()) {
            throw ValidationException::withMessages(['version' => __('PHP :version is the version new websites get, so it stays.', ['version' => $version])]);
        }

        if ($this->updates->busy()) {
            throw ValidationException::withMessages(['version' => __('A backup or task is running. Wait for it to finish before removing a PHP version.')]);
        }

        $websites = Domain::query()->where('php_version', $version)->orderBy('name')->limit(6)->pluck('name');

        if ($websites->isNotEmpty()) {
            throw ValidationException::withMessages(['version' => __('These websites still use PHP :version: :names. Choose another PHP version for them first.', [
                'version' => $version,
                'names' => $websites->take(5)->implode(', ').($websites->count() > 5 ? ', …' : ''),
            ])]);
        }

        $this->start('php_remove', $version);

        $this->audit->record('server.php_remove_started', null, ['version' => $version], $actor);
    }

    /**
     * Give a PHP version exactly these extra extensions: the agent installs
     * those it lacks and removes the others it offers.
     *
     * @param  list<string>  $extensions
     *
     * @throws ValidationException
     */
    public function setExtensions(string $version, array $extensions, User $actor): void
    {
        $this->start('php_extensions', $version, $extensions);

        $this->audit->record('server.php_extensions_started', null, ['version' => $version, 'extensions' => $extensions], $actor);
    }

    /**
     * Turn the ionCube Loader on, which the agent downloads from ionCube
     * and installs only from the archive this RAYXO version trusts, or off,
     * for every PHP version of the server.
     *
     * @return array{enabled: bool, versions: list<string>, missing: list<string>, loader: string|null}
     *
     * @throws ValidationException
     */
    public function setIonCube(bool $enabled, User $actor): array
    {
        try {
            $state = $this->ionCubeState($this->agent->call('php.ioncube', ['enabled' => $enabled], 900));
        } catch (AgentException $exception) {
            throw ValidationException::withMessages(['enabled' => match ($exception->reason) {
                'checksum' => __('The ionCube Loader was not installed: the download from ionCube does not match the checksum this RAYXO version expects, so nothing was changed. Try again later, or update RAYXO if it keeps happening.'),
                'unavailable' => __('ionCube no longer offers the ionCube Loader this RAYXO version installs, so nothing was changed. Update RAYXO to install a newer one.'),
                AgentException::BUSY => self::busyMessage(),
                default => __('The ionCube Loader could not be changed: :message', ['message' => $exception->getMessage()]),
            }]);
        }

        $this->audit->record('server.ioncube_changed', null, ['enabled' => $state['enabled'], 'versions' => $state['versions'], 'loader' => $state['loader']], $actor);

        return $state;
    }

    /**
     * Why the agent refuses a change of the server while another one runs.
     */
    public static function busyMessage(): string
    {
        return __('Another change of the server is running: a panel update, a new hostname or port, or a change of its software. Try again when it is done.');
    }

    /**
     * @param  list<string>  $extensions
     *
     * @throws ValidationException
     */
    private function start(string $operation, string $version, array $extensions = []): void
    {
        $leaving = $operation === 'php_remove' ? $version : null;
        $before = $this->phpVersions->changing($leaving, started: false);

        try {
            $this->agent->call('software.start', ['operation' => $operation, 'php_version' => $version, 'extensions' => $extensions], 60);
        } catch (AgentException $exception) {
            $this->phpVersions->notChanging($before);

            throw ValidationException::withMessages(['version' => match ($exception->reason) {
                AgentException::BUSY => self::busyMessage(),
                'in_use' => __('The server still runs websites on PHP :version. Wait until the tasks of those websites are done, then try again.', ['version' => $version]),
                default => __('The change could not be started: :message', ['message' => $exception->getMessage()]),
            }]);
        }

        $this->phpVersions->changing($leaving, started: true);
    }

    /**
     * Whether php.net no longer fixes security holes in version.
     */
    private function outdated(string $version): bool
    {
        $until = self::SECURITY_FIXES_UNTIL[$version] ?? null;

        if ($until !== null) {
            return now()->toDateString() > $until;
        }

        return version_compare($version, (string) array_key_first(self::SECURITY_FIXES_UNTIL), '<');
    }

    /**
     * The commands of accounts that call a PHP version by name, such as
     * php7.4: they stop working when that version is removed.
     *
     * @return Collection<int, string>
     */
    private function commandsNamingAVersion(): Collection
    {
        return CronJob::query()->where('command', 'like', '%php%.%')->pluck('command')
            ->concat(GitRepository::query()->where('post_deploy_command', 'like', '%php%.%')->pluck('post_deploy_command'))
            ->values();
    }

    private function names(string $command, string $version): bool
    {
        return preg_match('/php'.preg_quote($version, '/').'(?!\d)/', $command) === 1;
    }

    /**
     * @param  array<mixed>  $state
     * @return array{enabled: bool, versions: list<string>, missing: list<string>, loader: string|null}
     */
    private function ionCubeState(array $state): array
    {
        $versions = fn (mixed $list): array => array_values(array_filter((array) $list, fn (mixed $version): bool => is_string($version) && preg_match('/^\d+\.\d+$/D', $version) === 1));

        return [
            'enabled' => ($state['enabled'] ?? false) === true,
            'versions' => $versions($state['versions'] ?? []),
            'missing' => $versions($state['missing'] ?? []),
            'loader' => is_string($state['loader'] ?? null) && $state['loader'] !== '' ? $state['loader'] : null,
        ];
    }
}
