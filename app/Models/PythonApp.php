<?php

namespace App\Models;

use App\Enums\PythonAppStatus;
use App\Enums\PythonAppType;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * A Python application a domain runs instead of PHP: the agent makes a
 * virtualenv (.venv) in the domain's document root, installs the folder's
 * requirements.txt and gunicorn in it as the account, and runs gunicorn as a
 * systemd service of the account (its user, its slice), listening on a
 * per-account unix socket that Nginx reverse-proxies the domain to.
 *
 * The domain is pointed at the app only once it started: until then the app
 * is not enabled and the domain serves what it served before. The
 * environment is stored encrypted (it holds the app's secrets) and sent to
 * the agent inside the (encrypted) task payload.
 *
 * `domain_id`, `enabled` and `status` are deliberately not mass assignable.
 *
 * @property int $id
 * @property int $domain_id
 * @property PythonAppType $type
 * @property string $module
 * @property array<string, string>|null $env
 * @property bool $enabled
 * @property PythonAppStatus $status
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read Domain $domain
 */
#[Fillable(['type', 'module', 'env'])]
#[Hidden(['env'])]
class PythonApp extends Model
{
    /**
     * The params of pyapp.venv: the account, the domain, the folder it is
     * served from (only when a subdomain has a folder of its own; the agent's
     * default is domains/<name>/public_html) and the app's type, which says
     * which server packages the virtualenv needs.
     *
     * @return array<string, mixed>
     */
    public function toVenvParams(): array
    {
        $domain = $this->domain;

        $params = [
            'username' => $domain->account->username,
            'domain' => $domain->name,
            'type' => $this->type->value,
        ];

        if ($domain->document_root !== null) {
            $params['root'] = $domain->document_root;
        }

        return $params;
    }

    /**
     * The params of pyapp.provision and pyapp.check: those of pyapp.venv, the
     * module:object gunicorn serves and the environment. With restart, the
     * agent restarts an app whose settings did not change, so it loads the
     * packages pyapp.venv installed.
     *
     * The env is left out when the app has none: the task payload is stored
     * and reloaded as an associative array, so an empty map would reach the
     * agent as a JSON array ([]) and fail its map[string]string decode; a
     * missing env is the agent's empty map.
     *
     * @return array<string, mixed>
     */
    public function toAgentParams(bool $restart = false): array
    {
        $params = $this->toVenvParams();
        $params['module'] = $this->module;

        if (! empty($this->env)) {
            $params['env'] = (object) $this->env;
        }

        if ($restart) {
            $params['restart'] = true;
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
            'type' => PythonAppType::class,
            'env' => 'encrypted:array',
            'enabled' => 'boolean',
            'status' => PythonAppStatus::class,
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
