<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\MailDeliveryStatus;
use App\Enums\Role;
use App\Models\Domain;
use App\Models\MailDelivery;
use App\Models\MailMessage;
use App\Models\Setting;
use App\Models\User;
use Carbon\CarbonImmutable;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/**
 * What became of every email, from the log of the mail server: the agent
 * reads it (mail.trace) and this keeps it, so an account can look up its
 * own. Each read starts where the previous one stopped; the cursor is kept
 * with what it led to, in one transaction, so nothing is kept twice.
 *
 * Whose email it is, is settled here. It was sent by the account whose
 * mailbox signed in or whose script ran, never by the one the sender
 * address names, which anyone can make up. It was received by the account
 * that had the recipient's domain at that time.
 */
class MailTraceService
{
    /**
     * The setting that holds where the last read stopped.
     */
    public const CURSOR_SETTING = 'mail_trace.cursor';

    /**
     * How long an email can be looked up, and how far back the first read
     * goes.
     */
    public const KEEP_DAYS = 30;

    /**
     * How many reads one collection makes at most, while the agent says
     * there is more.
     */
    private const MAX_READS = 10;

    /**
     * How long one collection goes on at most, in seconds; the next one
     * reads the rest. Well within the time its lock holds.
     */
    private const MAX_SECONDS = 60;

    /**
     * How many refused emails are kept of one account per day. Whoever
     * tries thousands of addresses of a domain is not worth more.
     */
    private const MAX_REFUSALS = 2000;

    /**
     * How many deliveries are kept at most, whatever their age.
     */
    private const MAX_DELIVERIES = 500_000;

    /**
     * How many of them one account may have, so one that sends or gets a
     * lot does not push out what the others look up.
     */
    private const MAX_DELIVERIES_OF_ONE = 50_000;

    /**
     * How many emails are kept that went to nobody yet: connections that
     * are busy handing one over, and those that broke off.
     */
    private const MAX_UNFINISHED = 20_000;

    /**
     * Postfix tries what an account's daily send limit holds back about
     * every minute. One it no longer tries was deleted.
     */
    private const HELD_MINUTES = 60;

    /**
     * Who has the domains of the report at hand, by name; null is nobody.
     *
     * @var array<string, array{int, CarbonImmutable|null}|null>
     */
    private array $domains = [];

    /**
     * The hosting accounts of the report at hand, by Linux user; null is
     * none.
     *
     * @var array<string, array{int, CarbonImmutable|null}|null>
     */
    private array $accounts = [];

    /**
     * How many refused emails of a day each account has, as the sender and
     * as the recipient.
     *
     * @var array<string, int>
     */
    private array $refusals = [];

    public function __construct(private AgentClient $agent) {}

    /**
     * Keep what happened since the last read. Does nothing while another
     * process is at it.
     *
     * @return int The number of emails read.
     *
     * @throws AgentException
     */
    public function collect(int $reads = self::MAX_READS): int
    {
        $lock = Cache::lock('mail-trace', 300);

        if (! $lock->get()) {
            return 0;
        }

        try {
            $messages = 0;
            $until = now()->addSeconds(self::MAX_SECONDS);

            for ($read = 0; $read < $reads && now()->lessThan($until); $read++) {
                $cursor = Setting::query()->firstOrCreate(['key' => self::CURSOR_SETTING], ['value' => ''])->value;
                $cursor = is_string($cursor) ? $cursor : '';

                $report = $this->agent->call('mail.trace', [
                    'cursor' => $cursor,
                    'days' => self::KEEP_DAYS,
                ], (int) config('agent.timeout'));

                $messages += $this->store($report, $cursor);

                if (($report['complete'] ?? true) !== false) {
                    $this->endHeld();

                    break;
                }
            }

            return $messages;
        } finally {
            $lock->release();
        }
    }

