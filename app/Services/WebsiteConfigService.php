<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Agent\NoAnswerException;
use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Models\Domain;
use App\Models\User;
use App\Models\WebsiteConfig;
use App\Support\NginxRules;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\ValidationException;

/**
 * What administrators add to the Nginx and Apache configuration of one
 * website, for what its owner cannot set ({@see NginxRules}). Only
 * administrators may: both servers read it as root. It is tried on the server
 * before it is saved, and is part of the website from then on, so an update
 * of RAYXO writes it again.
 *
 * A backup of the account does not hold it. Someone who can change a backup
 * could put configuration in one, and with it take over the server it comes
 * back on.
 */
class WebsiteConfigService
{
    /**
     * The largest addition to one server, in bytes, as the agent takes it.
     */
    public const MAX_BYTES = 65_536;

    /**
     * How many earlier versions of a website are kept.
     */
    public const KEEP = 10;

    /**
     * How long the agent may take: it waits for a change to the same account
     * that is still going on.
     */
    private const TIMEOUT = 120;

    public function __construct(
        private AgentClient $agent,
        private AuditLogger $audit,
        private DomainService $domains,
    ) {}

    /**
     * What a change must name, so that nobody overwrites what another
     * administrator saved in the meantime.
     */
    public function hash(?WebsiteConfig $config): string
    {
        return hash('sha256', json_encode([(string) $config?->nginx, (string) $config?->apache], JSON_THROW_ON_ERROR));
    }

    /**
     * The website's configuration as the web servers read it now; null while
     * the agent cannot say.
     *
     * @return array{nginx: string, apache: string}|null
     */
    public function generated(Domain $website): ?array
    {
        try {
            $result = $this->agent->call('web.show_domain', ['username' => $website->account->username, 'domain' => $website->name]);
        } catch (AgentException) {
            return null;
        }

        return ['nginx' => (string) ($result['nginx'] ?? ''), 'apache' => (string) ($result['apache'] ?? '')];
    }

    /**
     * Try the additions on the server and keep them once both servers
     * accept them. A version that was put back is a new one too.
     *
     * @throws ValidationException When they were not accepted, with what the server said.
     */
    public function save(Domain $website, string $nginx, string $apache, string $hash, User $actor): void
    {
        $this->domains->ensureWebSettingsCanChange($website, 'config');

        if (! in_array($website->account->status, [AccountStatus::Active, AccountStatus::Suspended], true)) {
            throw ValidationException::withMessages(['config' => __('The account of this website is not on the server.')]);
        }

        if ($this->hash($website->config) !== $hash) {
            throw $this->changedMeanwhile();
        }

        $config = new WebsiteConfig(['nginx' => $this->text($nginx), 'apache' => $this->text($apache)]);

        if ($this->hash($config) === $hash) {
            return;
        }

        $this->apply($website, $config, $actor);

        $saved = DB::transaction(function () use ($website, $config, $hash, $actor): ?bool {
            $locked = $this->locked($website, $actor);

            if ($locked === null) {
                return null;
            }

            $previous = $locked->config()->first();
            $unchanged = $this->hash($previous) === $hash;

            if ($unchanged) {
                $config->domain()->associate($locked);
                $config->author()->associate($actor);
                $config->save();

                $kept = $locked->configs()->orderByDesc('id')->limit(self::KEEP + 1)->pluck('id');
                $locked->configs()->whereNotIn('id', $kept)->delete();
            }

            // Once more, in the queue: a change of the website that waits
            // there still has the additions from before, and so do its
            // aliases. When someone else was first, theirs come back.
            $this->domains->reapplyWebsite($locked, $actor);

            if (! $unchanged) {
                return false;
            }

            // What they say may hold a password, so only that they changed.
            $this->audit->record('domain.config_changed', $locked, [
                'domain' => $locked->name,
                'nginx_bytes' => ['from' => strlen((string) $previous?->nginx), 'to' => strlen((string) $config->nginx)],
                'apache_bytes' => ['from' => strlen((string) $previous?->apache), 'to' => strlen((string) $config->apache)],
                'version' => $config->id,
                'username' => $locked->account->username,
            ], $actor);

            return true;
        });

        if ($saved === null) {
            throw ValidationException::withMessages(['config' => __('This domain is being deleted.')]);
        }

        if (! $saved) {
            throw $this->changedMeanwhile();
        }
    }

    /**
     * The website, locked for the rest of the transaction, after its
     * configuration was tried. Trying takes a while and does not wait in the
     * queue, so it may have been deleted meanwhile: then that goes on, and
     * null is returned.
     */
    private function locked(Domain $website, User $actor): ?Domain
    {
        $locked = Domain::query()->lockForUpdate()->find($website->id);

        if ($locked !== null && $locked->status !== DomainStatus::Deleting) {
            return $locked;
        }

        $this->domains->removeLeftover($website->name, $website->user_id, $actor);

        return null;
    }

    /**
     * Have the agent put the website in place with the additions: it tests
     * them with both servers, and puts everything back when one refuses.
     *
     * @throws ValidationException
     */
    private function apply(Domain $website, WebsiteConfig $config, User $actor): void
    {
        $tried = Domain::query()->findOrFail($website->id)->setRelation('config', $config);

        try {
            $this->agent->call('web.apply_domain', [
                ...$this->domains->agentParams($tried, $tried->account),
                'explain_rejection' => true,
            ], self::TIMEOUT);
        } catch (AgentException $exception) {
            if ($exception->reason === 'rejected') {
                throw ValidationException::withMessages(['config' => __('The change was not saved: :reason', ['reason' => $exception->getMessage()])]);
            }

            report($exception);

            // The agent may still use the additions, which nobody saved: the
            // queue puts the website back as it was.
            if ($exception instanceof NoAnswerException) {
                DB::transaction(function () use ($website, $actor): void {
                    if (($locked = $this->locked($website, $actor)) !== null) {
                        $this->domains->reapplyWebsite($locked, $actor);
                    }
                });
            }

            throw ValidationException::withMessages(['config' => __('The website could not be configured: :reason', ['reason' => $exception->getMessage()])]);
        }
    }

    private function changedMeanwhile(): ValidationException
    {
        return ValidationException::withMessages(['config' => __('Someone else changed this configuration since you opened it. Open it again to see the change.')]);
    }

    /**
     * The text of a form, with the line ends of the server; null for none.
     */
    private function text(string $content): ?string
    {
        $content = str_replace(["\r\n", "\r"], "\n", $content);

        return trim($content) === '' ? null : rtrim($content)."\n";
    }
}
