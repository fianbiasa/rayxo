<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\Role;
use App\Models\MailAutoreply;
use App\Models\Mailbox;
use App\Models\MailFilter;
use App\Models\MailSpamSetting;
use App\Models\User;
use App\Support\MailRuleValidation;
use App\Support\SieveScript;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The automatic reply and filters of mailboxes. Every change writes the
 * mailbox's whole Sieve script again ({@see SieveScript}), which the agent
 * puts in the mailbox's folder as the account (mail.sieve_apply); Dovecot
 * runs it on the next delivery.
 */
class MailRulesService
{
    /**
     * The most filters one mailbox may have.
     */
    public const MAX_FILTERS = 50;

    /**
     * The most bytes the rules of an account's mailboxes take in a backup:
     * with its DNS records ({@see DnsBackupService::MAX_BYTES}) they stay
     * well below the 8 MiB the agent accepts in one request.
     */
    public const MAX_BACKUP_BYTES = 2 * 1024 * 1024;

    public function __construct(
        private MailService $mail,
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
    ) {}

    /**
     * Save the mailbox's automatic reply.
     *
     * @param  array{enabled: bool, subject: string, body: string, starts_on: string|null, ends_on: string|null, interval_days: int}  $data  Already validated.
     *
     * @throws ValidationException
     */
    public function saveAutoreply(Mailbox $mailbox, array $data, User $actor): MailAutoreply
    {
        $this->mail->ensureAccountIsActive($mailbox->mailDomain->domain->account, 'subject');

        $autoreply = $mailbox->autoreply()->firstOrNew();
        $autoreply->forceFill($data)->save();

        $this->audit->record('mailbox.autoreply_updated', $mailbox, [
            'address' => $this->mail->address($mailbox),
            'enabled' => $data['enabled'],
            'starts_on' => $data['starts_on'],
            'ends_on' => $data['ends_on'],
        ], $actor);

        $this->apply($mailbox, $actor);

        return $autoreply;
    }

    /**
     * Save the mailbox's own spam filter: the score from which mail is
     * spam, what happens to it, and senders that never or always count as
     * spam (addresses and @domains).
     *
     * @param  array{threshold: int, action: string, whitelist: list<string>, blacklist: list<string>}  $data  Already validated.
     *
     * @throws ValidationException
     */
    public function saveSpamSettings(Mailbox $mailbox, array $data, User $actor): MailSpamSetting
    {
        $this->mail->ensureAccountIsActive($mailbox->mailDomain->domain->account, 'threshold');

        $setting = $mailbox->spamSetting()->firstOrNew();
        $setting->forceFill($data)->save();

        $this->audit->record('mailbox.spam_settings_updated', $mailbox, [
            'address' => $this->mail->address($mailbox),
            'threshold' => $data['threshold'],
            'action' => $data['action'],
            'whitelist' => count($data['whitelist']),
            'blacklist' => count($data['blacklist']),
        ], $actor);

        $this->apply($mailbox, $actor);

        return $setting;
    }

    /**
     * Add a filter after the mailbox's others.
     *
     * @param  array{field: string, operator: string, value: string, action: string, target: string|null}  $data  Already validated.
     *
     * @throws ValidationException
     */
    public function createFilter(Mailbox $mailbox, array $data, User $actor): MailFilter
    {
        $this->mail->ensureAccountIsActive($mailbox->mailDomain->domain->account, 'value');

        if ($mailbox->filters()->count() >= self::MAX_FILTERS) {
            throw ValidationException::withMessages([
                'value' => __('An email account can have at most :max filters.', ['max' => self::MAX_FILTERS]),
            ]);
        }

        if ($data['action'] === 'forward' && $data['target'] === $this->mail->address($mailbox)) {
            throw ValidationException::withMessages([
                'target' => __('A filter cannot forward mail to its own email account.'),
            ]);
        }

        $filter = new MailFilter;
        $filter->forceFill(['mailbox_id' => $mailbox->id, ...$data])->save();

        $this->audit->record('mailbox.filter_created', $mailbox, [
            'address' => $this->mail->address($mailbox),
            ...$data,
        ], $actor);

        $this->apply($mailbox, $actor);

        return $filter;
    }

    /**
     * Remove a filter.
     *
     * @throws ValidationException
     */
    public function deleteFilter(MailFilter $filter, User $actor): void
    {
        $mailbox = $filter->mailbox;

        $this->mail->ensureAccountIsActive($mailbox->mailDomain->domain->account, 'filter');

        $this->audit->record('mailbox.filter_deleted', $mailbox, [
            'address' => $this->mail->address($mailbox),
            'field' => $filter->field,
            'value' => $filter->value,
        ], $actor);

        $filter->delete();

        $this->apply($mailbox, $actor);
    }

    /**
     * The automatic reply, filters and spam filter of each mailbox, by its
     * id, for a backup. Those past MAX_BACKUP_BYTES are left out: the whole
     * backup would fail when its settings did not fit in one request.
     *
     * @param  Collection<int, Mailbox>  $mailboxes
     * @return array<int, array<string, mixed>>
     */
    public function backupSettings(Collection $mailboxes): array
    {
        $size = 0;
        $settings = [];

        foreach ($mailboxes as $mailbox) {
            $rules = $this->rules($mailbox);
            $size += strlen((string) json_encode($rules));

            if ($size > self::MAX_BACKUP_BYTES) {
                break;
            }

            $settings[$mailbox->id] = $rules;
        }

        return $settings;
    }

