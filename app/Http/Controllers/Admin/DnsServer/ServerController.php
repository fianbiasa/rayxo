<?php

namespace App\Http\Controllers\Admin\DnsServer;

use App\Agent\AgentException;
use App\Http\Controllers\Controller;
use App\Models\DnsSource;
use App\Rules\ValidDomain;
use App\Services\DnsSourceService;
use Closure;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Servers page of a DNS server: the hosting servers it answers for,
 * each with the join code that connects it.
 */
class ServerController extends Controller
{
    public function __construct(private DnsSourceService $sources) {}

    /**
     * What the servers' zones look like takes the agent a moment, so it
     * follows the page; it is null when the agent does not answer.
     */
    public function index(): Response
    {
        return Inertia::render('admin/dns-server/servers', [
            'servers' => fn (): array => $this->sources->all()->map(fn (DnsSource $source): array => [
                'id' => $source->id,
                'name' => $source->name,
                'address' => $source->address,
                'added_at' => $source->created_at?->toIso8601String(),
            ])->all(),
            'status' => Inertia::defer(fn (): ?array => $this->status()),
        ]);
    }

    /**
     * Add a server and show its join code.
     */
    public function store(Request $request): RedirectResponse
    {
        $request->merge(['name' => ValidDomain::normalize($request->input('name'))]);

        $validated = $request->validate([
            'name' => ['required', 'string', 'max:150', new ValidDomain, Rule::unique(DnsSource::class)],
            'address' => $this->addressRules(),
        ], $this->messages());

        $source = $this->change(fn (): DnsSource => $this->sources->add((string) $validated['name'], (string) $validated['address'], $request->user()), 'name');

        return $this->showCode($source, $request);
    }

    /**
     * Follow a server to its new address.
     */
    public function update(Request $request, DnsSource $dnsSource): RedirectResponse
    {
        $validated = $request->validate(['address' => $this->addressRules($dnsSource)], $this->messages());

        $this->change(fn () => $this->sources->move($dnsSource, (string) $validated['address'], $request->user()), 'address');

        Inertia::flash('toast', ['type' => 'success', 'message' => __('The zones of :name are now copied from :address.', ['name' => $dnsSource->name, 'address' => $dnsSource->address])]);

        return back();
    }

    /**
     * Show a server's join code again.
     */
    public function code(Request $request, DnsSource $dnsSource): RedirectResponse
    {
        return $this->showCode($dnsSource, $request);
    }

    /**
     * Replace a server's join code.
     */
    public function renew(Request $request, DnsSource $dnsSource): RedirectResponse
    {
        $this->change(fn () => $this->sources->renewCode($dnsSource, $request->user()), 'code');

        return $this->showCode($dnsSource, $request);
    }

    /**
     * Stop answering for a server and its domains.
     */
    public function destroy(Request $request, DnsSource $dnsSource): RedirectResponse
    {
        $this->change(fn () => $this->sources->remove($dnsSource, $request->user()), 'server');

        Inertia::flash('toast', ['type' => 'success', 'message' => __('This DNS server no longer answers for :name.', ['name' => $dnsSource->name])]);

        return back();
    }

    /**
     * The code comes once, as flash data, never with the page itself.
     */
    private function showCode(DnsSource $source, Request $request): RedirectResponse
    {
        Inertia::flash('dns_join_code', ['server' => $source->name, 'code' => $this->sources->joinCode($source, $request->user())]);

        return back();
    }

    /**
     * @template T
     *
     * @param  Closure(): T  $change
     * @return T
     *
     * @throws ValidationException
     */
    private function change(Closure $change, string $field): mixed
    {
        try {
            return $change();
        } catch (AgentException $exception) {
            report($exception);

            throw ValidationException::withMessages([$field => __('The DNS server could not be changed: :detail', ['detail' => Str::limit($exception->getMessage(), 300)])]);
        }
    }

    /**
     * @return list<mixed>
     */
    private function addressRules(?DnsSource $source = null): array
    {
        return ['required', 'string', 'ipv4', Rule::notIn([config('hosting.public_ip'), '0.0.0.0', '127.0.0.1']), Rule::unique(DnsSource::class)->ignore($source)];
    }

    /**
     * @return array<string, string>
     */
    private function messages(): array
    {
        return [
            'name.unique' => __('This server is already here.'),
            'address.ipv4' => __('Enter the IPv4 address of the hosting server.'),
            'address.not_in' => __('Enter the address of the hosting server, not of this DNS server.'),
            'address.unique' => __('Another server here has this address.'),
        ];
    }

    /**
     * @return array<string, mixed>|null
     */
    private function status(): ?array
    {
        try {
            return $this->sources->status();
        } catch (AgentException $exception) {
            report($exception);

            return null;
        }
    }
}
