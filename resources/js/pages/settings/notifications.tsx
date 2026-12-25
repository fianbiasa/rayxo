import { Form, Head, router } from '@inertiajs/react';
import {
    Bell,
    Mail,
    Send,
    ShieldAlert,
    ShieldCheck,
    Trash2,
} from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import SettingsCard from '@/components/settings-card';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatRelative } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import { destroy, resend, test, update, verify } from '@/routes/notifications';

type ChannelType = 'email' | 'telegram';

type Channel = {
    target: string;
    events: string[];
    enabled: boolean;
    verified: boolean;
    last_sent_at: string | null;
    last_error: string | null;
};

type Props = {
    channels: Record<ChannelType, Channel | null>;
    events: string[];
    account_email: string;
    telegram_bot: string | null;
};

const eventLabels: Record<
    string,
    { title: TranslationKey; description: TranslationKey }
> = {
    service_failed: {
        title: tk('Server service down'),
        description: tk(
            'Nginx, MariaDB, email or another service stops, including when the watchdog manages to start it again.',
        ),
    },
    disk_full: {
        title: tk('Server disk almost full'),
        description: tk('90% or more of the server disk is used.'),
    },
    quota_exceeded: {
        title: tk('Quota used up'),
        description: tk(
            "An account's disk or bandwidth runs out, or a website stops because of its limits.",
        ),
    },
    ticket: {
        title: tk('Tickets'),
        description: tk('New tickets, or replies to your tickets.'),
    },
    ssl_failed: {
        title: tk('SSL certificate problems'),
        description: tk(
            'Issuing a certificate fails, or a certificate expires within 7 days and has not been renewed.',
        ),
    },
    backup: {
        title: tk('Automatic backups'),
        description: tk(
            "Automatic backups are skipped for lack of disk space, or an account's backup fails.",
        ),
    },
    update_available: {
        title: tk('Update available'),
        description: tk(
            'A new RAYXO release, or a newer release of an installed PHP version, can be installed.',
        ),
    },
    config_drifted: {
        title: tk('Config drift'),
        description: tk(
            'The configuration on the server differs from what RAYXO should have written.',
        ),
    },
    wordpress: {
        title: tk('WordPress updates'),
        description: tk(
            'The automatic nightly update of a WordPress site does not finish.',
        ),
    },
    dns_cluster: {
        title: tk('DNS cluster'),
        description: tk(
            'A DNS server and a hosting server stop answering each other, or do not give the same answers.',
        ),
    },
    dnssec: {
        title: tk('DNSSEC'),
        description: tk(
            'The signatures of a domain do not fit its DS record at the registrar, so many resolvers refuse the domain.',
        ),
    },
    virus_found: {
        title: tk('Antivirus'),
        description: tk(
            'ClamAV moves an infected file to quarantine, the malware check finds a suspicious file in a website, or one of these nightly checks stops with an error.',
        ),
    },
};

export default function Notifications({
    channels,
    events,
    account_email,
    telegram_bot,
}: Props) {
    return (
        <>
            <Head title={t('Notifications')} />

            <ChannelCard
                type="email"
                icon={Mail}
                title={t('Email')}
                description={t(
                    'Alerts are sent to this email address. The same alert is sent at most once a day.',
                )}
                channel={channels.email}
                events={events}
                defaultTarget={account_email}
            >
                {({ target, setTarget, invalid }) => (
                    <Input
                        id="email-target"
                        name="target"
                        type="email"
                        required
                        value={target}
                        onChange={(event) => setTarget(event.target.value)}
                        aria-invalid={invalid ? true : undefined}
                    />
                )}
            </ChannelCard>

            {telegram_bot === null ? (
                <SettingsCard
                    icon={Send}
                    title="Telegram"
                    description={t(
                        'The server administrator has not set up a Telegram bot yet, so alerts can only go by email.',
                    )}
                >
                    <p className="text-sm text-muted-foreground">
                        {t('Not available yet.')}
                    </p>
                </SettingsCard>
            ) : (
                <ChannelCard
                    type="telegram"
                    icon={Send}
                    title="Telegram"
                    description={t(
                        'Alerts are sent by @:bot. Open @:bot in Telegram and press Start first, so the bot may message you. You can see your chat ID by sending a message to @userinfobot.',
                        { bot: telegram_bot },
                    )}
                    channel={channels.telegram}
                    events={events}
                    defaultTarget=""
                >
                    {({ target, setTarget, invalid }) => (
                        <Input
                            id="telegram-target"
                            name="target"
                            inputMode="numeric"
                            required
                            placeholder={t('Chat ID, for example 123456789')}
                            value={target}
                            onChange={(event) => setTarget(event.target.value)}
                            aria-invalid={invalid ? true : undefined}
                        />
                    )}
                </ChannelCard>
            )}
        </>
    );
}

