<?php

namespace App\Models;

use App\Enums\AppInstallationStatus;
use App\Enums\AppRecipe;
use App\Enums\WwwMode;
use Database\Factories\AppInstallationFactory;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * An app RAYXO made from a recipe (Laravel) in a folder of its domain,
 * domains/<domain>/<folder>, which the domain is then served from (its
 * public folder). One per domain. The agent makes it as the account.
 *
 * Nothing is mass assignable; AppService sets every column.
 *
 * @property int $id
 * @property int $user_id
 * @property int $domain_id
 * @property AppRecipe $recipe
 * @property string $folder
 * @property string $php_version
 * @property int|null $database_id
 * @property int|null $database_user_id
 * @property AppInstallationStatus $status
 * @property string|null $task_id
 * @property string|null $version
 * @property string|null $previous_root
 * @property string|null $error
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 * @property-read User $account
 * @property-read Domain $domain
 * @property-read Database|null $database
 * @property-read DatabaseUser|null $databaseUser
 * @property-read Task|null $task
 */
class AppInstallation extends Model
{
    /** @use HasFactory<AppInstallationFactory> */
    use HasFactory;

    /**
     * @var array<string, mixed>
     */
    protected $attributes = [
        'status' => 'installing',
    ];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'recipe' => AppRecipe::class,
            'status' => AppInstallationStatus::class,
        ];
    }

    /**
     * The hosting account the app belongs to.
     *
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * The domain the app serves.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }

    /**
     * The MySQL database made for the app.
     *
     * @return BelongsTo<Database, $this>
     */
    public function database(): BelongsTo
    {
        return $this->belongsTo(Database::class);
    }

    /**
     * The database user made for the app.
     *
     * @return BelongsTo<DatabaseUser, $this>
     */
    public function databaseUser(): BelongsTo
    {
        return $this->belongsTo(DatabaseUser::class);
    }

    /**
     * The agent task now working on the app.
     *
     * @return BelongsTo<Task, $this>
     */
    public function task(): BelongsTo
    {
        return $this->belongsTo(Task::class);
    }

    /**
     * Whether an agent task is still working on the app.
     */
    public function isBusy(): bool
    {
        return $this->task_id !== null && $this->task !== null && ! $this->task->status->isFinished();
    }

    /**
     * The app's folder, relative to the home.
     */
    public function path(): string
    {
        return 'domains/'.$this->domain->name.'/'.$this->folder;
    }

    /**
     * The folder of the app its domain is served from, relative to the home.
     */
    public function publicPath(): string
    {
        return $this->path().'/'.$this->recipe->publicFolder();
    }

    /**
     * The address the app answers on: its domain's, with www when the domain
     * sends its visitors there, over HTTPS once it has a certificate.
     */
    public function url(): string
    {
        $domain = $this->domain;

        return ($domain->hasActiveSsl() ? 'https://' : 'http://').($domain->www_mode === WwwMode::Www ? 'www.' : '').$domain->name;
    }
}
