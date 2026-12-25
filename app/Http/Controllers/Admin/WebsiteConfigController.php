<?php

namespace App\Http\Controllers\Admin;

use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Http\Controllers\Controller;
use App\Models\Domain;
use App\Models\WebsiteConfig;
use App\Services\WebsiteConfigService;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * What administrators add to the Nginx and Apache configuration of one
 * website, when its owner cannot do it with the Nginx rules.
 */
class WebsiteConfigController extends Controller
{
    public function __construct(private WebsiteConfigService $configs) {}

    /**
     * List the websites of the server, those with additions first,
     * optionally filtered by their name or username.
     */
    public function index(Request $request): Response
    {
        $validated = $request->validate(['search' => ['nullable', 'string', 'max:100']]);
        $search = strtolower(trim((string) ($validated['search'] ?? '')));

        $websites = Domain::query()
            ->with(['account:id,username,status', 'config.author:id,username'])
            ->withExists('config')
            ->where('type', '!=', DomainType::Pointer)
            ->where('status', '!=', DomainStatus::Deleting)
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->where('name', 'like', "%{$search}%")
                ->orWhereHas('account', fn (Builder $query) => $query->where('username', 'like', "%{$search}%"))))
            ->orderByDesc('config_exists')
            ->orderBy('name')
            ->paginate(50)
            ->withQueryString()
            ->through(fn (Domain $website): array => [
                'id' => $website->id,
                'name' => $website->display_name,
                'account' => $website->account->username,
                'account_status' => $website->account->status->value,
                'status' => $website->status->value,
                'nginx' => trim((string) $website->config?->nginx) !== '',
                'apache' => trim((string) $website->config?->apache) !== '',
                'changed_at' => $website->config?->created_at?->toIso8601String(),
                'changed_by' => $website->config?->author?->username,
            ]);

        return Inertia::render('admin/website-configs/index', [
            'websites' => $websites,
            'filters' => ['search' => $search],
        ]);
    }

    /**
     * What is added to one website, its earlier versions, and the
     * configuration the servers have now.
     */
    public function show(Domain $domain): Response
    {
        abort_unless($domain->hasOwnFolder(), 404);

        $versions = $domain->configs()->with('author:id,username')->orderByDesc('id')->get();

        return Inertia::render('admin/website-configs/show', [
            'website' => [
                'id' => $domain->id,
                'name' => $domain->display_name,
                'account' => $domain->account->username,
                'status' => $domain->status->value,
                'app' => match (true) {
                    $domain->nodeApp?->enabled === true => 'node',
                    $domain->pythonApp?->enabled === true => 'python',
                    default => null,
                },
                'has_rules' => $domain->nginx_rules !== null || $domain->routes()->exists(),
            ],
            'config' => [
                'nginx' => (string) $domain->config?->nginx,
                'apache' => (string) $domain->config?->apache,
                'hash' => $this->configs->hash($domain->config),
            ],
            // The first is the one in use.
            'versions' => $versions->skip(1)->map(fn (WebsiteConfig $version): array => [
                'id' => $version->id,
                'nginx' => (string) $version->nginx,
                'apache' => (string) $version->apache,
                'created_at' => $version->created_at?->toIso8601String(),
                'author' => $version->author?->username,
            ])->values(),
            'generated' => Inertia::defer(fn (): ?array => $this->configs->generated($domain)),
        ]);
    }

    /**
     * Try the additions on the server and keep them once it accepts them.
     */
    public function update(Request $request, Domain $domain): RedirectResponse
    {
        abort_unless($domain->hasOwnFolder(), 404);

        $validated = $request->validate([
            'nginx' => ['present', 'nullable', 'string'],
            'apache' => ['present', 'nullable', 'string'],
            'hash' => ['required', 'string', 'size:64'],
        ]);

        foreach (['nginx', 'apache'] as $server) {
            $content = (string) $validated[$server];

            if (strlen($content) >= WebsiteConfigService::MAX_BYTES || str_contains($content, "\0") || ! mb_check_encoding($content, 'UTF-8')) {
                throw ValidationException::withMessages([$server => __('The configuration must be text of at most 64 KB.')]);
            }
        }

        $this->configs->save($domain, (string) $validated['nginx'], (string) $validated['apache'], $validated['hash'], $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The configuration of :domain is saved and in use.', ['domain' => $domain->display_name])]);

        return back();
    }
}
