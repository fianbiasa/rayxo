<?php

namespace App\Http\Controllers;

use App\Services\SshService;
use App\Services\TerminalService;
use App\Support\AccountLimits;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

class TerminalController extends Controller
{
    public function __construct(
        private TerminalService $terminal,
        private SshService $ssh,
    ) {}

    /**
     * The signed-in account's terminal, or why it has none.
     */
    public function index(Request $request): Response
    {
        $account = $request->user();

        return Inertia::render('terminal/index', [
            'access' => [
                'allowed' => AccountLimits::for($account)->allowsSsh(),
                'active' => $this->ssh->isActive($account),
                'pending' => $this->ssh->syncState($account)['pending'],
            ],
        ]);
    }

    /**
     * A ticket for one terminal of the signed-in account. The browser shows
     * it in the WebSocket's first message, never in an address.
     *
     * @throws ValidationException
     */
    public function store(Request $request): JsonResponse
    {
        $account = $request->user();

        return response()
            ->json([
                'ticket' => $this->terminal->open($account, $request->getSchemeAndHttpHost(), $account),
                'path' => TerminalService::PATH,
            ])
            ->header('Cache-Control', 'no-store');
    }
}
