<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\Role;
use App\Enums\TaskStatus;
use App\Enums\WorkerKind;
use App\Enums\WorkerStatus;
use App\Http\Requests\WorkerRequest;
use App\Models\Domain;
use App\Models\Task;
use App\Models\User;
use App\Models\Worker;
use App\Support\AccountLimits;
use App\Support\NginxRules;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The background processes of hosting accounts: commands that keep running,
 * such as a queue worker, and Laravel Reverb. The panel record is written
 * right away and the agent runs it as systemd services of the account
 * ({@see WorkerDispatcher}); how it is doing is asked of the server
 * ({@see WorkerStateService}).
 *
 * The website of a Reverb process sends visitors of two paths to it, so what
 * changes them also applies the website again. A backup of the account holds
 * its processes; a restore starts them once their files are back.
 */
class WorkerService
{
    /**
     * The most copies of one process, as the agent takes it.
     */
    public const MAX_COPIES = 10;

    /**
     * The most processes an account can have, all copies together, whatever
     * its package allows.
     */
    public const MAX_WORKERS = 50;

    public function __construct(
        private WorkerDispatcher $dispatcher,
        private DomainService $domains,
        private AuditLogger $audit,
    ) {}

    /**
     * Add a process and start it, within the account's package.
     *
     * @param  array<string, mixed>  $data  As WorkerRequest validated it.
     *
     * @throws ValidationException
     */
    public function create(User $account, array $data, User $actor): Worker
    {
        $this->ensureAccountIsActive($account);

        return DB::transaction(function () use ($account, $data, $actor): Worker {
            $this->ensureThereIsRoom($account, (int) $data['copies'], $actor);

            $domain = $this->websiteOf($account, $data['domain_id']);
            $worker = $this->fill(new Worker, $domain, $data);
            $worker->account()->associate($account);

            $this->ensureWebsiteCanChange($worker, $domain);
            $this->ensurePathsAreFree($worker, $domain);

            $worker->forceFill(['enabled' => true, 'status' => WorkerStatus::Pending])->save();

            $this->dispatcher->sync($worker, $actor);
            $this->reapplyWebsites($worker->answersVisitors() ? [$domain] : [], $actor);

            $this->audit->record('worker.created', $worker, $this->describe($worker), $actor);

            return $worker;
        });
    }

    /**
     * Change a process: it starts again with what changed.
     *
     * @param  array<string, mixed>  $data  As WorkerRequest validated it.
     *
     * @throws ValidationException
     */
    public function update(Worker $worker, array $data, User $actor): void
    {
        $account = $worker->account;

        $this->ensureAccountIsActive($account);
        $this->ensureCanChange($worker);

        DB::transaction(function () use ($worker, $account, $data, $actor): void {
            $added = (int) $data['copies'] - $worker->copies;

            if ($added > 0) {
                $this->ensureThereIsRoom($account, $added, $actor);
            }

            $previous = $worker->domain;
            $domain = $this->websiteOf($account, $data['domain_id']);
            $this->fill($worker, $domain, $data);

            if (! $worker->isDirty()) {
                return;
            }

            $this->ensureWebsiteCanChange($worker, $domain);
            $this->ensurePathsAreFree($worker, $domain);

            $onlyName = array_keys($worker->getDirty()) === ['name'];
            $pathsChanged = $worker->isDirty(['domain_id', 'path']);

            $worker->save();

            // Its name is only shown in the panel.
            if (! $onlyName && $worker->enabled) {
                $this->dispatcher->sync($worker, $actor);
                $this->reapplyWebsites($pathsChanged && $worker->answersVisitors() ? [$domain, $previous] : [], $actor);
            }

            $this->audit->record('worker.updated', $worker, $this->describe($worker), $actor);
        });
    }

    /**
     * Pause a process, which stops it, or start it again.
     *
     * @throws ValidationException
     */
    public function setEnabled(Worker $worker, bool $enabled, User $actor): void
    {
        $this->ensureAccountIsActive($worker->account);
        $this->ensureCanChange($worker);

        if ($worker->enabled === $enabled) {
            return;
        }

        DB::transaction(function () use ($worker, $enabled, $actor): void {
            $worker->forceFill(['enabled' => $enabled])->save();

            $this->dispatcher->sync($worker, $actor);
            $this->reapplyWebsites($worker->kind === WorkerKind::Reverb ? [$worker->domain] : [], $actor);

            $this->audit->record($enabled ? 'worker.resumed' : 'worker.paused', $worker, $this->describe($worker), $actor);
        });
    }

