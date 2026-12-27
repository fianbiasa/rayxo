<?php

namespace App\Http\Controllers;

use App\Enums\WorkerKind;
use App\Enums\WwwMode;
use App\Http\Requests\WorkerRequest;
use App\Models\Domain;
use App\Models\User;
use App\Models\Worker;
use App\Services\WorkerService;
use App\Services\WorkerStateService;
use App\Support\AccountLimits;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The background processes of the signed-in account: commands that keep
 * running, such as a queue worker, and Laravel Reverb.
 */
class WorkerController extends Controller
{
    public function __construct(
        private WorkerService $workers,
        private WorkerStateService $states,
    ) {}

    /**
     * List the account's processes and how each is doing. What one of them
     * printed is sent when asked for.
     */
    public function index(Request $request): Response
    {
        /** @var User $account */
        $account = $request->user();

        return Inertia::render('workers/index', [
            'workers' => $account->workers()
                ->with('domain')
                ->orderBy('id')
                ->get()
                ->map(fn (Worker $worker): array => [
                    'id' => $worker->id,
                    'name' => $worker->name,
                    'kind' => $worker->kind->value,
                    'command' => $worker->command,
                    'folder' => $worker->folder,
                    'path' => $worker->path,
                    'copies' => $worker->copies,
                    'enabled' => $worker->enabled,
                    'status' => $worker->status->value,
                    'domain_id' => $worker->domain_id,
                    'domain' => $worker->domain->display_name,
                    'php_version' => $worker->domain->php_version,
                    'env' => $worker->kind === WorkerKind::Reverb ? $this->reverbEnv($worker->domain) : null,
                ]),
            'states' => Inertia::defer(fn (): object => (object) $this->states->of($account)),
            'domains' => $account->domains()
                ->orderBy('name')
                ->get()
                ->filter(fn (Domain $domain): bool => $domain->hasOwnFolder())
                ->map(fn (Domain $domain): array => [
                    'id' => $domain->id,
                    'name' => $domain->display_name,
                    'folder' => $this->projectFolder($domain),
                    'php_version' => $domain->php_version,
                ])
                ->values(),
            'home' => '/home/'.$account->username,
            'limits' => AccountLimits::for($account)->toArray(),
            'max_copies' => WorkerService::MAX_COPIES,
            'output' => Inertia::optional(fn (): ?array => $this->output($request, $account)),
        ]);
    }

    /**
     * Add a process and start it.
     */
    public function store(WorkerRequest $request): RedirectResponse
    {
        /** @var User $account */
        $account = $request->user();

        $worker = $this->workers->create($account, $request->validated(), $account);

        Inertia::flash('toast', ['type' => 'success', 'message' => __(':name is being started.', ['name' => $worker->name])]);

        return to_route('workers.index');
    }

    /**
     * Change a process.
     */
    public function update(WorkerRequest $request, Worker $worker): RedirectResponse
    {
        $this->workers->update($worker, $request->validated(), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __(':name was saved.', ['name' => $worker->name])]);

        return back();
    }

    /**
     * Pause a process or start it again.
     */
    public function toggle(Request $request, Worker $worker): RedirectResponse
    {
        Gate::authorize('update', $worker);

        $enabled = (bool) $request->validate(['enabled' => ['required', 'boolean']])['enabled'];

        $this->workers->setEnabled($worker, $enabled, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => $enabled
            ? __(':name is being started.', ['name' => $worker->name])
            : __(':name is being stopped.', ['name' => $worker->name])]);

        return back();
    }

    /**
     * Restart a process, so it runs the code the account changed.
     */
    public function restart(Request $request, Worker $worker): RedirectResponse
    {
        Gate::authorize('update', $worker);

        $this->workers->restart($worker, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __(':name is being restarted.', ['name' => $worker->name])]);

        return back();
    }

    /**
     * Stop a process and delete it.
     */
    public function destroy(Request $request, Worker $worker): RedirectResponse
    {
        Gate::authorize('update', $worker);

        $this->workers->delete($worker, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __(':name was deleted.', ['name' => $worker->name])]);

        return back();
    }

    /**
     * What the process asked for printed; lines are null when the server
     * could not say.
     *
     * @return array{id: int, lines: list<array{time: string, copy: int, text: string, event: string|null, code: string|null}>|null}|null
     */
    private function output(Request $request, User $account): ?array
    {
        $worker = $account->workers()->find($request->integer('worker'));

        return $worker === null ? null : ['id' => $worker->id, 'lines' => $this->states->output($worker)];
    }

    /**
     * Where an app of the website usually is: the folder above the one it
     * is served from when that is the public folder of a framework.
     */
    private function projectFolder(Domain $domain): string
    {
        $folder = (string) $domain->documentRoot();
        $parent = dirname($folder);

        return basename($folder) === 'public' && substr_count($parent, '/') > 0 ? $parent : $folder;
    }

    /**
     * What the .env of a Laravel app says of where Reverb is: at the address
     * the visitors of its website use, which leads to it.
     *
     * @return array{host: string, port: int, scheme: string}
     */
    private function reverbEnv(Domain $domain): array
    {
        $https = $domain->hasActiveSsl();

        return [
            'host' => ($domain->www_mode === WwwMode::Www ? 'www.' : '').$domain->name,
            'port' => $https ? 443 : 80,
            'scheme' => $https ? 'https' : 'http',
        ];
    }
}