    /**
     * Read what is new for someone who looks at it now, at most every ten
     * seconds. Without the agent they see what is there.
     */
    public function refresh(): void
    {
        if (! Cache::add('mail-trace.refreshed', true, 10)) {
            return;
        }

        try {
            $this->collect(reads: 1);
        } catch (AgentException $exception) {
            report($exception);
        }
    }

    /**
     * Forget what is too old or too much, every ten minutes.
     */
    public function prune(): void
    {
        if (! Cache::add('mail-trace.pruned', true, 600)) {
            return;
        }

        foreach (['sender_user_id', 'recipient_user_id', 'forwarder_user_id'] as $column) {
            $crowded = MailDelivery::query()
                ->whereNotNull($column)
                ->groupBy($column)
                ->havingRaw('count(*) > ?', [self::MAX_DELIVERIES_OF_ONE])
                ->pluck($column);

            foreach ($crowded as $account) {
                $this->keepNewest(MailDelivery::query()->where($column, $account), self::MAX_DELIVERIES_OF_ONE);
            }
        }

        // An email that is still being tried has a new line now and then.
        MailDelivery::query()->where('last_at', '<', now()->subDays(self::KEEP_DAYS))->delete();
        $this->keepNewest(MailDelivery::query(), self::MAX_DELIVERIES);

        // Without a delivery: a connection that broke off, or all of its
        // deliveries went above. Looking through all of them takes a while.
        if (Cache::add('mail-trace.swept', true, 3600)) {
            MailMessage::query()
                ->where('sent_at', '<', now()->subDay())
                ->whereDoesntHave('deliveries')
                ->delete();
        }

        $this->keepNewest(
            MailMessage::query()->where('sent_at', '>=', now()->subDay())->whereDoesntHave('deliveries'),
            self::MAX_UNFINISHED,
        );
    }

    /**
     * Delete all but the newest of some emails or deliveries.
     *
     * @template TModel of MailMessage|MailDelivery
     *
     * @param  Builder<TModel>  $query
     */
    private function keepNewest(Builder $query, int $count): void
    {
        $last = $query->clone()->orderByDesc('id')->skip($count)->value('id');

        if ($last !== null) {
            $query->where('id', '<=', $last)->delete();
        }
    }

    /**
     * Keep one report of the agent, which starts at $from, and its cursor.
     *
     * @param  array<string, mixed>  $report
     */
    private function store(array $report, string $from): int
    {
        /** @var list<array<string, mixed>> $messages */
        $messages = array_values(array_filter((array) ($report['messages'] ?? []), 'is_array'));

        $this->findOwners($messages);

        return DB::transaction(function () use ($messages, $report, $from): int {
            // Another process that took over because this one was slow has
            // kept it already.
            if (Setting::query()->where('key', self::CURSOR_SETTING)->lockForUpdate()->value('value') !== $from) {
                return 0;
            }

            foreach ($messages as $message) {
                try {
                    DB::transaction(fn () => $this->storeMessage($message));
                } catch (QueryException $exception) {
                    // One email the database does not take (a data or
                    // constraint error) must not keep the cursor, and with
                    // it every later email, where it is.
                    if (! in_array(substr((string) $exception->getCode(), 0, 2), ['22', '23'], true)) {
                        throw $exception;
                    }

                    report($exception);
                }
            }

            if (is_string($report['cursor'] ?? null) && $report['cursor'] !== '') {
                Setting::query()->updateOrCreate(['key' => self::CURSOR_SETTING], ['value' => $report['cursor']]);
            }

            return count($messages);
        });
    }

