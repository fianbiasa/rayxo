<?php

namespace App\Models;

use Database\Factories\DnsSourceFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Carbon;

/**
 * A hosting server whose zones this DNS server answers for, with the key
 * they are copied with.
 *
 * @property int $id
 * @property string $name
 * @property string $address
 * @property string $key_name
 * @property string $secret
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['name', 'address', 'key_name', 'secret'])]
#[Hidden(['key_name', 'secret'])]
class DnsSource extends Model
{
    /** @use HasFactory<DnsSourceFactory> */
    use HasFactory;

    /**
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return ['secret' => 'encrypted'];
    }
}
