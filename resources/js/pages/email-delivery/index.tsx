import { Form, Head, router } from '@inertiajs/react';
import {
    ArrowDownLeft,
    ArrowRight,
    ArrowUpRight,
    MailSearch,
    RefreshCw,
    Search,
    Server,
} from 'lucide-react';
import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { useState } from 'react';
import { PageHeader } from '@/components/page-header';
import { Pagination } from '@/components/pagination';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { formatBytes, formatDateTime, formatRelative } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { index as adminEmailDelivery } from '@/routes/admin/email-delivery';
import { index as emailDelivery } from '@/routes/email-delivery';
import { index as resellerEmailDelivery } from '@/routes/reseller/email-delivery';
import type { Paginated } from '@/types';

type Status =
    | 'sent'
    | 'deferred'
    | 'bounced'
    | 'rejected'
    | 'postponed'
    | 'held'
    | 'deleted';

type Direction = 'sent' | 'received' | 'internal' | 'server';

type Delivery = {
    id: number;
    last_at: string;
    sent_at: string;
    direction: Direction;
    /** Empty for a report of a mail server, null when the log did not say. */
    sender: string | null;
    recipient: string;
    /** The address it was sent to, when a forwarder made recipient of it. */
    original: string | null;
    status: Status;
    /** What the answer means, in plain words. */
    reason: string | null;
    code: string | null;
    relay: string | null;
    answer: string | null;
    folder: string | null;
    discarded: boolean;
    attempts: number;
    size: number;
    message_id: string | null;
    queue_id: string | null;
    client: string | null;
    login: string | null;
    script: boolean;
    sender_account: string | null;
    recipient_account: string | null;
};

type Scope = 'admin' | 'reseller' | 'user';

const routes = {
    admin: adminEmailDelivery,
    reseller: resellerEmailDelivery,
    user: emailDelivery,
};

const statuses: Record<
    Status,
    { badge: string; label: TranslationKey; next: TranslationKey | null }
> = {
    sent: { badge: 'success', label: tk('Delivered'), next: null },
    deferred: {
        badge: 'suspended',
        label: tk('Deferred'),
        next: tk(
            'This server keeps trying by itself for up to 5 days. After that the sender gets a report.',
        ),
    },
    held: { badge: 'suspended', label: tk('Waiting'), next: null },
    bounced: {
        badge: 'failed',
        label: tk('Not delivered'),
        next: tk(
            'This server does not try again. The sender got a report by email.',
        ),
    },
    rejected: {
        badge: 'failed',
        label: tk('Refused'),
        next: tk(
            'This server did not accept the email. The server or mail app that sent it tells the sender.',
        ),
    },
    postponed: {
        badge: 'suspended',
        label: tk('Refused for now'),
        next: tk(
            'This server did not accept the email yet. Other mail servers try again by themselves; a mail app has to send it again.',
        ),
    },
    deleted: { badge: 'cancelled', label: tk('Deleted'), next: null },
};

const directions: Record<
    Direction,
    { icon: LucideIcon; label: TranslationKey }
> = {
    sent: { icon: ArrowUpRight, label: tk('Outgoing email') },
    received: { icon: ArrowDownLeft, label: tk('Incoming email') },
    internal: { icon: ArrowRight, label: tk('Within the server') },
    server: { icon: Server, label: tk('From the server') },
};

const descriptions: Record<Scope, TranslationKey> = {
    admin: tk(
        'What became of every email through this server in the last :days days: delivered, still being tried, or refused, and why.',
    ),
    reseller: tk(
        "What became of your accounts' email in the last :days days: delivered, still being tried, or refused, and why.",
    ),
    user: tk(
        'What became of the email you sent and received in the last :days days: delivered, still being tried, or refused, and why.',
    ),
};

/**
 * What became of emails, from the log of the mail server: every one for
 * administrators, those of its accounts for a reseller, its own for a
 * hosting account.
 */
