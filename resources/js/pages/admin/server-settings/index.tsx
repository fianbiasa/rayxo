import { Form, Head, router, useForm, usePoll } from '@inertiajs/react';
import {
    ArrowUpCircle,
    CheckCircle2,
    Clock,
    ExternalLink,
    Languages,
    Mail,
    MailCheck,
    Network,
    PencilLine,
    RefreshCw,
    Send,
    ShieldAlert,
    ShieldCheck,
    Upload,
} from 'lucide-react';
import type { FormEvent, ReactNode } from 'react';
import { useEffect, useState } from 'react';
import InputError from '@/components/input-error';
import type { CheckedNameserver } from '@/components/nameserver-check';
import {
    NameserverCheck,
    SaveNameserversAnyway,
} from '@/components/nameserver-check';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import {
    Field,
    indonesianTimezones,
    SizeField,
} from '@/components/php-settings-form';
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
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { useIsDnsServer } from '@/hooks/use-is-dns-server';
import { useLanguage } from '@/hooks/use-language';
import { formatDateTime, formatRelative } from '@/lib/format';
import { t, tk } from '@/lib/i18n';
import {
    bandwidth as updateBandwidth,
    customSmtp as updateCustomSmtp,
    databaseRemoteAccess as updateDatabaseRemoteAccess,
    hostname as updateHostname,
    hostnameCertificate,
    locale as updateLocale,
    mailLimits as updateMailLimits,
    nameservers as updateNameservers,
    phpUploads,
    port as tryPort,
    securityPolicy as updateSecurityPolicy,
    telegram as updateTelegram,
    timezone as updateTimezone,
    update as startUpdate,
    updateChannel as setUpdateChannel,
    updateCheck as checkUpdate,
    waf as updateWaf,
} from '@/routes/admin/server-settings';
import { infoPage as updateInfoPage } from '@/routes/admin/dns-server';
import { index as antivirusIndex } from '@/routes/admin/antivirus';
import { index as softwareIndex } from '@/routes/admin/software';
import { test as testCustomSmtp } from '@/routes/admin/server-settings/custom-smtp';
import { destroy as removeTelegram } from '@/routes/admin/server-settings/telegram';
import {
    cancel as cancelPort,
    confirm as confirmPort,
} from '@/routes/admin/server-settings/port';

type HostnameCertificate = {
    hostname: string;
    names: string[];
    issuer: string;
    expires_at: string;
    lets_encrypt: boolean;
};

/** What visitors of a DNS server's host name see. */
type InfoPage = { name: string; website: string; url: string };

type CertificateRequest = { pending: boolean; error: string | null };

/** The latest hostname change: setup.sh running again in the background. */
type Reconfigure = {
    hostname?: string;
    panel_port?: number;
    started_at: string;
    running: boolean;
    exit_code: number | null;
    error: string;
    log: string[];
} | null;

/** A port opened next to the panel's own, until confirmed or closed. */
type PortTrial = {
    port: number;
    previous: number;
    expires_at: string;
    confirmed: boolean;
};

/** The latest one-click update: setup.sh of a new release running in the background. */
type UpdateState = {
    version: string;
    started_at: string;
    running: boolean;
    exit_code: number | null;
    error: string;
    log: string[];
} | null;

/** A published release the panel can update to. */
type Release = {
    version: string;
    tag: string;
    prerelease: boolean;
    setup_url: string;
    notes_url: string;
};

type UpdateInfo = {
    installed: string;
    channel: 'stable' | 'beta';
    stable: Release | null;
    beta: Release | null;
    available: Release | null;
};

type Props = {
    server: {
        hostname: string;
        version: string;
        timezone: string;
        certificate: HostnameCertificate | null;
        reconfigure: Reconfigure;
        update: UpdateState;
        panel_port: number;
        port_trial: PortTrial | null;
    } | null;
    error: string | null;
    certificate_request: CertificateRequest;
    timezones: string[];
    php_uploads: { limit: string; default: string; sizes: string[] };
    nameservers: string[];
    /** Missing while public DNS is asked. */
    nameserver_check?: CheckedNameserver[] | null;
    public_ip: string | null;
    mail_limits: MailLimits;
    bandwidth: { suspend_over_limit: boolean };
    database_remote_access: boolean;
    waf: Waf;
    custom_smtp: CustomSmtp;
    update: UpdateInfo;
    telegram_bot: string | null;
    security_policy: SecurityPolicy;
    default_locale: string;
    /** The DNS servers of the cluster; none without one. */
    dns_servers: string[];
    info_page: InfoPage | null;
};

type Waf = { mode: 'off' | 'detection' | 'on' };

type CustomSmtp = {
    enabled: boolean;
    host: string;
    port: number;
    username: string;
    encryption: 'none' | 'tls' | 'ssl';
    from_address: string;
    from_name: string;
    password_set: boolean;
};

type MailLimits = {
    account: number | null;
    server: number | null;
    default_account: number;
};

type SecurityPolicy = {
    require_2fa: string[];
    password_min_length: { admin: number; reseller: number; user: number };
    default_min: number;
    max_min: number;
};

export default function ServerSettings({
    server,
    error,
    certificate_request,
    timezones,
    php_uploads,
    nameservers,
    nameserver_check,
    public_ip,
    mail_limits,
    bandwidth,
    database_remote_access,
    waf,
    custom_smtp,
    update,
    telegram_bot,
    security_policy,
    default_locale,
    dns_servers,
    info_page,
}: Props) {
    const isDnsServer = useIsDnsServer();
    const { start, stop } = usePoll(
        5_000,
        { only: ['server', 'certificate_request'] },
        { autoStart: false },
    );

    const busy =
        certificate_request.pending ||
        server?.reconfigure?.running === true ||
        server?.update?.running === true ||
        (server?.port_trial ?? null) !== null;

    // Follow a certificate request or a hostname change until it finishes.
    useEffect(() => {
        if (busy) {
            start();
        } else {
            stop();
        }
    }, [busy, start, stop]);

    return (
        <>
            <Head title={t('Server Settings')} />

            <PageHeader
                title={t('Server Settings')}
                description={
                    isDnsServer
                        ? t(
                              "The panel's hostname and SSL, its updates, the server timezone and how the panel sends its email.",
                          )
                        : t(
                              "The panel's hostname and SSL, the server timezone, the upload size websites may use, email send limits, and DNS nameservers.",
                          )
                }
            />

            {error !== null && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>{error}</AlertDescription>
                </Alert>
            )}

            {server !== null && (
                <HostnamePanel
                    hostname={server.hostname}
                    certificate={server.certificate}
                    request={certificate_request}
                />
            )}

            {server !== null && (
                <HostnameChangePanel
                    current={server.hostname}
                    change={hostnameChange(server.reconfigure, server.hostname)}
                />
            )}

            {server !== null && (
                <PortPanel
                    current={server.panel_port}
                    trial={server.port_trial}
                    change={
                        server.reconfigure?.panel_port
                            ? server.reconfigure
                            : null
                    }
                />
            )}

            {info_page !== null && <InfoPagePanel page={info_page} />}

            <UpdatePanel info={update} change={server?.update ?? null} />

            <div className="grid gap-6 lg:grid-cols-2">
                {server !== null && (
                    <TimezonePanel
                        current={server.timezone}
                        timezones={timezones}
                    />
                )}
                {!isDnsServer && <UploadPanel uploads={php_uploads} />}
            </div>

            <LanguagePanel current={default_locale} />

            {!isDnsServer && <MailLimitPanel limits={mail_limits} />}

            <SecurityPolicyPanel policy={security_policy} />

            {!isDnsServer && (
                <>
                    <BandwidthPanel
                        suspendOverLimit={bandwidth.suspend_over_limit}
                    />

                    <DatabaseRemotePanel enabled={database_remote_access} />

                    <Panel
                        title={t('PHP versions and ionCube')}
                        description={t(
                            'PHP versions, their extensions and the ionCube Loader have their own page.',
                        )}
                    >
                        <Button
                            variant="outline"
                            onClick={() => router.visit(softwareIndex().url)}
                        >
                            {t('Open the Software page')}
                        </Button>
                    </Panel>
                    <Panel
                        title={t('Antivirus (ClamAV)')}
                        description={t(
                            'Status, scan modes, on-demand scans and the quarantine of infected files now have their own page.',
                        )}
                    >
                        <Button
                            variant="outline"
                            onClick={() => router.visit(antivirusIndex().url)}
                        >
                            {t('Open the Antivirus page')}
                        </Button>
                    </Panel>
                    <WafPanel waf={waf} />
                </>
            )}
            <CustomSmtpPanel customSmtp={custom_smtp} />

            <TelegramPanel bot={telegram_bot} />

            {!isDnsServer && (
                <NameserverPanel
                    current={nameservers}
                    checked={nameserver_check}
                    publicIp={public_ip}
                    dnsServers={dns_servers}
                />
            )}
        </>
    );
}

