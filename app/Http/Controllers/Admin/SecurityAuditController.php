<?php

namespace App\Http\Controllers\Admin;

use App\Concerns\ReadsFromAgent;
use App\Http\Controllers\Controller;
use App\Services\SecurityToolsService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The admin Security audit page: what Lynis thinks of the server's own
 * settings. It only reports; nothing on the server is changed.
 */
class SecurityAuditController extends Controller
{
    use ReadsFromAgent;

    public function __construct(private SecurityToolsService $tools) {}

    public function index(): Response
    {
        return Inertia::render('admin/security-audit/index', [
            'audit' => fn (): ?array => $this->fromAgent($this->tools->audit(...)),
            'job' => fn (): ?array => $this->fromAgent(fn (): ?array => $this->tools->job(SecurityToolsService::LYNIS)),
        ]);
    }

    /**
     * Turn the weekly audit on or off.
     */
    public function update(Request $request): RedirectResponse
    {
        $request->validate(['enabled' => ['required', 'boolean']]);

        $enabled = $request->boolean('enabled');
        $this->tools->setAudit($enabled, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => $enabled
            ? __('Lynis is being installed; the first audit starts by itself.')
            : __('The weekly security audit is off. The last report stays.')]);

        return back();
    }

    /**
     * Run an audit now.
     */
    public function run(Request $request): RedirectResponse
    {
        $this->tools->runAudit($request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The security audit has started; it takes a minute or two.')]);

        return back();
    }
}