export default function EmailDelivery({
    scope,
    deliveries,
    filters,
    keep_days: keepDays,
}: {
    scope: Scope;
    deliveries: Paginated<Delivery>;
    filters: {
        search: string;
        direction: string;
        status: string;
        days: number;
    };
    keep_days: number;
}) {
    const [direction, setDirection] = useState(filters.direction || 'all');
    const [status, setStatus] = useState(filters.status || 'all');
    const [days, setDays] = useState(String(filters.days));
    const [shown, setShown] = useState<Delivery | null>(null);
    const [reloading, setReloading] = useState(false);

    const isFiltered =
        filters.search !== '' ||
        filters.direction !== '' ||
        filters.status !== '' ||
        filters.days !== keepDays;

    return (
        <>
            <Head title={t('Email Delivery')} />

            <PageHeader
                title={t('Email Delivery')}
                description={t(descriptions[scope], { days: keepDays })}
                actions={
                    <Button
                        variant="secondary"
                        disabled={reloading}
                        onClick={() =>
                            router.reload({
                                only: ['deliveries'],
                                onStart: () => setReloading(true),
                                onFinish: () => setReloading(false),
                            })
                        }
                    >
                        {reloading ? <Spinner /> : <RefreshCw />}
                        {t('Reload')}
                    </Button>
                }
            />

            <Panel
                flush
                title={t('Emails')}
                description={tc(
                    ':count entry|:count entries',
                    deliveries.total,
                )}
            >
                <Form
                    {...routes[scope].form()}
                    options={{ preserveState: true, replace: true }}
                    className="flex flex-wrap items-center gap-2 px-6 pb-4"
                >
                    {direction !== 'all' && (
                        <input
                            type="hidden"
                            name="direction"
                            value={direction}
                        />
                    )}
                    {status !== 'all' && (
                        <input type="hidden" name="status" value={status} />
                    )}
                    {days !== String(keepDays) && (
                        <input type="hidden" name="days" value={days} />
                    )}
                    <div className="relative min-w-56 flex-1">
                        <Search className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-muted-foreground" />
                        <Input
                            type="search"
                            name="search"
                            defaultValue={filters.search}
                            placeholder={t('Search by email address or domain')}
                            aria-label={t('Search emails')}
                            maxLength={255}
                            className="h-10 pl-10"
                        />
                    </div>
                    <Choice
                        label={t('Outgoing or incoming')}
                        value={direction}
                        onChange={setDirection}
                        options={[
                            ['all', t('Outgoing and incoming')],
                            ['sent', t('Outgoing email')],
                            ['received', t('Incoming email')],
                        ]}
                    />
                    <Choice
                        label={t('Filter by result')}
                        value={status}
                        onChange={setStatus}
                        options={[
                            ['all', t('All results')],
                            ['delivered', t('Delivered')],
                            ['waiting', t('Still trying')],
                            ['failed', t('Not delivered')],
                        ]}
                    />
                    <Choice
                        label={t('Period')}
                        value={days}
                        onChange={setDays}
                        options={[
                            ['1', t('Last 24 hours')],
                            ['7', t('Last :days days', { days: 7 })],
                            [
                                String(keepDays),
                                t('Last :days days', { days: keepDays }),
                            ],
                        ]}
                    />
                    <Button type="submit" variant="outline">
                        {t('Search')}
                    </Button>
                </Form>

                {deliveries.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <MailSearch className="size-6" />
                        </span>
                        <p className="max-w-md text-sm text-muted-foreground">
                            {isFiltered
                                ? t(
                                      'No emails match this filter. An email that never reached this server is not listed here: the reason is with the server that sent it.',
                                  )
                                : t('No emails yet.')}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th
                                        className={`${tableStyles.th} hidden sm:table-cell`}
                                    >
                                        {t('Time')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Sender and recipient')}
                                    </th>
                                    {scope !== 'user' && (
                                        <th
                                            className={`${tableStyles.th} hidden md:table-cell`}
                                        >
                                            {t('Account')}
                                        </th>
                                    )}
                                    <th
                                        className={`${tableStyles.th} hidden sm:table-cell`}
                                    >
                                        {t('Result')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {deliveries.data.map((delivery) => (
                                    <DeliveryRow
                                        key={delivery.id}
                                        scope={scope}
                                        delivery={delivery}
                                        onShow={() => setShown(delivery)}
                                    />
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}

                {deliveries.last_page > 1 && (
                    <div className="border-t px-6 py-4">
                        <Pagination page={deliveries} />
                    </div>
                )}
            </Panel>

            <Dialog
                open={shown !== null}
                onOpenChange={(open) => !open && setShown(null)}
            >
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    {shown !== null && <Details delivery={shown} />}
                </DialogContent>
            </Dialog>
        </>
    );
}

function Choice({
    label,
    value,
    onChange,
    options,
}: {
    label: string;
    value: string;
    onChange: (value: string) => void;
    options: [string, string][];
}) {
    return (
        <Select value={value} onValueChange={onChange}>
            <SelectTrigger
                aria-label={label}
                className="h-10 w-auto min-w-36 rounded-xl bg-card"
            >
                <SelectValue />
            </SelectTrigger>
            <SelectContent className="rounded-xl">
                {options.map(([option, text]) => (
                    <SelectItem key={option} value={option}>
                        {text}
                    </SelectItem>
                ))}
            </SelectContent>
        </Select>
    );
}

/** The envelope sender, or what stands there without one. */
function senderOf(delivery: Delivery): string {
    if (delivery.sender === '') {
        return t('Report of a mail server');
    }

    return delivery.sender ?? t('Unknown sender');
}

function DeliveryRow({
    scope,
    delivery,
    onShow,
}: {
    scope: Scope;
    delivery: Delivery;
    onShow: () => void;
}) {
    const { icon: Icon, label } = directions[delivery.direction];
    const status = statuses[delivery.status];
    const accounts = [
        ...new Set(
            [delivery.sender_account, delivery.recipient_account].filter(
                (account) => account !== null,
            ),
        ),
    ];

    const time = (
        <time
            dateTime={delivery.last_at}
            title={formatDateTime(delivery.last_at)}
        >
            {formatRelative(delivery.last_at)}
        </time>
    );
    const result = (
        <>
            <StatusBadge status={status.badge} label={t(status.label)} />
            {(delivery.reason ?? delivery.answer) !== null && (
                <p className="mt-1.5 line-clamp-3 max-w-md min-w-52 text-xs wrap-anywhere text-muted-foreground">
                    {delivery.reason ?? delivery.answer}
                </p>
            )}
            <Button
                variant="link"
                size="sm"
                className="h-auto p-0 pt-1.5 text-xs"
                aria-label={t('Details of the email to :address', {
                    address: delivery.recipient,
                })}
                onClick={onShow}
            >
                {t('Details')}
            </Button>
        </>
    );

    return (
        <tr className={tableStyles.row}>
            <td
                className={`${tableStyles.td} hidden align-top whitespace-nowrap text-muted-foreground sm:table-cell`}
            >
                {time}
            </td>
            <td className={`${tableStyles.td} align-top sm:w-1/2 sm:min-w-68`}>
                <div className="flex items-start gap-2.5">
                    <span
                        title={t(label)}
                        className="mt-0.5 text-muted-foreground"
                    >
                        <Icon className="size-4" aria-hidden="true" />
                        <span className="sr-only">{t(label)}</span>
                    </span>
                    <div className="min-w-0">
                        <p className="wrap-anywhere text-muted-foreground">
                            {senderOf(delivery)}
                        </p>
                        <p className="font-semibold wrap-anywhere">
                            {delivery.recipient}
                        </p>
                        {delivery.original !== null && (
                            <p className="text-xs wrap-anywhere text-muted-foreground">
                                {t('through :address', {
                                    address: delivery.original,
                                })}
                            </p>
                        )}
                        {/* A phone has no room for the other columns. */}
                        <div className="mt-2 sm:hidden">
                            <p className="mb-2 text-xs text-muted-foreground">
                                {time}
                            </p>
                            {result}
                        </div>
                    </div>
                </div>
            </td>
            {scope !== 'user' && (
                <td
                    className={`${tableStyles.td} hidden align-top md:table-cell`}
                >
                    {accounts.join(' → ') || '—'}
                </td>
            )}
            <td className={`${tableStyles.td} hidden align-top sm:table-cell`}>
                {result}
            </td>
        </tr>
    );
}

function Details({ delivery }: { delivery: Delivery }) {
    const status = statuses[delivery.status];
    const origin = delivery.login
        ? t('Mailbox :address, from :client', {
              address: delivery.login,
              client: delivery.client ?? '—',
          })
        : delivery.script
          ? delivery.sender_account
              ? t('A website, cron job or mail filter of :account', {
                    account: delivery.sender_account,
                })
              : t('A website, cron job or mail filter')
          : delivery.client;

    return (
        <>
            <DialogHeader>
                <DialogTitle>{t('Email details')}</DialogTitle>
                <DialogDescription className="break-all">
                    {senderOf(delivery)} → {delivery.recipient}
                </DialogDescription>
            </DialogHeader>

            <div className="space-y-2 rounded-xl border bg-muted/40 p-4 text-sm">
                <StatusBadge status={status.badge} label={t(status.label)} />
                {delivery.reason !== null && <p>{delivery.reason}</p>}
                {status.next !== null && (
                    <p className="text-muted-foreground">{t(status.next)}</p>
                )}
            </div>

            <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[10rem_1fr]">
                <Detail label={t('First seen')}>
                    {formatDateTime(delivery.sent_at)}
                </Detail>
                <Detail
                    label={
                        delivery.attempts > 1 ? t('Last attempt') : t('Result')
                    }
                >
                    {formatDateTime(delivery.last_at)}
                    {delivery.attempts > 1 &&
                        ` (${tc(':count attempt|:count attempts', delivery.attempts)})`}
                </Detail>
                {delivery.original !== null && (
                    <Detail label={t('Sent to')}>{delivery.original}</Detail>
                )}
                {origin !== null && (
                    <Detail label={t('Sent from')}>{origin}</Detail>
                )}
                {delivery.relay !== null && (
                    <Detail label={t('Server that answered')} code>
                        {delivery.relay}
                    </Detail>
                )}
                {delivery.answer !== null && (
                    <Detail label={t('Its answer')} code>
                        {delivery.answer}
                    </Detail>
                )}
                {delivery.code !== null && (
                    <Detail label={t('Code')} code>
                        {delivery.code}
                    </Detail>
                )}
                {delivery.size > 0 && (
                    <Detail label={t('Size')}>
                        {formatBytes(delivery.size)}
                    </Detail>
                )}
                {delivery.queue_id !== null && (
                    <Detail label={t('Queue ID')} code>
                        {delivery.queue_id}
                    </Detail>
                )}
                {delivery.message_id !== null && (
                    <Detail label={t('Message-ID')} code>
                        {delivery.message_id}
                    </Detail>
                )}
            </dl>
        </>
    );
}

function Detail({
    label,
    code = false,
    children,
}: {
    label: string;
    code?: boolean;
    children: ReactNode;
}) {
    return (
        <>
            <dt className="text-muted-foreground">{label}</dt>
            <dd
                className={
                    code ? 'font-mono text-xs leading-5 break-all' : 'break-all'
                }
            >
                {children}
            </dd>
        </>
    );
}
