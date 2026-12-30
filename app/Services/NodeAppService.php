<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\NodeAppStatus;
use App\Http\Requests\NodeAppRequest;
use App\Models\Domain;
use App\Models\NodeApp;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * Turns a domain's Node.js app on and off. The panel record is written right
 * away and the work on the server is queued for the agent: nodeapp.provision /
 * nodeapp.deprovision run the account's built app as a systemd service from
 * the domain's document root, listening on a per-account unix socket, and the
 * domain's website is re-applied so Nginx proxies the domain to that app (or
 * back to Apache/PHP when the app is turned off).
 *
 * The account builds its own app over SSH; the panel only runs the built
 * output. The environment is stored encrypted so it can be shown to the
 * account and sent to the agent inside the (encrypted) task payload. A backup
 * of the account holds each app's entry and environment, so a restore, a move
 * from another RAYXO server or an import brings the app back on.
 */
class NodeAppService
{
    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private DomainService $domains,
    ) {}

    /**
     * Turn on, or update, the domain's Node.js app and have the agent run it.
     * The app starts first, then the domain is re-applied so Nginx proxies to
     * it. Calling it again updates the entry and environment.
     *
     * @param  array<string, string>  $env
     *
     * @throws ValidationException
     */
    public function enable(Domain $domain, string $entry, array $env, User $actor): NodeApp
    {
        $this->ensureCanRunNodeApp($domain);

        return DB::transaction(function () use ($domain, $entry, $env, $actor): NodeApp {
            $app = $domain->nodeApp()->lockForUpdate()->first() ?? new NodeApp;
            $app->domain()->associate($domain);
            $app->entry = $entry;
            $app->env = $env === [] ? null : $env;
            $app->enabled = true;
            $app->status = NodeAppStatus::Pending;
            $app->save();

            $this->dispatchProvision($domain, $app, $actor);
            $this->domains->reapplyWebsite($domain, $actor);

            $this->audit->record('nodeapp.enabled', $domain, [
                'domain' => $domain->name,
                'entry' => $entry,
            ], $actor);

            return $app;
        });
    }

    /**
     * Change the running app's entry and environment, then restart it.
     *
     * @param  array<string, string>  $env
     *
     * @throws ValidationException
     */
    public function update(Domain $domain, string $entry, array $env, User $actor): NodeApp
    {
        $app = $domain->nodeApp;

        if ($app === null || ! $app->enabled) {
            throw ValidationException::withMessages(['node_app' => __('Turn the Node.js app on first.')]);
        }

        return DB::transaction(function () use ($domain, $app, $entry, $env, $actor): NodeApp {
            $app->forceFill([
                'entry' => $entry,
                'env' => $env === [] ? null : $env,
                'status' => NodeAppStatus::Pending,
            ])->save();

            $this->dispatchProvision($domain, $app, $actor);

            $this->audit->record('nodeapp.env_changed', $domain, [
                'domain' => $domain->name,
                'entry' => $entry,
            ], $actor);

            return $app;
        });
    }

    /**
     * Turn off the domain's Node.js app: the domain goes back to Apache/PHP
     * first, then the agent stops and removes the app. The panel record is
     * deleted.
     */
    public function disable(Domain $domain, User $actor): void
    {
        $app = $domain->nodeApp;

        if ($app === null) {
            return;
        }

        DB::transaction(function () use ($domain, $app, $actor): void {
            $app->forceFill(['enabled' => false])->save();

            // Send the domain back to Apache/PHP before the app is stopped, so
            // no request reaches an app that is about to go.
            $this->domains->reapplyWebsite($domain, $actor);
            $this->tasks->dispatch('nodeapp.deprovision', [
                'username' => $domain->account->username,
                'domain' => $domain->name,
            ], $domain->account, $actor);

            $app->delete();

            $this->audit->record('nodeapp.disabled', $domain, ['domain' => $domain->name], $actor);
        });
    }

    /**
     * Restart the app after the account rebuilt it over SSH.
     *
     * @throws ValidationException
     */
    public function restart(Domain $domain, User $actor): void
    {
        $app = $domain->nodeApp;

        if ($app === null || ! $app->enabled) {
            throw ValidationException::withMessages(['node_app' => __('Turn the Node.js app on first.')]);
        }

        DB::transaction(function () use ($domain, $app, $actor): void {
            $app->forceFill(['status' => NodeAppStatus::Pending])->save();

            $this->tasks->dispatch('nodeapp.restart', [
                'username' => $domain->account->username,
                'domain' => $domain->name,
            ], $domain->account, $actor);

            $this->audit->record('nodeapp.restarted', $domain, ['domain' => $domain->name], $actor);
        });
    }

    /**
     * Stop and remove every Node.js app of an account being deleted. Runs
     * before account.delete so the apps are stopped before the Linux user goes.
     */
    public function cleanup(User $account, User $actor): void
    {
        $account->domains()
            ->whereHas('nodeApp')
            ->get()
            ->each(fn (Domain $domain) => $this->tasks->dispatch('nodeapp.deprovision', [
                'username' => $account->username,
                'domain' => $domain->name,
            ], $account, $actor));
    }

    /**
     * The Node.js apps of the account for its backups: each app's domain,
     * entry and environment (as the name/value pairs the panel edits), so a
     * restore can bring it back.
     *
     * @return list<array{domain: string, entry: string, env: list<array{name: string, value: string}>}>
     */
    public function backupSettings(User $account): array
    {
        $apps = [];

        $saved = NodeApp::query()
            ->with('domain')
            ->whereHas('domain', fn ($query) => $query->where('user_id', $account->id))
            ->orderBy('id')
            ->get();

        foreach ($saved as $app) {
            $env = [];

            foreach ($app->env ?? [] as $name => $value) {
                $env[] = ['name' => $name, 'value' => $value];
            }

            $apps[] = ['domain' => $app->domain->name, 'entry' => $app->entry, 'env' => $env];
        }

        return $apps;
    }

    /**
     * Bring back the Node.js apps of a backup's settings on the account's
     * domains that have none now, as {@see backupSettings()} wrote them. Each
     * stays off (Restoring) until the restore has put its files back, when
     * startRestored() turns it on: started earlier it would find no app to
     * run. Returns what was left out, with why.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        $skipped = [];

        foreach ((array) ($settings['node_apps'] ?? []) as $saved) {
            if (! is_array($saved) || ! is_string($saved['domain'] ?? null)) {
                continue;
            }

            $what = __('The Node.js app of :domain', ['domain' => $saved['domain']]);
            $saved['entry'] = is_string($saved['entry'] ?? null) ? trim($saved['entry']) : ($saved['entry'] ?? null);
            $saved['env'] = is_array($saved['env'] ?? null) ? array_values($saved['env']) : [];

            $validator = Validator::make($saved, NodeAppRequest::appRules(), NodeAppRequest::appMessages());

            if ($validator->fails()) {
                $skipped[] = $what.': '.$validator->errors()->first();

                continue;
            }

            $domain = $account->domains()->where('name', $saved['domain'])->first();

            if ($domain === null || ! $domain->hasOwnFolder()) {
                $skipped[] = $what.': '.__('Its domain did not come back.');

                continue;
            }

            // An app the domain runs now stays as it is.
            if ($domain->nodeApp()->exists()) {
                continue;
            }

            // A domain runs one kind of app: what it serves now stays.
            $skip = match (true) {
                $domain->pythonApp()->exists() => $what.': '.__('Its domain runs a Python app now.'),
                $domain->appInstallation()->exists() => $what.': '.__('Its domain serves an app now.'),
                $domain->wordpressSites()->exists() => $what.': '.__('Its domain has a WordPress site now.'),
                default => null,
            };

            if ($skip !== null) {
                $skipped[] = $skip;

                continue;
            }

            $env = [];

            foreach ($saved['env'] as $pair) {
                $env[$pair['name']] = $pair['value'];
            }

            $app = new NodeApp;
            $app->domain()->associate($domain);
            $app->entry = $saved['entry'];
            $app->env = $env === [] ? null : $env;
            $app->enabled = false;
            $app->status = NodeAppStatus::Restoring;
            $app->save();
        }

        return $skipped;
    }

    /**
     * Turn on the account's Node.js apps a restore brought back, now that it
     * put their files back: each app starts, then its domain is pointed at it.
     * Returns how many were turned on.
     */
    public function startRestored(User $account, ?User $actor): int
    {
        $started = 0;

        // Read them all first: turning one on takes it out of the query.
        $account->domains()
            ->whereHas('nodeApp', fn ($query) => $query->where('status', NodeAppStatus::Restoring))
            ->with('nodeApp')
            ->orderBy('id')
            ->get()
            ->each(function (Domain $domain) use ($actor, &$started): void {
                DB::transaction(function () use ($domain, $actor): void {
                    $app = $domain->nodeApp;
                    $app->forceFill(['enabled' => true, 'status' => NodeAppStatus::Pending])->save();

                    $this->dispatchProvision($domain, $app, $actor);
                    $this->domains->reapplyWebsite($domain, $actor);

                    $this->audit->record('nodeapp.enabled', $domain, [
                        'domain' => $domain->name,
                        'entry' => $app->entry,
                    ], $actor);
                });

                $started++;
            });

        return $started;
    }

    private function dispatchProvision(Domain $domain, NodeApp $app, ?User $actor, string $action = 'nodeapp.provision'): void
    {
        $app->setRelation('domain', $domain);

        $this->tasks->dispatch($action, $app->toAgentParams(), $domain->account, $actor);
    }

    /**
     * Queue a drift check of every enabled Node.js app's unit and environment
     * file, for the config-drift scan.
     */
    public function checkAll(?User $actor = null): int
    {
        $queued = 0;

        Domain::query()
            ->whereHas('nodeApp', fn ($query) => $query->where('enabled', true))
            ->with(['nodeApp', 'account'])
            ->orderBy('id')
            ->each(function (Domain $domain) use ($actor, &$queued): void {
                $app = $domain->nodeApp;

                if ($app !== null && $app->enabled) {
                    $this->dispatchProvision($domain, $app, $actor, 'nodeapp.check');
                    $queued++;
                }
            });

        return $queued;
    }

    /**
     * Re-provision every enabled Node.js app, so a full rebuild (e.g. after an
     * upgrade) re-renders each app's systemd unit and recreates its socket. The
     * website rebuild re-points Nginx at the socket, so without this the socket
     * would be missing after an upgrade that changed how apps are served.
     */
    public function reapplyAll(?User $actor = null): int
    {
        $queued = 0;

        Domain::query()
            ->whereHas('nodeApp', fn ($query) => $query->where('enabled', true))
            ->with(['nodeApp', 'account'])
            ->orderBy('id')
            ->each(function (Domain $domain) use ($actor, &$queued): void {
                $app = $domain->nodeApp;

                if ($app !== null && $app->enabled) {
                    $this->dispatchProvision($domain, $app, $actor);
                    $queued++;
                }
            });

        return $queued;
    }

    /**
     * @throws ValidationException
     */
    private function ensureCanRunNodeApp(Domain $domain): void
    {
        $message = match (true) {
            $domain->account->status !== AccountStatus::Active => __('The account must be active to run a Node.js app.'),
            ! $domain->hasOwnFolder() => __('Only a domain or subdomain with its own folder can run a Node.js app.'),
            $domain->pythonApp()->exists() => __('This domain runs a Python app; turn the app off before turning on Node.js.'),
            $domain->appInstallation()->exists() => __('This domain serves an app; delete the app before turning on Node.js.'),
            $domain->wordpressSites()->exists() => __('This domain has a WordPress site, which the Node.js app would take the place of.'),
            default => null,
        };

        if ($message !== null) {
            throw ValidationException::withMessages(['node_app' => $message]);
        }
    }
}
