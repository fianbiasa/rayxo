<?php

namespace App\Models;

use App\Enums\WordpressAutoUpdate;
use App\Enums\WordpressSiteStatus;
use App\Enums\WwwMode;
use Database\Factories\WordpressSiteFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasOne;
use Illuminate\Support\Carbon;

/**
 * A WordPress site in a domain's website folder: one the panel installed, or
 * one a scan found (a site moved over from cPanel or DirectAdmin, or one the
 * account put there itself). The agent looks after it with WP-CLI, run as
 * the account.
 *
 * What WP-CLI last reported (version, updates, plugins, themes, admins,
 * maintenance) is kept here so the page can show it without asking the
 * server; the daily check and every change refresh it.
 *
 * Only `path` is mass assignable; the account, domain, status and task are
 * set by WordpressService.
 *
 * @property int $id
 * @property int $user_id
 * @property int $domain_id
 * @property string $path
 * @property int|null $database_id
 * @property int|null $database_user_id
 * @property int|null $staging_of_id
 * @property WordpressAutoUpdate $auto_update
 * @property WordpressSiteStatus $status
 * @property string|null $task_id
 * @property string|null $version
 * @property string|null $site_url
 * @property string|null $core_update
 * @property list<array{name: string, title: string, status: string, version: string, update: string}>|null $plugins
 * @property list<array{name: string, title: string, status: string, version: string, update: string}>|null $themes
 * @property list<array{id: int, login: string, email: string}>|null $admins
 * @property bool $maintenance
 * @property Carbon|null $checked_at
 * @property string|null $error
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read User $account
 * @property-read Domain $domain
 * @property-read Database|null $database
 * @property-read DatabaseUser|null $databaseUser
 * @property-read Task|null $task
 * @property-read WordpressSite|null $stagingOf
 * @property-read WordpressSite|null $staging
 */
#[Fillable(['path'])]
class WordpressSite extends Model
{
    /** @use HasFactory<WordpressSiteFactory> */
    use HasFactory;

    /**
     * Folder names a site may not be installed in: WordPress's own.
     *
     * @var list<string>
     */
    public const RESERVED_FOLDERS = ['wp-admin', 'wp-content', 'wp-includes'];

    /**
     * @var array<string, mixed>
     */
    protected $attributes = [
        'path' => '',
        'status' => 'installing',
        'maintenance' => false,
        'auto_update' => 'off',
    ];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'status' => WordpressSiteStatus::class,
            'auto_update' => WordpressAutoUpdate::class,
            'plugins' => 'array',
            'themes' => 'array',
            'admins' => 'array',
            'maintenance' => 'boolean',
            'checked_at' => 'datetime',
        ];
    }

    /**
     * The hosting account the site belongs to.
     *
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * The domain whose website folder holds the site.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }

    /**
     * The site's database.
     *
     * @return BelongsTo<Database, $this>
     */
    public function database(): BelongsTo
    {
        return $this->belongsTo(Database::class);
    }

    /**
     * The database user the installer made for the site.
     *
     * @return BelongsTo<DatabaseUser, $this>
     */
    public function databaseUser(): BelongsTo
    {
        return $this->belongsTo(DatabaseUser::class);
    }

    /**
     * The agent task now working on the site.
     *
     * @return BelongsTo<Task, $this>
     */
    public function task(): BelongsTo
    {
        return $this->belongsTo(Task::class);
    }

    /**
     * The live site this one is a staging copy of.
     *
     * @return BelongsTo<WordpressSite, $this>
     */
    public function stagingOf(): BelongsTo
    {
        return $this->belongsTo(WordpressSite::class, 'staging_of_id');
    }

    /**
     * The staging copy of this site, if it has one.
     *
     * @return HasOne<WordpressSite, $this>
     */
    public function staging(): HasOne
    {
        return $this->hasOne(WordpressSite::class, 'staging_of_id');
    }

    /**
     * Whether the site is a staging copy of another.
     */
    public function isStaging(): bool
    {
        return $this->staging_of_id !== null;
    }

    /**
     * The folder the site lives in, relative to the home: its domain's
     * website folder, or a folder inside it.
     */
    public function folder(): string
    {
        $root = (string) $this->domain->documentRoot();

        return $this->path === '' ? $root : $root.'/'.$this->path;
    }

    /**
     * Whether an agent task is still working on the site.
     */
    public function isBusy(): bool
    {
        return $this->task_id !== null && $this->task !== null && ! $this->task->status->isFinished();
    }

    /**
     * The address the site answers on: the domain's, with www when the domain
     * sends its visitors there, over HTTPS once it has a certificate.
     */
    public function url(): string
    {
        $domain = $this->domain;
        $host = $domain->www_mode === WwwMode::Www ? 'www.'.$domain->name : $domain->name;
        $scheme = $domain->hasActiveSsl() ? 'https' : 'http';

        return $scheme.'://'.$host.($this->path === '' ? '' : '/'.$this->path);
    }

    /**
     * How many plugins and themes have an update on offer.
     */
    public function extensionUpdates(): int
    {
        $pending = fn (?array $items): int => count(array_filter($items ?? [], fn (array $item): bool => ($item['update'] ?? '') !== ''));

        return $pending($this->plugins) + $pending($this->themes);
    }
}