    /**
     * Start a process again after the account changed its code: each copy
     * finishes its job first.
     *
     * @throws ValidationException
     */
    public function restart(Worker $worker, User $actor): void
    {
        $this->ensureAccountIsActive($worker->account);
        $this->ensureCanChange($worker);

        if (! $worker->enabled) {
            throw ValidationException::withMessages(['worker' => __('Resume the process first.')]);
        }

        DB::transaction(function () use ($worker, $actor): void {
            // One the server does not have as it is set is set up again.
            if ($worker->status === WorkerStatus::Failed) {
                $this->dispatcher->sync($worker, $actor);
            } else {
                $this->dispatcher->restart($worker, $actor);
            }

            $this->audit->record('worker.restarted', $worker, $this->describe($worker), $actor);
        });
    }

    /**
     * Restart the processes of the website, after a deploy of its code.
     * Returns how many.
     */
    public function restartOf(Domain $domain, User $actor): int
    {
        if ($domain->account->status !== AccountStatus::Active) {
            return 0;
        }

        $workers = $domain->workers()
            ->where('enabled', true)
            ->where('status', '!=', WorkerStatus::Restoring)
            ->orderBy('id')
            ->get();

        $workers->each(fn (Worker $worker) => $this->restart($worker, $actor));

        return $workers->count();
    }

    /**
     * Stop a process and delete it.
     */
    public function delete(Worker $worker, User $actor): void
    {
        DB::transaction(function () use ($worker, $actor): void {
            $domain = $worker->domain;
            $answered = $worker->answersVisitors();

            $this->audit->record('worker.deleted', $worker, $this->describe($worker), $actor);
            $this->dispatcher->remove($worker, $actor);

            $worker->delete();

            $this->reapplyWebsites($answered ? [$domain] : [], $actor);
        });
    }

    /**
     * Whether the server has the process as it is set, once the agent
     * finished the task it waits for. An earlier one says nothing anymore.
     */
    public function applyTaskResult(Task $task): void
    {
        if (! in_array($task->action, ['worker.apply', 'worker.restart', 'worker.remove'], true)
            || ! in_array($task->status, [TaskStatus::Success, TaskStatus::Failed], true)) {
            return;
        }

        Worker::query()
            ->where('task_id', $task->id)
            ->where('status', WorkerStatus::Pending)
            ->first()
            ?->forceFill(['status' => $task->status === TaskStatus::Success ? WorkerStatus::Active : WorkerStatus::Failed])
            ->save();
    }

    /**
     * The processes of the account for its backups, by website, so a
     * restore can bring them back. Their files are in the account's files.
     *
     * @return list<array{domain: string, name: string, kind: string, command: string|null, folder: string, path: string|null, copies: int, enabled: bool}>
     */
    public function backupSettings(User $account): array
    {
        return array_values($account->workers()->with('domain')->orderBy('id')->get()->map(fn (Worker $worker): array => [
            'domain' => $worker->domain->name,
            'name' => $worker->name,
            'kind' => $worker->kind->value,
            'command' => $worker->command,
            'folder' => $worker->folder,
            'path' => $worker->path,
            'copies' => $worker->copies,
            'enabled' => $worker->enabled,
        ])->all());
    }

