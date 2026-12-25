<?php

namespace App\Models;

use App\Support\NginxRules;
use Database\Factories\DomainRouteFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * A path of a website that another website of the same account answers, with
 * the address unchanged ({@see NginxRules}). It goes with either of the two.
 *
 * @property int $id
 * @property int $domain_id
 * @property string $path A path like "/api", never the whole website.
 * @property int $target_id
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['path', 'target_id'])]
class DomainRoute extends Model
{
    /** @use HasFactory<DomainRouteFactory> */
    use HasFactory;

    /**
     * The website the path belongs to.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }

    /**
     * The website that answers it.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function target(): BelongsTo
    {
        return $this->belongsTo(Domain::class, 'target_id');
    }
}
