<?php

namespace App\Support;

use App\Models\MailFilter;
use App\Models\MailSpamSetting;
use App\Rules\ValidMailAddresses;
use Closure;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Validation\Rule;

/**
 * What the filters, the automatic reply and the spam filter of a mailbox
 * may hold, whether they come from a form or from a backup: all of it ends
 * up in the mailbox's Sieve script ({@see SieveScript}).
 */
final class MailRuleValidation
{
    /**
     * What a filter checks (from, to, subject), how (contains, is), the text
     * (one line), and what happens: move to a folder (a plain folder name),
     * forward to an address, or delete.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function filter(mixed $action): array
    {
        return [
            'field' => ['required', Rule::in(MailFilter::FIELDS)],
            'operator' => ['required', Rule::in(MailFilter::OPERATORS)],
            'value' => ['required', 'string', 'max:200', 'regex:/^[^\x00-\x1f\x7f]+$/uD'],
            'action' => ['required', Rule::in(MailFilter::ACTIONS)],
            'target' => match ($action) {
                'move' => ['required', 'string', 'max:64', 'regex:/^[^\x00-\x1f\x7f\/"\\\\.][^\x00-\x1f\x7f\/"\\\\]*$/u'],
                'forward' => ['required', 'string', 'max:254', new ValidMailAddresses],
                default => ['nullable'],
            },
        ];
    }

    /**
     * Whether the automatic reply is on, its subject (one line) and body,
     * the optional first and last day, and how many days one sender waits
     * for the next reply.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function autoreply(): array
    {
        return [
            'enabled' => ['required', 'boolean'],
            'subject' => ['required_if_accepted:enabled', 'nullable', 'string', 'max:150', 'regex:/^[^\x00-\x1f\x7f]*$/uD'],
            'body' => ['required_if_accepted:enabled', 'nullable', 'string', 'max:5000', 'regex:/^[^\x00]*$/uD'],
            'starts_on' => ['nullable', 'date_format:Y-m-d'],
            'ends_on' => ['nullable', 'date_format:Y-m-d', 'after_or_equal:starts_on'],
            'interval_days' => ['required', 'integer', 'min:1', 'max:30'],
        ];
    }

    /**
     * The score from which mail is spam, what happens to it, and the senders
     * (addresses and "@domain") that never or always count as spam.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public static function spamSetting(): array
    {
        $sender = function (string $attribute, mixed $value, Closure $fail): void {
            $value = is_string($value) ? $value : '';
            $domain = str_starts_with($value, '@') ? substr($value, 1) : null;
            $valid = $domain !== null
                ? preg_match('/^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$/D', $domain) === 1
                : filter_var($value, FILTER_VALIDATE_EMAIL) !== false && strlen($value) <= 254;

            if (! $valid) {
                $fail(__(':sender is not an email address or a domain.', ['sender' => $value]));
            }
        };

        return [
            'threshold' => ['required', 'integer', 'min:'.MailSpamSetting::MIN_THRESHOLD, 'max:'.MailSpamSetting::MAX_THRESHOLD],
            'action' => ['required', Rule::in(MailSpamSetting::ACTIONS)],
            'whitelist' => ['array', 'max:'.MailSpamSetting::MAX_SENDERS],
            'whitelist.*' => ['string', $sender],
            'blacklist' => ['array', 'max:'.MailSpamSetting::MAX_SENDERS],
            'blacklist.*' => ['string', $sender],
        ];
    }
}
