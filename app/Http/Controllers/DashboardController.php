<?php

namespace App\Http\Controllers;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\Role;
use App\Enums\TaskStatus;
use App\Models\Announcement;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\Task;
use App\Models\User;
use App\Services\AnnouncementService;
use App\Services\DnsService;
use App\Services\DnsSourceService;
use App\Services\ImpersonationService;
use App\Services\ProcessService;
use App\Services\UsageStatisticsService;
use App\Support\AccountLimits;
use App\Support\ResellerLimits;
use App\Support\ServerMode;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

class DashboardController extends Controller
{
    /**
     * Show the dashboard: the features of the account's role, which the
     * page takes from the menu, and beside them what the account asks for
     * most. Admins get counts for the whole server, recent activity and
     * live server information from the agent (deferred, so a slow agent
     * never blocks the page); resellers get their accounts and what they
     * use and give out against their reseller package; hosting accounts get
     * the facts of their hosting and what their package allows.
     */
    public function __invoke(Request $request, AgentClient $agent, UsageStatisticsService $statistics, ProcessService $processes, AnnouncementService $announcements): Response
    {
        $user = $request->user();
        $props = [];

        if (! $user->isAdmin()) {
            $props['announcements'] = $announcements->receivedBy($user)
                ->where('created_at', '>=', now()->subDays(30))
                ->limit(3)
                ->get()
                ->map(fn (Announcement $announcement): array => [
                    'id' => $announcement->id,
                    'subject' => $announcement->subject,
                    'body' => $announcement->body,
                    'created_at' => $announcement->created_at?->toIso8601String(),
                ]);
        }

        if ($user->isAdmin() && ServerMode::isDnsServer()) {
            $props['dnsServer'] = Inertia::defer(fn (): array => $this->dnsServerStats());
            $props['recentActivity'] = $this->recentActivity();
            $props['systemInfo'] = Inertia::defer(fn (): array => $this->systemInfo($agent));
        } elseif ($user->isAdmin()) {
            $props['stats'] = $this->serverStats();
            $props['serverAddress'] = config('hosting.public_ip');
            $props['recentActivity'] = $this->recentActivity();
            $props['systemInfo'] = Inertia::defer(fn (): array => $this->systemInfo($agent));
        } elseif ($user->isReseller()) {
            $user->loadMissing('resellerPackage');

            $props['stats'] = ['accounts' => $this->countByStatus(User::query()->where('owner_id', $user->id)->where('role', Role::User))];
            $props['resellerLimits'] = ResellerLimits::for($user)->toArray();
            $props['account'] = [
                'nameservers' => $user->resellerSetting?->nameservers ?: app(DnsService::class)->nameservers(),
                'previous_login' => $this->previousLogin($request, $user),
            ];
        } elseif ($user->hasRole(Role::User)) {
            $props['stats'] = ['domains' => $this->countByStatus($user->domains()->getQuery())];
            $props['account'] = $this->accountFacts($request, $user);
            $props['limits'] = AccountLimits::for($user)->toArray();
            $props['usageHistory'] = $statistics->history([$user->id]);
            $props['resourceUsage'] = Inertia::defer(fn (): ?array => $processes->accountUsage($user));
        }

        return Inertia::render('dashboard', $props);
    }

    /**
     * What a hosting account needs to set up a website, an FTP program or a
     * domain at its registrar.
     *
     * @return array{home: string, ip_address: string|null, nameservers: list<string>, main_domain: array{display_name: string, ssl_active: bool}|null, previous_login: array{ip_address: string|null, created_at: string}|null}
     */
    private function accountFacts(Request $request, User $user): array
    {
        $mainDomain = $user->domains()->where('is_primary', true)->first();

        return [
            'home' => '/home/'.$user->username,
            'ip_address' => $user->ipv4Address->address ?? config('hosting.public_ip'),
            'nameservers' => app(DnsService::class)->nameserversFor($user),
            'main_domain' => $mainDomain === null ? null : [
                'display_name' => $mainDomain->display_name,
                'ssl_active' => $mainDomain->hasActiveSsl(),
            ],
            'previous_login' => $this->previousLogin($request, $user),
        ];
    }

