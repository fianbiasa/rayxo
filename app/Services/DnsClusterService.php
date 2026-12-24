<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\TaskStatus;
use App\Models\DnsNode;
use App\Models\Setting;
use App\Models\Task;
use App\Models\User;
use App\Support\DnsJoinCode;
use App\Support\NotificationEvents;
use Illuminate\Support\Facades\Cache;
use Illuminate\Validation\ValidationException;

/**
 * The DNS servers this hosting server shares its zones with. They are
 * optional: without any, this server answers for its zones alone. This
 * server stays the one place its zones are changed; the agent hands every
 * change on, and a DNS server is joined with a code made on it.
 */
class DnsClusterService
{
    /**
     * The most DNS servers one server shares its zones with; the agent
     * refuses more.
     */
    public const MAX_NODES = 8;

    /**
     * What was wrong at the last check, per DNS server, so that only what
     * is still wrong at the next one raises an alert.
     */
    public const TROUBLE = 'dns.cluster_trouble';

    private const APPLY = 'dns.cluster_apply';

    public function __construct(
        private AgentClient $agent,
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private NotificationService $notifications,
    ) {}

    /**
     * Whether this server shares its zones at all.
     */
    public function enabled(): bool
    {
        return DnsNode::query()->exists();
    }

    /**
     * The name the DNS servers know this server by: its hostname when it
     * joined the first of them. A later hostname does not change it.
     */
    public function serverName(): string
    {
        $joined = DnsNode::query()->value('server');

        return is_string($joined) ? $joined : strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST));
    }

    /**
     * Join the DNS server that made the code, or follow the new code of one
     * that is already joined.
     *
     * @throws ValidationException
     */
    public function join(string $text, User $actor): DnsNode
    {
        $code = DnsJoinCode::decode($text);

        if ($code === null) {
            $this->refuse(__('This is not a complete join code. Copy it again from the panel of the DNS server.'));
        }

        if ($code->server !== $this->serverName()) {
            $this->refuse(__('This code is for :other, but the DNS servers know this server as :name. Add a server named :name on the DNS server and use its code.', [
                'other' => $code->server,
                'name' => $this->serverName(),
            ]));
        }

        if ($code->address === config('hosting.public_ip')) {
            $this->refuse(__('This code comes from this server itself. A DNS server has to be another server.'));
        }

        $node = DnsNode::query()->firstWhere('name', $code->node) ?? new DnsNode;

        if (DnsNode::query()->where('address', $code->address)->whereKeyNot($node->id ?? 0)->exists()) {
            $this->refuse(__('Another DNS server with the address :address is already joined. Remove that one first.', ['address' => $code->address]));
        }

        if (! $node->exists && DnsNode::query()->count() >= self::MAX_NODES) {
            $this->refuse(__('A server can share its zones with at most :count DNS servers.', ['count' => self::MAX_NODES]));
        }

        $node->fill([
            'name' => $code->node,
            'address' => $code->address,
            'server' => $code->server,
            'key_name' => $code->keyName,
            'secret' => $code->secret,
        ])->save();

        $this->audit->record('dns.cluster_joined', null, ['server' => $node->name, 'address' => $node->address], $actor);
        $this->apply($actor);

        return $node;
    }

    /**
     * Stop sharing the zones with a DNS server. It keeps the last copy it
     * has until this server is removed there.
     */
    public function leave(DnsNode $node, User $actor): void
    {
        $node->delete();

        $this->audit->record('dns.cluster_left', null, ['server' => $node->name, 'address' => $node->address], $actor);
        $this->apply($actor);
    }

    /**
     * Have the agent share this server's zones with exactly the DNS servers
     * joined.
     */
    public function apply(?User $actor = null): Task
    {
        return $this->tasks->dispatch(self::APPLY, [
            'server' => $this->serverName(),
            'nodes' => DnsNode::query()->orderBy('id')->get()->map(fn (DnsNode $node): array => [
                'name' => $node->name,
                'address' => $node->address,
                'key_name' => $node->key_name,
                'secret' => $node->secret,
            ])->all(),
        ], null, $actor);
    }

    /**
     * How the last change of the DNS servers went; null without one, or
     * once it is done.
     *
     * @return array{status: string, error: string|null}|null
     */
    public function change(): ?array
    {
        $task = Task::query()->where('action', self::APPLY)->latest()->latest('id')->first();

        return $task === null || $task->status === TaskStatus::Success
            ? null
            : ['status' => $task->status->value, 'error' => $task->error];
    }

    /**
     * What every DNS server answers for the zones of this server.
     *
     * @return array{zones: int, nodes: list<array{name: string, reachable: bool, synced: int, problems: list<array{zone: string, state: string, serial: int, node_serial: int}>, problem_count: int}>}
     *
     * @throws AgentException
     */
    public function status(): array
    {
        $status = $this->agent->call('dns.cluster_status', [], 90);
        $nodes = [];

        foreach ((array) ($status['nodes'] ?? []) as $node) {
            if (! is_array($node)) {
                continue;
            }

            /** @var list<array{zone: string, state: string, serial: int, node_serial: int}> $problems */
            $problems = array_values(array_filter((array) ($node['problems'] ?? []), is_array(...)));

            $nodes[] = [
                'name' => (string) ($node['name'] ?? ''),
                'reachable' => ($node['reachable'] ?? false) === true,
                'synced' => (int) ($node['synced'] ?? 0),
                'problems' => $problems,
                'problem_count' => (int) ($node['problem_count'] ?? 0),
            ];
        }

        return ['zones' => (int) ($status['zones'] ?? 0), 'nodes' => $nodes];
    }

    /**
     * Tell the administrators about a DNS server that does not answer, or
     * that answers for a zone differently than this server. A copy that
     * lags for a moment is normal, so only what was already wrong at the
     * last check counts.
     */
    public function check(): void
    {
        if (! $this->enabled()) {
            Setting::query()->where('key', self::TROUBLE)->delete();

            return;
        }

        try {
            $status = $this->status();
        } catch (AgentException) {
            // The agent is busy or restarting; the next check tells more.
            return;
        }

        $before = Setting::query()->firstWhere('key', self::TROUBLE)?->value;
        $trouble = [];

        foreach ($status['nodes'] as $node) {
            $name = $node['name'];
            $last = is_array($before) && is_array($before[$name] ?? null) ? $before[$name] : [];

            $trouble[$name] = [
                'silent' => ! $node['reachable'],
                'zones' => array_column($node['problems'], 'zone'),
            ];

            if (! $node['reachable']) {
                if (($last['silent'] ?? false) === true) {
                    $this->alert($name, 'silent', fn (): array => [
                        __('DNS server :name does not answer', ['name' => $name]),
                        __('This server shares its DNS zones with :name, but it has not answered for several minutes. The other nameservers of your domains keep answering. See the DNS cluster page.', ['name' => $name]),
                    ]);
                }

                continue;
            }

            Cache::forget('alert:'.$this->alertKey($name, 'silent'));

            $wrong = array_values(array_intersect($trouble[$name]['zones'], (array) ($last['zones'] ?? [])));

            if ($wrong === []) {
                if ($trouble[$name]['zones'] === []) {
                    Cache::forget('alert:'.$this->alertKey($name, 'zones'));
                }

                continue;
            }

            $this->alert($name, 'zones', fn (): array => [
                __('DNS server :name gives other answers', ['name' => $name]),
                __('DNS server :name does not answer like this server for :count domain(s), such as :domain. See the DNS cluster page.', [
                    'name' => $name,
                    'count' => count($wrong),
                    'domain' => $wrong[0],
                ]),
            ]);
        }

        Setting::query()->updateOrCreate(['key' => self::TROUBLE], ['value' => $trouble]);
    }

    /**
     * @param  \Closure(): array{0: string, 1: string}  $message
     */
    private function alert(string $node, string $kind, \Closure $message): void
    {
        $this->notifications->toAdmins(NotificationEvents::DNS_CLUSTER, $message, $this->alertKey($node, $kind));
    }

    private function alertKey(string $node, string $kind): string
    {
        return 'dns-cluster:'.$node.':'.$kind;
    }

    /**
     * @throws ValidationException
     */
    private function refuse(string $message): never
    {
        throw ValidationException::withMessages(['code' => $message]);
    }
}