function ChannelCard({
    type,
    icon,
    title,
    description,
    channel,
    events,
    defaultTarget,
    children,
}: {
    type: ChannelType;
    icon: typeof Mail;
    title: string;
    description: string;
    channel: Channel | null;
    events: string[];
    defaultTarget: string;
    children: (field: {
        target: string;
        setTarget: (value: string) => void;
        invalid: boolean;
    }) => React.ReactNode;
}) {
    const [target, setTarget] = useState(channel?.target ?? defaultTarget);
    const [enabled, setEnabled] = useState(channel?.enabled ?? true);
    const [chosen, setChosen] = useState<string[]>(channel?.events ?? events);
    const [testing, setTesting] = useState(false);

    const toggle = (event: string, checked: boolean) =>
        setChosen((current) =>
            checked
                ? [...current, event]
                : current.filter((value) => value !== event),
        );

    return (
        <SettingsCard icon={icon} title={title} description={description}>
            {channel !== null && <Verification type={type} channel={channel} />}

            <Form
                {...update.form(type)}
                options={{ preserveScroll: true }}
                transform={(data) => ({
                    ...data,
                    target,
                    enabled,
                    events: chosen,
                })}
                className="grid gap-5"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-1.5 sm:max-w-sm">
                            <Label htmlFor={`${type}-target`}>
                                {type === 'email'
                                    ? t('Email address')
                                    : t('Chat ID')}
                            </Label>
                            {children({
                                target,
                                setTarget,
                                invalid: Boolean(errors.target),
                            })}
                            <InputError message={errors.target} />
                        </div>

                        <fieldset className="grid gap-3">
                            <legend className="mb-1 text-sm font-medium">
                                {t('Send alerts for')}
                            </legend>
                            {events.map((event) => (
                                <div
                                    key={event}
                                    className="flex items-start gap-3"
                                >
                                    <Checkbox
                                        id={`${type}-${event}`}
                                        checked={chosen.includes(event)}
                                        onCheckedChange={(checked) =>
                                            toggle(event, checked === true)
                                        }
                                        className="mt-0.5"
                                    />
                                    <Label
                                        htmlFor={`${type}-${event}`}
                                        className="grid gap-0.5 font-normal"
                                    >
                                        <span>
                                            {eventLabels[event] === undefined
                                                ? event
                                                : t(eventLabels[event].title)}
                                        </span>
                                        <span className="text-xs text-muted-foreground">
                                            {eventLabels[event] !== undefined &&
                                                t(
                                                    eventLabels[event]
                                                        .description,
                                                )}
                                        </span>
                                    </Label>
                                </div>
                            ))}
                            <InputError message={errors.events} />
                        </fieldset>

                        <div className="flex items-center gap-3">
                            <Checkbox
                                id={`${type}-enabled`}
                                checked={enabled}
                                onCheckedChange={(checked) =>
                                    setEnabled(checked === true)
                                }
                            />
                            <Label htmlFor={`${type}-enabled`}>
                                {t('Active')}
                            </Label>
                        </div>

                        <div className="flex flex-wrap items-center gap-2">
                            <Button type="submit" disabled={processing}>
                                {processing ? <Spinner /> : <Bell />}
                                {t('Save')}
                            </Button>
                            {channel !== null && (
                                <>
                                    <Button
                                        type="button"
                                        variant="outline"
                                        disabled={testing}
                                        onClick={() =>
                                            router.post(
                                                test.url(type),
                                                {},
                                                {
                                                    preserveScroll: true,
                                                    onStart: () =>
                                                        setTesting(true),
                                                    onFinish: () =>
                                                        setTesting(false),
                                                },
                                            )
                                        }
                                    >
                                        {testing ? <Spinner /> : <Send />}
                                        {t('Send test')}
                                    </Button>
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        onClick={() =>
                                            router.delete(destroy.url(type), {
                                                preserveScroll: true,
                                            })
                                        }
                                    >
                                        <Trash2 /> {t('Delete')}
                                    </Button>
                                </>
                            )}
                        </div>

                        {channel !== null &&
                            (channel.last_error !== null ||
                                channel.last_sent_at !== null) && (
                                <p
                                    className={
                                        channel.last_error !== null
                                            ? 'text-sm text-destructive-foreground'
                                            : 'text-xs text-muted-foreground'
                                    }
                                >
                                    {channel.last_error !== null
                                        ? t(
                                              'The last alert could not be sent: :error',
                                              { error: channel.last_error },
                                          )
                                        : t('The last alert was sent :time.', {
                                              time: formatRelative(
                                                  channel.last_sent_at!,
                                              ),
                                          })}
                                </p>
                            )}
                    </>
                )}
            </Form>
        </SettingsCard>
    );
}

