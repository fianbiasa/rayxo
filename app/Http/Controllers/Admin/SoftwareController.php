<?php

namespace App\Http\Controllers\Admin;

use App\Concerns\ReadsFromAgent;
use App\Http\Controllers\Controller;
use App\Services\PhpVersionService;
use App\Services\SoftwareService;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The admin Software page: PHP versions and their extensions, the ionCube
 * Loader, and the versions of the server's other software.
 */
class SoftwareController extends Controller
{
    use ReadsFromAgent;

    public function __construct(
        private SoftwareService $software,
        private PhpVersionService $phpVersions,
    ) {}

    /**
     * The overview takes the agent a moment, so it follows the page; it is
     * null when the agent does not answer.
     */
    public function index(): Response
    {
        return Inertia::render('admin/software/index', [
            'job' => fn (): ?array => $this->fromAgent($this->software->job(...)),
            'overview' => Inertia::defer(fn (): ?array => $this->fromAgent($this->software->overview(...))),
        ]);
    }

    /**
     * Install a PHP version the package repository offers.
     */
    public function installPhp(Request $request): RedirectResponse
    {
        $version = (string) $request->validate([
            'version' => ['required', 'string', 'regex:/^\d\.\d$/D', Rule::notIn($this->phpVersions->available())],
        ], ['version.not_in' => __('PHP :version is already installed.', ['version' => $request->string('version')->toString()])])['version'];

        $this->software->install($version, $request->user());

        return $this->started(__('Installing PHP :version has started; follow it on this page.', ['version' => $version]));
    }

    /**
     * Update one PHP version, or all of them when none is named.
     */
    public function updatePhp(Request $request): RedirectResponse
    {
        $version = $request->validate([
            'version' => ['nullable', 'string', Rule::in($this->phpVersions->available())],
        ])['version'] ?? null;

        $this->software->update($version, $request->user());

        return $this->started($version === null
            ? __('Updating PHP has started; follow it on this page.')
            : __('Updating PHP :version has started; follow it on this page.', ['version' => $version]));
    }

    /**
     * Look for PHP updates now.
     */
    public function checkPhp(): RedirectResponse
    {
        $this->software->checkForUpdates();

        return $this->started(__('The check for PHP updates has started; follow it on this page.'));
    }

    /**
     * Remove a PHP version no website uses.
     */
    public function removePhp(Request $request, string $version): RedirectResponse
    {
        $this->abortUnlessInstalled($version);
        $this->software->remove($version, $request->user());

        return $this->started(__('Removing PHP :version has started; follow it on this page.', ['version' => $version]));
    }

    /**
     * Set the extra extensions of a PHP version.
     */
    public function updateExtensions(Request $request, string $version): RedirectResponse
    {
        $this->abortUnlessInstalled($version);

        $validated = $request->validate([
            'extensions' => ['present', 'array', 'max:50'],
            'extensions.*' => ['string', 'distinct', 'regex:/^[a-z0-9]{1,30}$/D'],
        ]);

        /** @var list<string> $extensions */
        $extensions = array_values($validated['extensions']);

        $this->software->setExtensions($version, $extensions, $request->user());

        return $this->started(__('Changing the extensions of PHP :version has started; follow it on this page.', ['version' => $version]));
    }

    /**
     * Turn the ionCube Loader on or off for every PHP version.
     */
    public function updateIonCube(Request $request): RedirectResponse
    {
        $validated = $request->validate(['enabled' => ['required', 'boolean']]);
        $state = $this->software->setIonCube((bool) $validated['enabled'], $request->user());

        $message = match (true) {
            $state['enabled'] => __('The ionCube Loader :loader is on for PHP :versions.', ['loader' => (string) $state['loader'], 'versions' => implode(', ', $state['versions'])]),
            (bool) $validated['enabled'] => __('ionCube makes no loader for the PHP versions of this server.'),
            default => __('The ionCube Loader is off.'),
        };

        Inertia::flash('toast', ['type' => $state['enabled'] || ! $validated['enabled'] ? 'success' : 'warning', 'message' => $message]);

        return back();
    }

    private function abortUnlessInstalled(string $version): void
    {
        abort_unless(in_array($version, $this->phpVersions->available(), true), 404);
    }

    private function started(string $message): RedirectResponse
    {
        Inertia::flash('toast', ['type' => 'success', 'message' => $message]);

        return back();
    }
}
