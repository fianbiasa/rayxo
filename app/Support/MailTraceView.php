<?php

namespace App\Support;

use App\Enums\MailDeliveryStatus;
use App\Models\MailDelivery;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Query\Builder as QueryBuilder;

/**
 * The emails someone may look up, and what they may see of each: everything
 * for administrators; for others the part of the accounts that are theirs.
 *
 * The sender does not learn where a forwarder of another account leads, or
 * to how many addresses, or what the recipient's mailbox did with the
 * email; the recipient does not learn from which device it was sent or who
 * signed in. A search only looks at what is shown, or its results would
 * tell the rest.
 */
final class MailTraceView
{
    /**
     * @param  list<int>|null  $accounts  The accounts that are theirs; null is everything.
     */
    private function __construct(private ?array $accounts) {}

    /**
     * What a user sees: administrators everything, resellers the emails of
     * their hosting accounts, others their own.
     */
    public static function for(User $user): self
    {
        return match (true) {
            $user->isAdmin() => new self(null),
            $user->isReseller() => new self(array_values(User::query()->where('owner_id', $user->id)->get(['id'])->map(fn (User $account): int => $account->id)->all())),
            default => new self([$user->id]),
        };
    }

    /**
     * The deliveries they may see, newest first.
     *
     * @param  array{search: string, direction: string, status: string, days: int}  $filters
     * @return Builder<MailDelivery>
     */
    public function deliveries(array $filters): Builder
    {
        $like = "%{$filters['search']}%";

        return MailDelivery::query()
            ->with(['message', 'senderAccount:id,username', 'recipientAccount:id,username', 'forwarderAccount:id,username'])
            ->where('last_at', '>=', now()->subDays($filters['days']))
            ->when($this->accounts !== null || $filters['direction'] !== '', fn (Builder $query) => $query
                ->where(function (Builder $query) use ($filters): void {
                    if ($filters['direction'] !== 'received') {
                        $this->whereTheirs($query, 'sender_user_id');
                    }

                    if ($filters['direction'] !== 'sent') {
                        $this->whereTheirs($query, 'recipient_user_id');
                        $this->whereTheirs($query, 'forwarder_user_id');
                    }
                }))
            ->when($this->accounts !== null, $this->oneOfAForwarder(...))
            ->when($filters['status'] !== '', fn (Builder $query) => $query->whereIn('status', match ($filters['status']) {
                'waiting' => MailDeliveryStatus::waiting(),
                'failed' => MailDeliveryStatus::failures(),
                default => [MailDeliveryStatus::Sent],
            }))
            ->when($filters['search'] !== '', fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->where('original', 'like', $like)
                ->orWhere(fn (Builder $query) => $query
                    ->where('recipient', 'like', $like)
                    ->when($this->accounts !== null, fn (Builder $query) => $query->where(fn (Builder $query) => $query
                        ->whereNull('original')
                        ->orWhereIn('recipient_user_id', $this->accounts ?? [])
                        ->orWhereIn('forwarder_user_id', $this->accounts ?? []))))
                ->orWhereHas('message', fn (Builder $query) => $query
                    ->where('sender', 'like', $like)
                    ->when($this->accounts === null, fn (Builder $query) => $query
                        ->orWhere('login', 'like', $like)
                        ->orWhere('username', $filters['search'])
                        ->orWhere('queue_id', $filters['search'])))))
            ->latest('last_at')
            ->latest('id');
    }

    /**
     * What they see of a delivery.
     *
     * @return array<string, mixed>
     */
    public function present(MailDelivery $delivery): array
    {
        $message = $delivery->message;
        $sent = $this->theirs($delivery->sender_user_id);
        $received = $this->theirs($delivery->recipient_user_id);
        $forwarded = $this->theirs($delivery->forwarder_user_id);
        $fromHere = $message->login !== null || $message->username !== null;
        $target = $received || $forwarded || $delivery->original === null;

        return [
            'id' => $delivery->id,
            'last_at' => $delivery->last_at->toIso8601String(),
            'sent_at' => $message->sent_at->toIso8601String(),
            'direction' => match (true) {
                $delivery->sender_user_id !== null && $sent => $received && $delivery->recipient_user_id !== null ? 'internal' : 'sent',
                $delivery->recipient_user_id !== null || $delivery->forwarder_user_id !== null => 'received',
                default => 'server',
            },
            'sender' => $message->sender,
            'recipient' => $target ? $delivery->recipient : $delivery->original,
            'original' => $target ? $delivery->original : null,
            'status' => $delivery->status->value,
            'reason' => ($target || $delivery->status !== MailDeliveryStatus::Sent
                ? MailDeliveryReason::explain($delivery, mailbox: $received)
                : __('The email was delivered.')) ?: null,
            'code' => $target ? $delivery->code : null,
            'relay' => $target ? $delivery->relay : null,
            'answer' => $target ? $delivery->answer : null,
            'folder' => $received ? $delivery->folder : null,
            'discarded' => $received && $delivery->discarded,
            'attempts' => $delivery->attempts,
            'size' => $message->size,
            'message_id' => $message->message_id,
            'queue_id' => $message->queue_id,
            'client' => $sent || ! $fromHere ? $message->client : null,
            'login' => $sent ? $message->login : null,
            'script' => $sent && $message->username !== null,
            'sender_account' => $sent ? ($delivery->senderAccount->username ?? $message->username) : null,
            'recipient_account' => ($received ? $delivery->recipientAccount?->username : null)
                ?? ($forwarded ? $delivery->forwarderAccount?->username : null),
        ];
    }

    /**
     * Of the addresses a forwarder of another account leads to, show only
     * one: where the email arrived, if it did. A mailbox that also passes
     * its email on is shown as that mailbox.
     *
     * @param  Builder<MailDelivery>  $query
     */
    private function oneOfAForwarder(Builder $query): void
    {
        $order = "CASE %s.status WHEN 'sent' THEN 0 WHEN 'deferred' THEN 1 ELSE 2 END";

        $query->where(fn (Builder $query) => $query
            ->whereNull('original')
            ->orWhereIn('recipient_user_id', $this->accounts ?? [])
            ->orWhereIn('forwarder_user_id', $this->accounts ?? [])
            ->orWhere(fn (Builder $query) => $query
                ->whereNotExists(fn (QueryBuilder $better) => $better
                    ->from('mail_deliveries', 'better')
                    ->whereColumn('better.mail_message_id', 'mail_deliveries.mail_message_id')
                    ->whereColumn('better.original', 'mail_deliveries.original')
                    ->whereRaw('('.sprintf($order, 'better').', better.id) < ('.sprintf($order, 'mail_deliveries').', mail_deliveries.id)'))
                ->whereNotExists(fn (QueryBuilder $mailbox) => $mailbox
                    ->from('mail_deliveries', 'mailbox')
                    ->whereColumn('mailbox.mail_message_id', 'mail_deliveries.mail_message_id')
                    ->whereColumn('mailbox.recipient', 'mail_deliveries.original')
                    ->whereNull('mailbox.original'))));
    }

    /**
     * @param  Builder<MailDelivery>  $query
     */
    private function whereTheirs(Builder $query, string $column): void
    {
        if ($this->accounts === null) {
            $query->orWhereNotNull($column);
        } else {
            $query->orWhereIn($column, $this->accounts);
        }
    }

    private function theirs(?int $account): bool
    {
        return $this->accounts === null || in_array($account, $this->accounts, true);
    }
}