function Verification({
    type,
    channel,
}: {
    type: ChannelType;
    channel: Channel;
}) {
    const [resending, setResending] = useState(false);

    if (channel.verified) {
        return (
            <p className="flex items-center gap-2 text-sm text-muted-foreground">
                <ShieldCheck className="size-4 text-emerald-600 dark:text-emerald-500" />
                {t('The target is verified.')}
            </p>
        );
    }

    return (
        <div className="grid gap-3 rounded-xl border border-amber-500/40 bg-amber-50 p-4 dark:bg-amber-950/20">
            <p className="flex items-start gap-2 text-sm">
                <ShieldAlert className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-500" />
                <span>
                    {t(
                        'The target is not verified yet, so no alerts are sent to it. Enter the code we sent to :target.',
                        {
                            target: (
                                <span className="font-medium">
                                    {channel.target}
                                </span>
                            ),
                        },
                    )}
                </span>
            </p>

            <Form
                {...verify.form(type)}
                options={{ preserveScroll: true }}
                resetOnSuccess
                className="flex flex-wrap items-start gap-2"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-1.5">
                            <Label htmlFor={`${type}-code`} className="sr-only">
                                {t('Verification code')}
                            </Label>
                            <Input
                                id={`${type}-code`}
                                name="code"
                                inputMode="numeric"
                                autoComplete="one-time-code"
                                required
                                placeholder={t('6-digit code')}
                                className="w-40"
                                aria-invalid={errors.code ? true : undefined}
                            />
                            <InputError message={errors.code} />
                        </div>

                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <ShieldCheck />}
                            {t('Verify')}
                        </Button>

                        <Button
                            type="button"
                            variant="outline"
                            disabled={resending}
                            onClick={() =>
                                router.post(
                                    resend.url(type),
                                    {},
                                    {
                                        preserveScroll: true,
                                        onStart: () => setResending(true),
                                        onFinish: () => setResending(false),
                                    },
                                )
                            }
                        >
                            {resending ? <Spinner /> : <Send />}
                            {t('Resend code')}
                        </Button>
                    </>
                )}
            </Form>
        </div>
    );
}
