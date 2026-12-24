<?php

namespace App\Models;

use Database\Factories\DnsNodeFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Hidden;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Carbon;

/**
 * A DNS server this hosting server shares its zones with, as its join code
 * described it.
 *
 * @property int $id
 * @property string $name
 * @property string $address
 * @property string $server
 * @property string $key_name
 * @property string $secret
 * @property Carbon|null $created_at
 * @property Carbon|null $updated_at
 */
#[Fillable(['name', 'address', 'server', 'key_name', 'secret'])]
#[Hidden(['key_name', 'secret'])]
class DnsNode extends Model
{
    /** @use HasFactory<DnsNodeFactory> */
    use HasFactory;

    /**
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return ['secret' => 'encrypted'];
    }
}
