<?php

namespace App\Http\Controllers;

use App\Http\Requests\PythonAppRequest;
use App\Models\Domain;
use App\Services\PythonAppService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;

/**
 * Turns a domain's Python app on and off from its web settings page.
 */
class PythonAppController extends Controller
{
    public function __construct(private PythonAppService $pythonApps) {}

    /**
     * Turn the domain's Python app on.
     */
    public function store(PythonAppRequest $request, Domain $domain): RedirectResponse
    {
        $this->pythonApps->enable($domain, $request->type(), $request->module(), $request->env(), $request->user());

        return $this->applied(__('The Python app of :domain is being set up. Installing its packages may take a few minutes.', ['domain' => $domain->display_name]));
    }

    /**
     * Change the running app's type, app object and environment.
     */
    public function update(PythonAppRequest $request, Domain $domain): RedirectResponse
    {
        $this->pythonApps->update($domain, $request->type(), $request->module(), $request->env(), $request->user());

        return $this->applied(__('The Python app of :domain is being updated.', ['domain' => $domain->display_name]));
    }

    /**
     * Turn the domain's Python app off.
     */
    public function destroy(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $this->pythonApps->disable($domain, $request->user());

        return $this->applied(__('The Python app of :domain is being turned off.', ['domain' => $domain->display_name]));
    }

    /**
     * Restart the app after the account changed its code.
     */
    public function restart(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $this->pythonApps->restart($domain, $request->user());

        return $this->applied(__('The Python app of :domain is being restarted.', ['domain' => $domain->display_name]));
    }

    /**
     * Install the app's packages again after its requirements.txt changed.
     */
    public function packages(Request $request, Domain $domain): RedirectResponse
    {
        Gate::authorize('update', $domain);

        $this->pythonApps->installPackages($domain, $request->user());

        return $this->applied(__('The packages of the Python app of :domain are being installed. This may take a few minutes.', ['domain' => $domain->display_name]));
    }

    /**
     * Back to the page, with a toast saying what happens next.
     */
    private function applied(string $message): RedirectResponse
    {
        Inertia::flash('toast', ['type' => 'success', 'message' => $message]);

        return back();
    }
}
