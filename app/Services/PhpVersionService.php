<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use Illuminate\Support\Facades\Cache;

/**
 * The PHP versions websites can run on: those installed on the server, as
 * the agent reports them. setup.sh installs them and the Software page
 * ({@see SoftwareService}) adds and removes some; the answer is cached for
 * a few minutes, and `rayxo:rebuild-web` (run after every upgrade)
 * forgets it, so newly installed versions show up right away.
 */
class PhpVersionService
{
    public const CACHE_KEY = 'hosting.php_versions';

    /**
     * Set while the Software page changes the server's PHP: the version that
     * is being removed, if any, and whether the agent has started.
     */
    private const CHANGING_KEY = 'hosting.php_versions_changing';

    public function __construct(private AgentClient $agent) {}

    /**
     * The installed versions, oldest first, without one that is being
     * removed. While the agent cannot be asked, only the default version,
     * which setup.sh always installs.
     *
     * @return list<string>
     */
    public function available(): array
    {
        $change = Cache::get(self::CHANGING_KEY);

        if (is_array($change)) {
            return array_values(array_diff($this->installed(), [$change['leaving'] ?? null])) ?: [$this->default()];
        }

        $cached = Cache::get(self::CACHE_KEY);

        if (is_array($cached) && $cached !== []) {
            /** @var list<string> $cached */
            return $cached;
        }

        $versions = $this->installed();

        if ($versions === []) {
            return [$this->default()];
        }

        Cache::put(self::CACHE_KEY, $versions, now()->addMinutes(10));

        return $versions;
    }

    /**
     * The versions are being changed: no website may move to the one that
     * leaves, and what the agent answers is not kept. This ends by itself
     * when nobody follows the change.
     *
     * @return array<mixed>|null What was changing before, for {@see notChanging()}.
     */
    public function changing(?string $leaving, bool $started): ?array
    {
        $before = Cache::get(self::CHANGING_KEY);
        Cache::put(self::CHANGING_KEY, ['leaving' => $leaving, 'started' => $started], now()->addHour());

        return is_array($before) ? $before : null;
    }

    /**
     * The change did not start: back to what was changing before.
     *
     * @param  array<mixed>|null  $before
     */
    public function notChanging(?array $before): void
    {
        if ($before === null) {
            $this->settled();
        } else {
            Cache::put(self::CHANGING_KEY, $before, now()->addHour());
        }
    }

    /**
     * The agent reports that no change is running. One that is only about
     * to start is not over yet.
     */
    public function changed(): void
    {
        $change = Cache::get(self::CHANGING_KEY);

        if (is_array($change) && ($change['started'] ?? false) === true) {
            $this->settled();
        }
    }

    /**
     * Nothing is changing any more: ask the agent which versions there are.
     */
    private function settled(): void
    {
        Cache::forget(self::CHANGING_KEY);
        $this->forget();
    }

    /**
     * The version new websites run on.
     */
    public function default(): string
    {
        return (string) config('hosting.default_php_version');
    }

    /**
     * Ask the agent again on the next call.
     */
    public function forget(): void
    {
        Cache::forget(self::CACHE_KEY);
    }

    /**
     * What the agent reports; nothing while it cannot be asked.
     *
     * @return list<string>
     */
    private function installed(): array
    {
        try {
            return $this->normalize($this->agent->call('php.versions')['versions'] ?? null);
        } catch (AgentException) {
            return [];
        }
    }

    /**
     * @return list<string>
     */
    private function normalize(mixed $versions): array
    {
        if (! is_array($versions)) {
            return [];
        }

        $valid = array_values(array_unique(array_filter(
            $versions,
            fn (mixed $version): bool => is_string($version) && preg_match('/^\d\.\d$/D', $version) === 1,
        )));

        usort($valid, fn (string $a, string $b): int => version_compare($a, $b));

        return $valid;
    }
}
