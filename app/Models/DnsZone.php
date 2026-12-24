<?php

namespace App\Models;

use App\Enums\DnssecState;
use App\Services\DnsService;
use Database\Factories\DnsZoneFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Support\Carbon;

/**
 * A DNS zone this server serves, for a domain or pointer of a hosting
 * account. The panel keeps its records; the agent copies the whole zone to
 * PowerDNS (dns.sync_zone).
 *
 * @property int $id
 * @property int $user_id
 * @property int|null $domain_id
 * @property string $name
 * @property bool $dnssec_enabled
 * @property string|null $dnssec_key The private half of the key the zone is signed with, kept when DNSSEC is off.
 * @property DnssecState|null $dnssec_state What the last check found, while DNSSEC is on.
 * @property Carbon|null $dnssec_checked_at
 * @property Carbon|null $dnssec_settled_at From when no resolver has an answer from before the signatures any more; null until every nameserver signs.
 * @property Carbon|null $dnssec_ds_seen_at When public DNS last had a DS record of this key.
 * @property int|null $longest_ttl The longest TTL of the zone as it was last sent to the agent.
 * @property Carbon|null $old_answers_until Until when resolvers may keep answers with a longer TTL than that.
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['name'])]
#[Hidden(['dnssec_key'])]
class DnsZone extends Model
{
    /** @use HasFactory<DnsZoneFactory> */
    use HasFactory;

    /**
     * @var array<string, mixed>
     */
    protected $attributes = ['dnssec_enabled' => false];

    /**
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'dnssec_enabled' => 'boolean',
            'dnssec_key' => 'encrypted',
            'dnssec_state' => DnssecState::class,
            'dnssec_checked_at' => 'datetime',
            'dnssec_settled_at' => 'datetime',
            'dnssec_ds_seen_at' => 'datetime',
            'old_answers_until' => 'datetime',
        ];
    }

    /**
     * The key the zone is signed with; null while DNSSEC is off.
     */
    public function signingKey(): ?string
    {
        return $this->dnssec_enabled ? $this->dnssec_key : null;
    }

    /**
     * How long resolvers may keep an answer of the zone, in seconds. NS
     * records do not count: resolvers follow them without looking at
     * signatures.
     */
    public function longestTtl(): int
    {
        return max((int) $this->records()->where('type', '!=', 'NS')->max('ttl'), DnsService::NEGATIVE_TTL);
    }

    /**
     * The hosting account the zone belongs to.
     *
     * @return BelongsTo<User, $this>
     */
    public function account(): BelongsTo
    {
        return $this->belongsTo(User::class, 'user_id');
    }

    /**
     * The domain or pointer the zone is for.
     *
     * @return BelongsTo<Domain, $this>
     */
    public function domain(): BelongsTo
    {
        return $this->belongsTo(Domain::class);
    }

    /**
     * @return HasMany<DnsRecord, $this>
     */
    public function records(): HasMany
    {
        return $this->hasMany(DnsRecord::class);
    }
}
