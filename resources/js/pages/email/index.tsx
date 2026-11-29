import { Form, Head, Link, useHttp } from '@inertiajs/react';
import {
    Cloud,
    ExternalLink,
    Filter,
    KeyRound,
    Mail,
    Pencil,
    RefreshCw,
    Trash2,
} from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import { AffixInput } from '@/components/affix-input';
import { DomainSwitcher } from '@/components/domain-switcher';
import {
    CatchAllPanel,
    ForwardersPanel,
    type ForwarderRow,
    type MailDomainOption,
} from '@/components/email-forwarders';
import { MailModePanel, MailServerNamesPanel } from '@/components/email-mode';
import { GeneratedPasswordInput } from '@/components/generated-password-input';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { StatusBadge } from '@/components/status-badge';
import { Checkbox } from '@/components/ui/checkbox';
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
import { formatBytes, formatMegabytes } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { openSignOnTab, postSignOnTicket } from '@/lib/sign-on';
import {
    destroy,
    rules,
    store,
    update,
    webmail as openWebmail,
    dnsCheck,
} from '@/routes/email';
import type { AccountLimits } from '@/types';

type MailboxRow = {
    id: number;
    address: string;
    domain: string;
    quota_mb: number | null;
    /** Its own daily send limit; null follows the hosting account's. */
    daily_send_limit: number | null;
    /** Mail it holds, as last measured (every 15 minutes); null until then. */
    used_kb: number | null;
    message_count: number | null;
    /** Suspended: it may not sign in, but its mail still arrives. */
    suspended: boolean;
    /** Whether its domain takes mail yet (the agent prepared it). */
    ready: boolean;
    /** Whether another service takes its domain's mail; it can still sign in. */
    external: boolean;
    created_at: string | null;
};

type Domain = MailDomainOption;

type Props = {
    mailboxes: MailboxRow[];
    forwarders: ForwarderRow[];
    domains: Domain[];
    max_quota_mb: number;
    max_destinations: number;
    /** Each hosting account's daily send limit; null is none. */
    account_send_limit: number | null;
    limits: AccountLimits;
    server: string;
    webmail: {
        /** Whether Roundcube is set up on this server. */
        available: boolean;
        url: string | null;
        /** How long a webmail session opened from here lasts. */
        session_hours: number;
    };
};

type Action =
    | { type: 'edit'; mailbox: MailboxRow }
    | { type: 'delete'; mailbox: MailboxRow };

