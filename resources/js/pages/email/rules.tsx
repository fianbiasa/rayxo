import { Form, Head, Link } from '@inertiajs/react';
import {
    ArrowLeft,
    Filter,
    MessageSquareReply,
    ShieldAlert,
    Trash2,
} from 'lucide-react';
import { useState } from 'react';
import { AffixInput } from '@/components/affix-input';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { index as emailIndex } from '@/routes/email';
import { update as updateAutoreply } from '@/routes/email/autoreply';
import { update as updateSpam } from '@/routes/email/spam';
import {
    destroy as destroyFilter,
    store as storeFilter,
} from '@/routes/email/filters';

type Autoreply = {
    enabled: boolean;
    subject: string;
    body: string;
    starts_on: string | null;
    ends_on: string | null;
    interval_days: number;
};

type FilterRow = {
    id: number;
    field: 'from' | 'to' | 'subject';
    operator: 'contains' | 'is';
    value: string;
    action: 'move' | 'forward' | 'discard';
    target: string | null;
};

type SpamSettings = {
    /** Whether the mailbox has its own filter (else the server's default). */
    custom: boolean;
    threshold: number;
    action: 'junk' | 'delete' | 'tag';
    whitelist: string[];
    blacklist: string[];
    max_senders: number;
};

type Props = {
    mailbox: { id: number; address: string; ready: boolean };
    autoreply: Autoreply | null;
    filters: FilterRow[];
    max_filters: number;
    spam: SpamSettings;
};

const fieldLabels: Record<FilterRow['field'], TranslationKey> = {
    from: tk('From'),
    to: tk('To or Cc'),
    subject: tk('Subject'),
};

const operatorLabels: Record<FilterRow['operator'], TranslationKey> = {
    contains: tk('contains'),
    is: tk('is exactly'),
};

const actionLabels: Record<FilterRow['action'], TranslationKey> = {
    move: tk('Move into folder'),
    forward: tk('Forward a copy to'),
    discard: tk('Delete'),
};

const textareaClass =
    'min-h-36 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

const triggerClass =
    'w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11';

export default function EmailRules({
    mailbox,
    autoreply,
    filters,
    max_filters,
    spam,
}: Props) {
    return (
        <>
            <Head
                title={t('Filters for :address', { address: mailbox.address })}
            />

            <div>
                <Button asChild variant="ghost" size="sm">
                    <Link href={emailIndex()}>
                        <ArrowLeft /> {t('All email accounts')}
                    </Link>
                </Button>
            </div>

            <PageHeader
                title={<span className="break-all">{mailbox.address}</span>}
                description={t(
                    'Spam filter, auto-reply and filters for mail coming into this account. Spam is handled first, so it never gets an auto-reply.',
                )}
            />

            {!mailbox.ready && (
                <p className="flex items-center gap-2 text-sm text-muted-foreground">
                    <Spinner />{' '}
                    {t(
                        "The domain's email is being set up; the settings here take effect after that.",
                    )}
                </p>
            )}

            <SpamPanel mailbox={mailbox} spam={spam} />

            <AutoreplyPanel mailbox={mailbox} autoreply={autoreply} />

            <FiltersPanel
                mailbox={mailbox}
                filters={filters}
                maxFilters={max_filters}
            />
        </>
    );
}