    /**
     * @return array{autoreply: array<string, mixed>|null, filters: list<array<string, mixed>>, spam: array<string, mixed>|null}
     */
    private function rules(Mailbox $mailbox): array
    {
        $autoreply = $mailbox->autoreply;
        $spam = $mailbox->spamSetting;

        return [
            'autoreply' => $autoreply === null ? null : [
                'enabled' => $autoreply->enabled,
                'subject' => $autoreply->subject,
                'body' => $autoreply->body,
                'starts_on' => $autoreply->starts_on?->toDateString(),
                'ends_on' => $autoreply->ends_on?->toDateString(),
                'interval_days' => $autoreply->interval_days,
            ],
            'filters' => array_values($mailbox->filters->sortBy('id')->map(fn (MailFilter $filter): array => $filter->only(['field', 'operator', 'value', 'action', 'target']))->all()),
            'spam' => $spam?->only(['threshold', 'action', 'whitelist', 'blacklist']),
        ];
    }

    /**
     * Give a mailbox made again from a backup the automatic reply, filters
     * and spam filter it had. A restore never brings the old script itself
     * back, so what the panel shows is what runs. Anything that is not valid
     * is left out.
     *
     * @param  array<mixed>  $saved  What backupSettings() held for it then.
     */
    public function bringBack(Mailbox $mailbox, array $saved, User $actor): void
    {
        $valid = fn (mixed $data, array $rules): ?array => is_array($data) && ($validator = Validator::make($data, $rules))->passes()
            ? $validator->validated()
            : null;

        $autoreply = $valid($saved['autoreply'] ?? null, MailRuleValidation::autoreply());
        $spam = $valid($saved['spam'] ?? null, MailRuleValidation::spamSetting());
        $filters = [];

        foreach (array_slice((array) ($saved['filters'] ?? []), 0, self::MAX_FILTERS) as $filter) {
            $filters[] = $valid($filter, MailRuleValidation::filter(is_array($filter) ? $filter['action'] ?? null : null));
        }

        $filters = array_filter($filters);

        if ($autoreply === null && $spam === null && $filters === []) {
            return;
        }

        if ($autoreply !== null) {
            $mailbox->autoreply()->firstOrNew()->forceFill([
                ...$autoreply,
                'subject' => (string) ($autoreply['subject'] ?? ''),
                'body' => (string) ($autoreply['body'] ?? ''),
            ])->save();
        }

        if ($spam !== null) {
            $mailbox->spamSetting()->firstOrNew()->forceFill(['whitelist' => [], 'blacklist' => [], ...$spam])->save();
        }

        foreach ($filters as $filter) {
            (new MailFilter)->forceFill([
                'mailbox_id' => $mailbox->id,
                ...$filter,
                'target' => $filter['action'] === 'discard' ? null : $filter['target'],
            ])->save();
        }

        $this->apply($mailbox, $actor);
    }

    /**
     * Have the agent write the mailbox's Sieve script as it now is; with no
     * automatic reply or filters, the script is removed.
     */
    public function apply(Mailbox $mailbox, ?User $actor, string $action = 'mail.sieve_apply'): void
    {
        $domain = $mailbox->mailDomain->domain;

        $script = SieveScript::build(
            $this->mail->address($mailbox),
            $mailbox->autoreply()->first(),
            $mailbox->filters()->get(),
            $mailbox->spamSetting()->first(),
        );

        $this->tasks->dispatch($action, [
            'username' => $domain->account->username,
            'domain' => $domain->name,
            'local_part' => $mailbox->local_part,
            'script' => $script,
        ], $domain->account, $actor);
    }

    /**
     * Write the Sieve script of every mailbox with an automatic reply or
     * filters again, for active and suspended accounts. Used by
     * rayxo:rebuild.
     *
     * @return int The number of mailboxes queued.
     */
    public function reapplyAll(?User $actor = null): int
    {
        $queued = 0;

        Mailbox::query()
            ->with('mailDomain.domain.account')
            ->where(fn ($query) => $query->whereHas('autoreply')->orWhereHas('filters')->orWhereHas('spamSetting'))
            ->whereHas('mailDomain.domain.account', fn ($query) => $query
                ->where('role', Role::User)
                ->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended]))
            ->orderBy('id')
            ->each(function (Mailbox $mailbox) use ($actor, &$queued): void {
                $this->apply($mailbox, $actor);
                $queued++;
            });

        return $queued;
    }

    /**
     * Queue a drift check of every managed mailbox's Sieve script, for the
     * config-drift scan.
     *
     * @return int The number of mailboxes queued.
     */
    public function checkAll(?User $actor = null): int
    {
        $queued = 0;

        Mailbox::query()
            ->with('mailDomain.domain.account')
            ->where(fn ($query) => $query->whereHas('autoreply')->orWhereHas('filters')->orWhereHas('spamSetting'))
            ->whereHas('mailDomain.domain.account', fn ($query) => $query
                ->where('role', Role::User)
                ->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended]))
            ->orderBy('id')
            ->each(function (Mailbox $mailbox) use ($actor, &$queued): void {
                $this->apply($mailbox, $actor, 'mail.check_sieve');
                $queued++;
            });

        return $queued;
    }
}
