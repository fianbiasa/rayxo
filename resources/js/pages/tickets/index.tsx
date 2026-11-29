import { Form, Head, Link, router } from '@inertiajs/react';
import { LifeBuoy, Plus } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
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
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { formatRelative } from '@/lib/format';
import { t } from '@/lib/i18n';
import { ticketPriority, ticketStatus } from '@/lib/tickets';
import { index, show, store } from '@/routes/tickets';
import type { Paginated } from '@/types';
import { TicketAttachmentsInput } from '@/components/ticket-attachments';
import type { AttachmentLimits } from '@/components/ticket-attachments';

type Row = {
    id: number;
    subject: string;
    status: string;
    priority: string;
    from: { username: string; name: string };
    last_message_at: string | null;
};

type Props = {
    box: 'mine' | 'inbox';
    status: string | null;
    tickets: Paginated<Row>;
    answers: boolean;
    can_open: boolean;
    recipient: 'reseller' | 'admin' | null;
    waiting: { mine: number; inbox: number };
    priorities: string[];
    max_body: number;
    attachment_limits: AttachmentLimits;
};

const textareaClass =
    'min-h-40 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

export default function Tickets({
    box,
    status,
    tickets,
    answers,
    can_open,
    recipient,
    waiting,
    priorities,
    max_body,
    attachment_limits,
}: Props) {
    const [creating, setCreating] = useState(false);
    const [priority, setPriority] = useState('normal');

    const visit = (next: { box?: string; status?: string | null }) =>
        router.get(
            index.url(),
            {
                box: next.box ?? box,
                ...((next.status ?? null) ? { status: next.status } : {}),
            },
            { preserveScroll: true },
        );

    return (
        <>
            <Head title={t('Tickets')} />

            <PageHeader
                title={t('Tickets')}
                description={
                    recipient === 'reseller'
                        ? t(
                              'Ask a question or report a problem to your hosting provider.',
                          )
                        : recipient === 'admin'
                          ? t(
                                'Ask a question or report a problem to the server administrator.',
                            )
                          : t(
                                'Tickets from resellers and from hosting accounts the administrator created.',
                            )
                }
                actions={
                    can_open && (
                        <Button onClick={() => setCreating(true)}>
                            <Plus /> {t('Create ticket')}
                        </Button>
                    )
                }
            />

            <div className="flex flex-wrap items-center gap-2">
                {answers && (
                    <>
                        <Button
                            size="sm"
                            variant={box === 'inbox' ? 'default' : 'outline'}
                            onClick={() =>
                                visit({ box: 'inbox', status: null })
                            }
                        >
                            {t('Inbox')}
                            {waiting.inbox > 0 &&
                                ` (${t(':count waiting', { count: waiting.inbox })})`}
                        </Button>
                        {can_open && (
                            <Button
                                size="sm"
                                variant={box === 'mine' ? 'default' : 'outline'}
                                onClick={() =>
                                    visit({ box: 'mine', status: null })
                                }
                            >
                                {t('My tickets')}
                                {waiting.mine > 0 &&
                                    ` (${t(':count answered', { count: waiting.mine })})`}
                            </Button>
                        )}
                        <span className="mx-1 h-5 w-px bg-border" />
                    </>
                )}
                {[null, 'open', 'answered', 'closed'].map((option) => (
                    <Button
                        key={option ?? 'all'}
                        size="sm"
                        variant={status === option ? 'secondary' : 'ghost'}
                        onClick={() => visit({ status: option })}
                    >
                        {option === null
                            ? t('All')
                            : t(ticketStatus[option].label)}
                    </Button>
                ))}
            </div>

            <Panel flush>
                {tickets.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-2 px-6 py-12 text-center text-sm text-muted-foreground">
                        <LifeBuoy className="size-8" />
                        {t('No tickets yet.')}
                    </div>
                ) : (
                    <table className={tableStyles.table}>
                        <thead className={tableStyles.head}>
                            <tr>
                                <th className={tableStyles.th}>
                                    {t('Subject')}
                                </th>
                                {box === 'inbox' && (
                                    <th className={tableStyles.th}>
                                        {t('From')}
                                    </th>
                                )}
                                <th className={tableStyles.th}>
                                    {t('Status')}
                                </th>
                                <th className={tableStyles.th}>
                                    {t('Priority')}
                                </th>
                                <th className={`${tableStyles.th} text-right`}>
                                    {t('Last message')}
                                </th>
                            </tr>
                        </thead>
                        <tbody className="divide-y">
                            {tickets.data.map((ticket) => (
                                <tr key={ticket.id} className={tableStyles.row}>
                                    <td className={tableStyles.td}>
                                        <Link
                                            href={show(ticket.id)}
                                            className="font-semibold text-primary hover:underline"
                                        >
                                            {ticket.subject}
                                        </Link>
                                    </td>
                                    {box === 'inbox' && (
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {ticket.from.username}
                                        </td>
                                    )}
                                    <td className={tableStyles.td}>
                                        <StatusBadge
                                            status={
                                                ticketStatus[ticket.status]
                                                    .badge
                                            }
                                            label={t(
                                                ticketStatus[ticket.status]
                                                    .label,
                                            )}
                                        />
                                    </td>
                                    <td className={`${tableStyles.td} text-sm`}>
                                        {t(ticketPriority[ticket.priority])}
                                    </td>
                                    <td
                                        className={`${tableStyles.td} text-right text-xs whitespace-nowrap text-muted-foreground`}
                                    >
                                        {ticket.last_message_at &&
                                            formatRelative(
                                                ticket.last_message_at,
                                            )}
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                )}
            </Panel>

            <Pagination page={tickets} />

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="rounded-2xl sm:max-w-xl">
                    <DialogHeader>
                        <DialogTitle>{t('Create ticket')}</DialogTitle>
                        <DialogDescription>
                            {recipient === 'reseller'
                                ? t('The ticket goes to your hosting provider.')
                                : t(
                                      'The ticket goes to the server administrator.',
                                  )}
                        </DialogDescription>
                    </DialogHeader>
                    <Form
                        {...store.form()}
                        className="grid gap-4"
                        onSuccess={() => setCreating(false)}
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="ticket-subject">
                                        {t('Subject')}
                                    </Label>
                                    <Input
                                        id="ticket-subject"
                                        name="subject"
                                        required
                                        maxLength={150}
                                    />
                                    <InputError message={errors.subject} />
                                </div>
                                <div className="grid gap-1.5 sm:max-w-48">
                                    <Label htmlFor="ticket-priority">
                                        {t('Priority')}
                                    </Label>
                                    <input
                                        type="hidden"
                                        name="priority"
                                        value={priority}
                                    />
                                    <Select
                                        value={priority}
                                        onValueChange={setPriority}
                                    >
                                        <SelectTrigger id="ticket-priority">
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent>
                                            {priorities.map((value) => (
                                                <SelectItem
                                                    key={value}
                                                    value={value}
                                                >
                                                    {t(ticketPriority[value])}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="ticket-body">
                                        {t('Message')}
                                    </Label>
                                    <textarea
                                        id="ticket-body"
                                        name="body"
                                        required
                                        maxLength={max_body}
                                        className={textareaClass}
                                    />
                                    <InputError message={errors.body} />
                                </div>
                                <TicketAttachmentsInput
                                    id="ticket-attachments"
                                    limits={attachment_limits}
                                    errors={errors}
                                />
                                <div>
                                    <Button type="submit" disabled={processing}>
                                        {processing && <Spinner />}
                                        {t('Send ticket')}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </>
    );
}
