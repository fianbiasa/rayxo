<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\PythonAppStatus;
use App\Enums\PythonAppType;
use App\Enums\TaskStatus;
use App\Http\Requests\PythonAppRequest;
use App\Models\Domain;
use App\Models\PythonApp;
use App\Models\Task;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * Turns a domain's Python app on and off. The panel record is written right
 * away and the work on the server is queued for the agent, one step after
 * the other ({@see applyTaskResult()}): pyapp.venv sets up the virtualenv in
 * the domain's document root (its requirements.txt and gunicorn, installed
 * as the account), pyapp.provision runs the app as a systemd service of the
 * account listening on a per-account unix socket, and only once the app
 * answers is the domain's website re-applied so Nginx proxies the domain to
 * it. Until then the domain serves what it served before; turning the app
 * off sends it back to Apache/PHP first.
 *
 * The account uploads its own app (over SFTP, or over SSH, where it can run
 * pip in the virtualenv itself); the panel sets it up and runs it. The
 * environment is stored encrypted so it can be shown to the account and
 * sent to the agent inside the (encrypted) task payload. A backup of the
 * account holds each app's type, app object and environment, so a restore,
 * a move from another RAYXO server or an import brings the app back on.
 */
class PythonAppService
{
    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private DomainService $domains,
    ) {}

    /**
     * Turn on the domain's Python app: the agent sets up its virtualenv,
     * starts it, and then the domain is pointed at it. Calling it again for
     * an app that did not come on (a step failed) starts over with the new
     * settings.
     *
     * @param  array<string, string>  $env
     *
     * @throws ValidationException
     */
    public function enable(Domain $domain, PythonAppType $type, string $module, array $env, User $actor): PythonApp
    {
        $this->ensureCanRunPythonApp($domain);

        return DB::transaction(function () use ($domain, $type, $module, $env, $actor): PythonApp {
            $app = $domain->pythonApp()->lockForUpdate()->first() ?? new PythonApp;

            if ($app->exists) {
                $this->ensureIdle($app);

                if ($app->enabled) {
                    throw ValidationException::withMessages(['python_app' => __('The Python app is on already.')]);
                }
            }

            $app->domain()->associate($domain);
            $app->type = $type;
            $app->module = $module;
            $app->env = $env === [] ? null : $env;
            $app->enabled = false;
            $app->status = PythonAppStatus::Preparing;
            $app->save();

            $this->dispatchVenv($domain, $app, $actor);

            $this->audit->record('pythonapp.enabled', $domain, [
                'domain' => $domain->name,
                'type' => $type->value,
                'module' => $module,
            ], $actor);

            return $app;
        });
    }

    /**
     * Change the running app's type, app object and environment. Another
     * type needs other server packages, so its virtualenv is set up again
     * first; otherwise the agent writes the service again and restarts the
     * app when anything changed.
     *
     * @param  array<string, string>  $env
     *
     * @throws ValidationException
     */
    public function update(Domain $domain, PythonAppType $type, string $module, array $env, User $actor): PythonApp
    {
        $app = $this->idleEnabledApp($domain);

        return DB::transaction(function () use ($domain, $app, $type, $module, $env, $actor): PythonApp {
            $newType = $app->type !== $type;

            $app->forceFill([
                'type' => $type,
                'module' => $module,
                'env' => $env === [] ? null : $env,
                'status' => $newType ? PythonAppStatus::Preparing : PythonAppStatus::Pending,
            ])->save();

            if ($newType) {
                $this->dispatchVenv($domain, $app, $actor);
            } else {
                $this->dispatchProvision($domain, $app, $actor);
            }

            $this->audit->record('pythonapp.updated', $domain, [
                'domain' => $domain->name,
                'type' => $type->value,
                'module' => $module,
            ], $actor);

            return $app;
        });
    }

    /**
     * Install the app's packages again after the account changed its
     * requirements.txt: the agent runs pip in the virtualenv, then restarts
     * the app so it loads them.
     *
     * @throws ValidationException
     */
    public function installPackages(Domain $domain, User $actor): void
    {
        $app = $this->idleEnabledApp($domain);

        DB::transaction(function () use ($domain, $app, $actor): void {
            $app->forceFill(['status' => PythonAppStatus::Preparing])->save();

            $this->dispatchVenv($domain, $app, $actor);

            $this->audit->record('pythonapp.packages_installed', $domain, ['domain' => $domain->name], $actor);
        });
    }

    /**
     * Restart the app after the account changed its code.
     *
     * @throws ValidationException
     */
    public function restart(Domain $domain, User $actor): void
    {
        $app = $this->idleEnabledApp($domain);

        DB::transaction(function () use ($domain, $app, $actor): void {
            $app->forceFill(['status' => PythonAppStatus::Pending])->save();

            $this->tasks->dispatch('pyapp.restart', [
                'username' => $domain->account->username,
                'domain' => $domain->name,
            ], $domain->account, $actor);

            $this->audit->record('pythonapp.restarted', $domain, ['domain' => $domain->name], $actor);
        });
    }

    /**
     * Turn off the domain's Python app: a domain pointed at it goes back to
     * Apache/PHP first, then the agent stops and removes the app's service
     * (its files and virtualenv stay: they are the account's). The panel
     * record is deleted.
     */
    public function disable(Domain $domain, User $actor): void
    {
        $app = $domain->pythonApp;

        if ($app === null) {
            return;
        }

        DB::transaction(function () use ($domain, $app, $actor): void {
            if ($app->enabled) {
                $app->forceFill(['enabled' => false])->save();

                // Send the domain back to Apache/PHP before the app is
                // stopped, so no request reaches an app that is about to go.
                $this->domains->reapplyWebsite($domain, $actor);
            }

            // Also for an app that never came on: a step may have started it.
            $this->tasks->dispatch('pyapp.deprovision', [
                'username' => $domain->account->username,
                'domain' => $domain->name,
            ], $domain->account, $actor);

            $app->delete();

            $this->audit->record('pythonapp.disabled', $domain, ['domain' => $domain->name], $actor);
        });
    }

    /**
     * Move the app on once the agent finished one of its steps. A virtualenv
     * that is set up starts the app, restarting it so it loads what pip
     * installed; an app that answers is active, and one being turned on gets
     * its domain only now. A failed step marks the app failed (the agent's
     * error is in the task list) and the domain keeps serving what it served.
     * A step of an app that moved on since (set up again, turned off and on,
     * brought back by a restore) changes nothing.
     */
    public function applyTaskResult(Task $task): void
    {
        if (! in_array($task->action, ['pyapp.venv', 'pyapp.provision', 'pyapp.restart'], true)
            || ! in_array($task->status, [TaskStatus::Success, TaskStatus::Failed], true)) {
            return;
        }

        $domain = Domain::findForTask($task);
        $app = $domain?->pythonApp;

        if ($domain === null || $app === null) {
            return;
        }

        if ($task->action === 'pyapp.venv') {
            // Only the set-up the app waits for moves it on.
            if ($app->status !== PythonAppStatus::Preparing) {
                return;
            }

            if ($task->status === TaskStatus::Failed) {
                $app->forceFill(['status' => PythonAppStatus::Failed])->save();

                return;
            }

            DB::transaction(function () use ($domain, $app, $task): void {
                $app->forceFill(['status' => PythonAppStatus::Pending])->save();

                $this->dispatchProvision($domain, $app, $task->actor, restart: true);
            });

            return;
        }

        // A start: of an app that is on (a restart, a rebuild, a drift fix)
        // or of one being turned on. A set-up queued since, or an app that
        // waits for its restore, decides for itself.
        if (in_array($app->status, [PythonAppStatus::Preparing, PythonAppStatus::Restoring], true)
            || (! $app->enabled && $app->status !== PythonAppStatus::Pending)) {
            return;
        }

        if ($task->status === TaskStatus::Failed) {
            $app->forceFill(['status' => PythonAppStatus::Failed])->save();

            return;
        }

        if ($app->enabled) {
            if ($app->status !== PythonAppStatus::Active) {
                $app->forceFill(['status' => PythonAppStatus::Active])->save();
            }

            return;
        }

        // The app answers: only now is the domain pointed at it.
        DB::transaction(function () use ($domain, $app, $task): void {
            $app->forceFill(['enabled' => true, 'status' => PythonAppStatus::Active])->save();

            $this->domains->reapplyWebsite($domain, $task->actor);
        });
    }

    /**
     * Stop and remove every Python app of an account being deleted. Runs
     * before account.delete so the apps are stopped before the Linux user goes.
     */
    public function cleanup(User $account, User $actor): void
    {
        $account->domains()
            ->whereHas('pythonApp')
            ->get()
            ->each(fn (Domain $domain) => $this->tasks->dispatch('pyapp.deprovision', [
                'username' => $account->username,
                'domain' => $domain->name,
            ], $account, $actor));
    }

    /**
     * The Python apps of the account for its backups: each app's domain,
     * type, app object and environment (as the name/value pairs the panel
     * edits), so a restore can bring it back. Its files and virtualenv are in
     * the account's files.
     *
     * @return list<array{domain: string, type: string, module: string, env: list<array{name: string, value: string}>}>
     */
    public function backupSettings(User $account): array
    {
        $apps = [];

        $saved = PythonApp::query()
            ->with('domain')
            ->whereHas('domain', fn ($query) => $query->where('user_id', $account->id))
            ->orderBy('id')
            ->get();

        foreach ($saved as $app) {
            $env = [];

            foreach ($app->env ?? [] as $name => $value) {
                $env[] = ['name' => $name, 'value' => $value];
            }

            $apps[] = ['domain' => $app->domain->name, 'type' => $app->type->value, 'module' => $app->module, 'env' => $env];
        }

        return $apps;
    }

    /**
     * Bring back the Python apps of a backup's settings on the account's
     * domains that have none now, as {@see backupSettings()} wrote them. Each
     * stays off (Restoring) until the restore has put its files back, when
     * startRestored() sets it up: set up earlier it would find no app to run.
     * Returns what was left out, with why.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        $skipped = [];

        foreach ((array) ($settings['python_apps'] ?? []) as $saved) {
            if (! is_array($saved) || ! is_string($saved['domain'] ?? null)) {
                continue;
            }

            $what = __('The Python app of :domain', ['domain' => $saved['domain']]);
            $saved['module'] = is_string($saved['module'] ?? null) ? trim($saved['module']) : ($saved['module'] ?? null);
            $saved['env'] = is_array($saved['env'] ?? null) ? array_values($saved['env']) : [];

            $validator = Validator::make($saved, PythonAppRequest::appRules(), PythonAppRequest::appMessages());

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
            if ($domain->pythonApp()->exists()) {
                continue;
            }

            // A domain runs one kind of app: what it serves now stays.
            $skip = match (true) {
                $domain->nodeApp()->exists() => $what.': '.__('Its domain runs a Node.js app now.'),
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

            $app = new PythonApp;
            $app->domain()->associate($domain);
            $app->type = PythonAppType::from($saved['type']);
            $app->module = $saved['module'];
            $app->env = $env === [] ? null : $env;
            $app->enabled = false;
            $app->status = PythonAppStatus::Restoring;
            $app->save();
        }

        return $skipped;
    }

    /**
     * Set up the account's Python apps a restore brought back, now that it
     * put their files back: each is set up and started as when it is turned
     * on, and gets its domain once it answers. Returns how many were queued.
     */
    public function startRestored(User $account, ?User $actor): int
    {
        $started = 0;

        // Read them all first: setting one up takes it out of the query.
        $account->domains()
            ->whereHas('pythonApp', fn ($query) => $query->where('status', PythonAppStatus::Restoring))
            ->with('pythonApp')
            ->orderBy('id')
            ->get()
            ->each(function (Domain $domain) use ($actor, &$started): void {
                DB::transaction(function () use ($domain, $actor): void {
                    $app = $domain->pythonApp;
                    $app->forceFill(['status' => PythonAppStatus::Preparing])->save();

                    $this->dispatchVenv($domain, $app, $actor);

                    $this->audit->record('pythonapp.enabled', $domain, [
                        'domain' => $domain->name,
                        'type' => $app->type->value,
                        'module' => $app->module,
                    ], $actor);
                });

                $started++;
            });

        return $started;
    }

    /**
     * Queue a drift check of every enabled Python app's unit and environment
     * file, for the config-drift scan.
     */
    public function checkAll(?User $actor = null): int
    {
        return $this->eachEnabled(fn (Domain $domain, PythonApp $app) => $this->dispatchProvision($domain, $app, $actor, action: 'pyapp.check'));
    }

    /**
     * Start every enabled Python app again from its settings, so a full
     * rebuild (after an upgrade, say) writes each app's systemd unit and
     * environment file again. The website rebuild re-points Nginx at the
     * app's socket.
     */
    public function reapplyAll(?User $actor = null): int
    {
        return $this->eachEnabled(fn (Domain $domain, PythonApp $app) => $this->dispatchProvision($domain, $app, $actor));
    }

    /**
     * Call queue with every enabled Python app and its domain. Returns how
     * many there were.
     *
     * @param  callable(Domain, PythonApp): void  $queue
     */
    private function eachEnabled(callable $queue): int
    {
        $queued = 0;

        Domain::query()
            ->whereHas('pythonApp', fn ($query) => $query->where('enabled', true))
            ->with(['pythonApp', 'account'])
            ->orderBy('id')
            ->each(function (Domain $domain) use ($queue, &$queued): void {
                $app = $domain->pythonApp;

                if ($app !== null && $app->enabled) {
                    $queue($domain, $app);
                    $queued++;
                }
            });

        return $queued;
    }

    private function dispatchVenv(Domain $domain, PythonApp $app, ?User $actor): void
    {
        $app->setRelation('domain', $domain);

        $this->tasks->dispatch('pyapp.venv', $app->toVenvParams(), $domain->account, $actor);
    }

    private function dispatchProvision(Domain $domain, PythonApp $app, ?User $actor, bool $restart = false, string $action = 'pyapp.provision'): void
    {
        $app->setRelation('domain', $domain);

        $this->tasks->dispatch($action, $app->toAgentParams($restart), $domain->account, $actor);
    }

    /**
     * The domain's app, when it is on and the agent is not working on it.
     *
     * @throws ValidationException
     */
    private function idleEnabledApp(Domain $domain): PythonApp
    {
        $app = $domain->pythonApp;

        if ($app === null || ! $app->enabled) {
            throw ValidationException::withMessages(['python_app' => __('Turn the Python app on first.')]);
        }

        $this->ensureIdle($app);

        return $app;
    }

    /**
     * @throws ValidationException
     */
    private function ensureIdle(PythonApp $app): void
    {
        if ($app->status->busy()) {
            throw ValidationException::withMessages(['python_app' => $app->status === PythonAppStatus::Restoring
                ? __('The Python app comes back once the restore is done.')
                : __('The Python app is being set up or started; wait until it is done.')]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureCanRunPythonApp(Domain $domain): void
    {
        $message = match (true) {
            $domain->account->status !== AccountStatus::Active => __('The account must be active to run a Python app.'),
            ! $domain->hasOwnFolder() => __('Only a domain or subdomain with its own folder can run a Python app.'),
            $domain->nodeApp()->exists() => __('This domain runs a Node.js app; turn the app off before turning on Python.'),
            $domain->appInstallation()->exists() => __('This domain serves an app; delete the app before turning on Python.'),
            $domain->wordpressSites()->exists() => __('This domain has a WordPress site, which the Python app would take the place of.'),
            default => null,
        };

        if ($message !== null) {
            throw ValidationException::withMessages(['python_app' => $message]);
        }
    }
}
