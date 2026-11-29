import { Form, Head } from '@inertiajs/react';
import { Megaphone, Send } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { store } from '@/routes/announcements';

type Announcement = {
    id: number;
    subject: string;
    body: string;
    from: string;
    created_at: string | null;
    audience?: string[];
    recipient_count?: number;
    emailed?: boolean;
};

type Props = {
    received: Announcement[];
    sent: Announcement[];
    can_send: boolean;
    audiences: Partial<Record<'reseller' | 'user', number>>;
    max_body: number;
};

const audienceLabels: Record<string, TranslationKey> = {
    reseller: tk('All resellers'),
    user: tk('All hosting accounts'),
};

const textareaClass =
    'min-h-40 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

export default function Announcements({
    received,
    sent,
    can_send,
    audiences,
    max_body,
}: Props) {
    const isAdmin = 'reseller' in audiences;
    const [chosen, setChosen] = useState<string[]>(['user']);
    const [email, setEmail] = useState(false);

    return (
        <>
            <Head title={t('Mass messages')} />

            <PageHeader
                title={can_send ? t('Mass messages') : t('Announcements')}
                description={
                    can_send
                        ? isAdmin
                            ? t(
                                  'Send a message to all resellers and/or all hosting accounts. It shows on their dashboard, and can be sent by email too.',
                              )
                            : t(
                                  'Send a message to all your hosting accounts. It shows on their dashboard, and can be sent by email too.',
                              )
                        : t('Announcements from your hosting provider.')
                }
            />

            {can_send && (
                <Panel title={t('Send message')}>
                    <Form
                        {...store.form()}
                        options={{ preserveScroll: true }}
                        resetOnSuccess
                        transform={(data) => ({
                            ...data,
                            audience: chosen,
                            email,
                        })}
                        className="grid gap-4"
                    >
                        {({ processing, errors }) => (
                            <>
                                {isAdmin ? (
                                    <fieldset className="grid gap-2">
                                        <legend className="mb-1 text-sm font-medium">
                                            {t('Recipients')}
                                        </legend>
                                        {(['reseller', 'user'] as const).map(
                                            (role) => (
                                                <div
                                                    key={role}
                                                    className="flex items-center gap-3"
                                                >
                                                    <Checkbox
                                                        id={`audience-${role}`}
                                                        checked={chosen.includes(
                                                            role,
                                                        )}
                                                        onCheckedChange={(
                                                            checked,
                                                        ) =>
                                                            setChosen(
                                                                (current) =>
                                                                    checked ===
                                                                    true
                                                                        ? [
                                                                              ...current,
                                                                              role,
                                                                          ]
                                                                        : current.filter(
                                                                              (
                                                                                  value,
                                                                              ) =>
                                                                                  value !==
                                                                                  role,
                                                                          ),
                                                            )
                                                        }
                                                    />
                                                    <Label
                                                        htmlFor={`audience-${role}`}
                                                    >
                                                        {t(
                                                            audienceLabels[
                                                                role
                                                            ],
                                                        )}{' '}
                                                        ({audiences[role]})
                                                    </Label>
                                                </div>
                                            ),
                                        )}
                                        <InputError message={errors.audience} />
                                    </fieldset>
                                ) : (
                                    <p className="text-sm text-muted-foreground">
                                        {tc(
                                            'Recipients: your :count active hosting account.|Recipients: your :count active hosting accounts.',
                                            audiences.user ?? 0,
                                        )}
                                    </p>
                                )}
                                <div className="grid gap-1.5">
                                    <Label htmlFor="announcement-subject">
                                        {t('Subject')}
                                    </Label>
                                    <Input
                                        id="announcement-subject"
                                        name="subject"
                                        required
                                        maxLength={150}
                                    />
                                    <InputError message={errors.subject} />
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="announcement-body">
                                        {t('Message')}
                                    </Label>
                                    <textarea
                                        id="announcement-body"
                                        name="body"
                                        required
                                        maxLength={max_body}
                                        className={textareaClass}
                                    />
                                    <InputError message={errors.body} />
                                </div>
                                <div className="flex items-center gap-3">
                                    <Checkbox
                                        id="announcement-email"
                                        checked={email}
                                        onCheckedChange={(checked) =>
                                            setEmail(checked === true)
                                        }
                                    />
                                    <Label htmlFor="announcement-email">
                                        {t(
                                            "Also send it to every account's email",
                                        )}
                                    </Label>
                                </div>
                                <div>
                                    <Button type="submit" disabled={processing}>
                                        {processing ? <Spinner /> : <Send />}
                                        {t('Send message')}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                </Panel>
            )}

            {can_send && sent.length > 0 && (
                <Panel title={t('Sent')}>
                    <ul className="divide-y">
                        {sent.map((announcement) => (
                            <li
                                key={announcement.id}
                                className="grid gap-1 py-3"
                            >
                                <span className="font-semibold">
                                    {announcement.subject}
                                </span>
                                <span className="text-xs text-muted-foreground">
                                    {announcement.created_at &&
                                        formatDateTime(
                                            announcement.created_at,
                                        )}{' '}
                                    ·{' '}
                                    {(announcement.audience ?? [])
                                        .map((role) => t(audienceLabels[role]))
                                        .join(` ${t('and')} `)}{' '}
                                    ·{' '}
                                    {tc(
                                        ':count account|:count accounts',
                                        announcement.recipient_count ?? 0,
                                    )}
                                    {announcement.emailed &&
                                        ` · ${t('also by email')}`}
                                </span>
                            </li>
                        ))}
                    </ul>
                </Panel>
            )}

            {(!can_send || received.length > 0) && (
                <Panel title={t('Received')}>
                    {received.length === 0 ? (
                        <p className="flex items-center gap-2 text-sm text-muted-foreground">
                            <Megaphone className="size-4" />{' '}
                            {t('No announcements yet.')}
                        </p>
                    ) : (
                        <div className="grid gap-4">
                            {received.map((announcement) => (
                                <article
                                    key={announcement.id}
                                    className="rounded-xl border px-5 py-4"
                                >
                                    <h3 className="font-semibold">
                                        {announcement.subject}
                                    </h3>
                                    <p className="mb-2 text-xs text-muted-foreground">
                                        {announcement.from}
                                        {announcement.created_at &&
                                            ` · ${formatDateTime(announcement.created_at)}`}
                                    </p>
                                    <p className="text-sm whitespace-pre-wrap">
                                        {announcement.body}
                                    </p>
                                </article>
                            ))}
                        </div>
                    )}
                </Panel>
            )}
        </>
    );
}