export default function EmailIndex({
    mailboxes,
    forwarders,
    domains,
    max_quota_mb,
    max_destinations,
    account_send_limit,
    limits,
    server,
    webmail,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    // The domain the lists show and the forms start with; "all" shows every
    // domain. The forms keep the page's state, so it stays after a change.
    const [domainFilter, setDomainFilter] = useState('all');
    const selectedDomain =
        domains.find((domain) => String(domain.id) === domainFilter) ?? null;
    // mail.<domain> once its certificate is there, else the server's name.
    const mailServer =
        selectedDomain?.mail_ssl === 'active' &&
        selectedDomain.mail_mode === 'local'
            ? `mail.${selectedDomain.name}`
            : server;
    const shownMailboxes =
        selectedDomain === null
            ? mailboxes
            : mailboxes.filter(
                  (mailbox) => mailbox.domain === selectedDomain.name,
              );
    const shownForwarders =
        selectedDomain === null
            ? forwarders
            : forwarders.filter(
                  (forwarder) => forwarder.domain === selectedDomain.name,
              );

    const limit = limits.quotas.email_accounts.limit;
    const used = limits.quotas.email_accounts.used ?? mailboxes.length;
    const isAtLimit = limit !== null && used >= limit;

    return (
        <>
            <Head title={t('Email')} />

            <PageHeader
                title={t('Email')}
                description={t(
                    'Email accounts for your domains, used through webmail or an email app (IMAP/POP3 and SMTP).',
                )}
            />

            {domains.length > 1 && (
                <DomainSwitcher
                    options={[
                        { value: 'all', label: t('All'), plain: true },
                        ...domains.map((domain) => ({
                            value: String(domain.id),
                            label: domain.name,
                        })),
                    ]}
                    value={selectedDomain === null ? 'all' : domainFilter}
                    onChange={setDomainFilter}
                />
            )}

            <Panel
                title={t('Create email account')}
                description={t(
                    "The first account on a domain also sets up that domain's email: MX, DKIM and DMARC records are added to its DNS.",
                )}
                action={
                    limit !== null && (
                        <span className="shrink-0 rounded-full bg-muted px-3 py-1 text-xs font-semibold whitespace-nowrap text-muted-foreground">
                            {tc(
                                ':used of :count email account|:used of :count email accounts',
                                limit,
                                { used },
                            )}
                        </span>
                    )
                }
            >
                {domains.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                        {t(
                            'No domains yet. Add a domain on the Domains page first.',
                        )}
                    </p>
                ) : (
                    <CreateMailboxForm
                        domains={domains}
                        selectedDomainId={selectedDomain?.id ?? null}
                        maxQuotaMb={max_quota_mb}
                        disabled={isAtLimit}
                    />
                )}
                {isAtLimit && (
                    <p className="mt-4 text-sm text-muted-foreground">
                        {limit === 0
                            ? t('Your package does not include email accounts.')
                            : tc(
                                  'Your package has reached its limit of :count email account.|Your package has reached its limit of :count email accounts.',
                                  limit,
                              )}{' '}
                        {t(
                            "Delete the accounts you don't use, or ask your hosting provider for a bigger package.",
                        )}
                    </p>
                )}
            </Panel>

            <Panel
                title={t('Email account list')}
                description={
                    selectedDomain === null
                        ? tc(
                              ':count email account|:count email accounts',
                              mailboxes.length,
                          )
                        : tc(
                              ':count email account on :domain|:count email accounts on :domain',
                              shownMailboxes.length,
                              { domain: selectedDomain.name },
                          )
                }
                flush
            >
                {shownMailboxes.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Mail className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {selectedDomain === null
                                ? t('No email accounts yet.')
                                : t('No email accounts on :domain yet.', {
                                      domain: selectedDomain.name,
                                  })}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Address')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Used / quota')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {shownMailboxes.map((mailbox) => (
                                    <tr
                                        key={mailbox.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <span className="font-mono font-semibold break-all">
                                                {mailbox.address}
                                            </span>
                                            {!mailbox.ready && (
                                                <p className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                                                    <Spinner />{' '}
                                                    {t(
                                                        "The domain's email is being set up",
                                                    )}
                                                </p>
                                            )}
                                            {mailbox.external && (
                                                <p className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                                                    <Cloud className="size-3.5" />
                                                    {t(
                                                        'New mail to this domain is received by another service',
                                                    )}
                                                </p>
                                            )}
                                            {mailbox.suspended && (
                                                <div className="mt-1">
                                                    <StatusBadge
                                                        status="suspended"
                                                        label={t(
                                                            'Login suspended',
                                                        )}
                                                    />
                                                </div>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                                        >
                                            <span className="text-foreground">
                                                {mailbox.used_kb === null
                                                    ? '—'
                                                    : formatBytes(
                                                          mailbox.used_kb *
                                                              1024,
                                                      )}
                                            </span>
                                            {' / '}
                                            {mailbox.quota_mb === null
                                                ? t('unlimited')
                                                : formatMegabytes(
                                                      mailbox.quota_mb,
                                                  )}
                                            {mailbox.message_count !== null && (
                                                <p className="text-xs">
                                                    {tc(
                                                        ':count message|:count messages',
                                                        mailbox.message_count,
                                                    )}
                                                </p>
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex items-center justify-end gap-1">
                                                {webmail.available &&
                                                    !mailbox.suspended && (
                                                        <WebmailButton
                                                            mailbox={mailbox}
                                                            sessionHours={
                                                                webmail.session_hours
                                                            }
                                                        />
                                                    )}
                                                <Button
                                                    asChild
                                                    variant="ghost"
                                                    size="icon"
                                                >
                                                    <Link
                                                        href={rules(mailbox.id)}
                                                        aria-label={t(
                                                            'Filters and auto-reply for :address',
                                                            {
                                                                address:
                                                                    mailbox.address,
                                                            },
                                                        )}
                                                        title={t(
                                                            'Filters and auto-reply',
                                                        )}
                                                    >
                                                        <Filter />
                                                    </Link>
                                                </Button>
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    aria-label={t(
                                                        'Edit email account :address',
                                                        {
                                                            address:
                                                                mailbox.address,
                                                        },
                                                    )}
                                                    onClick={() =>
                                                        openDialog({
                                                            type: 'edit',
                                                            mailbox,
                                                        })
                                                    }
                                                >
                                                    <Pencil />
                                                </Button>
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    aria-label={t(
                                                        'Delete email account :address',
                                                        {
                                                            address:
                                                                mailbox.address,
                                                        },
                                                    )}
                                                    onClick={() =>
                                                        openDialog({
                                                            type: 'delete',
                                                            mailbox,
                                                        })
                                                    }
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
            </Panel>

            <ForwardersPanel
                forwarders={shownForwarders}
                domains={domains}
                selectedDomainId={selectedDomain?.id ?? null}
                maxDestinations={max_destinations}
                limit={limits.quotas.email_forwarders.limit}
                used={limits.quotas.email_forwarders.used ?? forwarders.length}
            />

            <CatchAllPanel
                domains={selectedDomain === null ? domains : [selectedDomain]}
            />

            <Panel
                title={t('How to connect')}
                description={t(
                    'Open webmail in a browser, or use an email app such as Thunderbird, Outlook or Mail on your phone.',
                )}
            >
                <dl className="grid gap-x-8 gap-y-3 text-sm sm:grid-cols-[auto_1fr]">
                    {webmail.available && webmail.url !== null && (
                        <>
                            <dt className="text-muted-foreground">
                                {t('Webmail')}
                            </dt>
                            <dd>
                                <a
                                    href={webmail.url}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="font-mono font-semibold break-all underline-offset-4 hover:underline"
                                >
                                    {webmail.url}
                                </a>{' '}
                                ·{' '}
                                {t(
                                    'sign in with the email address and its password, or with the Webmail button above without a password',
                                )}
                            </dd>
                        </>
                    )}
                    <dt className="text-muted-foreground">
                        {t('Incoming server')}
                    </dt>
                    <dd>
                        <span className="font-mono font-semibold break-all">
                            {mailServer}
                        </span>{' '}
                        · {t('IMAP port 993 (SSL/TLS) or POP3 port 995')}
                    </dd>
                    <dt className="text-muted-foreground">
                        {t('Outgoing server')}
                    </dt>
                    <dd>
                        <span className="font-mono font-semibold break-all">
                            {mailServer}
                        </span>{' '}
                        ·{' '}
                        {t(
                            'SMTP port 465 (SSL/TLS) or 587 (STARTTLS), with authentication',
                        )}
                    </dd>
                    <dt className="text-muted-foreground">{t('Login')}</dt>
                    <dd>{t('The full email address and its password.')}</dd>
                </dl>
            </Panel>

            <MailModePanel
                domains={selectedDomain === null ? domains : [selectedDomain]}
            />

            <MailServerNamesPanel
                domains={selectedDomain === null ? domains : [selectedDomain]}
                server={server}
            />

            <MailDnsPanel
                domains={domains.filter(
                    (domain) =>
                        domain.mail_status === 'active' &&
                        domain.mail_domain_id !== null,
                )}
            />

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {action?.type === 'edit' && (
                        <EditMailboxForm
                            key={`edit-${action.mailbox.id}`}
                            mailbox={action.mailbox}
                            maxQuotaMb={max_quota_mb}
                            accountSendLimit={account_send_limit}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <Form
                            key={`delete-${action.mailbox.id}`}
                            {...destroy.form(action.mailbox.id)}
                            options={{
                                preserveScroll: true,
                                preserveState: true,
                            }}
                            onSuccess={closeDialog}
                            className="grid gap-4"
                        >
                            {({ processing, errors }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t('Delete :address?', {
                                                address: action.mailbox.address,
                                            })}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {t(
                                                'This account can no longer sign in, mail to this address is rejected, and all the mail in it is deleted too.',
                                            )}
                                        </DialogDescription>
                                    </DialogHeader>
                                    <InputError message={errors.mailbox} />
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
                                            {t('Delete email account')}
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function CreateMailboxForm({
    domains,
    selectedDomainId,
    maxQuotaMb,
    disabled,
}: {
    domains: Domain[];
    /** The domain chosen at the top of the page, which the form follows. */
    selectedDomainId: number | null;
    maxQuotaMb: number;
    disabled: boolean;
}) {
    const [localPart, setLocalPart] = useState('');
    const [domainId, setDomainId] = useState(
        String(selectedDomainId ?? domains[0].id),
    );
    const [followedDomainId, setFollowedDomainId] = useState(selectedDomainId);

    if (selectedDomainId !== followedDomainId) {
        setFollowedDomainId(selectedDomainId);

        if (selectedDomainId !== null) {
            setDomainId(String(selectedDomainId));
        }
    }

    const [password, setPassword] = useState('');
    const [quota, setQuota] = useState('');

    const reset = () => {
        setLocalPart('');
        setPassword('');
        setQuota('');
    };

    return (
        <Form
            {...store.form()}
            options={{ preserveScroll: true, preserveState: true }}
            onSuccess={reset}
            className="grid max-w-2xl gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <div className="grid gap-2">
                        <Label htmlFor="mail-local-part">
                            {t('Email address')}
                        </Label>
                        <input
                            type="hidden"
                            name="domain_id"
                            value={domainId}
                        />
                        <div className="flex flex-col gap-2 sm:flex-row">
                            <div className="min-w-0 flex-1">
                                <AffixInput
                                    id="mail-local-part"
                                    name="local_part"
                                    suffix="@"
                                    value={localPart}
                                    onChange={(event) =>
                                        setLocalPart(
                                            event.target.value.toLowerCase(),
                                        )
                                    }
                                    required
                                    disabled={disabled}
                                    maxLength={64}
                                    placeholder={t('info')}
                                    invalid={Boolean(errors.local_part)}
                                />
                            </div>
                            <Select
                                value={domainId}
                                onValueChange={setDomainId}
                                disabled={disabled}
                            >
                                <SelectTrigger
                                    aria-label={t('Domain')}
                                    aria-invalid={
                                        errors.domain_id ? true : undefined
                                    }
                                    className="w-full rounded-xl bg-card px-3.5 font-mono data-[size=default]:h-11 sm:w-auto sm:min-w-56"
                                >
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent className="rounded-xl">
                                    {domains.map((domain) => (
                                        <SelectItem
                                            key={domain.id}
                                            value={String(domain.id)}
                                        >
                                            {domain.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </div>
                        <InputError
                            message={errors.local_part ?? errors.domain_id}
                        />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="mail-password">
                            {t('Mailbox password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="mail-password"
                            value={password}
                            onChange={setPassword}
                            required
                            placeholder={t('At least 12 characters')}
                            disabled={disabled}
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <QuotaField
                        id="mail-quota"
                        value={quota}
                        onChange={setQuota}
                        maxQuotaMb={maxQuotaMb}
                        disabled={disabled}
                        error={errors.quota_mb}
                    />

                    <div>
                        <Button
                            type="submit"
                            size="lg"
                            disabled={processing || disabled}
                        >
                            {processing ? <Spinner /> : <Mail />}
                            {t('Create email account')}
                        </Button>
                    </div>
                </>
            )}
        </Form>
    );
}

function EditMailboxForm({
    mailbox,
    maxQuotaMb,
    accountSendLimit,
    onSuccess,
}: {
    mailbox: MailboxRow;
    maxQuotaMb: number;
    accountSendLimit: number | null;
    onSuccess: () => void;
}) {
    const [password, setPassword] = useState('');
    const [quota, setQuota] = useState(
        mailbox.quota_mb === null ? '' : String(mailbox.quota_mb),
    );
    const [sendLimit, setSendLimit] = useState(
        mailbox.daily_send_limit === null
            ? ''
            : String(mailbox.daily_send_limit),
    );
    const [suspended, setSuspended] = useState(mailbox.suspended);

    return (
        <Form
            {...update.form(mailbox.id)}
            options={{ preserveScroll: true, preserveState: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Edit :address', { address: mailbox.address })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Leave the password empty to keep the current one.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Label htmlFor="edit-mail-password">
                            {t('New mailbox password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="edit-mail-password"
                            value={password}
                            onChange={setPassword}
                            required={false}
                            placeholder={t('Keep the current password')}
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <QuotaField
                        id="edit-mail-quota"
                        value={quota}
                        onChange={setQuota}
                        maxQuotaMb={maxQuotaMb}
                        error={errors.quota_mb}
                    />

                    <div className="grid gap-2">
                        <Label htmlFor="edit-mail-send-limit">
                            {t('Daily send limit')}
                        </Label>
                        <Input
                            id="edit-mail-send-limit"
                            name="daily_send_limit"
                            type="number"
                            min={1}
                            max={accountSendLimit ?? undefined}
                            value={sendLimit}
                            onChange={(event) =>
                                setSendLimit(event.target.value)
                            }
                            placeholder={
                                accountSendLimit === null
                                    ? t('Unlimited')
                                    : t("Use the account's limit (:limit)", {
                                          limit: accountSendLimit,
                                      })
                            }
                            className="rounded-xl"
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                "Recipients per 24 hours for mail sent with this email account's login.",
                            )}
                        </p>
                        <InputError message={errors.daily_send_limit} />
                    </div>

                    <div className="flex items-start gap-3 rounded-xl border p-3">
                        <input
                            type="hidden"
                            name="suspended"
                            value={suspended ? '1' : '0'}
                        />
                        <Checkbox
                            id="edit-mail-suspended"
                            checked={suspended}
                            onCheckedChange={(checked) =>
                                setSuspended(checked === true)
                            }
                        />
                        <div className="grid gap-1">
                            <Label htmlFor="edit-mail-suspended">
                                {t('Suspend login')}
                            </Label>
                            <p className="text-xs text-muted-foreground">
                                {t(
                                    "It can't sign in (email apps, webmail) or send mail; incoming mail is still received.",
                                )}
                            </p>
                            <InputError message={errors.suspended} />
                        </div>
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <KeyRound />}
                            {t('Save')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

type WebmailTicket = { url: string; ticket: string };

/**
 * Opens webmail in a new tab, signed in to the mailbox without its
 * password (see lib/sign-on).
 */
function WebmailButton({
    mailbox,
    sessionHours,
}: {
    mailbox: MailboxRow;
    sessionHours: number;
}) {
    const http = useHttp<Record<string, never>, WebmailTicket>({});

    const open = async () => {
        const tab = openSignOnTab(t('Webmail'), t('Opening webmail…'));

        let response: WebmailTicket | undefined;

        try {
            response = await http.post(openWebmail.url(mailbox.id), {
                onError: (errors) => {
                    const message = Object.values(errors)[0];

                    if (message) {
                        toast.error(message);
                    }
                },
            });
        } catch {
            toast.error(
                t('Webmail could not be opened. Try again in a moment.'),
            );
        }

        if (!response) {
            tab?.close();

            return;
        }

        postSignOnTicket(tab, response.url, '_rayxo_ticket', response.ticket);
    };

    return (
        <Button
            variant="outline"
            size="sm"
            disabled={!mailbox.ready || http.processing}
            onClick={open}
            aria-label={t('Open webmail for :address', {
                address: mailbox.address,
            })}
            title={
                mailbox.ready
                    ? tc(
                          'Signs in automatically without a password; valid for :count hour|Signs in automatically without a password; valid for :count hours',
                          sessionHours,
                      )
                    : t("The domain's email is being set up")
            }
        >
            {http.processing ? <Spinner /> : <ExternalLink />}
            {t('Webmail')}
        </Button>
    );
}

/** How many megabytes a mailbox may hold; empty is no limit. */
function QuotaField({
    id,
    value,
    onChange,
    maxQuotaMb,
    disabled = false,
    error,
}: {
    id: string;
    value: string;
    onChange: (value: string) => void;
    maxQuotaMb: number;
    disabled?: boolean;
    error?: string;
}) {
    return (
        <div className="grid gap-2">
            <Label htmlFor={id}>{t('Quota')}</Label>
            <div className="sm:max-w-56">
                <AffixInput
                    id={id}
                    name="quota_mb"
                    type="number"
                    inputMode="numeric"
                    min={1}
                    max={maxQuotaMb}
                    step={1}
                    suffix="MB"
                    value={value}
                    onChange={(event) => onChange(event.target.value)}
                    disabled={disabled}
                    placeholder={t('Unlimited')}
                    invalid={Boolean(error)}
                />
            </div>
            <p className="text-xs text-muted-foreground">
                {t(
                    "Leave empty for no limit; it still counts toward the account's disk quota.",
                )}
            </p>
            <InputError message={error} />
        </div>
    );
}

type DnsRecordCheck = {
    key: string;
    name: string;
    type: string;
    status: 'ok' | 'missing' | 'wrong' | 'unknown';
    found: string[];
    expected: string;
};

type DnsCheck = { checked_at: string; records: DnsRecordCheck[] };

const dnsStatuses: Record<
    DnsRecordCheck['status'],
    { status: string; label: TranslationKey }
> = {
    ok: { status: 'active', label: tk('Correct') },
    missing: { status: 'failed', label: tk('No record') },
    wrong: { status: 'suspended', label: tk("Doesn't match") },
    unknown: { status: 'cancelled', label: tk('No answer') },
};

/**
 * Whether public DNS has each mail domain's records as this server needs
 * them. Domains whose DNS is elsewhere (such as Cloudflare) need these
 * records added there; the expected values can be copied from here.
 */
function MailDnsPanel({ domains }: { domains: Domain[] }) {
    if (domains.length === 0) {
        return null;
    }

    return (
        <Panel
            title={t('Email DNS status')}
            description={t(
                "Whether public DNS already has the MX, SPF, DKIM and DMARC records this server needs. If the domain's DNS is managed elsewhere (Cloudflare, for example), copy the values that aren't right yet over there.",
            )}
        >
            <div className="grid gap-4">
                {domains.map((domain) => (
                    <MailDnsDomain key={domain.id} domain={domain} />
                ))}
            </div>
        </Panel>
    );
}

function MailDnsDomain({ domain }: { domain: Domain }) {
    const http = useHttp<Record<string, never>, DnsCheck>({});
    const [result, setResult] = useState<DnsCheck | null>(null);

    const check = async () => {
        if (domain.mail_domain_id === null) {
            return;
        }

        try {
            const response = await http.get(
                dnsCheck.url(domain.mail_domain_id, { query: { fresh: 1 } }),
            );

            if (response) {
                setResult(response);
            }
        } catch {
            toast.error(
                t("DNS can't be checked right now. Try again in a moment."),
            );
        }
    };

    return (
        <div className="rounded-xl border p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-mono font-semibold">{domain.name}</span>
                <Button
                    variant="secondary"
                    size="sm"
                    disabled={http.processing}
                    onClick={check}
                >
                    {http.processing ? <Spinner /> : <RefreshCw />}
                    {t('Check DNS')}
                </Button>
            </div>
            {result !== null && (
                <ul className="mt-3 grid gap-3 text-sm">
                    {result.records.map((record) => (
                        <li key={record.key} className="grid gap-1">
                            <div className="flex flex-wrap items-center gap-2">
                                <span className="font-semibold uppercase">
                                    {record.key}
                                </span>
                                <StatusBadge
                                    status={dnsStatuses[record.status].status}
                                    label={t(dnsStatuses[record.status].label)}
                                />
                                <span className="font-mono text-xs break-all text-muted-foreground">
                                    {record.type} {record.name}
                                </span>
                            </div>
                            {record.status !== 'ok' && (
                                <p className="font-mono text-xs break-all">
                                    {t('Expected: :value', {
                                        value: record.expected,
                                    })}
                                </p>
                            )}
                            {record.status === 'wrong' &&
                                record.found.length > 0 && (
                                    <p className="font-mono text-xs break-all text-muted-foreground">
                                        {t('Currently: :value', {
                                            value: record.found.join(' | '),
                                        })}
                                    </p>
                                )}
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}
