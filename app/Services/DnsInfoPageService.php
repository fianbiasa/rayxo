<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Models\Setting;
use App\Models\User;

/**
 * The page visitors see at the host name of a DNS server: whose server it
 * is and whether it answers. The agent writes it and checks the DNS server
 * every minute; the panel only says what it shows.
 */
class DnsInfoPageService
{
    public const SETTING = 'dns.info_page';

    /**
     * The most characters the agent accepts (agent/internal/infopage).
     */
    public const MAX_NAME = 80;

    public const MAX_WEBSITE = 200;

    public function __construct(
        private AgentClient $agent,
        private AuditLogger $audit,
        private ServerSettingsService $settings,
    ) {}

    /**
     * The hosting business the page names, and where that links to; both are
     * empty until the admin fills them in.
     *
     * @return array{name: string, website: string}
     */
    public function settings(): array
    {
        $saved = Setting::query()->where('key', self::SETTING)->value('value');
        $saved = is_array($saved) ? $saved : [];

        return [
            'name' => is_string($saved['name'] ?? null) ? $saved['name'] : '',
            'website' => is_string($saved['website'] ?? null) ? $saved['website'] : '',
        ];
    }

    /**
     * The address of the page.
     */
    public function url(): string
    {
        return 'https://'.$this->hostname().'/';
    }

    /**
     * Change what the page shows. The panel keeps it only once the page
     * shows it.
     *
     * @throws AgentException
     */
    public function update(string $name, string $website, User $actor): void
    {
        $page = ['name' => $name, 'website' => $website];

        $this->apply($page);
        Setting::query()->updateOrCreate(['key' => self::SETTING], ['value' => $page]);

        $this->audit->record('dns.info_page_changed', null, $page, $actor);
    }

    /**
     * Have the agent write the page as the panel knows it.
     *
     * @param  array{name: string, website: string}|null  $page
     *
     * @throws AgentException
     */
    public function apply(?array $page = null): void
    {
        // The agent checks the DNS server first, and twice when it is silent.
        $this->agent->call('dns.info_page', [
            'hostname' => $this->hostname(),
            'address' => (string) config('hosting.public_ip'),
            ...($page ?? $this->settings()),
            'locale' => $this->settings->defaultLocale(),
        ], 90);
    }

    private function hostname(): string
    {
        return strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST));
    }
}