    /**
     * Keep what a report has of one email: a new one, or more of one that
     * was kept before.
     *
     * @param  array<string, mixed>  $data
     */
    private function storeMessage(array $data): void
    {
        $at = CarbonImmutable::createFromTimestampUTC((int) ($data['at'] ?? 0));
        $queueId = $this->text($data, 'queue_id');
        $known = array_filter([
            'client' => $this->text($data, 'client'),
            'login' => $this->text($data, 'login'),
            'username' => $this->text($data, 'user'),
            'message_id' => $this->text($data, 'message_id'),
            'sender' => is_string($data['sender'] ?? null) ? $data['sender'] : null,
            'size' => (int) ($data['size'] ?? 0) ?: null,
        ], fn (mixed $value): bool => $value !== null);

        $message = ($data['started'] ?? false) === true || $queueId === null ? null : $this->unfinished($queueId, $at);

        /** @var list<array<string, mixed>> $deliveries */
        $deliveries = array_values(array_filter((array) ($data['deliveries'] ?? []), 'is_array'));

        // The end of an email that is not known here, such as one deleted
        // before it was tried.
        if ($message === null && $deliveries === [] && $known === []) {
            return;
        }

        $message ??= new MailMessage(['queue_id' => $queueId, 'sent_at' => $at, 'finished' => false]);
        $message->fill($known);
        $message->finished = $message->finished || ($data['finished'] ?? false) === true;

        // A refused email is only kept when one of its refusals is, but one
        // that is not finished may still go on to its other recipients.
        if ($message->exists || $deliveries === [] || ($queueId !== null && ! $message->finished)) {
            $message->save();
        }

        foreach ($deliveries as $delivery) {
            $this->storeDelivery($message, $delivery);
        }

        $end = match (true) {
            ($data['deleted'] ?? false) === true => MailDeliveryStatus::Deleted,
            ($data['expired'] ?? false) === true => MailDeliveryStatus::Bounced,
            default => null,
        };

        if ($end !== null && $message->exists) {
            $message->deliveries()->where('status', MailDeliveryStatus::Deferred)->update(['status' => $end]);
        }
    }

