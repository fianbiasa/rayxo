import { Form } from '@inertiajs/react';
import { Pencil, ShieldCheck } from 'lucide-react';
import { useState } from 'react';
import type { MailDomainOption } from '@/components/email-forwarders';
import InputError from '@/components/input-error';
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
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { StatusBadge } from '@/components/status-badge';
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import { update as updateMode } from '@/routes/email/mode';
import { store as storeSsl } from '@/routes/email/ssl';

/** Who takes a domain's mail: this server, or one of the other services. */
type Receiver = 'local' | 'google' | 'zoho' | 'other';

const receivers: Record<
    Receiver,
    { label: TranslationKey; explanation: TranslationKey }
> = {
    local: {
        label: tk('This server'),
        explanation: tk(
            'Mail to this domain goes to the email accounts on this server. If the panel changed its MX record for Google Workspace or Zoho, that record is set back to mail.:domain.',
        ),
    },
    google: {
        label: tk('Google Workspace'),
        explanation: tk(
            "The MX record is changed to smtp.google.com and include:_spf.google.com is added to SPF. Get Google's DKIM record from the Google Admin Console, then add it on the DNS page.",
        ),
    },
    zoho: {
        label: tk('Zoho Mail'),
        explanation: tk(
            'The MX records are changed to mx.zoho.com, mx2.zoho.com and mx3.zoho.com, and include:zohomail.com is added to SPF. For a Zoho account in another data center (zoho.eu, for example), choose Other service.',
        ),
    },
    other: {
        label: tk('Other service'),
        explanation: tk(
            'The panel sets no records, and removes the Google Workspace or Zoho MX and SPF records it set before. Set the MX and SPF records on the DNS page as your email service instructs.',
        ),
    },
};

const triggerClass =
    'w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11';

function receiverOf(domain: MailDomainOption): Receiver {
    return domain.mail_mode === 'external'
        ? (domain.mail_provider ?? 'other')
        : 'local';
}

/**
 * Who takes each domain's mail: this server, or another service such as
 * Google Workspace or Zoho Mail. For those two the panel sets the domain's
 * MX and SPF records; the domain's mailboxes can still sign in, so old mail
 * can be moved.
 */
