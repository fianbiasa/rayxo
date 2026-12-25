<?php

namespace App\Models;

use App\Services\WebsiteConfigService;
use Database\Factories\WebsiteConfigFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * One version of what the administrator added to the Nginx and Apache
 * configuration of a website; the newest is in use, the others can be put
 * back. Only {@see WebsiteConfigService} makes them: both servers read them
 * as root, so they never come from an account or from its backup. They may
 * hold passwords, so they are stored encrypted.
 *
 * @property int $id
 * @property int $domain_id
 * @property int|null $user_id The administrator who saved it.
 * @property string|null $nginx
 * @property string|null $apache
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['nginx', 'apache'])]
class WebsiteConfig extends Model
{
    /** @use HasFactory<WebsiteConfigFactory> */
    use HasFactory;

    /**
     * @var list<string>
     */
    protected $hidden = ['nginx', 'apache'];

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'nginx' => 'encrypted',
            'apache' => 'encrypted',
        ];
    }

    /**
     * Whether it adds nothing: the version that took the additions out.
     */
    public function isEmpty(): bool
    {
        return trim((string) $this->nginx) === '' && trim((string) $this->apache) === '';
    }

    /**
     * The additions as the agent's `web.apply_domain` expects them; only
     * those there are.
     *
     * @return array{custom_nginx?: string, custom_apache?: string}
     */
    public function forAgent(): array
    {
        return array_filter([
            'custom_nginx' => (string) $this->nginx,
            'custom_apache' => (string) $this->apache,
        ], fn (string $content): bool => trim($content) !== '');
    }

    /**
     * The website it belongs to.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }

    /**
     * The administrator who saved it.
     *
     * @return BelongsTo<User, $this>
     */
    public function author(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }
}