    /**
     * The email kept before that a report goes on with.
     */
    private function unfinished(string $queueId, CarbonImmutable $at): ?MailMessage
    {
        return MailMessage::query()
            ->where('queue_id', $queueId)
            ->where('finished', false)
            // Postfix gives short IDs, the ones without a z, to others
            // later, and nothing says that a connection broke off before
            // its email was there. A report of the mail server, which has
            // no beginning in the log, must not go on with one of those.
            ->when(! str_contains($queueId, 'z'), fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->whereNotNull('sender')
                ->orWhere('sent_at', '>=', $at->subHour())))
            ->latest('id')
            ->get()
            // The database takes capitals for small letters, Postfix does not.
            ->first(fn (MailMessage $message): bool => $message->queue_id === $queueId);
    }

    /**
     * Keep what became of an email for one recipient.
     *
     * @param  array<string, mixed>  $data
     */
    private function storeDelivery(MailMessage $message, array $data): void
    {
        $status = MailDeliveryStatus::tryFrom((string) ($data['status'] ?? ''));
        $recipient = $this->text($data, 'recipient');

        if ($status === null || $recipient === null) {
            return;
        }

        $at = CarbonImmutable::createFromTimestampUTC((int) ($data['at'] ?? 0));
        $original = $this->text($data, 'original');
        $attempts = max(1, (int) ($data['attempts'] ?? 1));
        $fromHere = $message->login !== null || $message->username !== null;

        // The report before this one had the line that says a script sent
        // it: Postfix keeps it and tries again.
        if ($status === MailDeliveryStatus::Postponed && $message->username !== null) {
            $status = MailDeliveryStatus::Held;
        }

        $owners = [
            'sender_user_id' => match (true) {
                $message->login !== null => $this->ownerOf($message->login, $at),
                $message->username !== null => $this->account($message->username, $at),
                default => null,
            },
            'recipient_user_id' => $this->ownerOf($recipient, $at),
            'forwarder_user_id' => $original === null ? null : $this->ownerOf($original, $at),
        ];

        $outcome = [
            'status' => $status,
            'code' => $this->text($data, 'code'),
            'relay' => $this->text($data, 'relay'),
            'answer' => $this->text($data, 'answer'),
            'folder' => $this->text($data, 'folder'),
            'discarded' => ($data['discarded'] ?? false) === true,
            'refusal_key' => null,
            'last_at' => $at,
        ];

        if ($status->isRefusal()) {
            // An email this server did not take from one of its own accounts
            // never got to the recipient: it is no business of theirs. One
            // from outside for a domain that is not here is nobody's.
            if ($fromHere) {
                $owners['recipient_user_id'] = $owners['forwarder_user_id'] = null;
            } elseif ($owners['recipient_user_id'] === null) {
                return;
            }

            $outcome['refusal_key'] = sha1(serialize([$status->value, $message->sender, $message->login, $message->username, $recipient, $outcome['answer']]));

            if ($this->repeats($outcome, $attempts) || ! $this->hasRoom($owners)) {
                return;
            }
        }

        $message->save();

        $delivery = $status->isRefusal() ? null : $message->deliveries()
            ->where('recipient', $recipient)
            ->where('original', $original)
            ->first();

        if ($delivery === null) {
            $message->deliveries()->create([...$owners, ...$outcome, 'recipient' => $recipient, 'original' => $original, 'attempts' => $attempts]);
        } else {
            $delivery->fill([...$outcome, 'attempts' => $delivery->attempts + $attempts])->save();
        }

        if (! $status->isRefusal() && $message->username !== null) {
            $this->release($message, array_filter([$recipient, $original]), $at);
        }
    }

    /**
     * Whether the refusal is the same as one of the last day, which then
     * counts it: Postfix tries an email held back by the daily send limit
     * every minute, each time as a new one, and other servers and mail apps
     * keep trying too.
     *
     * @param  array<string, mixed>  $outcome
     */
    private function repeats(array $outcome, int $attempts): bool
    {
        $earlier = MailDelivery::query()
            ->where('refusal_key', $outcome['refusal_key'])
            ->where('last_at', '>=', $outcome['last_at']->subDay())
            ->latest('last_at')
            ->first();

        $earlier?->fill([
            // It may have been taken for deleted while Postfix stood still.
            'status' => $outcome['status'],
            'attempts' => $earlier->attempts + $attempts,
            'last_at' => $outcome['last_at']->max($earlier->last_at),
        ])->save();

        return $earlier !== null;
    }

    /**
     * Whether another refused email of its account may be kept today; those
     * of no account count together.
     *
     * @param  array<string, int|null>  $owners
     */
    private function hasRoom(array $owners): bool
    {
        $column = $owners['sender_user_id'] !== null ? 'sender_user_id' : 'recipient_user_id';
        $key = "{$column}:{$owners[$column]}";

        $this->refusals[$key] ??= MailDelivery::query()
            ->when(
                $owners[$column] !== null,
                fn (Builder $query) => $query->where($column, $owners[$column]),
                fn (Builder $query) => $query->whereNull(['sender_user_id', 'recipient_user_id']),
            )
            ->where('last_at', '>=', now()->subDay())
            ->whereIn('status', [MailDeliveryStatus::Rejected, MailDeliveryStatus::Postponed, MailDeliveryStatus::Held])
            ->count();

        return $this->refusals[$key]++ < self::MAX_REFUSALS;
    }

    /**
     * Forget that an email was held back by the daily send limit now that
     * one like it is on its way. If it was another one, Postfix soon tries
     * the one that is still held, which puts it back.
     *
     * @param  array<int, string>  $recipients
     */
    private function release(MailMessage $message, array $recipients, CarbonImmutable $at): void
    {
        $held = MailDelivery::query()
            ->where('status', MailDeliveryStatus::Held)
            ->whereIn('recipient', $recipients)
            ->where('last_at', '<=', $at)
            ->whereHas('message', fn (Builder $query) => $query
                ->where('username', $message->username)
                ->where('sender', $message->sender))
            ->pluck('mail_message_id');

        if ($held->isNotEmpty()) {
            MailMessage::query()->whereIn('id', $held)->delete();
        }
    }

    /**
     * Emails that were held back and that Postfix no longer tries.
     */
    private function endHeld(): void
    {
        MailDelivery::query()
            ->where('status', MailDeliveryStatus::Held)
            ->where('last_at', '<', now()->subMinutes(self::HELD_MINUTES))
            ->update(['status' => MailDeliveryStatus::Deleted]);
    }

    /**
     * Look up whose the addresses and Linux users of a report are, all at
     * once. Those of an email it goes on with are looked up when they are
     * needed.
     *
     * @param  list<array<string, mixed>>  $messages
     */
    private function findOwners(array $messages): void
    {
        $hostname = $this->hostname();
        $domains = [];
        $users = [];

        foreach ($messages as $message) {
            $users[] = $this->text($message, 'user');
            $addresses = [$this->text($message, 'login')];

            foreach ((array) ($message['deliveries'] ?? []) as $delivery) {
                if (is_array($delivery)) {
                    array_push($addresses, $this->text($delivery, 'recipient'), $this->text($delivery, 'original'));
                }
            }

            foreach ($addresses as $address) {
                [$local, $domain] = $this->split($address ?? '');

                if ($domain === $hostname) {
                    $users[] = $local;
                } else {
                    $domains[] = $domain;
                }
            }
        }

        $this->refusals = [];
        $this->domains = [];
        $this->accounts = [];

        foreach (array_chunk(array_values(array_unique(array_filter($domains))), 500) as $names) {
            $this->findDomains($names);
        }

        foreach (array_chunk(array_values(array_unique(array_filter($users))), 500) as $names) {
            $this->findAccounts($names);
        }
    }

    /**
     * @param  list<string>  $names
     */
    private function findDomains(array $names): void
    {
        $this->domains += array_fill_keys($names, null);

        foreach (Domain::query()->whereIn('name', $names)->get(['name', 'user_id', 'created_at']) as $domain) {
            $this->domains[$domain->name] = [$domain->user_id, $domain->created_at?->toImmutable()];
        }
    }

    /**
     * @param  list<string>  $names
     */
    private function findAccounts(array $names): void
    {
        $this->accounts += array_fill_keys($names, null);

        foreach (User::query()->where('role', Role::User)->whereIn('username', $names)->get(['id', 'username', 'created_at']) as $account) {
            $this->accounts[$account->username] = [$account->id, $account->created_at?->toImmutable()];
        }
    }

    /**
     * The account an address belonged to at that time: the one with its
     * domain, or, for an address of the server itself, the one it names.
     */
    private function ownerOf(string $address, CarbonImmutable $at): ?int
    {
        [$local, $domain] = $this->split($address);

        if ($domain === $this->hostname()) {
            return $this->account($local, $at);
        }

        if (! array_key_exists($domain, $this->domains)) {
            $this->findDomains([$domain]);
        }

        return $this->since($this->domains[$domain], $at);
    }

    private function account(string $username, CarbonImmutable $at): ?int
    {
        if (! array_key_exists($username, $this->accounts)) {
            $this->findAccounts([$username]);
        }

        return $this->since($this->accounts[$username], $at);
    }

    /**
     * The owner, unless it was not there yet: the domain or username may
     * have been someone else's before.
     *
     * @param  array{int, CarbonImmutable|null}|null  $owner
     */
    private function since(?array $owner, CarbonImmutable $at): ?int
    {
        return $owner === null || ($owner[1] !== null && $owner[1]->greaterThan($at)) ? null : $owner[0];
    }

    /**
     * @return array{string, string} The local part and the domain, in lower case.
     */
    private function split(string $address): array
    {
        $at = strrpos($address, '@');

        return $at === false
            ? [strtolower($address), '']
            : [strtolower(substr($address, 0, $at)), strtolower(substr($address, $at + 1))];
    }

    private function hostname(): string
    {
        return strtolower((string) parse_url((string) config('app.url'), PHP_URL_HOST));
    }

    /**
     * @param  array<string, mixed>  $data
     */
    private function text(array $data, string $key): ?string
    {
        $value = $data[$key] ?? null;

        return is_string($value) && $value !== '' ? $value : null;
    }
}
