<?php

namespace App\Enums;

/**
 * What became of an email for one recipient, as the agent tells it
 * (mail.trace).
 */
enum MailDeliveryStatus: string
{
    /**
     * The recipient's server, or the mailbox here, has it.
     */
    case Sent = 'sent';

    /**
     * Not accepted yet; Postfix tries again by itself.
     */
    case Deferred = 'deferred';

    /**
     * Given up on; the sender got a report.
     */
    case Bounced = 'bounced';

    /**
     * Refused by this server.
     */
    case Rejected = 'rejected';

    /**
     * Refused by this server for now; the sender should try again.
     */
    case Postponed = 'postponed';

    /**
     * From a script of an account, and waiting for its daily send limit.
     */
    case Held = 'held';

    /**
     * Taken out of the queue by the administrator.
     */
    case Deleted = 'deleted';

    /**
     * The statuses that are over without the recipient having it.
     *
     * @return list<self>
     */
    public static function failures(): array
    {
        return [self::Bounced, self::Rejected, self::Postponed, self::Deleted];
    }

    /**
     * The statuses that end by themselves.
     *
     * @return list<self>
     */
    public static function waiting(): array
    {
        return [self::Deferred, self::Held];
    }

    /**
     * Whether this server did not take the email in: a sender that keeps
     * trying gives the same line again and again.
     */
    public function isRefusal(): bool
    {
        return in_array($this, [self::Rejected, self::Postponed, self::Held], true);
    }
}
