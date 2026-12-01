<?php

namespace App\Http\Controllers\Admin;

use App\Http\Controllers\Controller;
use App\Models\WordpressSite;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

class WordpressController extends Controller
{
    /**
     * List the WordPress sites of every account, those behind on WordPress
     * first, with what the daily check last read of them.
     */
    public function index(Request $request): Response
    {
        $outdatedOnly = $request->boolean('outdated');

        $sites = WordpressSite::query()
            ->with(['account:id,username', 'domain'])
            ->when($outdatedOnly, fn ($query) => $query->whereNotNull('core_update'))
            ->orderByRaw('core_update is null')
            ->orderBy('user_id')
            ->orderBy('id')
            ->paginate(25)
            ->withQueryString()
            ->through(fn (WordpressSite $site): array => [
                'id' => $site->id,
                'account' => $site->account->username,
                'url' => $site->site_url ?: $site->url(),
                'status' => $site->status->value,
                'version' => $site->version,
                'core_update' => $site->core_update,
                'extension_updates' => $site->extensionUpdates(),
                'auto_update' => $site->auto_update->value,
                'is_staging' => $site->isStaging(),
                'error' => $site->error,
                'checked_at' => $site->checked_at?->toIso8601String(),
            ]);

        return Inertia::render('admin/wordpress/index', [
            'sites' => $sites,
            'outdated' => WordpressSite::query()->whereNotNull('core_update')->count(),
            'total' => WordpressSite::query()->count(),
            'outdated_only' => $outdatedOnly,
        ]);
    }
}
