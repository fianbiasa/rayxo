<?php

namespace App\Models;

use App\Enums\NodeAppStatus;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * A Node.js application a domain runs instead of PHP: the agent runs the
 * account's own built app as a systemd service (as the account's user, in its
 * slice) from the domain's document root, listening on a per-account unix
 * socket, and Nginx reverse-proxies the domain to it. The account builds the
 * app over SSH; the panel only runs the built output.
 *
 * The environment is stored encrypted (it holds the app's secrets) and sent to
 * the agent inside the (encrypted) task payload.
 *
 * An app a restore brought back is off and Restoring until the restore has put
 * its files back; then it is turned on ({@see NodeAppService::startRestored()}).
 *
 * `domain_id`, `enabled` and `status` are deliberately not mass assignable.
 *
 * @property int $id
 * @property int $domain_id
 * @property string $entry
 * @property array<string, string>|null $env
 * @property bool $enabled
 * @property NodeAppStatus $status
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read Domain $domain
 */
#[Fillable(['entry', 'env'])]
#[Hidden(['env'])]
class NodeApp extends Model
{
    /**
     * The params of nodeapp.provision and nodeapp.check: the account, the
     * domain, the folder it is served from (only when a subdomain has a folder
     * of its own; the agent's default is domains/<name>/public_html), the
     * entry script and the environment.
     *
     * The env is left out when the app has none: the task payload is stored
     * and reloaded as an associative array, so an empty map would reach the
     * agent as a JSON array ([]) and fail its map[string]string decode; a
     * missing env is the agent's empty map.
     *
     * @return array<string, mixed>
     */
    public function toAgentParams(): array
    {
        $domain = $this->domain;

        $params = [
            'username' => $domain->account->username,
            'domain' => $domain->name,
            'entry' => $this->entry,
        ];

        if ($domain->document_root !== null) {
            $params['root'] = $domain->document_root;
        }

        if (! empty($this->env)) {
            $params['env'] = (object) $this->env;
        }

        return $params;
    }

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'env' => 'encrypted:array',
            'enabled' => 'boolean',
            'status' => NodeAppStatus::class,
        ];
    }

    /**
     * The domain this app serves.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }
}