function AutoreplyPanel({
    mailbox,
    autoreply,
}: {
    mailbox: Props['mailbox'];
    autoreply: Autoreply | null;
}) {
    const [enabled, setEnabled] = useState(autoreply?.enabled ?? false);

    return (
        <Panel
            title={t('Auto-reply')}
            description={t(
                "Senders get this reply, for example while you're on leave. Each sender gets it at most once per interval you choose.",
            )}
        >
            <Form
                {...updateAutoreply.form(mailbox.id)}
                options={{ preserveScroll: true, preserveState: true }}
                className="grid max-w-2xl gap-5"
            >
                {({ processing, errors }) => (
                    <>
                        <input
                            type="hidden"
                            name="enabled"
                            value={enabled ? '1' : '0'}
                        />
                        <div className="flex items-center gap-3">
                            <Checkbox
                                id="autoreply-enabled"
                                checked={enabled}
                                onCheckedChange={(checked) =>
                                    setEnabled(checked === true)
                                }
                            />
                            <Label htmlFor="autoreply-enabled">
                                {t('Send an auto-reply')}
                            </Label>
                        </div>

                        <div className="grid gap-2">
                            <Label htmlFor="autoreply-subject">
                                {t('Subject')}
                            </Label>
                            <Input
                                id="autoreply-subject"
                                name="subject"
                                defaultValue={autoreply?.subject ?? ''}
                                maxLength={150}
                                placeholder={t('Out of office')}
                                className="h-11 rounded-xl bg-card"
                                aria-invalid={errors.subject ? true : undefined}
                            />
                            <InputError message={errors.subject} />
                        </div>

                        <div className="grid gap-2">
                            <Label htmlFor="autoreply-body">
                                {t('Reply message')}
                            </Label>
                            <textarea
                                id="autoreply-body"
                                name="body"
                                defaultValue={autoreply?.body ?? ''}
                                maxLength={5000}
                                placeholder={t(
                                    "Thank you for your email. I'm out of the office until the 20th and will reply when I'm back.",
                                )}
                                className={textareaClass}
                                aria-invalid={errors.body ? true : undefined}
                            />
                            <InputError message={errors.body} />
                        </div>

                        <div className="grid gap-4 sm:grid-cols-3">
                            <div className="grid gap-2">
                                <Label htmlFor="autoreply-starts">
                                    {t('Start date')}
                                </Label>
                                <Input
                                    id="autoreply-starts"
                                    name="starts_on"
                                    type="date"
                                    defaultValue={autoreply?.starts_on ?? ''}
                                    className="h-11 rounded-xl bg-card"
                                    aria-invalid={
                                        errors.starts_on ? true : undefined
                                    }
                                />
                                <InputError message={errors.starts_on} />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="autoreply-ends">
                                    {t('End date')}
                                </Label>
                                <Input
                                    id="autoreply-ends"
                                    name="ends_on"
                                    type="date"
                                    defaultValue={autoreply?.ends_on ?? ''}
                                    className="h-11 rounded-xl bg-card"
                                    aria-invalid={
                                        errors.ends_on ? true : undefined
                                    }
                                />
                                <InputError message={errors.ends_on} />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="autoreply-interval">
                                    {t('Interval per sender')}
                                </Label>
                                <AffixInput
                                    id="autoreply-interval"
                                    name="interval_days"
                                    type="number"
                                    inputMode="numeric"
                                    min={1}
                                    max={30}
                                    step={1}
                                    suffix={t('days')}
                                    defaultValue={autoreply?.interval_days ?? 1}
                                    invalid={Boolean(errors.interval_days)}
                                />
                                <InputError message={errors.interval_days} />
                            </div>
                        </div>
                        <p className="-mt-2 text-xs text-muted-foreground">
                            {t(
                                'Leave the dates empty to keep replying until you turn it off.',
                            )}
                        </p>

                        <div>
                            <Button
                                type="submit"
                                size="lg"
                                disabled={processing}
                            >
                                {processing ? (
                                    <Spinner />
                                ) : (
                                    <MessageSquareReply />
                                )}
                                {t('Save auto-reply')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}

function FiltersPanel({
    mailbox,
    filters,
    maxFilters,
}: {
    mailbox: Props['mailbox'];
    filters: FilterRow[];
    maxFilters: number;
}) {
    const [field, setField] = useState<FilterRow['field']>('subject');
    const [operator, setOperator] = useState<FilterRow['operator']>('contains');
    const [action, setAction] = useState<FilterRow['action']>('move');
    const [formKey, setFormKey] = useState(0);
    const [deleting, setDeleting] = useState<FilterRow | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);
    const isFull = filters.length >= maxFilters;

    return (
        <Panel
            title={t('Filters')}
            description={t(
                'Filters run in order on every incoming email. A filter that moves or deletes the email stops the filters after it.',
            )}
        >
            <div className="grid gap-6">
                <Form
                    key={formKey}
                    {...storeFilter.form(mailbox.id)}
                    options={{ preserveScroll: true, preserveState: true }}
                    onSuccess={() => setFormKey((key) => key + 1)}
                    className="grid gap-4"
                >
                    {({ processing, errors }) => (
                        <>
                            <input type="hidden" name="field" value={field} />
                            <input
                                type="hidden"
                                name="operator"
                                value={operator}
                            />
                            <input type="hidden" name="action" value={action} />

                            <div className="grid gap-2">
                                <Label htmlFor="filter-value">{t('If')}</Label>
                                <div className="grid gap-2 sm:grid-cols-[auto_auto_1fr]">
                                    <Select
                                        value={field}
                                        onValueChange={(value) =>
                                            setField(
                                                value as FilterRow['field'],
                                            )
                                        }
                                        disabled={isFull}
                                    >
                                        <SelectTrigger
                                            aria-label={t('Part to check')}
                                            className={`${triggerClass} sm:min-w-40`}
                                        >
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            {Object.entries(fieldLabels).map(
                                                ([value, label]) => (
                                                    <SelectItem
                                                        key={value}
                                                        value={value}
                                                    >
                                                        {t(label)}
                                                    </SelectItem>
                                                ),
                                            )}
                                        </SelectContent>
                                    </Select>
                                    <Select
                                        value={operator}
                                        onValueChange={(value) =>
                                            setOperator(
                                                value as FilterRow['operator'],
                                            )
                                        }
                                        disabled={isFull}
                                    >
                                        <SelectTrigger
                                            aria-label={t('How to match')}
                                            className={`${triggerClass} sm:min-w-36`}
                                        >
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            {Object.entries(operatorLabels).map(
                                                ([value, label]) => (
                                                    <SelectItem
                                                        key={value}
                                                        value={value}
                                                    >
                                                        {t(label)}
                                                    </SelectItem>
                                                ),
                                            )}
                                        </SelectContent>
                                    </Select>
                                    <Input
                                        id="filter-value"
                                        name="value"
                                        required
                                        maxLength={200}
                                        disabled={isFull}
                                        placeholder={
                                            field === 'subject'
                                                ? t('invoice')
                                                : 'billing@example.com'
                                        }
                                        className="h-11 rounded-xl bg-card"
                                        aria-invalid={
                                            errors.value ? true : undefined
                                        }
                                    />
                                </div>
                                <InputError message={errors.value} />
                            </div>

                            <div className="grid gap-2">
                                <Label htmlFor="filter-target">
                                    {t('Then')}
                                </Label>
                                <div className="grid gap-2 sm:grid-cols-[auto_1fr]">
                                    <Select
                                        value={action}
                                        onValueChange={(value) =>
                                            setAction(
                                                value as FilterRow['action'],
                                            )
                                        }
                                        disabled={isFull}
                                    >
                                        <SelectTrigger
                                            aria-label={t('Filter action')}
                                            className={`${triggerClass} sm:min-w-52`}
                                        >
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            {Object.entries(actionLabels).map(
                                                ([value, label]) => (
                                                    <SelectItem
                                                        key={value}
                                                        value={value}
                                                    >
                                                        {t(label)}
                                                    </SelectItem>
                                                ),
                                            )}
                                        </SelectContent>
                                    </Select>
                                    {action !== 'discard' && (
                                        <Input
                                            id="filter-target"
                                            name="target"
                                            required
                                            disabled={isFull}
                                            type={
                                                action === 'forward'
                                                    ? 'email'
                                                    : 'text'
                                            }
                                            maxLength={
                                                action === 'forward' ? 254 : 64
                                            }
                                            placeholder={
                                                action === 'forward'
                                                    ? 'name@gmail.com'
                                                    : t('Invoices')
                                            }
                                            className="h-11 rounded-xl bg-card"
                                            aria-invalid={
                                                errors.target ? true : undefined
                                            }
                                        />
                                    )}
                                </div>
                                <InputError message={errors.target} />
                                {action === 'move' && (
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            "The folder is created automatically if it doesn't exist yet.",
                                        )}
                                    </p>
                                )}
                            </div>

                            <div>
                                <Button
                                    type="submit"
                                    size="lg"
                                    disabled={processing || isFull}
                                >
                                    {processing ? <Spinner /> : <Filter />}
                                    {t('Add filter')}
                                </Button>
                            </div>
                            {isFull && (
                                <p className="text-sm text-muted-foreground">
                                    {tc(
                                        'This email account already has :count filter, the maximum.|This email account already has :count filters, the maximum.',
                                        maxFilters,
                                    )}
                                </p>
                            )}
                        </>
                    )}
                </Form>

                {filters.length > 0 && (
                    <div className="-mx-6 -mb-6 overflow-x-auto border-t">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('If')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Then')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {filters.map((filter) => (
                                    <tr
                                        key={filter.id}
                                        className={tableStyles.row}
                                    >
                                        <td
                                            className={`${tableStyles.td} text-sm`}
                                        >
                                            {t(fieldLabels[filter.field])}{' '}
                                            {t(operatorLabels[filter.operator])}{' '}
                                            <span className="font-mono font-semibold break-all">
                                                "{filter.value}"
                                            </span>
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-sm`}
                                        >
                                            {t(actionLabels[filter.action])}{' '}
                                            {filter.target !== null && (
                                                <span className="font-mono font-semibold break-all">
                                                    {filter.target}
                                                </span>
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex justify-end">
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    aria-label={t(
                                                        'Delete filter',
                                                    )}
                                                    onClick={() => {
                                                        setDeleting(filter);
                                                        setDialogOpen(true);
                                                    }}
                                                >
                                                    <Trash2 />
                                                </Button>
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </div>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {deleting !== null && (
                        <Form
                            key={`delete-${deleting.id}`}
                            {...destroyFilter.form(deleting.id)}
                            options={{
                                preserveScroll: true,
                                preserveState: true,
                            }}
                            onSuccess={() => setDialogOpen(false)}
                            className="grid gap-4"
                        >
                            {({ processing, errors }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t('Delete this filter?')}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {t(fieldLabels[deleting.field])}{' '}
                                            {t(
                                                operatorLabels[
                                                    deleting.operator
                                                ],
                                            )}{' '}
                                            "{deleting.value}".{' '}
                                            {t(
                                                'Mail that arrives after this is no longer filtered by it.',
                                            )}
                                        </DialogDescription>
                                    </DialogHeader>
                                    <InputError message={errors.filter} />
                                    <DialogFooter className="gap-2">
                                        <DialogClose asChild>
                                            <Button
                                                type="button"
                                                variant="secondary"
                                            >
                                                {t('Cancel')}
                                            </Button>
                                        </DialogClose>
                                        <Button
                                            type="submit"
                                            variant="destructive"
                                            disabled={processing}
                                        >
                                            {processing && <Spinner />}
                                            {t('Delete filter')}
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    )}
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

const spamActions: Record<SpamSettings['action'], TranslationKey> = {
    junk: tk('Move to the Junk folder'),
    delete: tk('Delete'),
    tag: tk('Only mark it (it stays in the Inbox)'),
};

/**
 * The mailbox's own spam filter: from which spam score mail is spam, what
 * happens to it, and senders that never or always count as spam.
 */
function SpamPanel({
    mailbox,
    spam,
}: {
    mailbox: Props['mailbox'];
    spam: SpamSettings;
}) {
    const [action, setAction] = useState<SpamSettings['action']>(spam.action);

    return (
        <Panel
            title={t('Spam filter')}
            description={
                spam.custom
                    ? t("This email account's own spam settings.")
                    : t(
                          'This email account uses the default settings: mail with a spam score of 6 or more goes to the Junk folder.',
                      )
            }
        >
            <Form
                {...updateSpam.form(mailbox.id)}
                options={{ preserveScroll: true }}
                className="grid gap-5"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-2">
                                <Label htmlFor="spam-threshold">
                                    {t('Treat as spam from score')}
                                </Label>
                                <Input
                                    id="spam-threshold"
                                    name="threshold"
                                    type="number"
                                    min={1}
                                    max={30}
                                    defaultValue={spam.threshold}
                                    className="rounded-xl"
                                    required
                                />
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'The score comes from Rspamd; lower is stricter. The default is 6.',
                                    )}
                                </p>
                                <InputError message={errors.threshold} />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="spam-action">
                                    {t('What happens to spam')}
                                </Label>
                                <input
                                    type="hidden"
                                    name="action"
                                    value={action}
                                />
                                <Select
                                    value={action}
                                    onValueChange={(value) =>
                                        setAction(
                                            value as SpamSettings['action'],
                                        )
                                    }
                                >
                                    <SelectTrigger
                                        id="spam-action"
                                        className={triggerClass}
                                    >
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        {(
                                            Object.keys(
                                                spamActions,
                                            ) as SpamSettings['action'][]
                                        ).map((key) => (
                                            <SelectItem key={key} value={key}>
                                                {t(spamActions[key])}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                                <InputError message={errors.action} />
                            </div>
                        </div>

                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-2">
                                <Label htmlFor="spam-whitelist">
                                    {t('Not spam (whitelist)')}
                                </Label>
                                <textarea
                                    id="spam-whitelist"
                                    name="whitelist"
                                    defaultValue={spam.whitelist.join('\n')}
                                    placeholder={
                                        'boss@example.com\n@partner.example'
                                    }
                                    className={textareaClass}
                                />
                                <InputError
                                    message={
                                        errors.whitelist ??
                                        Object.entries(errors).find(([key]) =>
                                            key.startsWith('whitelist.'),
                                        )?.[1]
                                    }
                                />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="spam-blacklist">
                                    {t('Always spam (blacklist)')}
                                </Label>
                                <textarea
                                    id="spam-blacklist"
                                    name="blacklist"
                                    defaultValue={spam.blacklist.join('\n')}
                                    placeholder={
                                        'ads@example.com\n@spammer.example'
                                    }
                                    className={textareaClass}
                                />
                                <InputError
                                    message={
                                        errors.blacklist ??
                                        Object.entries(errors).find(([key]) =>
                                            key.startsWith('blacklist.'),
                                        )?.[1]
                                    }
                                />
                            </div>
                        </div>
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'One sender per line: a full address, or @domain for every address on that domain. At most :max per list.',
                                { max: spam.max_senders },
                            )}
                        </p>

                        <div>
                            <Button type="submit" disabled={processing}>
                                {processing ? <Spinner /> : <ShieldAlert />}
                                {t('Save spam filter')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}
