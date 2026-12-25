<?php

namespace App\Models;

use App\Services\MailTraceService;
use Database\Factories\MailMessageFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Table;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Support\Carbon;

/**
 * An email that passed through the server, from the mail server's log
 * ({@see MailTraceService}); what became of it for each recipient are its
 * deliveries. Kept for {@see MailTraceService::KEEP_DAYS} days.
 *
 * @property int $id
 * @property string|null $queue_id Postfix's name for it; short ones it uses again for others. Null for one refused before it got one.
 * @property Carbon $sent_at
 * @property string|null $client The server or device it came from, name[address].
 * @property string|null $login The mailbox that signed in to send it.
 * @property string|null $username The Linux user whose website, cron job or mail filter sent it.
 * @property string|null $message_id
 * @property string|null $sender The envelope sender: empty for a report of a mail server, null when the log did not say.
 * @property int $size
 * @property bool $finished Whether Postfix is done with it.
 */
#[Table('mail_messages', timestamps: false)]
#[Fillable(['queue_id', 'sent_at', 'client', 'login', 'username', 'message_id', 'sender', 'size', 'finished'])]
class MailMessage extends Model
{
    /** @use HasFactory<MailMessageFactory> */
    use HasFactory;

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'sent_at' => 'datetime',
            'size' => 'integer',
            'finished' => 'boolean',
        ];
    }

    /**
     * @return HasMany<MailDelivery, $this>
     */
    public function deliveries(): HasMany
    {
        return $this->hasMany(MailDelivery::class);
    }
}
