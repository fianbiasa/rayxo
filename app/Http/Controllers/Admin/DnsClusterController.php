<?php

namespace App\Http\Controllers\Admin;

use App\Agent\AgentException;
use App\Enums\TaskStatus;
use App\Http\Controllers\Controller;
use App\Models\DnsNode;
use App\Services\DnsClusterService;
use App\Services\DnsService;
use App\Services\NameserverCheckService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The admin DNS cluster page: the DNS servers this server shares its zones
 * with, and whether they answer like it does.
 */
class DnsClusterController extends Controller
{
    public function __construct(private DnsClusterService $cluster) {}

    /**
     * The state of the DNS servers and where the nameservers lead take a
     * moment, so they follow the page; the state is null when the agent does
     * not answer.
     */
    public function index(DnsService $dns, NameserverCheckService $nameservers): Response
    {
        return Inertia::render('admin/dns-cluster/index', [
            'server_name' => $this->cluster->serverName(),
            'public_ip' => config('hosting.public_ip') ?: null,
            'nameservers' => $dns->nameservers(),
            'nameserver_check' => Inertia::defer(fn (): ?array => DnsNode::query()->exists() ? $nameservers->check($dns->nameservers()) : null, 'nameservers'),
            'nodes' => fn (): array => DnsNode::query()->orderBy('id')->get()->map(fn (DnsNode $node): array => [
                'id' => $node->id,
                'name' => $node->name,
                'address' => $node->address,
                'joined_at' => $node->created_at?->toIso8601String(),
            ])->all(),
            'max_nodes' => DnsClusterService::MAX_NODES,
            'change' => fn (): ?array => $this->cluster->change(),
            'status' => Inertia::defer(fn (): ?array => $this->status()),
        ]);
    }

    /**
     * Join the DNS server that made the code.
     */
    public function store(Request $request): RedirectResponse
    {
        $validated = $request->validate(['code' => ['required', 'string', 'max:2000']]);
        $node = $this->cluster->join((string) $validated['code'], $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The DNS zones are now being shared with :name.', ['name' => $node->name])]);

        return back();
    }

    /**
     * Set the DNS servers up again, after that failed.
     */
    public function retry(Request $request): RedirectResponse
    {
        if (($this->cluster->change()['status'] ?? null) === TaskStatus::Failed->value) {
            $this->cluster->apply($request->user());
        }

        return back();
    }

    public function destroy(Request $request, DnsNode $dnsNode): RedirectResponse
    {
        $this->cluster->leave($dnsNode, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The DNS zones are no longer shared with :name.', ['name' => $dnsNode->name])]);

        return back();
    }

    /**
     * @return array<string, mixed>|null
     */
    private function status(): ?array
    {
        if (! $this->cluster->enabled()) {
            return null;
        }

        try {
            return $this->cluster->status();
        } catch (AgentException $exception) {
            report($exception);

            return null;
        }
    }
}
