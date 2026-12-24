<?php

namespace App\Http\Controllers;

use App\Models\DnsZone;
use App\Services\DnssecService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;

/**
 * Turns DNSSEC of a zone on and off, for its owner and for administrators.
 */
class DnssecController extends Controller
{
    public function __construct(private DnssecService $dnssec) {}

    public function store(Request $request, DnsZone $dnsZone): RedirectResponse
    {
        Gate::authorize('update', $dnsZone);

        $this->dnssec->enable($dnsZone, $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('DNSSEC of :domain is being turned on.', ['domain' => $dnsZone->name])]);

        return back();
    }

    public function destroy(Request $request, DnsZone $dnsZone): RedirectResponse
    {
        Gate::authorize('update', $dnsZone);

        $this->dnssec->disable($dnsZone, $request->boolean('anyway'), $request->user());

        Inertia::flash('toast', ['type' => 'success', 'message' => __('DNSSEC of :domain is being turned off.', ['domain' => $dnsZone->name])]);

        return back();
    }
}