    /**
     * Bring back the processes of a backup's settings that the account does
     * not have now, as {@see backupSettings()} wrote them, within its
     * package. They wait (Restoring) until the restore has put their files
     * back, when startRestored() starts them. Returns what was left out,
     * with why.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings): array
    {
        $skipped = [];

        foreach ((array) ($settings['workers'] ?? []) as $saved) {
            if (! is_array($saved)) {
                continue;
            }

            $name = is_string($saved['name'] ?? null) ? $saved['name'] : '';
            $what = __('The background process “:name”', ['name' => $name]);
            $validator = Validator::make($saved, WorkerRequest::workerRules(), WorkerRequest::workerMessages());

            if ($validator->fails()) {
                $skipped[] = $what.': '.$validator->errors()->first();

                continue;
            }

            $domain = is_string($saved['domain'] ?? null)
                ? $account->domains()->where('name', $saved['domain'])->first()
                : null;

            if ($domain === null || ! $domain->hasOwnFolder()) {
                $skipped[] = $what.': '.__('Its domain did not come back.');

                continue;
            }

            $isReverb = $saved['kind'] === WorkerKind::Reverb->value;
            $worker = $this->fill(new Worker, $domain, [
                ...$saved,
                'command' => $isReverb ? null : $saved['command'],
                'path' => $isReverb ? ($saved['path'] ?? null) : null,
                'copies' => $isReverb ? 1 : $saved['copies'],
            ]);
            $worker->account()->associate($account);

            // One the account has now stays as it is.
            if ($domain->workers()->where($worker->only(['kind', 'command', 'folder', 'path']))->exists()) {
                continue;
            }

            try {
                $this->ensureThereIsRoom($account, $worker->copies, null);
                $this->ensurePathsAreFree($worker, $domain);
            } catch (ValidationException $exception) {
                $skipped[] = $what.': '.collect($exception->errors())->flatten()->first();

                continue;
            }

            $enabled = ($saved['enabled'] ?? true) !== false;

            $worker->forceFill([
                'enabled' => $enabled,
                'status' => $enabled ? WorkerStatus::Restoring : WorkerStatus::Active,
            ])->save();
        }

        return $skipped;
    }

    /**
     * Start the processes a restore brought back, now that it put their
     * files back, and lead the paths of Reverb to it. Returns how many.
     */
    public function startRestored(User $account, ?User $actor): int
    {
        $workers = $account->workers()->where('status', WorkerStatus::Restoring)->with('domain')->orderBy('id')->get();

        if ($workers->isEmpty()) {
            return 0;
        }

        DB::transaction(function () use ($workers, $actor): void {
            $websites = [];

            foreach ($workers as $worker) {
                $this->dispatcher->sync($worker, $actor);

                if ($worker->answersVisitors()) {
                    $websites[] = $worker->domain;
                }
            }

            $this->reapplyWebsites($websites, $actor);
        });

        return $workers->count();
    }

    /**
     * Compare every process that is on with what the server runs, for the
     * config-drift scan.
     */
    public function checkAll(?User $actor = null): int
    {
        return $this->eachEnabled(fn (Worker $worker) => $this->dispatcher->check($worker, $actor));
    }

    /**
     * Write every process that is on to the server again, for a rebuild. One
     * that did not change keeps running.
     */
    public function reapplyAll(?User $actor = null): int
    {
        return $this->eachEnabled(fn (Worker $worker) => $this->dispatcher->sync($worker, $actor));
    }

    /**
     * Bring the server in line with process id again after its files
     * drifted, from its settings now: one that was deleted or paused since
     * the check goes.
     *
     * @param  array<string, mixed>  $params  Those of the check.
     */
    public function rewrite(User $account, array $params, ?User $actor): void
    {
        $id = (int) ($params['id'] ?? 0);
        $worker = $account->workers()->find($id);

        if ($worker === null) {
            $gone = new Worker;
            $gone->id = $id;
            $gone->setRelation('account', $account);

            $this->dispatcher->remove($gone, $actor);

            return;
        }

        $this->dispatcher->sync($worker, $actor);
    }