    /**
     * The account's login before the current one, so that its owner notices
     * one that was someone else's. Whoever signed in as the account is not
     * in its logins, and sees the last.
     *
     * @return array{ip_address: string|null, created_at: string}|null
     */
    private function previousLogin(Request $request, User $user): ?array
    {
        $login = AuditLog::query()
            ->where('subject_type', $user->getMorphClass())
            ->where('subject_id', $user->id)
            ->where('action', 'auth.login')
            ->latest('created_at')
            ->latest('id')
            ->skip(app(ImpersonationService::class)->impersonator($request) === null ? 1 : 0)
            ->first();

        return $login === null ? null : [
            'ip_address' => $login->ip_address,
            'created_at' => $login->created_at->toIso8601String(),
        ];
    }

    /**
     * What a DNS server answers for, or why it is not known.
     *
     * @return array{servers: int, waiting: int, silent: int, domains: int, clashes: int}|array{error: string}
     */
    private function dnsServerStats(): array
    {
        try {
            $status = app(DnsSourceService::class)->status();
        } catch (AgentException $exception) {
            report($exception);

            return ['error' => __('The server agent could not be reached.')];
        }

        $sources = collect($status['sources']);

        return [
            'servers' => $sources->count(),
            'waiting' => $sources->where('joined', false)->count(),
            'silent' => $sources->where('joined', true)->where('reachable', false)->count(),
            'domains' => count($status['zones']),
            'clashes' => count($status['clashes']),
        ];
    }

    /**
     * @return array{accounts: array<string, int>, domains: array<string, int>, tasks: array{active: int, failed_24h: int, total_24h: int}}
     */
    private function serverStats(): array
    {
        $since = now()->subDay();

        return [
            'accounts' => $this->countByStatus(User::query()->where('role', Role::User)),
            'domains' => $this->countByStatus(Domain::query()),
            'tasks' => [
                'active' => Task::query()->whereIn('status', [TaskStatus::Queued, TaskStatus::Running])->count(),
                'failed_24h' => Task::query()->where('status', TaskStatus::Failed)->where('created_at', '>=', $since)->count(),
                'total_24h' => Task::query()->where('created_at', '>=', $since)->count(),
            ],
        ];
    }

    /**
     * The number of rows per status, plus their total.
     *
     * @param  Builder<covariant \Illuminate\Database\Eloquent\Model>  $query
     * @return array<string, int>
     */
    private function countByStatus(Builder $query): array
    {
        $counts = $query->toBase()
            ->selectRaw('status, count(*) as aggregate')
            ->groupBy('status')
            ->pluck('aggregate', 'status')
            ->map(fn (mixed $count): int => (int) $count)
            ->all();

        return ['total' => array_sum($counts), ...$counts];
    }

    /**
     * @return list<array{id: int, action: string, actor: string|null, created_at: string}>
     */
    private function recentActivity(): array
    {
        $logs = AuditLog::query()
            ->with('actor:id,username')
            ->latest('created_at')
            ->limit(6)
            ->get()
            ->map(fn (AuditLog $log): array => [
                'id' => $log->id,
                'action' => $log->action,
                'actor' => $log->actor?->username,
                'created_at' => $log->created_at->toIso8601String(),
            ]);

        return array_values($logs->all());
    }

    /**
     * @return array{data: array<string, mixed>|null, error: string|null}
     */
    private function systemInfo(AgentClient $agent): array
    {
        try {
            return ['data' => $agent->call('system.info'), 'error' => null];
        } catch (AgentException $exception) {
            report($exception);

            return ['data' => null, 'error' => __('The server agent could not be reached.')];
        }
    }
}