/**
 * The hostname change to show: none when the latest run of setup.sh was
 * for the port, or failed for the name the server has by now (changed
 * outside the panel, such as by the VPS provider along with the PTR).
 */
function hostnameChange(change: Reconfigure, current: string): Reconfigure {
    if (!change?.hostname) {
        return null;
    }

    const stale =
        !change.running &&
        change.exit_code !== 0 &&
        change.hostname === current;

    return stale ? null : change;
}

function HostnamePanel({
    hostname,
    certificate,
    request,
}: {
    hostname: string;
    certificate: HostnameCertificate | null;
    request: CertificateRequest;
}) {
    const isDnsServer = useIsDnsServer();
    const [confirming, setConfirming] = useState(false);
    const [processing, setProcessing] = useState(false);
    const [actionError, setActionError] = useState<string | null>(null);

    const issue = () => {
        setProcessing(true);
        setActionError(null);
        router.post(
            hostnameCertificate().url,
            {},
            {
                preserveScroll: true,
                onSuccess: () => setConfirming(false),
                onError: (errors) =>
                    setActionError(Object.values(errors)[0] ?? null),
                onFinish: () => setProcessing(false),
            },
        );
    };

    return (
        <Panel
            title={t('Hostname & SSL')}
            description={
                isDnsServer
                    ? t(
                          "This certificate is used by the panel. Let's Encrypt renews it automatically.",
                      )
                    : t(
                          "This certificate is used by the panel, phpMyAdmin and FTP. Let's Encrypt renews it automatically.",
                      )
            }
            action={
                <Button
                    variant="secondary"
                    disabled={request.pending}
                    onClick={() => setConfirming(true)}
                >
                    {request.pending ? <Spinner /> : <ShieldCheck />}
                    {request.pending
                        ? t('Requesting a certificate…')
                        : t('Reissue SSL')}
                </Button>
            }
        >
            <dl className="grid gap-x-8 gap-y-4 text-sm sm:grid-cols-2 lg:grid-cols-4">
                <Detail label={t('Hostname')}>
                    <span className="font-mono">{hostname || '—'}</span>
                </Detail>
                <Detail label={t('Certificate')}>
                    {certificate === null ? (
                        <StatusBadge status="failed" label={t('Unreadable')} />
                    ) : certificate.lets_encrypt ? (
                        <StatusBadge status="active" label="Let's Encrypt" />
                    ) : (
                        <StatusBadge
                            status="suspended"
                            label={t('Self-signed')}
                        />
                    )}
                </Detail>
                <Detail label={t('Issuer')}>
                    {certificate?.issuer || '—'}
                </Detail>
                <Detail label={t('Valid until')}>
                    {certificate
                        ? `${formatDateTime(certificate.expires_at)} (${formatRelative(certificate.expires_at)})`
                        : '—'}
                </Detail>
            </dl>

            {certificate !== null && !certificate.lets_encrypt && (
                <Alert className="mt-5">
                    <ShieldAlert />
                    <AlertDescription>
                        {t(
                            'The panel still uses a self-signed certificate, so browsers show a warning. Make sure the A record of :hostname points to this server and port 80 is open, then reissue SSL.',
                            { hostname },
                        )}
                    </AlertDescription>
                </Alert>
            )}

            {request.error !== null && (
                <Alert variant="destructive" className="mt-5">
                    <ShieldAlert />
                    <AlertDescription className="break-words">
                        {t('The last request failed: :error', {
                            error: request.error,
                        })}
                    </AlertDescription>
                </Alert>
            )}

            <Dialog
                open={confirming}
                onOpenChange={(open) => {
                    setConfirming(open);
                    setActionError(null);
                }}
            >
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>
                            {t('Reissue SSL for :hostname?', { hostname })}
                        </DialogTitle>
                        <DialogDescription>
                            {isDnsServer
                                ? t(
                                      "Let's Encrypt first checks that :hostname reaches this server through port 80. A certificate that is still valid for more than 30 days is reused.",
                                      { hostname },
                                  )
                                : t(
                                      "Let's Encrypt first checks that :hostname reaches this server through port 80. A certificate that is still valid for more than 30 days is reused; the panel and FTP then use that Let's Encrypt certificate.",
                                      { hostname },
                                  )}
                        </DialogDescription>
                    </DialogHeader>
                    {actionError && (
                        <Alert variant="destructive">
                            <AlertDescription>{actionError}</AlertDescription>
                        </Alert>
                    )}
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button disabled={processing} onClick={issue}>
                            {processing && <Spinner />}
                            {t('Reissue')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

function HostnameChangePanel({
    current,
    change,
}: {
    current: string;
    change: Reconfigure;
}) {
    const isDnsServer = useIsDnsServer();
    const [open, setOpen] = useState(false);
    const port = typeof window === 'undefined' ? '' : window.location.port;
    const panelUrl = (name: string) =>
        `https://${name}${port ? `:${port}` : ''}`;

    return (
        <Panel
            title={t('Change hostname')}
            description={
                isDnsServer
                    ? t("The panel's SSL and address change along with it.")
                    : t(
                          "Everything that uses the hostname changes along with it: the panel's SSL, phpMyAdmin, FTP, the panel's email (Postfix & DKIM) and the panel's address.",
                      )
            }
            action={
                <Button
                    variant="secondary"
                    disabled={change?.running === true}
                    onClick={() => setOpen(true)}
                >
                    <PencilLine />
                    {t('Change hostname')}
                </Button>
            }
        >
            {change === null ? (
                <p className="text-sm text-muted-foreground">
                    {isDnsServer
                        ? t(
                              'The A record of the new hostname must point to this server first; if it does not, nothing is changed. The hosting servers that are connected stay connected.',
                          )
                        : t(
                              "The requirements are the same as during installation: the A record of the new hostname points to this server's IP, and the PTR (reverse DNS) of the server's IP points to the new hostname, set through your VPS provider. If they are not right yet, nothing is changed.",
                          )}
                </p>
            ) : change.running ? (
                <Alert>
                    <Spinner />
                    <AlertDescription>
                        {t(
                            'Changing the hostname to :hostname… The panel stops answering for a moment while its services restart; this page updates itself.',
                            {
                                hostname: (
                                    <span className="font-mono">
                                        {change.hostname ?? ''}
                                    </span>
                                ),
                            },
                        )}
                    </AlertDescription>
                </Alert>
            ) : change.exit_code === 0 ? (
                <Alert>
                    <CheckCircle2 />
                    <AlertDescription>
                        {t(
                            isDnsServer
                                ? tk(
                                      'The hostname is now :hostname. Open the panel at :address.',
                                  )
                                : tk(
                                      'The hostname is now :hostname. Open the panel at :address, then update the SPF, DKIM and DMARC records in DNS as listed in /etc/rayxo/dns-records.txt.',
                                  ),
                            {
                                hostname: (
                                    <span className="font-mono">
                                        {change.hostname ?? ''}
                                    </span>
                                ),
                                address: (
                                    <a
                                        className="font-medium underline"
                                        href={panelUrl(change.hostname ?? '')}
                                    >
                                        {panelUrl(change.hostname ?? '')}
                                    </a>
                                ),
                            },
                        )}
                    </AlertDescription>
                </Alert>
            ) : (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription className="break-words">
                        {t(
                            'The hostname was not changed to :hostname: :error',
                            {
                                hostname: (
                                    <span className="font-mono">
                                        {change.hostname ?? ''}
                                    </span>
                                ),
                                error:
                                    change.error ||
                                    t(
                                        'the process stopped before it finished; see the log below.',
                                    ),
                            },
                        )}
                    </AlertDescription>
                </Alert>
            )}

            {change !== null && change.log.length > 0 && (
                <details className="mt-4 text-sm" open={change.running}>
                    <summary className="cursor-pointer text-muted-foreground">
                        {t('Process log')}
                    </summary>
                    <pre className="mt-2 max-h-72 overflow-auto rounded-xl bg-muted p-3 text-xs leading-relaxed whitespace-pre-wrap">
                        {change.log.join('\n')}
                    </pre>
                </details>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="rounded-2xl">
                    <Form
                        {...updateHostname.form()}
                        options={{ preserveScroll: true }}
                        onSuccess={() => setOpen(false)}
                        className="grid gap-5"
                    >
                        {({ processing, errors }) => (
                            <>
                                <DialogHeader>
                                    <DialogTitle>
                                        {t('Change the server hostname')}
                                    </DialogTitle>
                                    <DialogDescription>
                                        {t(
                                            isDnsServer
                                                ? tk(
                                                      'Currently :hostname. Before you continue, point the A record of the new hostname to this server. It takes a few minutes; afterwards the panel opens at the new hostname.',
                                                  )
                                                : tk(
                                                      'Currently :hostname. Before you continue, point the A record of the new hostname to this server and ask your VPS provider to set the PTR to the new hostname. It takes a few minutes; afterwards the panel opens at the new hostname.',
                                                  ),
                                            {
                                                hostname: (
                                                    <span className="font-mono">
                                                        {current}
                                                    </span>
                                                ),
                                            },
                                        )}
                                    </DialogDescription>
                                </DialogHeader>
                                <Field
                                    id="hostname"
                                    label={t('New hostname')}
                                    error={errors.hostname}
                                >
                                    <Input
                                        id="hostname"
                                        name="hostname"
                                        placeholder="server2.yourdomain.com"
                                        autoComplete="off"
                                        className="rounded-xl font-mono"
                                        required
                                    />
                                </Field>
                                <DialogFooter className="gap-2">
                                    <DialogClose asChild>
                                        <Button
                                            type="button"
                                            variant="secondary"
                                        >
                                            {t('Cancel')}
                                        </Button>
                                    </DialogClose>
                                    <Button type="submit" disabled={processing}>
                                        {processing && <Spinner />}
                                        {t('Change hostname')}
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

function PortPanel({
    current,
    trial,
    change,
}: {
    current: number;
    trial: PortTrial | null;
    change: Reconfigure;
}) {
    const [processing, setProcessing] = useState(false);
    const [actionError, setActionError] = useState<string | null>(null);
    const browser = typeof window === 'undefined' ? null : window.location;
    const onTrialPort =
        trial !== null &&
        browser !== null &&
        browser.port === String(trial.port);
    const trialUrl =
        trial !== null && browser !== null
            ? `https://${browser.hostname}:${trial.port}${browser.pathname}`
            : '';

    const send = (action: 'confirm' | 'cancel') => {
        setProcessing(true);
        setActionError(null);
        const options = {
            preserveScroll: true,
            onError: (errors: Record<string, string>) =>
                setActionError(Object.values(errors)[0] ?? null),
            onFinish: () => setProcessing(false),
        };

        if (action === 'confirm') {
            router.post(confirmPort().url, {}, options);
        } else {
            router.delete(cancelPort().url, options);
        }
    };

    return (
        <Panel
            title={t('Panel port')}
            description={t(
                'The panel is now on port :port. A new port is first opened alongside it, then used once you confirm it through that port; if it is not confirmed within 5 minutes, the new port is closed again automatically.',
                { port: current },
            )}
        >
            {actionError && (
                <Alert variant="destructive" className="mb-4">
                    <ShieldAlert />
                    <AlertDescription>{actionError}</AlertDescription>
                </Alert>
            )}

            {change !== null && (change.running || trial?.confirmed) ? (
                <Alert>
                    <Spinner />
                    <AlertDescription>
                        {t(
                            'Moving the panel to port :port… This page updates itself.',
                            {
                                port: change.panel_port,
                            },
                        )}
                    </AlertDescription>
                </Alert>
            ) : trial !== null && onTrialPort ? (
                <div className="grid gap-4">
                    <Alert>
                        <CheckCircle2 />
                        <AlertDescription>
                            {t(
                                'Port :port can be reached from your network. Use this port for the panel? Port :previous is closed afterwards.',
                                { port: trial.port, previous: trial.previous },
                            )}
                        </AlertDescription>
                    </Alert>
                    <div className="flex flex-wrap gap-2">
                        <Button
                            disabled={processing}
                            onClick={() => send('confirm')}
                        >
                            {processing && <Spinner />}
                            {t('Use port :port', { port: trial.port })}
                        </Button>
                        <Button
                            variant="secondary"
                            disabled={processing}
                            onClick={() => send('cancel')}
                        >
                            {t('Cancel port trial')}
                        </Button>
                    </div>
                </div>
            ) : trial !== null ? (
                <div className="grid gap-4">
                    <Alert>
                        <Clock />
                        <AlertDescription>
                            {t(
                                "Port :port is open temporarily until :time. Open :address and confirm there. If that page doesn't open, port :port is probably blocked by the provider's firewall; leave it, it closes automatically later.",
                                {
                                    port: trial.port,
                                    time: formatDateTime(trial.expires_at),
                                    address: (
                                        <a
                                            className="font-medium underline"
                                            href={trialUrl}
                                        >
                                            {trialUrl}
                                        </a>
                                    ),
                                },
                            )}
                        </AlertDescription>
                    </Alert>
                    <div>
                        <Button
                            variant="secondary"
                            disabled={processing}
                            onClick={() => send('cancel')}
                        >
                            {processing && <Spinner />}
                            {t('Cancel port trial')}
                        </Button>
                    </div>
                </div>
            ) : (
                <Form
                    {...tryPort.form()}
                    options={{ preserveScroll: true }}
                    className="grid gap-4"
                >
                    {({ processing: trying, errors }) => (
                        <>
                            {change !== null &&
                                !change.running &&
                                (change.exit_code === 0 ? (
                                    <Alert>
                                        <CheckCircle2 />
                                        <AlertDescription>
                                            {t(
                                                'The panel is now on port :port.',
                                                {
                                                    port: change.panel_port,
                                                },
                                            )}
                                        </AlertDescription>
                                    </Alert>
                                ) : (
                                    <Alert variant="destructive">
                                        <ShieldAlert />
                                        <AlertDescription className="break-words">
                                            {t(
                                                'The panel was not moved to port :port: :error',
                                                {
                                                    port: change.panel_port,
                                                    error:
                                                        change.error ||
                                                        t(
                                                            'the process stopped before it finished.',
                                                        ),
                                                },
                                            )}
                                        </AlertDescription>
                                    </Alert>
                                ))}
                            <div className="grid gap-4 sm:grid-cols-[1fr_auto] sm:items-end">
                                <Field
                                    id="port"
                                    label={t('New port')}
                                    error={errors.port}
                                >
                                    <Input
                                        id="port"
                                        name="port"
                                        type="number"
                                        min={1024}
                                        max={65535}
                                        placeholder={t('e.g. 8443')}
                                        className="rounded-xl"
                                        required
                                    />
                                </Field>
                                <Button type="submit" disabled={trying}>
                                    {trying && <Spinner />}
                                    {t('Try this port')}
                                </Button>
                            </div>
                            <p className="text-sm text-muted-foreground">
                                {t(
                                    "Open that port first in your VPS provider's firewall or security group.",
                                )}
                            </p>
                        </>
                    )}
                </Form>
            )}
        </Panel>
    );
}

function TimezonePanel({
    current,
    timezones,
}: {
    current: string;
    timezones: string[];
}) {
    const [value, setValue] = useState(current || 'UTC');
    const ordered = [
        ...indonesianTimezones,
        ...timezones.filter((zone) => !indonesianTimezones.includes(zone)),
    ];

    return (
        <Panel
            title={t('Timezone')}
            description={t(
                "Used by cron job schedules and the server's logs. Websites have their own timezone in their PHP settings.",
            )}
        >
            <Form
                {...updateTimezone.form()}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <Field
                            id="timezone"
                            label={t('Server timezone')}
                            error={errors.timezone}
                        >
                            <input
                                type="hidden"
                                name="timezone"
                                value={value}
                            />
                            <Select value={value} onValueChange={setValue}>
                                <SelectTrigger
                                    id="timezone"
                                    aria-invalid={
                                        errors.timezone ? true : undefined
                                    }
                                    className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                                >
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent className="max-h-80 rounded-xl">
                                    {ordered.map((zone) => (
                                        <SelectItem key={zone} value={zone}>
                                            {zone}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </Field>
                        <div>
                            <Button
                                type="submit"
                                disabled={processing || value === current}
                            >
                                {processing ? <Spinner /> : <Clock />}
                                {t('Save timezone')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}

/**
 * The panel's default language: the sign-in pages, email, the API and
 * every account that has not picked a language use it. Saving reloads the
 * page, which may now be in the new language too.
 */
function LanguagePanel({ current }: { current: string }) {
    const { locales } = useLanguage();
    const [value, setValue] = useState(current);

    return (
        <Panel
            title={t('Default language')}
            description={t(
                'For the sign-in pages, email, the API, and every account that has not picked a language of its own.',
            )}
        >
            <Form
                {...updateLocale.form()}
                options={{ preserveScroll: true }}
                onSuccess={() => window.location.reload()}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <input type="hidden" name="locale" value={value} />
                        <Select value={value} onValueChange={setValue}>
                            <SelectTrigger
                                id="default-locale"
                                aria-label={t('Default language')}
                                aria-invalid={errors.locale ? true : undefined}
                                className="w-72 rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {locales.map((locale) => (
                                    <SelectItem
                                        key={locale.value}
                                        value={locale.value}
                                        lang={locale.value}
                                    >
                                        {locale.label}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <Button
                            type="submit"
                            disabled={processing || value === current}
                        >
                            {processing ? <Spinner /> : <Languages />}
                            {t('Save language')}
                        </Button>
                        {errors.locale && (
                            <p className="w-full text-xs text-destructive">
                                {errors.locale}
                            </p>
                        )}
                    </>
                )}
            </Form>
        </Panel>
    );
}

function UploadPanel({
    uploads,
}: {
    uploads: { limit: string; default: string; sizes: string[] };
}) {
    const [limit, setLimit] = useState(uploads.limit);
    const [fallback, setFallback] = useState(uploads.default);

    return (
        <Panel
            title={t('PHP upload limit')}
            description={t(
                "Websites that haven't chosen their own size use the default size. Saving changes reapplies every website.",
            )}
        >
            <Form
                {...phpUploads.form()}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <SizeField
                                id="limit"
                                label={t('Largest size allowed')}
                                value={limit}
                                sizes={uploads.sizes}
                                onChange={setLimit}
                                error={errors.limit}
                            />
                            <SizeField
                                id="default"
                                label={t('Default size')}
                                value={fallback}
                                sizes={uploads.sizes}
                                onChange={setFallback}
                                error={errors.default}
                            />
                        </div>
                        <div>
                            <Button
                                type="submit"
                                disabled={
                                    processing ||
                                    (limit === uploads.limit &&
                                        fallback === uploads.default)
                                }
                            >
                                {processing ? <Spinner /> : <Upload />}
                                {t('Save upload limit')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}

/**
 * How many recipients the mail of hosting accounts may reach per 24 hours,
 * per account and for all accounts together. Empty is no limit.
 */
/**
 * The Telegram bot that sends alerts to the chats accounts set up under
 * Settings > Notifikasi. Its token is kept encrypted and never shown again.
 */
function TelegramPanel({ bot }: { bot: string | null }) {
    return (
        <Panel
            title={t('Telegram bot for notifications')}
            description={t(
                'Create a bot with @BotFather (the /newbot command), then paste its token here. Each account chooses which notifications the bot sends to its Telegram chat, under Settings > Notifications.',
            )}
        >
            <div className="grid gap-4">
                {bot !== null && (
                    <div className="flex flex-wrap items-center gap-3">
                        <StatusBadge status="active" label={`@${bot}`} />
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() =>
                                router.delete(removeTelegram.url(), {
                                    preserveScroll: true,
                                })
                            }
                        >
                            {t('Remove bot')}
                        </Button>
                    </div>
                )}
                <Form
                    {...updateTelegram.form()}
                    options={{ preserveScroll: true }}
                    resetOnSuccess
                    className="flex flex-wrap items-start gap-3"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid min-w-72 flex-1 gap-1.5">
                                <Input
                                    name="token"
                                    type="password"
                                    autoComplete="off"
                                    required
                                    maxLength={100}
                                    placeholder={
                                        bot === null
                                            ? '123456789:AA…'
                                            : t('New token to replace the bot')
                                    }
                                    aria-label={t('Bot token')}
                                    aria-invalid={
                                        errors.token ? true : undefined
                                    }
                                />
                                <InputError message={errors.token} />
                            </div>
                            <Button type="submit" disabled={processing}>
                                {processing && <Spinner />}
                                {bot === null
                                    ? t('Set up bot')
                                    : t('Change bot')}
                            </Button>
                        </>
                    )}
                </Form>
            </div>
        </Panel>
    );
}

/**
 * Whether MariaDB answers from outside the server, for the hosts accounts
 * allow on their Databases page. Changing it restarts MariaDB.
 */
function UpdatePanel({
    info,
    change,
}: {
    info: UpdateInfo;
    change: UpdateState;
}) {
    const [open, setOpen] = useState(false);
    const [channel, setChannel] = useState<UpdateInfo['channel']>(info.channel);

    const channels: { value: UpdateInfo['channel']; label: string }[] = [
        { value: 'stable', label: t('Stable (official releases)') },
        { value: 'beta', label: t('Beta (includes pre-releases)') },
    ];

    const latest = info.channel === 'beta' ? info.beta : info.stable;

    // The agent keeps the result of the last update for good. It is only news
    // until something else is installed or a newer release is out: it never
    // takes the place of the button for the next update.
    const finished = change !== null && !change.running;
    const succeeded =
        finished &&
        change.exit_code === 0 &&
        change.version === info.installed &&
        info.available === null;
    const failed =
        finished &&
        change.exit_code !== null &&
        change.exit_code !== 0 &&
        change.version !== info.installed &&
        (info.available !== null || latest === null);

    return (
        <Panel
            title={t('Panel update')}
            description={t(
                "Update RAYXO right from here. The agent runs the new release's setup.sh in the background; the panel stops answering for a moment while its services restart. Updates are refused while a backup or task is running.",
            )}
        >
            <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
                <span>
                    {t('Installed version: :version', {
                        version: (
                            <span className="font-mono font-medium">
                                {info.installed || t('unknown')}
                            </span>
                        ),
                    })}
                </span>
                {latest && (
                    <span className="text-muted-foreground">
                        {t('Latest (:channel): :version', {
                            channel: info.channel,
                            version: (
                                <a
                                    className="font-mono underline"
                                    href={latest.notes_url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                >
                                    {t('v:version', {
                                        version: latest.version,
                                    })}
                                </a>
                            ),
                        })}
                    </span>
                )}
            </div>

            <Form
                {...setUpdateChannel.form()}
                options={{ preserveScroll: true }}
                className="mt-4 flex flex-wrap items-center gap-3"
            >
                {({ processing }) => (
                    <>
                        <Label htmlFor="update-channel" className="text-sm">
                            {t('Channel')}
                        </Label>
                        <input type="hidden" name="channel" value={channel} />
                        <Select
                            value={channel}
                            onValueChange={(value) =>
                                setChannel(value as UpdateInfo['channel'])
                            }
                        >
                            <SelectTrigger
                                id="update-channel"
                                className="w-64 rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {channels.map((option) => (
                                    <SelectItem
                                        key={option.value}
                                        value={option.value}
                                    >
                                        {option.label}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <Button
                            type="submit"
                            variant="secondary"
                            disabled={processing || channel === info.channel}
                        >
                            {t('Save channel')}
                        </Button>
                    </>
                )}
            </Form>

            <div className="mt-4 grid gap-4">
                {change?.running ? (
                    <Alert>
                        <Spinner />
                        <AlertDescription>
                            <p>
                                {t(
                                    'Updating to :version… The panel stops answering for a moment while its services restart; this page updates itself.',
                                    {
                                        version: (
                                            <span className="font-mono">
                                                {t('v:version', {
                                                    version: change.version,
                                                })}
                                            </span>
                                        ),
                                    },
                                )}
                            </p>
                        </AlertDescription>
                    </Alert>
                ) : succeeded ? (
                    <Alert>
                        <CheckCircle2 />
                        <AlertDescription>
                            <p>
                                {t('The panel has been updated to :version.', {
                                    version: (
                                        <span className="font-mono">
                                            {t('v:version', {
                                                version: change.version,
                                            })}
                                        </span>
                                    ),
                                })}
                            </p>
                        </AlertDescription>
                    </Alert>
                ) : failed ? (
                    <Alert variant="destructive">
                        <ShieldAlert />
                        <AlertDescription className="break-words">
                            <p>
                                {t('The update to :version failed: :error', {
                                    version: (
                                        <span className="font-mono">
                                            {t('v:version', {
                                                version: change.version,
                                            })}
                                        </span>
                                    ),
                                    error:
                                        change.error ||
                                        t(
                                            'the process stopped before it finished; see the log below.',
                                        ),
                                })}
                            </p>
                        </AlertDescription>
                    </Alert>
                ) : null}

                {!change?.running && (
                    <div className="flex flex-wrap items-center gap-4">
                        {info.available ? (
                            <>
                                <StatusBadge
                                    status="suspended"
                                    label={t('Update available: v:version', {
                                        version: info.available.version,
                                    })}
                                />
                                <Button onClick={() => setOpen(true)}>
                                    <ArrowUpCircle />
                                    {t('Update to v:version', {
                                        version: info.available.version,
                                    })}
                                </Button>
                            </>
                        ) : (
                            !succeeded && (
                                <p className="text-sm text-muted-foreground">
                                    {info.installed === ''
                                        ? t(
                                              "The installed version can't be read (the agent didn't answer).",
                                          )
                                        : latest === null
                                          ? t(
                                                "The releases can't be read: GitHub didn't answer.",
                                            )
                                          : t(
                                                'The panel is on the latest version of this channel.',
                                            )}
                                </p>
                            )
                        )}
                        <Form
                            {...checkUpdate.form()}
                            options={{ preserveScroll: true }}
                        >
                            {({ processing, errors }) => (
                                <div className="flex flex-wrap items-center gap-3">
                                    <Button
                                        type="submit"
                                        variant="secondary"
                                        disabled={processing}
                                    >
                                        {processing ? (
                                            <Spinner />
                                        ) : (
                                            <RefreshCw />
                                        )}
                                        {t('Check for updates')}
                                    </Button>
                                    <InputError message={errors.update} />
                                </div>
                            )}
                        </Form>
                    </div>
                )}
            </div>

            {change !== null && change.log.length > 0 && (
                <details className="mt-4 text-sm" open={change.running}>
                    <summary className="cursor-pointer text-muted-foreground">
                        {t('Process log')}
                    </summary>
                    <pre className="mt-2 max-h-72 overflow-auto rounded-xl bg-muted p-3 text-xs leading-relaxed whitespace-pre-wrap">
                        {change.log.join('\n')}
                    </pre>
                </details>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="rounded-2xl">
                    <Form
                        {...startUpdate.form()}
                        options={{ preserveScroll: true }}
                        onSuccess={() => setOpen(false)}
                        className="grid gap-5"
                    >
                        {({ processing }) => (
                            <>
                                <DialogHeader>
                                    <DialogTitle>
                                        {t('Panel update')}
                                    </DialogTitle>
                                    <DialogDescription>
                                        {t(
                                            "Update from :from to :to. The agent runs the new release's setup.sh; it takes a few minutes, and the panel stops answering while its services restart. Make sure no important backup is running.",
                                            {
                                                from: (
                                                    <span className="font-mono">
                                                        {info.installed || '?'}
                                                    </span>
                                                ),
                                                to: (
                                                    <span className="font-mono">
                                                        {t('v:version', {
                                                            version:
                                                                info.available
                                                                    ?.version,
                                                        })}
                                                    </span>
                                                ),
                                            },
                                        )}
                                    </DialogDescription>
                                </DialogHeader>
                                <DialogFooter className="gap-2">
                                    <DialogClose asChild>
                                        <Button
                                            type="button"
                                            variant="secondary"
                                        >
                                            {t('Cancel')}
                                        </Button>
                                    </DialogClose>
                                    <Button type="submit" disabled={processing}>
                                        {processing && <Spinner />}
                                        {t('Update now')}
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

function WafPanel({ waf }: { waf: Waf }) {
    const [mode, setMode] = useState<Waf['mode']>(waf.mode);

    const badge: Record<Waf['mode'], { status: string; label: string }> = {
        on: { status: 'active', label: t('Active') },
        detection: { status: 'suspended', label: t('Detection only') },
        off: { status: 'neutral', label: t('Off') },
    };

    const options: { value: Waf['mode']; label: string }[] = [
        { value: 'off', label: t('Off') },
        { value: 'detection', label: t("Detection only (log, don't block)") },
        { value: 'on', label: t('On (block)') },
    ];

    return (
        <Panel
            title={t('ModSecurity (WAF)')}
            description={t(
                "A web application firewall with the OWASP Core Rule Set, protecting sites from SQLi, XSS and common web attacks. This is the default mode for every website; each domain can override it in Web settings. Start with 'Detection only' to find false positives in the audit log before actually blocking.",
            )}
        >
            <Form
                {...updateWaf.form()}
                options={{ preserveScroll: true }}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <StatusBadge
                            status={badge[waf.mode].status}
                            label={badge[waf.mode].label}
                        />
                        <input type="hidden" name="mode" value={mode} />
                        <Select
                            value={mode}
                            onValueChange={(value) =>
                                setMode(value as Waf['mode'])
                            }
                        >
                            <SelectTrigger
                                id="waf-mode"
                                aria-invalid={errors.mode ? true : undefined}
                                className="w-72 rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {options.map((option) => (
                                    <SelectItem
                                        key={option.value}
                                        value={option.value}
                                    >
                                        {option.label}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <Button
                            type="submit"
                            disabled={processing || mode === waf.mode}
                        >
                            {processing ? <Spinner /> : <ShieldCheck />}
                            {t('Save mode')}
                        </Button>
                        {errors.mode && (
                            <p className="w-full text-xs text-destructive">
                                {errors.mode}
                            </p>
                        )}
                    </>
                )}
            </Form>
        </Panel>
    );
}

/**
 * The page at the host name of a DNS server, which its visitors see instead
 * of the panel's sign-in page.
 */
function InfoPagePanel({ page }: { page: InfoPage }) {
    return (
        <Panel
            title={t('Information page')}
            description={t(
                "Visitors who open this server's hostname see this page: whose server it is and whether DNS works, checked every minute. It does not say where the panel is.",
            )}
        >
            <Form
                // Shows the website as it was saved, with its https://.
                key={`${page.name} ${page.website}`}
                {...updateInfoPage.form()}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field
                                id="info-page-name"
                                label={t('Business name (optional)')}
                                error={errors.name}
                            >
                                <Input
                                    id="info-page-name"
                                    name="name"
                                    defaultValue={page.name}
                                    maxLength={80}
                                    autoComplete="organization"
                                    aria-invalid={
                                        errors.name ? true : undefined
                                    }
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="info-page-website"
                                label={t('Website (optional)')}
                                error={errors.website}
                            >
                                <Input
                                    id="info-page-website"
                                    name="website"
                                    defaultValue={page.website}
                                    maxLength={200}
                                    inputMode="url"
                                    placeholder="https://example.com"
                                    autoComplete="off"
                                    aria-invalid={
                                        errors.website ? true : undefined
                                    }
                                    className="rounded-xl"
                                />
                            </Field>
                        </div>
                        <div className="flex flex-wrap items-center gap-3">
                            <Button type="submit" disabled={processing}>
                                {processing ? <Spinner /> : <CheckCircle2 />}
                                {t('Save page')}
                            </Button>
                            <Button variant="outline" asChild>
                                <a
                                    href={page.url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                >
                                    <ExternalLink />
                                    {t('Open the page')}
                                </a>
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}

function CustomSmtpPanel({ customSmtp }: { customSmtp: CustomSmtp }) {
    const s = customSmtp;
    const [enabled, setEnabled] = useState(s.enabled);
    const isDnsServer = useIsDnsServer();
    const [encryption, setEncryption] = useState<CustomSmtp['encryption']>(
        s.encryption,
    );

    return (
        <Panel
            title={t('Custom SMTP (panel email)')}
            description={
                isDnsServer
                    ? t(
                          'This server has no mail server of its own. Set up an SMTP server so the panel can send alerts and password resets by email.',
                      )
                    : t(
                          "By default the panel sends its own email (notifications, password resets, tickets) through the mail server the installer set up. Turn on custom SMTP to use another SMTP server; when it is off or left empty, the server's built-in email is used.",
                      )
            }
        >
            <Form
                {...updateCustomSmtp.form()}
                options={{ preserveScroll: true }}
                transform={(data) => ({ ...data, enabled })}
                className="space-y-5"
            >
                {({ processing, errors }) => (
                    <>
                        <label className="flex flex-wrap items-center gap-3">
                            <Checkbox
                                checked={enabled}
                                onCheckedChange={(value) =>
                                    setEnabled(value === true)
                                }
                            />
                            <span className="text-sm font-medium">
                                {t('Turn on custom SMTP')}
                            </span>
                            <StatusBadge
                                status={s.enabled ? 'active' : 'neutral'}
                                label={s.enabled ? t('Active') : t('Off')}
                            />
                        </label>

                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field
                                id="smtp-host"
                                label={t('SMTP host')}
                                error={errors.host}
                            >
                                <Input
                                    id="smtp-host"
                                    name="host"
                                    defaultValue={s.host}
                                    placeholder="smtp.example.com"
                                    autoComplete="off"
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="smtp-port"
                                label={t('Port')}
                                error={errors.port}
                            >
                                <Input
                                    id="smtp-port"
                                    name="port"
                                    type="number"
                                    min={1}
                                    max={65535}
                                    defaultValue={s.port || 587}
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="smtp-encryption"
                                label={t('Security')}
                                error={errors.encryption}
                            >
                                <input
                                    type="hidden"
                                    name="encryption"
                                    value={encryption}
                                />
                                <Select
                                    value={encryption}
                                    onValueChange={(value) =>
                                        setEncryption(
                                            value as CustomSmtp['encryption'],
                                        )
                                    }
                                >
                                    <SelectTrigger
                                        id="smtp-encryption"
                                        className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                                    >
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className="rounded-xl">
                                        <SelectItem value="tls">
                                            {t('STARTTLS (usually port 587)')}
                                        </SelectItem>
                                        <SelectItem value="ssl">
                                            {t('SSL/TLS (usually port 465)')}
                                        </SelectItem>
                                        <SelectItem value="none">
                                            {t('No encryption')}
                                        </SelectItem>
                                    </SelectContent>
                                </Select>
                            </Field>
                            <Field
                                id="smtp-username"
                                label={t('Username')}
                                error={errors.username}
                            >
                                <Input
                                    id="smtp-username"
                                    name="username"
                                    defaultValue={s.username}
                                    autoComplete="off"
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="smtp-password"
                                label={t('SMTP password')}
                                error={errors.password}
                            >
                                <Input
                                    id="smtp-password"
                                    name="password"
                                    type="password"
                                    autoComplete="new-password"
                                    placeholder={
                                        s.password_set
                                            ? t(
                                                  'Saved — enter a new one to change it',
                                              )
                                            : ''
                                    }
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="smtp-from-address"
                                label={t('Sender email (from)')}
                                error={errors.from_address}
                            >
                                <Input
                                    id="smtp-from-address"
                                    name="from_address"
                                    type="email"
                                    defaultValue={s.from_address}
                                    placeholder="panel@example.com"
                                    autoComplete="off"
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="smtp-from-name"
                                label={t('Sender name')}
                                error={errors.from_name}
                            >
                                <Input
                                    id="smtp-from-name"
                                    name="from_name"
                                    defaultValue={s.from_name}
                                    placeholder={t('RAYXO Panel')}
                                    autoComplete="off"
                                    className="rounded-xl"
                                />
                            </Field>
                        </div>

                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <Mail />}
                            {t('Save SMTP')}
                        </Button>
                    </>
                )}
            </Form>

            <div className="mt-5 space-y-3 border-t pt-5">
                <p className="text-sm font-medium">{t('Send a test email')}</p>
                <p className="text-xs text-muted-foreground">
                    {t(
                        'Save the settings first, then send a test using the saved configuration.',
                    )}
                </p>
                <Form
                    {...testCustomSmtp.form()}
                    options={{ preserveScroll: true }}
                    className="flex flex-wrap items-end gap-3"
                >
                    {({ processing, errors }) => (
                        <>
                            <Field
                                id="smtp-test-email"
                                label={t('Send to')}
                                error={errors.email}
                            >
                                <Input
                                    id="smtp-test-email"
                                    name="email"
                                    type="email"
                                    placeholder="you@example.com"
                                    autoComplete="off"
                                    className="w-64 rounded-xl"
                                    required
                                />
                            </Field>
                            <Button
                                type="submit"
                                variant="outline"
                                disabled={processing}
                            >
                                {processing ? <Spinner /> : <Send />}
                                {t('Send test')}
                            </Button>
                        </>
                    )}
                </Form>
            </div>
        </Panel>
    );
}

function DatabaseRemotePanel({ enabled }: { enabled: boolean }) {
    return (
        <Panel
            title={t('Remote database access')}
            description={t(
                'Opens MariaDB on port 3306 to the hosts each account allows on its MariaDB databases page. Database users can still only connect from the hosts their account allows.',
            )}
        >
            <Form
                {...updateDatabaseRemoteAccess.form()}
                options={{ preserveScroll: true }}
                transform={() => ({ enabled: !enabled })}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <StatusBadge
                            status={enabled ? 'active' : 'neutral'}
                            label={
                                enabled
                                    ? t('Open to remote hosts')
                                    : t('Only from this server')
                            }
                        />
                        <Button
                            type="submit"
                            variant={enabled ? 'outline' : 'default'}
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {enabled
                                ? t('Close remote access')
                                : t('Open remote access')}
                        </Button>
                        <p className="w-full text-xs text-muted-foreground">
                            {t(
                                "MariaDB restarts, so websites lose their database for a few seconds. Port 3306 also has to be opened in the VPS provider's firewall.",
                            )}
                        </p>
                        <InputError message={errors.enabled} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

/**
 * Bandwidth is counted from the logs of websites, mail and FTP, per
 * calendar month. Accounts over their package's bandwidth can be
 * suspended until the next month.
 */
function BandwidthPanel({ suspendOverLimit }: { suspendOverLimit: boolean }) {
    const [enabled, setEnabled] = useState(suspendOverLimit);

    return (
        <Panel
            title={t('Bandwidth limit')}
            description={t(
                'Bandwidth is counted from the website, email and FTP logs every 15 minutes, per calendar month. The limit is set in the package.',
            )}
        >
            <Form
                {...updateBandwidth.form()}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <input
                            type="hidden"
                            name="suspend_over_limit"
                            value={enabled ? 1 : 0}
                        />
                        <div className="flex items-start gap-3">
                            <Checkbox
                                id="suspend_over_limit"
                                checked={enabled}
                                onCheckedChange={(checked) =>
                                    setEnabled(checked === true)
                                }
                                className="mt-0.5"
                            />
                            <div className="grid gap-1">
                                <Label htmlFor="suspend_over_limit">
                                    {t(
                                        "Automatically suspend accounts that go over their package's bandwidth limit",
                                    )}
                                </Label>
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'Accounts are unsuspended automatically when the month changes. Without this, usage over the limit is only shown.',
                                    )}
                                </p>
                            </div>
                        </div>
                        <InputError message={errors.suspend_over_limit} />
                        <div>
                            <Button type="submit" disabled={processing}>
                                {processing && <Spinner />}
                                {t('Save')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}

function MailLimitPanel({ limits }: { limits: MailLimits }) {
    const [account, setAccount] = useState(limits.account?.toString() ?? '');
    const [server, setServer] = useState(limits.server?.toString() ?? '');

    return (
        <Panel
            title={t('Email send limits')}
            description={t(
                'Counted per recipient over 24 hours, for email sent by hosting accounts (through SMTP login, webmail, or PHP mail() and cron). Email over the limit is deferred and retried later, not dropped. Leave empty for no limit. Default per account: :limit.',
                { limit: limits.default_account },
            )}
        >
            <Form
                {...updateMailLimits.form()}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field
                                id="account"
                                label={t('Per hosting account')}
                                error={errors.account}
                            >
                                <Input
                                    id="account"
                                    name="account"
                                    type="number"
                                    min={1}
                                    placeholder={t('Unlimited')}
                                    value={account}
                                    onChange={(event) =>
                                        setAccount(event.target.value)
                                    }
                                    className="rounded-xl"
                                />
                            </Field>
                            <Field
                                id="server"
                                label={t(
                                    'Whole server (all accounts combined)',
                                )}
                                error={errors.server}
                            >
                                <Input
                                    id="server"
                                    name="server"
                                    type="number"
                                    min={1}
                                    placeholder={t('Unlimited')}
                                    value={server}
                                    onChange={(event) =>
                                        setServer(event.target.value)
                                    }
                                    className="rounded-xl"
                                />
                            </Field>
                        </div>
                        <div>
                            <Button
                                type="submit"
                                disabled={
                                    processing ||
                                    (account ===
                                        (limits.account?.toString() ?? '') &&
                                        server ===
                                            (limits.server?.toString() ?? ''))
                                }
                            >
                                {processing ? <Spinner /> : <MailCheck />}
                                {t('Save send limits')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}

const securityRoleLabels = {
    admin: tk('Admin'),
    reseller: tk('Reseller'),
    user: tk('Hosting accounts'),
} as const;

/**
 * Require two-factor authentication for privileged roles, and set the shortest
 * password each role may use. The minimum can only make passwords stronger:
 * the server never lets it drop below the built-in default.
 */
function SecurityPolicyPanel({ policy }: { policy: SecurityPolicy }) {
    // A DNS server has only its administrator.
    const isDnsServer = useIsDnsServer();
    const { data, setData, put, processing, errors } = useForm({
        require_2fa: policy.require_2fa,
        password_min_length: { ...policy.password_min_length },
    });

    const fieldErrors = errors as Record<string, string>;

    const toggleRole = (role: 'admin' | 'reseller') =>
        setData(
            'require_2fa',
            data.require_2fa.includes(role)
                ? data.require_2fa.filter((value) => value !== role)
                : [...data.require_2fa, role],
        );

    const submit = (event: FormEvent) => {
        event.preventDefault();
        put(updateSecurityPolicy().url, { preserveScroll: true });
    };

    return (
        <Panel
            title={t('Security policy')}
            description={
                isDnsServer
                    ? t(
                          'Require two-factor authentication, and set the minimum password length. The minimum can only make passwords stronger; the server never lowers it below the default.',
                      )
                    : t(
                          'Require two-factor authentication for admins and resellers, and set the minimum password length per role. The minimum can only make passwords stronger; the server never lowers it below the default.',
                      )
            }
        >
            <form onSubmit={submit} className="grid gap-6">
                <fieldset className="grid gap-3">
                    <legend className="mb-1 text-sm font-medium">
                        {t('Require two-factor authentication (2FA)')}
                    </legend>
                    {(isDnsServer
                        ? (['admin'] as const)
                        : (['admin', 'reseller'] as const)
                    ).map((role) => (
                        <label
                            key={role}
                            className="flex items-center gap-3 text-sm"
                        >
                            <Checkbox
                                checked={data.require_2fa.includes(role)}
                                onCheckedChange={() => toggleRole(role)}
                            />
                            {t(securityRoleLabels[role])}
                        </label>
                    ))}
                    <InputError message={errors.require_2fa} />
                </fieldset>

                <div className="grid gap-4 sm:grid-cols-3">
                    {(isDnsServer
                        ? (['admin'] as const)
                        : (['admin', 'reseller', 'user'] as const)
                    ).map((role) => (
                        <Field
                            key={role}
                            id={`min-${role}`}
                            label={t('Minimum length — :role', {
                                role: t(securityRoleLabels[role]),
                            })}
                            error={fieldErrors[`password_min_length.${role}`]}
                        >
                            <Input
                                id={`min-${role}`}
                                type="number"
                                min={policy.default_min}
                                max={policy.max_min}
                                value={data.password_min_length[role]}
                                onChange={(event) =>
                                    setData('password_min_length', {
                                        ...data.password_min_length,
                                        [role]: Number(event.target.value),
                                    })
                                }
                                className="rounded-xl"
                            />
                        </Field>
                    ))}
                </div>

                <div>
                    <Button type="submit" disabled={processing}>
                        {processing ? <Spinner /> : <ShieldCheck />}
                        {t('Save security policy')}
                    </Button>
                </div>
            </form>
        </Panel>
    );
}

/**
 * The nameservers every DNS zone of this server names. They must resolve
 * to this server, or to the DNS servers of its cluster, which the admin
 * sets up at the registrar.
 */
function NameserverPanel({
    current,
    checked,
    publicIp,
    dnsServers,
}: {
    current: string[];
    checked: CheckedNameserver[] | null | undefined;
    publicIp: string | null;
    /** The DNS servers of the cluster; none without one. */
    dnsServers: string[];
}) {
    const [ns1, setNs1] = useState(current[0] ?? '');
    const [ns2, setNs2] = useState(current[1] ?? '');
    const isUnchanged =
        ns1 === (current[0] ?? '') && ns2 === (current[1] ?? '');

    return (
        <Panel
            title={t('Nameservers')}
            description={t(
                "Listed in every DNS zone on this server. Point your customers' domain nameservers to these names; saving changes rewrites every zone.",
            )}
        >
            <Form
                {...updateNameservers.form()}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field
                                id="ns1"
                                label={t('Nameserver 1')}
                                error={errors.ns1}
                            >
                                <Input
                                    id="ns1"
                                    name="ns1"
                                    value={ns1}
                                    onChange={(event) =>
                                        setNs1(event.target.value)
                                    }
                                    required
                                    autoComplete="off"
                                    spellCheck={false}
                                    className="font-mono"
                                    aria-invalid={errors.ns1 ? true : undefined}
                                />
                            </Field>
                            <Field
                                id="ns2"
                                label={t('Nameserver 2')}
                                error={errors.ns2}
                            >
                                <Input
                                    id="ns2"
                                    name="ns2"
                                    value={ns2}
                                    onChange={(event) =>
                                        setNs2(event.target.value)
                                    }
                                    autoComplete="off"
                                    spellCheck={false}
                                    placeholder={t('Optional')}
                                    className="font-mono"
                                    aria-invalid={errors.ns2 ? true : undefined}
                                />
                            </Field>
                        </div>
                        {dnsServers.length > 0 ? (
                            <p className="text-sm text-muted-foreground">
                                {t(
                                    'This server shares its zones with the DNS servers :names. Use these names here, or names of your own that point to their addresses, so the domains stay reachable when this server is down.',
                                    { names: dnsServers.join(', ') },
                                )}
                            </p>
                        ) : (
                            <p className="text-sm text-muted-foreground">
                                {publicIp !== null
                                    ? t(
                                          'Create an A record pointing to :ip for each nameserver.',
                                          {
                                              ip: (
                                                  <span className="font-mono">
                                                      {publicIp}
                                                  </span>
                                              ),
                                          },
                                      )
                                    : t(
                                          'Create an A record for each nameserver.',
                                      )}{' '}
                                {t(
                                    "If a nameserver uses a domain whose zone is also on this server, also register it as a glue record at that domain's registrar.",
                                )}
                            </p>
                        )}
                        <div>
                            <Button
                                type="submit"
                                disabled={processing || isUnchanged}
                            >
                                {processing ? <Spinner /> : <Network />}
                                {t('Save nameservers')}
                            </Button>
                        </div>
                        <SaveNameserversAnyway
                            message={errors.save_anyway}
                            processing={processing}
                        />
                        <NameserverCheck
                            checked={checked}
                            prop="nameserver_check"
                        />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
    return (
        <div className="grid gap-1">
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="font-medium">{children}</dd>
        </div>
    );
}
