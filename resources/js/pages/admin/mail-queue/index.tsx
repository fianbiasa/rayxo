import { Head, router } from '@inertiajs/react';
import { Inbox, RefreshCw, RotateCw, ShieldAlert, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { Spinner } from '@/components/ui/spinner';
import { formatBytes, formatDateTime, formatRelative } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { destroy, retry } from '@/routes/admin/mail-queue';

type QueuedMessage = {
    queue: string;
    id: string;
    arrived_at: number;
    size: number;
    sender: string;
    recipients: { address: string; reason?: string }[];
};

type Props = {
    queue: { total: number; messages: QueuedMessage[] } | null;
    error: string | null;
};

/**
 * Where a message waits, as a badge: the queues of Postfix in words.
 */
const queues: Record<string, { status: string; label: TranslationKey }> = {
    deferred: { status: 'suspended', label: tk('Deferred') },
    active: { status: 'running', label: tk('Sending') },
    incoming: { status: 'queued', label: tk('Incoming') },
    maildrop: { status: 'queued', label: tk('Waiting') },
    hold: { status: 'cancelled', label: tk('On hold') },
};

export default function MailQueue({ queue, error }: Props) {
    const [selected, setSelected] = useState<string[]>([]);
    const [deleting, setDeleting] = useState<string[] | null>(null);
    const [busy, setBusy] = useState(false);
    const [actionError, setActionError] = useState<string | null>(null);

    const messages = queue?.messages ?? [];
    const allSelected =
        messages.length > 0 && selected.length === messages.length;

    function retryMessages(id?: string) {
        setActionError(null);
        router.post(retry.url(), id ? { id } : {}, {
            preserveScroll: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
            onError: (errors) =>
                setActionError(Object.values(errors)[0] ?? null),
        });
    }

    function deleteMessages(ids: string[]) {
        setActionError(null);
        router.delete(destroy.url(), {
            data: { ids },
            preserveScroll: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
            onSuccess: () => {
                setDeleting(null);
                setSelected((current) =>
                    current.filter((id) => !ids.includes(id)),
                );
            },
            onError: (errors) => {
                setDeleting(null);
                setActionError(Object.values(errors)[0] ?? null);
            },
        });
    }

    return (
        <>
            <Head title={t('Mail Queue')} />

            <PageHeader
                title={t('Mail Queue')}
                description={t(
                    "Email from this server that hasn't been sent yet. Deferred: the receiving server hasn't accepted it yet, and Postfix retries automatically for up to 5 days. Waiting: not processed yet, including email held back by the daily send limit; it goes out by itself once the limit frees up again.",
                )}
                actions={
                    <div className="flex flex-wrap gap-2">
                        <Button
                            variant="secondary"
                            disabled={busy}
                            onClick={() =>
                                router.reload({ only: ['queue', 'error'] })
                            }
                        >
                            <RefreshCw />
                            {t('Reload')}
                        </Button>
                        <Button
                            disabled={busy || messages.length === 0}
                            onClick={() => retryMessages()}
                        >
                            {busy ? <Spinner /> : <RotateCw />}
                            {t('Retry all')}
                        </Button>
                    </div>
                }
            />

            {error !== null && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>{error}</AlertDescription>
                </Alert>
            )}

            {actionError !== null && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>{actionError}</AlertDescription>
                </Alert>
            )}

            {queue !== null && messages.length === 0 && (
                <Panel title={t('The queue is empty')}>
                    <p className="flex items-center gap-2 text-sm text-muted-foreground">
                        <Inbox className="size-4" />
                        {t('All email from this server has been sent.')}
                    </p>
                </Panel>
            )}

            {messages.length > 0 && (
                <Panel
                    title={tc(
                        ':count message in the queue|:count messages in the queue',
                        queue?.total ?? 0,
                    )}
                    description={
                        (queue?.total ?? 0) > messages.length
                            ? t('Showing the newest :count.', {
                                  count: messages.length,
                              })
                            : undefined
                    }
                    flush
                >
                    {selected.length > 0 && (
                        <div className="flex items-center justify-between gap-3 border-t bg-muted/30 px-6 py-3 text-sm">
                            <span>
                                {t(':count selected', {
                                    count: selected.length,
                                })}
                            </span>
                            <Button
                                variant="destructive"
                                size="sm"
                                disabled={busy}
                                onClick={() => setDeleting(selected)}
                            >
                                <Trash2 />
                                {t('Delete selected')}
                            </Button>
                        </div>
                    )}
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={`${tableStyles.th} w-10`}>
                                        <Checkbox
                                            aria-label={t('Select all')}
                                            checked={allSelected}
                                            onCheckedChange={(checked) =>
                                                setSelected(
                                                    checked === true
                                                        ? messages.map(
                                                              (message) =>
                                                                  message.id,
                                                          )
                                                        : [],
                                                )
                                            }
                                        />
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Arrived')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Sender and recipients')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th
                                        className={`${tableStyles.th} hidden text-right sm:table-cell`}
                                    >
                                        {t('Size')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {messages.map((message) => (
                                    <MessageRow
                                        key={message.id}
                                        message={message}
                                        selected={selected.includes(message.id)}
                                        busy={busy}
                                        onSelect={(checked) =>
                                            setSelected((current) =>
                                                checked
                                                    ? [...current, message.id]
                                                    : current.filter(
                                                          (id) =>
                                                              id !== message.id,
                                                      ),
                                            )
                                        }
                                        onRetry={() =>
                                            retryMessages(message.id)
                                        }
                                        onDelete={() =>
                                            setDeleting([message.id])
                                        }
                                    />
                                ))}
                            </tbody>
                        </table>
                    </div>
                </Panel>
            )}

            <Dialog
                open={deleting !== null}
                onOpenChange={(open) => !open && setDeleting(null)}
            >
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>
                            {tc(
                                'Delete :count message from the queue?|Delete :count messages from the queue?',
                                deleting?.length ?? 0,
                            )}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                "Deleted messages won't be sent and can't be brought back. The sender isn't told.",
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <DialogClose asChild>
                            <Button variant="secondary">{t('Cancel')}</Button>
                        </DialogClose>
                        <Button
                            variant="destructive"
                            disabled={busy}
                            onClick={() =>
                                deleting !== null && deleteMessages(deleting)
                            }
                        >
                            {busy ? <Spinner /> : <Trash2 />}
                            {t('Delete')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}

function MessageRow({
    message,
    selected,
    busy,
    onSelect,
    onRetry,
    onDelete,
}: {
    message: QueuedMessage;
    selected: boolean;
    busy: boolean;
    onSelect: (checked: boolean) => void;
    onRetry: () => void;
    onDelete: () => void;
}) {
    const arrived = new Date(message.arrived_at * 1000).toISOString();
    const known = queues[message.queue];
    const badge =
        known === undefined
            ? { status: 'queued', label: message.queue }
            : { status: known.status, label: t(known.label) };

    return (
        <tr className={tableStyles.row}>
            <td className={`${tableStyles.td} w-10 align-top`}>
                <Checkbox
                    aria-label={t('Select :name', { name: message.id })}
                    checked={selected}
                    onCheckedChange={(checked) => onSelect(checked === true)}
                />
            </td>
            <td
                className={`${tableStyles.td} align-top whitespace-nowrap`}
                title={formatDateTime(arrived)}
            >
                {formatRelative(arrived)}
                <div className="font-mono text-xs text-muted-foreground">
                    {message.id}
                </div>
            </td>
            <td className={`${tableStyles.td} align-top`}>
                <div className="font-medium break-all">
                    {message.sender === '' ? t('(no sender)') : message.sender}
                </div>
                <ul className="mt-1 grid gap-1 text-xs text-muted-foreground">
                    {message.recipients.map((recipient) => (
                        <li key={recipient.address} className="break-all">
                            → {recipient.address}
                            {recipient.reason && (
                                <span className="block text-warning-foreground">
                                    {recipient.reason}
                                </span>
                            )}
                        </li>
                    ))}
                </ul>
            </td>
            <td className={`${tableStyles.td} align-top`}>
                <StatusBadge status={badge.status} label={badge.label} />
            </td>
            <td
                className={`${tableStyles.td} hidden text-right align-top tabular-nums sm:table-cell`}
            >
                {formatBytes(message.size)}
            </td>
            <td className={`${tableStyles.td} align-top`}>
                <div className="flex justify-end gap-1">
                    {message.queue === 'deferred' && (
                        <Button
                            variant="ghost"
                            size="sm"
                            disabled={busy}
                            onClick={onRetry}
                        >
                            <RotateCw />
                            {t('Retry')}
                        </Button>
                    )}
                    <Button
                        variant="ghost"
                        size="sm"
                        disabled={busy}
                        onClick={onDelete}
                        aria-label={t('Delete :name', { name: message.id })}
                    >
                        <Trash2 />
                    </Button>
                </div>
            </td>
        </tr>
    );
}
