<?php

namespace App\Http\Controllers\Admin\DnsServer;

use App\Agent\AgentException;
use App\Http\Controllers\Controller;
use App\Models\DnsSource;
use App\Rules\ValidDomain;
use App\Services\DnsSourceService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Domains page of a DNS server: every domain it answers for and its
 * records, to look at. They are changed in the panel of the server they
 * come from.
 */
class DomainController extends Controller
{
    private const PER_PAGE = 50;

    public function __construct(private DnsSourceService $sources) {}

    public function index(Request $request): Response
    {
        $search = Str::lower($request->string('search')->trim()->limit(253, '')->toString());
        $server = $request->string('server')->toString();

        try {
            $status = $this->sources->status();
        } catch (AgentException $exception) {
            report($exception);
            $status = null;
        }

        $zones = collect($status['zones'] ?? [])
            ->when($search !== '', fn ($zones) => $zones->filter(fn (array $zone): bool => str_contains($zone['name'], $search)))
            ->when($server !== '', fn ($zones) => $zones->where('source', $server))
            ->sortBy('name')
            ->values();

        $page = max(1, $request->integer('page', 1));

        return Inertia::render('admin/dns-server/domains', [
            'available' => $status !== null,
            'domains' => (new LengthAwarePaginator($zones->forPage($page, self::PER_PAGE)->values(), $zones->count(), self::PER_PAGE, $page, ['path' => $request->url()]))->withQueryString(),
            'clashes' => $status['clashes'] ?? [],
            'servers' => $this->sources->all()->pluck('name'),
            'filters' => ['search' => $search, 'server' => $server],
        ]);
    }

    /**
     * The records of one domain, as this server answers them.
     */
    public function show(string $domain): Response
    {
        try {
            $records = $this->sources->records($domain);
            $zone = collect($this->sources->status()['zones'])->firstWhere('name', $domain);
        } catch (AgentException $exception) {
            report($exception);
            abort(503, __('The agent did not answer. Check that rayxod is running: systemctl status rayxod'));
        }

        abort_if($records === null || $zone === null, 404);

        return Inertia::render('admin/dns-server/domain', ['domain' => $zone, 'records' => $records]);
    }

    /**
     * Answer with another server's copy of a domain that two servers have.
     */
    public function claim(Request $request, string $domain): RedirectResponse
    {
        $validated = $request->validate(['server' => ['required', 'string']]);
        $source = DnsSource::query()->firstWhere('name', $validated['server']);

        if ($source === null) {
            throw ValidationException::withMessages(['server' => __('This server is not here any more.')]);
        }

        try {
            $this->sources->claim($domain, $source, $request->user());
        } catch (AgentException $exception) {
            report($exception);

            throw ValidationException::withMessages(['server' => __('The DNS server could not be changed: :detail', ['detail' => Str::limit($exception->getMessage(), 300)])]);
        }

        Inertia::flash('toast', ['type' => 'success', 'message' => __(':domain is now answered with the copy of :name.', ['domain' => $domain, 'name' => $source->name])]);

        return back();
    }

    /**
     * What this server, the domain's own server and the internet say about
     * a domain.
     */
    public function check(Request $request): Response
    {
        $domain = null;
        $result = null;

        if ($request->filled('domain')) {
            $request->merge(['domain' => ValidDomain::normalize($request->input('domain'))]);
            $domain = (string) $request->validate(['domain' => ['string', function (string $attribute, mixed $value, \Closure $fail): void {
                if (! is_string($value) || ! ValidDomain::isWellFormed($value)) {
                    $fail(__('Enter a domain name, such as example.com.'));
                }
            }]])['domain'];

            try {
                $result = $this->sources->lookup($domain);
            } catch (AgentException $exception) {
                report($exception);

                throw ValidationException::withMessages(['domain' => __('The agent did not answer. Check that rayxod is running: systemctl status rayxod')]);
            }
        }

        return Inertia::render('admin/dns-server/check', ['domain' => $domain, 'result' => $result]);
    }
}
