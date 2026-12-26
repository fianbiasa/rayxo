<?php

namespace App\Support;

use App\Enums\MailDeliveryStatus;
use App\Models\MailDelivery;

/**
 * What the answer of a mail server means and what to do about it, in plain
 * words. Servers phrase their answers as they like; the code (RFC 3463)
 * and the usual words tell most of them apart.
 */
final class MailDeliveryReason
{
    /**
     * @param  bool  $mailbox  Whether to tell what the recipient's mailbox did with it.
     * @return string Empty when the answer says it best.
     */
    public static function explain(MailDelivery $delivery, bool $mailbox): string
    {
        $answer = strtolower((string) $delivery->answer);

        return match ($delivery->status) {
            MailDeliveryStatus::Sent => self::arrival($delivery, $mailbox),
            MailDeliveryStatus::Held => __('This account reached its daily send limit. The email goes out by itself once there is room again.'),
            MailDeliveryStatus::Deleted => __('The email was deleted from the mail queue before it could be delivered.'),
            MailDeliveryStatus::Rejected, MailDeliveryStatus::Postponed => self::refusedHere($answer) ?: self::problem($delivery->code, $answer),
            MailDeliveryStatus::Deferred, MailDeliveryStatus::Bounced => self::refusedElsewhere($delivery->code, $answer) ?: self::problem($delivery->code, $answer),
        };
    }

    /**
     * Where an email that arrived is now.
     */
    private static function arrival(MailDelivery $delivery, bool $mailbox): string
    {
        $local = str_contains((string) $delivery->relay, 'dovecot-lmtp');

        return match (true) {
            $delivery->relay === 'local' && str_starts_with((string) $delivery->answer, 'forwarded as') => __('The email was passed on to another address.'),
            $delivery->relay === 'local' => __('The email is in the mail file of the Linux user (/var/mail) on this server, not in a mailbox.'),
            ! $local => __('The other mail server accepted the email. If the recipient does not see it, it may be in their spam folder.'),
            ! $mailbox => __('The email is in the mailbox of the recipient.'),
            $delivery->discarded => __('A filter of the mailbox deleted the email.'),
            $delivery->folder === null, $delivery->folder === 'INBOX' => __('The email is in the inbox.'),
            $delivery->folder === 'Junk' => __('The email looks like spam, so it is in the Junk folder.'),
            default => __('The email is in the mailbox: :folder.', ['folder' => str_replace('INBOX', __('Inbox'), $delivery->folder)]),
        };
    }

    /**
     * What this server refuses, or nothing when it is none of these.
     */
    private static function refusedHere(string $answer): string
    {
        return match (true) {
            str_contains($answer, 'daily sending limit') => __('The daily send limit was reached, so the email was not accepted. Send it again later.'),
            str_contains($answer, 'not owned by user') => __("The mail app signed in as one address but sent as another. Use the mailbox's own address as the sender."),
            str_contains($answer, 'relay access denied') => __("The recipient's domain does not receive email on this server. To receive it here, create an email account or forwarder on that domain first. If another service receives its email, check that its MX records point there."),
            str_contains($answer, 'client host rejected: access denied') => __('The mail app or website did not sign in. Ports 465 and 587 only take email after signing in with an email account.'),
            self::has($answer, '/blocked using|blocklist|blacklist/') => __('This server does not accept email from the sending server because it is on a block list.'),
            self::has($answer, '/virus|malware|infected/') => __('This server found a virus in the email.'),
            self::has($answer, '/spam|gtube/') => __('This server refused the email because it looks like spam.'),
            default => '',
        };
    }

    /**
     * What other servers refuse.
     */
    private static function refusedElsewhere(?string $code, string $answer): string
    {
        return match (true) {
            self::has($answer, '/\brelay(ing)? (access )?(denied|not (permitted|allowed))|\b(unable|not (permitted|allowed)) to relay\b/') => __("The other mail server does not take email for the recipient's domain. That domain's MX record may be wrong."),
            self::has($answer, '/\b(spf|dkim|dmarc)\b|unauthenticated|not authenticated/') || self::has((string) $code, '/^[45]\.7\.2[0-9]$/') => __("The other mail server could not confirm that the email really comes from the sender's domain. Check the domain's SPF, DKIM and DMARC records."),
            self::has($answer, '/blocked using|block ?list|black ?list|spamhaus|barracuda|spamcop|sorbs|poor reputation|bad reputation|low reputation|\blisted\b/') => __("The other mail server does not trust this server's IP address, for example because it is on a block list. The administrator can ask for it to be removed."),
            self::has($answer, '/spam|junk|unsolicited|content (was )?(rejected|blocked)|virus/') => __('The other mail server refused the email because it looks like spam.'),
            default => '',
        };
    }

    /**
     * What both have in common.
     */
    private static function problem(?string $code, string $answer): string
    {
        $code = substr((string) $code, 2);

        return match (true) {
            self::has($answer, '/mail to (command|file) is restricted/') => __('A .forward file can pass email on to an address only, not to a program or a file.'),
            str_contains($answer, 'nullmx') => __("The recipient's domain does not take email."),
            self::has($answer, '/greylist|gr[ae]y-list|rate limit|too many|try again later|slow down/') => __('The mail server asks to try again later.'),
            $code === '2.2' || self::has($answer, '/quota|mailbox (is )?full|out of storage|insufficient (system )?storage/') => __("The recipient's mailbox is full."),
            $code === '1.1' || self::has($answer, '/user unknown|unknown user|no such (user|recipient|mailbox)|does not exist|invalid (recipient|mailbox)|mailbox (unavailable|not found)|recipient (not found|unknown)/') => __("The recipient's address does not exist. Check its spelling."),
            $code === '3.4' || self::has($answer, '/too large|size exceeds|exceeds (the )?(maximum|size)/') => __('The email is too large.'),
            in_array($code, ['1.2', '4.4'], true) || self::has($answer, '/host not found|domain not found|name service error/') => __("The recipient's domain does not exist or has no mail server. Check its spelling."),
            $code === '4.1' || self::has($answer, '/timed out|connection refused|no route to host|network is unreachable|lost connection|connection reset/') => __("The recipient's mail server does not answer."),
            $code === '4.6' || str_contains($answer, 'loop') => __('The email goes in circles: a forwarder leads back to where it came from.'),
            default => '',
        };
    }

    private static function has(string $text, string $pattern): bool
    {
        return preg_match($pattern, $text) === 1;
    }
}
