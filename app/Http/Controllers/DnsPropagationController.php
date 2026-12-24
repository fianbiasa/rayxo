<?php

namespace App\Http\Controllers;

use App\Agent\AgentException;
use App\Models\DnsRecord;
use App\Models\DnsZone;
use App\Services\DnsPropagationService;
use Illuminate\Http\JsonResponse;
use Illuminate\Support\Facades\Gate;

/**
 * Whether the world has a record, or the domain's nameservers, as the panel
 * has them.
 */
class DnsPropagationController extends Controller
{
    public function __construct(private DnsPropagationService $propagation) {}

    public function zone(DnsZone $dnsZone): JsonResponse
    {
        return $this->check($dnsZone, null);
    }

    public function record(DnsRecord $dnsRecord): JsonResponse
    {
        return $this->check($dnsRecord->zone, $dnsRecord);
    }

    private function check(DnsZone $zone, ?DnsRecord $record): JsonResponse
    {
        Gate::authorize('update', $zone);

        try {
            return response()->json($this->propagation->check($zone, $record));
        } catch (AgentException $exception) {
            report($exception);

            return response()->json(['message' => __('The check did not finish. Try again in a moment.')], 503);
        }
    }
}
