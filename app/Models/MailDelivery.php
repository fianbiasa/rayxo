<?php

namespace App\Models;

use App\Enums\MailDeliveryStatus;
use App\Support\MailTraceView;
use Database\Factories\MailDeliveryFactory;
use Illuminate\Database\Eloquent\Attributes\Fillable;
use Illuminate\Database\Eloquent\Attributes\Table;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Support\Carbon;

/**
 * What became of an email for one recipient. Whose it was is kept from
 * when it passed: the account that sent it, the one of the recipient, and
 * the one of the forwarder in between. Each may see a different part of it
 * ({@see MailTraceView}).
 *
 * @property int $id
 * @property int $mail_message_id
 * @property int|null $sender_user_id The account that signed in or ran the script; the envelope sender proves nothing.
 * @property int|null $recipient_user_id
 * @property int|null $forwarder_user_id
 * @property string $recipient
 * @property string|null $original The address it was sent to, when a forwarder, catch-all or pointer made $recipient of it.
 * @property MailDeliveryStatus $status
 * @property string|null $code The enhanced status code, such as 5.1.1.
 * @property string|null $relay The server that answered.
 * @property string|null $answer What it said, or why none was reached.
 * @property string|null $folder Where the mailbox put it.
 * @property bool $discarded Whether a filter of the mailbox deleted it.
 * @property int $attempts
 * @property string|null $refusal_key The same for refusals that say the same of the same email.
 * @property Carbon $last_at
 * @property-read MailMessage $message
 */
#[Table('mail_deliveries', timestamps: false)]
#[Fillable(['sender_user_id', 'recipient_user_id', 'forwarder_user_id', 'recipient', 'original', 'status', 'code', 'relay', 'answer', 'folder', 'discarded', 'attempts', 'refusal_key', 'last_at'])]
class MailDelivery extends Model
{
    /** @use HasFactory<MailDeliveryFactory> */
    use HasFactory;

    /**
     * Get the attributes that should be cast.
     *
     * @return array<string, string>
     */
    protected function casts(): array
    {
        return [
            'status' => MailDeliveryStatus::class,
            'discarded' => 'boolean',
            'attempts' => 'integer',
            'last_at' => 'datetime',
        ];
    }

    /**
     * @return BelongsTo<MailMessage, $this>
     */
    public function message(): BelongsTo
    {
        return $this->belongsTo(MailMessage::class, 'mail_message_id');
    }

    /**
     * @return BelongsTo<User, $this>
     */
    public function senderAccount(): BelongsTo
    {
        return $this->belongsTo(User::class, 'sender_user_id');
    }

    /**
     * @return BelongsTo<User, $this>
     */
    public function recipientAccount(): BelongsTo
    {
        return $this->belongsTo(User::class, 'recipient_user_id');
    }

    /**
     * @return BelongsTo<User, $this>
     */
    public function forwarderAccount(): BelongsTo
    {
        return $this->belongsTo(User::class, 'forwarder_user_id');
    }
}
