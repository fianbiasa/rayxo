<?php

namespace App\Http\Controllers\Admin\DnsServer;

use App\Agent\AgentException;
use App\Http\Controllers\Controller;
use App\Http\Requests\Admin\UpdateDnsInfoPageRequest;
use App\Services\DnsInfoPageService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;

/**
 * What visitors see at the host name of a DNS server, set on the Server
 * Settings page.
 */
class InfoPageController extends Controller
{
    public function __invoke(UpdateDnsInfoPageRequest $request, DnsInfoPageService $page): RedirectResponse
    {
        try {
            $page->update((string) $request->validated('name'), (string) $request->validated('website'), $request->user());
        } catch (AgentException $exception) {
            report($exception);

            throw ValidationException::withMessages(['name' => __('The information page could not be changed: :detail', ['detail' => Str::limit($exception->getMessage(), 300)])]);
        }

        Inertia::flash('toast', ['type' => 'success', 'message' => __('Information page saved.')]);

        return back();
    }
}