export function MailModePanel({ domains }: { domains: MailDomainOption[] }) {
    const [editing, setEditing] = useState<MailDomainOption | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    if (domains.length === 0) {
        return null;
    }

    return (
        <Panel
            title={t('Email receiver')}
            description={t(
                "Who receives each domain's mail: this server, or another service such as Google Workspace or Zoho Mail.",
            )}
            flush
        >
            <div className="overflow-x-auto">
                <table className={tableStyles.table}>
                    <thead className={tableStyles.head}>
                        <tr>
                            <th className={tableStyles.th}>{t('Domain')}</th>
                            <th className={tableStyles.th}>
                                {t('Received by')}
                            </th>
                            <th className={tableStyles.th}>
                                <span className="sr-only">{t('Actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {domains.map((domain) => (
                            <tr key={domain.id} className={tableStyles.row}>
                                <td
                                    className={`${tableStyles.td} font-mono font-semibold break-all`}
                                >
                                    {domain.name}
                                </td>
                                <td
                                    className={`${tableStyles.td} text-sm text-muted-foreground`}
                                >
                                    {t(receivers[receiverOf(domain)].label)}
                                </td>
                                <td className={tableStyles.td}>
                                    <div className="flex justify-end">
                                        <Button
                                            variant="ghost"
                                            size="icon"
                                            aria-label={t(
                                                'Edit the email receiver of :domain',
                                                { domain: domain.name },
                                            )}
                                            onClick={() => {
                                                setEditing(domain);
                                                setDialogOpen(true);
                                            }}
                                        >
                                            <Pencil />
                                        </Button>
                                    </div>
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {editing !== null && (
                        <MailModeForm
                            key={`mail-mode-${editing.id}`}
                            domain={editing}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

function MailModeForm({
    domain,
    onSuccess,
}: {
    domain: MailDomainOption;
    onSuccess: () => void;
}) {
    const [receiver, setReceiver] = useState<Receiver>(receiverOf(domain));

    return (
        <Form
            {...updateMode.form(domain.id)}
            options={{ preserveScroll: true, preserveState: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Email receiver for :domain', {
                                domain: domain.name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Mail from websites and accounts on this server to this domain also goes to the chosen receiver.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <input
                        type="hidden"
                        name="mode"
                        value={receiver === 'local' ? 'local' : 'external'}
                    />
                    {receiver !== 'local' && (
                        <input type="hidden" name="provider" value={receiver} />
                    )}

                    <div className="grid gap-2">
                        <Label htmlFor="mail-receiver">
                            {t('Received by')}
                        </Label>
                        <Select
                            value={receiver}
                            onValueChange={(value) =>
                                setReceiver(value as Receiver)
                            }
                        >
                            <SelectTrigger
                                id="mail-receiver"
                                className={triggerClass}
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {Object.entries(receivers).map(
                                    ([value, { label }]) => (
                                        <SelectItem key={value} value={value}>
                                            {t(label)}
                                        </SelectItem>
                                    ),
                                )}
                            </SelectContent>
                        </Select>
                        <p className="text-sm text-muted-foreground">
                            {t(receivers[receiver].explanation, {
                                domain: domain.name,
                            })}
                        </p>
                        {receiver !== 'local' && (
                            <p className="text-sm text-muted-foreground">
                                {t(
                                    "This domain's existing email accounts can still sign in (IMAP and webmail) to move old mail, but they don't receive new mail; its forwarders and catch-all don't apply. If this domain's DNS is managed outside this server (Cloudflare, for example), change its records there.",
                                )}
                            </p>
                        )}
                        <InputError message={errors.mode ?? errors.provider} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {t('Save')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/**
 * The server name mail apps can use for each domain: mail.<domain> once
 * its certificate is there (SNI), otherwise the server's own name.
 */
export function MailServerNamesPanel({
    domains,
    server,
}: {
    domains: MailDomainOption[];
    server: string;
}) {
    const shown = domains.filter(
        (domain) =>
            domain.mail_domain_id !== null &&
            domain.mail_status === 'active' &&
            domain.mail_mode === 'local',
    );

    if (shown.length === 0) {
        return null;
    }

    return (
        <Panel
            title={t('Email server names')}
            description={t(
                'Once its SSL is active, email apps can use mail.<domain> as the incoming and outgoing server. Until then, use :server. The certificate renews automatically.',
                { server },
            )}
            flush
        >
            <div className="overflow-x-auto">
                <table className={tableStyles.table}>
                    <thead className={tableStyles.head}>
                        <tr>
                            <th className={tableStyles.th}>{t('Server')}</th>
                            <th className={tableStyles.th}>SSL</th>
                            <th className={tableStyles.th}>
                                <span className="sr-only">{t('Actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {shown.map((domain) => (
                            <tr key={domain.id} className={tableStyles.row}>
                                <td
                                    className={`${tableStyles.td} font-mono font-semibold break-all`}
                                >
                                    mail.{domain.name}
                                </td>
                                <td className={`${tableStyles.td} text-sm`}>
                                    {domain.mail_ssl === null ? (
                                        <span className="text-muted-foreground">
                                            {t('None yet')}
                                        </span>
                                    ) : (
                                        <StatusBadge status={domain.mail_ssl} />
                                    )}
                                    {domain.mail_ssl === 'failed' &&
                                        domain.mail_ssl_error !== null && (
                                            <p className="mt-1 text-xs break-all text-muted-foreground">
                                                {domain.mail_ssl_error}
                                            </p>
                                        )}
                                </td>
                                <td className={tableStyles.td}>
                                    {(domain.mail_ssl === null ||
                                        domain.mail_ssl === 'failed') &&
                                        domain.mail_domain_id !== null && (
                                            <Form
                                                {...storeSsl.form(
                                                    domain.mail_domain_id,
                                                )}
                                                options={{
                                                    preserveScroll: true,
                                                }}
                                                className="flex justify-end"
                                            >
                                                {({ processing, errors }) => (
                                                    <div className="grid justify-items-end gap-1">
                                                        <Button
                                                            type="submit"
                                                            variant="secondary"
                                                            size="sm"
                                                            disabled={
                                                                processing
                                                            }
                                                        >
                                                            {processing ? (
                                                                <Spinner />
                                                            ) : (
                                                                <ShieldCheck />
                                                            )}
                                                            {domain.mail_ssl ===
                                                            'failed'
                                                                ? t('Try again')
                                                                : t(
                                                                      'Install SSL',
                                                                  )}
                                                        </Button>
                                                        <InputError
                                                            message={errors.ssl}
                                                        />
                                                    </div>
                                                )}
                                            </Form>
                                        )}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        </Panel>
    );
}
