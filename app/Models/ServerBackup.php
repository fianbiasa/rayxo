<?php

namespace App\Models;

use App\Enums\RemoteCopyStatus;
use App\Enums\ServerBackupStatus;
use Database\Factories\ServerBackupFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Scope;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * A backup of a hosting account the agent keeps outside its home, in the
 * folder of config('hosting.backups.dir'), as name.
 *
 * @property int $id
 * @property int|null $backup_run_id
 * @property int|null $user_id Null once the account is deleted.
 * @property int|null $owner_id The account's administrator or reseller when the backup was made.
 * @property string $username
 * @property string $name
 * @property ServerBackupStatus $status
 * @property bool $on_server Whether the file is on this server; false once only the remote copy is left.
 * @property RemoteCopyStatus|null $remote_status Its copy on the remote destination, if one was made.
 * @property string|null $remote_error
 * @property Carbon|null $remote_at When the copy reached the remote destination.
 * @property string|null $remote_server The server folder the copy lives under on the destination.
 * @property bool $files
 * @property bool $email
 * @property list<string> $databases
 * @property list<string>|null $postgres_databases Null for backups made before PostgreSQL databases were backed up.
 * @property int|null $size_bytes
 * @property int $skipped Files left out because they could not be read.
 * @property string|null $error
 * @property Carbon|null $started_at
 * @property Carbon|null $finished_at
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['backup_run_id', 'user_id', 'owner_id', 'username', 'name', 'status', 'files', 'email', 'databases', 'postgres_databases'])]
class ServerBackup extends Model
{
    /** @use HasFactory<ServerBackupFactory> */
    use HasFactory;

    /**
     * A new backup is on this server, and has no copy elsewhere yet.
     *
     * @var array<string, mixed>
     */
    protected $attributes = [
        'on_server' => true,
    ];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'status' => ServerBackupStatus::class,
            'on_server' => 'boolean',
            'remote_status' => RemoteCopyStatus::class,
            'remote_at' => 'datetime',
            'files' => 'boolean',
            'email' => 'boolean',
            'imported' => 'boolean',
            'databases' => 'array',
            'postgres_databases' => 'array',
            'size_bytes' => 'integer',
            'skipped' => 'integer',
            'started_at' => 'datetime',
            'finished_at' => 'datetime',
        ];
    }

    /**
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * @return BelongsTo<User, $this>
     */
    public function owner(): BelongsTo
    {
        return $this->belongsTo(User::class, 'owner_id');
    }

    /**
     * Whether an administrator or a reseller made it by hand, outside the
     * automatic backups.
     */
    public function isManual(): bool
    {
        return $this->backup_run_id === null;
    }

    /**
     * Whether it was taken from another server (a scan, transfer or import)
     * rather than made here. It has no run, like a hand-made backup, but the
     * automatic rotation of hand-made backups must leave it alone.
     */
    public function isImported(): bool
    {
        return $this->imported === true;
    }

    /**
     * The backups viewer may see: every one for an administrator, those of
     * its accounts for a reseller.
     *
     * @param  Builder<ServerBackup>  $query
     */
    #[Scope]
    protected function visibleTo(Builder $query, User $viewer): void
    {
        if (! $viewer->isAdmin()) {
            $query->where('owner_id', $viewer->id);
        }
    }

    /**
     * @return BelongsTo<BackupRun, $this>
     */
    public function run(): BelongsTo
    {
        return $this->belongsTo(BackupRun::class, 'backup_run_id');
    }

    /**
     * Where the backup's file is.
     */
    public function path(): string
    {
        return rtrim((string) config('hosting.backups.dir'), '/').'/'.$this->name;
    }
}