    /**
     * @param  callable(Worker): void  $queue
     */
    private function eachEnabled(callable $queue): int
    {
        $queued = 0;

        Worker::query()
            ->where('enabled', true)
            ->where('status', '!=', WorkerStatus::Restoring)
            ->whereHas('domain', fn ($query) => $query->where('status', '!=', DomainStatus::Deleting))
            ->whereHas('account', fn ($query) => $query->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended]))
            ->with(['account', 'domain'])
            ->eachById(function (Worker $worker) use ($queue, &$queued): void {
                $queue($worker);
                $queued++;
            });

        return $queued;
    }

    /**
     * Apply each of the websites again, once.
     *
     * @param  list<Domain>  $websites
     */
    private function reapplyWebsites(array $websites, ?User $actor): void
    {
        foreach (collect($websites)->unique('id') as $website) {
            // Its processes changed since they were read.
            $website->unsetRelation('workers');

            if ($website->status !== DomainStatus::Deleting) {
                $this->domains->reapplyWebsite($website, $actor);
            }
        }
    }

    /**
     * @param  array<string, mixed>  $data
     */
    private function fill(Worker $worker, Domain $domain, array $data): Worker
    {
        $worker->fill([
            'name' => $data['name'],
            'kind' => $data['kind'],
            'command' => $data['command'] ?? null,
            'folder' => $data['folder'],
            'path' => $data['path'] ?? null,
            'copies' => (int) $data['copies'],
        ]);
        $worker->domain()->associate($domain);

        return $worker;
    }

    /**
     * @return array<string, mixed>
     */
    private function describe(Worker $worker): array
    {
        return [
            'name' => $worker->name,
            'domain' => $worker->domain->name,
            'command' => $worker->kind === WorkerKind::Reverb ? 'Reverb' : $worker->command,
            'folder' => $worker->folder,
            'copies' => $worker->copies,
            'username' => $worker->account->username,
        ];
    }

    /**
     * The account's website a process may belong to.
     *
     * @throws ValidationException
     */
    private function websiteOf(User $account, mixed $domainId): Domain
    {
        $domain = $account->domains()->whereKey($domainId)->first();

        if ($domain === null || ! $domain->hasOwnFolder() || $domain->status === DomainStatus::Deleting) {
            throw ValidationException::withMessages(['domain_id' => __('Choose one of your domains with a folder of its own.')]);
        }

        return $domain;
    }

    /**
     * The website of a Reverb process is applied again with it.
     *
     * @throws ValidationException
     */
    private function ensureWebsiteCanChange(Worker $worker, Domain $domain): void
    {
        if ($worker->kind === WorkerKind::Reverb) {
            $this->domains->ensureWebSettingsCanChange($domain, 'domain_id');
        }
    }

    /**
     * Refuse the paths of a Reverb process that something else of its
     * website answers.
     *
     * @throws ValidationException
     */
    private function ensurePathsAreFree(Worker $worker, Domain $domain): void
    {
        $paths = $worker->paths();

        if ($paths === []) {
            return;
        }

        // Changes of the website's rules wait for this one, and the other
        // way around.
        $website = Domain::query()->lockForUpdate()->findOrFail($domain->id);

        $rules = [
            ...$website->routes()->pluck('path')->all(),
            ...array_column(NginxRules::staticFolders($website), 'path'),
        ];

        if (($taken = array_values(array_intersect($paths, $rules))) !== []) {
            throw ValidationException::withMessages(['path' => __('The Nginx rules of this website use :path already. Choose another path.', ['path' => $taken[0]])]);
        }

        $others = $website->workers()->whereKeyNot($worker->id)->get()->flatMap(fn (Worker $other): array => $other->paths())->all();

        if (($taken = array_values(array_intersect($paths, $others))) !== []) {
            throw ValidationException::withMessages(['path' => __('Another background process answers :path of this website already. Choose another path.', ['path' => $taken[0]])]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureAccountIsActive(User $account): void
    {
        if (! $account->hasRole(Role::User) || $account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages(['worker' => __('Background processes can only be changed while the account is active.')]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureCanChange(Worker $worker): void
    {
        if ($worker->status === WorkerStatus::Restoring) {
            throw ValidationException::withMessages(['worker' => __('The background process starts once the restore is done.')]);
        }

        if ($worker->domain->status === DomainStatus::Deleting) {
            throw ValidationException::withMessages(['worker' => __('This domain is being deleted.')]);
        }
    }

    /**
     * Refuse the copies the account's package has no room for. The account's
     * row stays locked until they are saved, so two requests cannot both take
     * the last free place.
     *
     * @throws ValidationException
     */
    private function ensureThereIsRoom(User $account, int $copies, ?User $actor): void
    {
        $locked = User::query()->with('package')->lockForUpdate()->findOrFail($account->id);
        $limits = AccountLimits::for($locked);
        $wanted = (int) $limits->usage('workers') + $copies;
        $limit = $limits->limit('workers');
        $own = $actor?->is($account) === true;

        $message = match (true) {
            $limit !== null && $wanted > $limit => match (true) {
                $limit === 0 && $own => __('Your package does not include background processes. Ask your provider for a package that does.'),
                $limit === 0 => __("This account's package does not include background processes."),
                $own => __('Your package allows :limit background processes, all copies together. Remove one or ask your provider for a bigger package.', ['limit' => $limit]),
                default => __("This account's package allows :limit background processes, all copies together.", ['limit' => $limit]),
            },
            $wanted > self::MAX_WORKERS => __('An account can have at most :max background processes, all copies together. Remove one first.', ['max' => self::MAX_WORKERS]),
            default => null,
        };

        if ($message !== null) {
            throw ValidationException::withMessages(['copies' => $message]);
        }
    }
}
