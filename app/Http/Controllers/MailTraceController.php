<?php

namespace App\Http\Controllers;

use App\Models\MailDelivery;
use App\Services\MailTraceService;
use App\Support\MailTraceView;
use Illuminate\Http\Request;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

/**
 * What became of emails: of every one for administrators, of those of its
 * hosting accounts for a reseller, and of its own for a hosting account.
 * {@see MailTraceView} decides what each of them sees.
 */
class MailTraceController extends Controller
{
    /**
     * The periods to choose from, in days.
     */
    private const PERIODS = [1, 7, MailTraceService::KEEP_DAYS];

    public function index(Request $request, MailTraceService $trace): Response
    {
        $validated = $request->validate([
            'search' => ['nullable', 'string', 'max:255'],
            'direction' => ['nullable', Rule::in(['sent', 'received'])],
            'status' => ['nullable', Rule::in(['delivered', 'waiting', 'failed'])],
            'days' => ['nullable', 'integer', Rule::in(self::PERIODS)],
        ]);

        $filters = [
            'search' => trim((string) ($validated['search'] ?? '')),
            'direction' => (string) ($validated['direction'] ?? ''),
            'status' => (string) ($validated['status'] ?? ''),
            'days' => (int) ($validated['days'] ?? MailTraceService::KEEP_DAYS),
        ];

        $trace->refresh();

        $user = $request->user();
        $view = MailTraceView::for($user);

        return Inertia::render('email-delivery/index', [
            'scope' => match (true) {
                $user->isAdmin() => 'admin',
                $user->isReseller() => 'reseller',
                default => 'user',
            },
            'deliveries' => $view->deliveries($filters)
                ->paginate(50)
                ->withQueryString()
                ->through(fn (MailDelivery $delivery): array => $view->present($delivery)),
            'filters' => $filters,
            'keep_days' => MailTraceService::KEEP_DAYS,
        ]);
    }
}
