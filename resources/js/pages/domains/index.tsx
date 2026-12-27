import { Form, Head, Link, router, usePoll } from '@inertiajs/react';
import {
    ChevronDown,
    CornerDownRight,
    ExternalLink,
    FileKey,
    FileSignature,
    FolderOpen,
    Globe,
    Info,
    Lock,
    LockOpen,
    MoreHorizontal,
    RotateCw,
    ScrollText,
    ShieldAlert,
    SlidersHorizontal,
    Trash2,
    Waypoints,
    X,
} from 'lucide-react';
import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import { AddWebsitePanel } from '@/components/add-website-panel';
import type { CertificateDomain } from '@/components/certificate-generator';
import {
    CertificateRequestForm,
    SelfSignedCertificateForm,
} from '@/components/certificate-generator';
import InputError from '@/components/input-error';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/page-header';
import type { PhpSettingOptions } from '@/components/php-settings-form';
import { PhpSettingsForm } from '@/components/php-settings-form';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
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
import {
    DropdownMenu,
    DropdownMenuCheckboxItem,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuRadioGroup,
    DropdownMenuRadioItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Spinner } from '@/components/ui/spinner';
import {
    Tooltip,
    TooltipContent,
    TooltipTrigger,
} from '@/components/ui/tooltip';
import { formatDate, formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { destroy } from '@/routes/domains';
import { store as storeCertificate } from '@/routes/domains/certificate';
import { update as updateForceHttps } from '@/routes/domains/force-https';
import { update as updateDocumentRoot } from '@/routes/domains/document-root';
import { update as updatePhpEnabled } from '@/routes/domains/php-enabled';
import { show as showLogs } from '@/routes/domains/logs';
import { show as showNginxRules } from '@/routes/domains/nginx';
import { show as showWebSettings } from '@/routes/domains/web';
import { update as updateWww } from '@/routes/domains/www';
import { update as updatePhpVersion } from '@/routes/domains/php';
import { destroy as destroySsl, store as storeSsl } from '@/routes/domains/ssl';
import type { AccountLimits } from '@/types';

type DomainStatus = 'pending' | 'active' | 'failed' | 'deleting';

type SslStatus = 'pending' | 'active' | 'failed' | 'removing' | 'replacing';

type WebsiteType = 'domain' | 'subdomain' | 'pointer';

type DomainRow = {
    id: number;
    name: string;
    display_name: string;
    type: WebsiteType;
    pointer_mode: 'alias' | 'redirect' | null;
    parent_id: number | null;
    parent_display_name: string | null;
    children_count: number;
    /** What deleting it takes along, counted over it and its subdomains and pointers. */
    deleted_with: {
        dns_zone: boolean;
        dnssec: string[];
        mailboxes: number;
        forwarders: number;
        ftp_accounts: number;
        apps: number;
        workers: number;
        site_entries: number;
        routes: string[];
    };
    php_version: string;
    php_settings: Record<string, string>;
    php_settings_changed: boolean;
    is_primary: boolean;
    status: DomainStatus;
    ssl_status: SslStatus | null;
    ssl_source: 'letsencrypt' | 'custom' | 'parent' | null;
    /** Whether its Let's Encrypt certificate also covers *.<name>. */
    ssl_wildcard: boolean;
    /** For a subdomain: whether its domain has a wildcard certificate it can use. */
    parent_has_wildcard: boolean;
    ssl_issuer: string | null;
    ssl_trusted: boolean | null;
    ssl_expires_at: string | null;
    ssl_error: string | null;
    certificate_request: CertificateDomain['certificate_request'];
    force_https: boolean;
    www_mode: WwwMode;
    /** Whether the website runs PHP; a pointer shows its domain's. */
    php_enabled: boolean;
    /** The folder it is served from, relative to the home; null for a pointer. */
    document_root: string | null;
    document_root_custom: boolean;
    created_at: string | null;
};

/** Which of a website's two names its visitors end up on. */
type WwwMode = 'both' | 'www' | 'bare';

type DomainAction = {
    type:
        | 'request-ssl'
        | 'custom-certificate'
        | 'certificate-request'
        | 'self-signed'
        | 'php-settings'
        | 'document-root'
        | 'remove-ssl'
        | 'delete';
    domain: DomainRow;
};

type Props = {
    domains: DomainRow[];
    php_versions: string[];
    default_php_version: string;
    php_setting_options: PhpSettingOptions;
    limits: AccountLimits;
    public_ip: string | null;
};

const deleteLabels: Record<WebsiteType, TranslationKey> = {
    domain: tk('Delete domain'),
    subdomain: tk('Delete subdomain'),
    pointer: tk('Delete pointer'),
};

const busyStatuses: DomainStatus[] = ['pending', 'deleting'];

const busySslStatuses: SslStatus[] = ['pending', 'removing', 'replacing'];

const deletableStatuses: DomainStatus[] = ['active', 'failed'];

function isSslBusy(domain: DomainRow): boolean {
    return (
        domain.ssl_status !== null &&
        busySslStatuses.includes(domain.ssl_status)
    );
}

/** Show the first error of a request made without a form, as a toast. */
function toastFirstError(errors: Record<string, string>) {
    const message = Object.values(errors)[0];

    if (message) {
        toast.error(message);
    }
}

export default function DomainsIndex({
    domains,
    php_versions,
    default_php_version,
    php_setting_options,
    limits,
    public_ip,
}: Props) {
    const [action, setAction] = useState<DomainAction | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const parents = domains.filter(
        (domain) => domain.type === 'domain' && domain.status !== 'deleting',
    );

    // Refresh the list while the agent is still setting up or removing
    // domains or their certificates.
    const hasBusyDomains = domains.some(
        (domain) => busyStatuses.includes(domain.status) || isSslBusy(domain),
    );
    const { start, stop } = usePoll(
        3000,
        { only: ['domains', 'limits'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (hasBusyDomains) {
            start();
        } else {
            stop();
        }
    }, [hasBusyDomains, start, stop]);

    const openDialog = (type: DomainAction['type'], domain: DomainRow) => {
        setAction({ type, domain });
        setDialogOpen(true);
    };

    const togglePhp = (domain: DomainRow) => {
        router.put(
            updatePhpEnabled.url(domain.id),
            { php_enabled: !domain.php_enabled },
            { preserveScroll: true, onError: toastFirstError },
        );
    };

    const changeWww = (domain: DomainRow, mode: WwwMode) => {
        if (mode === domain.www_mode) {
            return;
        }

        router.put(
            updateWww.url(domain.id),
            { www_mode: mode },
            { preserveScroll: true, onError: toastFirstError },
        );
    };

    const toggleForceHttps = (domain: DomainRow) => {
        router.put(
            updateForceHttps.url(domain.id),
            { force_https: !domain.force_https },
            { preserveScroll: true, onError: toastFirstError },
        );
    };

    const changePhpVersion = (domain: DomainRow, version: string) => {
        if (version === domain.php_version) {
            return;
        }

        router.put(
            updatePhpVersion.url(domain.id),
            { php_version: version },
            { preserveScroll: true, onError: toastFirstError },
        );
    };

    const cancelSsl = (domain: DomainRow) => {
        router.delete(destroySsl.url(domain.id), {
            preserveScroll: true,
            onError: toastFirstError,
        });
    };

    return (
        <>
            <Head title={t('Domain names')} />

            <PageHeader
                title={t('Domain names')}
                description={t(
                    'The websites in your account: domains, subdomains and pointers. Each one opens with www, without it, or both, as you choose.',
                )}
            />

            <AddWebsitePanel parents={parents} limits={limits} />

            <Panel
                title={t('Website list')}
                description={tc(
                    ':count website|:count websites',
                    domains.length,
                )}
                flush
            >
                {domains.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Globe className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {t(
                                'No domains yet. Add your first domain above to start building a website.',
                            )}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Domain')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th className={tableStyles.th}>SSL</th>
                                    <th className={tableStyles.th}>PHP</th>
                                    <th className={tableStyles.th}>
                                        {t('Added')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {domains.map((domain) => (
                                    <tr
                                        key={domain.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <DomainName domain={domain} />
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={domain.status}
                                            />
                                        </td>
                                        <td className={tableStyles.td}>
                                            <SslCell
                                                domain={domain}
                                                sslAllowed={limits.ssl}
                                                onRequest={() =>
                                                    openDialog(
                                                        'request-ssl',
                                                        domain,
                                                    )
                                                }
                                            />
                                        </td>
                                        <td className={tableStyles.td}>
                                            <PhpVersionCell
                                                domain={domain}
                                                versions={php_versions}
                                                defaultVersion={
                                                    default_php_version
                                                }
                                                onChange={changePhpVersion}
                                                onTogglePhp={togglePhp}
                                                onSettings={() =>
                                                    openDialog(
                                                        'php-settings',
                                                        domain,
                                                    )
                                                }
                                            />
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                                        >
                                            {domain.created_at
                                                ? formatDateTime(
                                                      domain.created_at,
                                                  )
                                                : '—'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <RowActions
                                                domain={domain}
                                                sslAllowed={limits.ssl}
                                                onAction={openDialog}
                                                onToggleForceHttps={
                                                    toggleForceHttps
                                                }
                                                onChangeWww={changeWww}
                                                onCancelSsl={cancelSsl}
                                            />
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {action?.type === 'request-ssl' && (
                        <RequestSslForm
                            key={`request-ssl-${action.domain.id}`}
                            domain={action.domain}
                            publicIp={public_ip}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'certificate-request' && (
                        <CertificateRequestForm
                            key={`certificate-request-${action.domain.id}`}
                            domain={
                                domains.find(
                                    (domain) => domain.id === action.domain.id,
                                ) ?? action.domain
                            }
                            onClose={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'self-signed' && (
                        <SelfSignedCertificateForm
                            key={`self-signed-${action.domain.id}`}
                            domain={action.domain}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'custom-certificate' && (
                        <CustomCertificateForm
                            key={`custom-certificate-${action.domain.id}`}
                            domain={action.domain}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'php-settings' && (
                        <PhpSettingsForm
                            key={`php-settings-${action.domain.id}`}
                            domain={action.domain}
                            settings={action.domain.php_settings}
                            options={php_setting_options}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'document-root' && (
                        <DocumentRootForm
                            key={`document-root-${action.domain.id}`}
                            domain={action.domain}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'remove-ssl' && (
                        <RemoveSslForm
                            key={`remove-ssl-${action.domain.id}`}
                            domain={action.domain}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <DeleteDomainForm
                            key={`delete-${action.domain.id}`}
                            domain={action.domain}
                            onSuccess={() => setDialogOpen(false)}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function DomainName({ domain }: { domain: DomainRow }) {
    const scheme = domain.ssl_status === 'active' ? 'https' : 'http';
    const isChild = domain.parent_id !== null;

    return (
        <div className={`flex items-center gap-3 ${isChild ? 'pl-6' : ''}`}>
            {isChild ? (
                <CornerDownRight className="size-4 shrink-0 text-muted-foreground" />
            ) : (
                <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent text-accent-foreground">
                    <Globe className="size-4" />
                </span>
            )}
            <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                    {domain.status === 'active' ? (
                        <a
                            href={`${scheme}://${domain.name}`}
                            target="_blank"
                            rel="noreferrer"
                            className="inline-flex items-center gap-1 font-semibold underline-offset-4 hover:text-primary hover:underline"
                        >
                            {domain.display_name}
                            <ExternalLink className="size-3.5 text-muted-foreground" />
                        </a>
                    ) : (
                        <span className="font-semibold">
                            {domain.display_name}
                        </span>
                    )}
                    {domain.is_primary && (
                        <span className="rounded-full bg-secondary px-2 py-0.5 text-[11px] font-semibold text-secondary-foreground">
                            {t('Main')}
                        </span>
                    )}
                    {domain.type !== 'domain' && (
                        <span className="rounded-full bg-muted px-2 py-0.5 text-[11px] font-semibold text-muted-foreground">
                            {domain.type === 'subdomain'
                                ? t('Subdomain')
                                : t('Pointer')}
                        </span>
                    )}
                </div>
                {domain.display_name !== domain.name && (
                    <code className="mt-0.5 block font-mono text-xs text-muted-foreground">
                        {domain.name}
                    </code>
                )}
                {domain.type === 'pointer' && (
                    <span className="mt-0.5 block text-xs text-muted-foreground">
                        {domain.pointer_mode === 'redirect'
                            ? t('Redirects to :domain', {
                                  domain: domain.parent_display_name,
                              })
                            : t('Shows the website of :domain', {
                                  domain: domain.parent_display_name,
                              })}
                    </span>
                )}
            </div>
        </div>
    );
}

/**
 * The PHP version of one website, which a domain or subdomain can switch to
 * any installed version. A pointer runs on its domain's version; one that
 * redirects runs no PHP at all.
 */
function PhpVersionCell({
    domain,
    versions,
    defaultVersion,
    onChange,
    onTogglePhp,
    onSettings,
}: {
    domain: DomainRow;
    versions: string[];
    defaultVersion: string;
    onChange: (domain: DomainRow, version: string) => void;
    onTogglePhp: (domain: DomainRow) => void;
    onSettings: () => void;
}) {
    if (domain.pointer_mode === 'redirect') {
        return <span className="font-medium text-muted-foreground">—</span>;
    }

    const canChange =
        domain.type !== 'pointer' &&
        (domain.status === 'active' || domain.status === 'failed') &&
        !isSslBusy(domain);

    if (!canChange) {
        return (
            <span className="font-medium">
                {domain.php_enabled ? domain.php_version : t('PHP off')}
            </span>
        );
    }

    if (!domain.php_enabled) {
        return (
            <DropdownMenu>
                <DropdownMenuTrigger asChild>
                    <Button
                        variant="outline"
                        size="sm"
                        className="gap-1 rounded-lg font-semibold text-muted-foreground"
                        aria-label={t('PHP for :domain: off', {
                            domain: domain.display_name,
                        })}
                    >
                        {t('PHP off')}
                        <ChevronDown className="size-3.5" />
                    </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent
                    align="start"
                    className="min-w-44 rounded-xl"
                >
                    <DropdownMenuCheckboxItem
                        checked={false}
                        onCheckedChange={() => onTogglePhp(domain)}
                    >
                        {t('PHP on')}
                    </DropdownMenuCheckboxItem>
                </DropdownMenuContent>
            </DropdownMenu>
        );
    }

    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button
                    variant="outline"
                    size="sm"
                    className="gap-1 rounded-lg font-semibold"
                    aria-label={
                        domain.php_settings_changed
                            ? t(
                                  'PHP for :domain: version :version, custom settings',
                                  {
                                      domain: domain.display_name,
                                      version: domain.php_version,
                                  },
                              )
                            : t('PHP for :domain: version :version', {
                                  domain: domain.display_name,
                                  version: domain.php_version,
                              })
                    }
                >
                    {domain.php_version}
                    {domain.php_settings_changed && (
                        <SlidersHorizontal className="size-3.5 text-primary" />
                    )}
                    <ChevronDown className="size-3.5 text-muted-foreground" />
                </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="min-w-44 rounded-xl">
                <DropdownMenuLabel className="text-xs font-semibold text-muted-foreground">
                    {t('PHP version')}
                </DropdownMenuLabel>
                <DropdownMenuRadioGroup
                    value={domain.php_version}
                    onValueChange={(version) => onChange(domain, version)}
                >
                    {versions.map((version) => (
                        <DropdownMenuRadioItem key={version} value={version}>
                            PHP {version}
                            {version === defaultVersion && (
                                <span className="ml-auto text-xs text-muted-foreground">
                                    {t('default')}
                                </span>
                            )}
                        </DropdownMenuRadioItem>
                    ))}
                </DropdownMenuRadioGroup>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={onSettings}>
                    <SlidersHorizontal /> {t('PHP settings…')}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuCheckboxItem
                    checked
                    onCheckedChange={() => onTogglePhp(domain)}
                >
                    {t('PHP on')}
                </DropdownMenuCheckboxItem>
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

/**
 * The certificate of one domain, with a shortcut to (re)request it when
 * the account's package includes SSL.
 */
function SslCell({
    domain,
    sslAllowed,
    onRequest,
}: {
    domain: DomainRow;
    sslAllowed: boolean;
    onRequest: () => void;
}) {
    const canRequest = domain.status === 'active' && sslAllowed;

    switch (domain.ssl_status) {
        case 'active':
        case 'replacing':
            return <ActiveCertificate domain={domain} />;
        case 'pending':
            return <StatusBadge status="pending" label={t('Processing')} />;
        case 'removing':
            return <StatusBadge status="removing" />;
        case 'failed':
            return (
                <div className="flex max-w-xs min-w-48 flex-col items-start gap-1.5">
                    <StatusBadge status="failed" />
                    {domain.ssl_error && (
                        <p className="text-xs break-words whitespace-pre-line text-muted-foreground">
                            {domain.ssl_error}
                        </p>
                    )}
                    {canRequest && (
                        <Button variant="outline" size="sm" onClick={onRequest}>
                            <RotateCw /> {t('Try again')}
                        </Button>
                    )}
                </div>
            );
        default:
            return (
                <div className="flex flex-col items-start gap-1.5">
                    <span className="text-sm text-muted-foreground">
                        {t('None yet')}
                    </span>
                    {canRequest && (
                        <Button variant="outline" size="sm" onClick={onRequest}>
                            <Lock /> {t('Install SSL')}
                        </Button>
                    )}
                    {!sslAllowed && <SslNotIncluded />}
                </div>
            );
    }
}

/** Why "Pasang SSL" is missing: the package does not include SSL. */
function SslNotIncluded() {
    return (
        <Tooltip>
            <TooltipTrigger asChild>
                <span
                    tabIndex={0}
                    className="inline-flex cursor-help items-center gap-1 text-xs whitespace-nowrap text-muted-foreground"
                >
                    <Info className="size-3.5" />
                    {t('Not in your package')}
                </span>
            </TooltipTrigger>
            <TooltipContent>
                {t(
                    'SSL is not included in your package. Ask your hosting provider for a package with SSL.',
                )}
            </TooltipContent>
        </Tooltip>
    );
}

/** The "⋯" menu of one domain row, with the actions its state allows. */
function RowActions({
    domain,
    sslAllowed,
    onAction,
    onToggleForceHttps,
    onChangeWww,
    onCancelSsl,
}: {
    domain: DomainRow;
    sslAllowed: boolean;
    onAction: (type: DomainAction['type'], domain: DomainRow) => void;
    onToggleForceHttps: (domain: DomainRow) => void;
    onChangeWww: (domain: DomainRow, mode: WwwMode) => void;
    onCancelSsl: (domain: DomainRow) => void;
}) {
    const isActive = domain.status === 'active';
    // A redirecting pointer sends everyone to its domain anyway.
    const canChooseWww = isActive && domain.pointer_mode !== 'redirect';
    const canChooseFolder =
        domain.type !== 'pointer' && (isActive || domain.status === 'failed');
    const canRequestSsl = isActive && sslAllowed && domain.ssl_status === null;
    const canRetrySsl =
        isActive && sslAllowed && domain.ssl_status === 'failed';
    const canCancelSsl = domain.ssl_status === 'failed';
    const hasActiveSsl = isActive && domain.ssl_status === 'active';
    const canInstallCertificate =
        isActive &&
        sslAllowed &&
        (domain.ssl_status === null ||
            domain.ssl_status === 'failed' ||
            domain.ssl_status === 'active');
    const hasSslActions =
        canRequestSsl ||
        canRetrySsl ||
        canCancelSsl ||
        hasActiveSsl ||
        canInstallCertificate;
    const canDelete =
        deletableStatuses.includes(domain.status) && !isSslBusy(domain);
    // A pointer shows its domain's web settings.
    const canEditWeb =
        domain.type !== 'pointer' && (isActive || domain.status === 'failed');

    if (
        !hasSslActions &&
        !canChooseWww &&
        !canChooseFolder &&
        !canEditWeb &&
        !canDelete
    ) {
        return null;
    }

    return (
        <div className="flex justify-end">
            <DropdownMenu>
                <DropdownMenuTrigger asChild>
                    <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t('Actions for :name', {
                            name: domain.display_name,
                        })}
                    >
                        <MoreHorizontal className="size-5" />
                    </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent
                    align="end"
                    className="min-w-48 rounded-xl"
                >
                    {hasSslActions && (
                        <DropdownMenuLabel className="text-xs font-semibold text-muted-foreground">
                            SSL
                        </DropdownMenuLabel>
                    )}
                    {canRequestSsl && (
                        <DropdownMenuItem
                            onSelect={() => onAction('request-ssl', domain)}
                        >
                            <Lock /> {t('Install SSL')}
                        </DropdownMenuItem>
                    )}
                    {canRetrySsl && (
                        <DropdownMenuItem
                            onSelect={() => onAction('request-ssl', domain)}
                        >
                            <RotateCw /> {t('Try again')}
                        </DropdownMenuItem>
                    )}
                    {canInstallCertificate && (
                        <DropdownMenuItem
                            onSelect={() =>
                                onAction('custom-certificate', domain)
                            }
                        >
                            <FileKey />
                            {domain.ssl_source === 'custom'
                                ? t('Replace certificate')
                                : t('Install your own certificate')}
                        </DropdownMenuItem>
                    )}
                    {canInstallCertificate && (
                        <DropdownMenuItem
                            onSelect={() =>
                                onAction('certificate-request', domain)
                            }
                        >
                            <FileSignature />
                            {domain.certificate_request
                                ? t('View CSR…')
                                : t('Create CSR…')}
                        </DropdownMenuItem>
                    )}
                    {canInstallCertificate && (
                        <DropdownMenuItem
                            onSelect={() => onAction('self-signed', domain)}
                        >
                            <ShieldAlert /> {t('Self-signed…')}
                        </DropdownMenuItem>
                    )}
                    {hasActiveSsl && (
                        <DropdownMenuCheckboxItem
                            checked={domain.force_https}
                            onCheckedChange={() => onToggleForceHttps(domain)}
                        >
                            {t('Force HTTPS')}
                        </DropdownMenuCheckboxItem>
                    )}
                    {hasActiveSsl && (
                        <DropdownMenuItem
                            onSelect={() => onAction('remove-ssl', domain)}
                        >
                            <LockOpen /> {t('Remove SSL')}
                        </DropdownMenuItem>
                    )}
                    {canCancelSsl && (
                        <DropdownMenuItem onSelect={() => onCancelSsl(domain)}>
                            <X /> {t('Cancel SSL request')}
                        </DropdownMenuItem>
                    )}
                    {(canChooseFolder || canEditWeb) && hasSslActions && (
                        <DropdownMenuSeparator />
                    )}
                    {canChooseFolder && (
                        <DropdownMenuItem
                            onSelect={() => onAction('document-root', domain)}
                        >
                            <FolderOpen /> {t('Website folder…')}
                        </DropdownMenuItem>
                    )}
                    {canEditWeb && (
                        <DropdownMenuItem asChild>
                            <Link href={showWebSettings(domain.id)}>
                                <SlidersHorizontal /> {t('Web settings…')}
                            </Link>
                        </DropdownMenuItem>
                    )}
                    {canEditWeb && (
                        <DropdownMenuItem asChild>
                            <Link href={showNginxRules(domain.id)}>
                                <Waypoints /> {t('Nginx rules…')}
                            </Link>
                        </DropdownMenuItem>
                    )}
                    {canEditWeb && (
                        <DropdownMenuItem asChild>
                            <Link href={showLogs(domain.id)}>
                                <ScrollText /> {t('Logs & statistics…')}
                            </Link>
                        </DropdownMenuItem>
                    )}
                    {canChooseWww && (
                        <>
                            {(hasSslActions ||
                                canChooseFolder ||
                                canEditWeb) && <DropdownMenuSeparator />}
                            <DropdownMenuLabel className="text-xs font-semibold text-muted-foreground">
                                {t('www address')}
                            </DropdownMenuLabel>
                            <DropdownMenuRadioGroup
                                value={domain.www_mode}
                                onValueChange={(mode) =>
                                    onChangeWww(domain, mode as WwwMode)
                                }
                            >
                                <DropdownMenuRadioItem value="both">
                                    {t('With & without www')}
                                </DropdownMenuRadioItem>
                                <DropdownMenuRadioItem value="www">
                                    {t('Always www.:domain', {
                                        domain: domain.display_name,
                                    })}
                                </DropdownMenuRadioItem>
                                <DropdownMenuRadioItem value="bare">
                                    {t('Always without www')}
                                </DropdownMenuRadioItem>
                            </DropdownMenuRadioGroup>
                        </>
                    )}
                    {(hasSslActions ||
                        canChooseWww ||
                        canChooseFolder ||
                        canEditWeb) &&
                        canDelete && <DropdownMenuSeparator />}
                    {canDelete && (
                        <DropdownMenuItem
                            variant="destructive"
                            onSelect={() => onAction('delete', domain)}
                        >
                            <Trash2 /> {t(deleteLabels[domain.type])}
                        </DropdownMenuItem>
                    )}
                </DropdownMenuContent>
            </DropdownMenu>
        </div>
    );
}

function Step({ number, children }: { number: number; children: ReactNode }) {
    return (
        <li className="flex gap-3">
            <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-bold text-primary">
                {number}
            </span>
            <span className="text-muted-foreground">{children}</span>
        </li>
    );
}

function Code({ children }: { children: ReactNode }) {
    return (
        <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-foreground select-all">
            {children}
        </code>
    );
}

function RequestSslForm({
    domain,
    publicIp,
    onSuccess,
}: {
    domain: DomainRow;
    publicIp: string | null;
    onSuccess: () => void;
}) {
    const [wildcard, setWildcard] = useState(false);

    if (domain.parent_has_wildcard) {
        return (
            <Form
                {...storeSsl.form(domain.id)}
                options={{ preserveScroll: true }}
                onSuccess={onSuccess}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <DialogHeader>
                            <DialogTitle>
                                {t('Install SSL for :domain?', {
                                    domain: domain.display_name,
                                })}
                            </DialogTitle>
                            <DialogDescription>
                                {t(
                                    ':parent has a wildcard certificate (*.:parent). This subdomain uses it right away, without waiting for a new certificate, and is renewed along with it. www.:domain is not covered by the wildcard.',
                                    {
                                        parent: domain.parent_display_name,
                                        domain: domain.display_name,
                                    },
                                )}
                            </DialogDescription>
                        </DialogHeader>

                        <InputError message={errors.domain} />

                        <DialogFooter className="gap-2">
                            <DialogClose asChild>
                                <Button type="button" variant="secondary">
                                    {t('Cancel')}
                                </Button>
                            </DialogClose>
                            <Button type="submit" disabled={processing}>
                                {processing ? <Spinner /> : <Lock />}
                                {t('Use the wildcard certificate')}
                            </Button>
                        </DialogFooter>
                    </>
                )}
            </Form>
        );
    }

    return (
        <Form
            {...storeSsl.form(domain.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Install SSL for :domain?', {
                                domain: domain.display_name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                "A free certificate from Let's Encrypt, installed for this domain and its www, then renewed automatically.",
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    {domain.type === 'domain' && (
                        <label className="flex items-start gap-3 rounded-xl border px-4 py-3 text-sm">
                            <input
                                type="checkbox"
                                name="wildcard"
                                value="1"
                                checked={wildcard}
                                onChange={(event) =>
                                    setWildcard(event.target.checked)
                                }
                                className="mt-0.5 size-4 accent-primary"
                            />
                            <span className="grid gap-1">
                                <span className="font-medium">
                                    {t('Include all subdomains (*.:domain)', {
                                        domain: domain.display_name,
                                    })}
                                </span>
                                <span className="text-muted-foreground">
                                    {t(
                                        'A wildcard certificate through DNS. Subdomains can use HTTPS right away, without a certificate of their own. This requires the nameservers of :domain at the registrar to point to this server already (see the DNS page).',
                                        { domain: domain.display_name },
                                    )}
                                </span>
                            </span>
                        </label>
                    )}

                    <ol className="grid gap-3 text-sm" hidden={wildcard}>
                        <Step number={1}>
                            {t(
                                'The domain must already point to this server: A records for :domain and :www to :ip. Going through the Cloudflare proxy (orange cloud) is fine.',
                                {
                                    domain: <Code>{domain.display_name}</Code>,
                                    www: <Code>www.{domain.display_name}</Code>,
                                    ip: publicIp ? (
                                        <Code>{publicIp}</Code>
                                    ) : (
                                        t("this server's IP")
                                    ),
                                },
                            )}
                        </Step>
                        <Step number={2}>
                            {t(
                                'If you use Cloudflare with :setting on, turn it off until the certificate is installed.',
                                {
                                    setting: (
                                        <strong className="text-foreground">
                                            {t('Always Use HTTPS')}
                                        </strong>
                                    ),
                                },
                            )}
                        </Step>
                        <Step number={3}>
                            {t(
                                'Once it is installed, change the SSL/TLS mode in Cloudflare to :mode.',
                                {
                                    mode: (
                                        <strong className="text-foreground">
                                            {t('Full (strict)')}
                                        </strong>
                                    ),
                                },
                            )}
                        </Step>
                    </ol>

                    <InputError message={errors.domain} />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <Lock />}
                            {t('Install SSL')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/** Days until the certificate expires; negative once it has. */
function daysUntil(date: string): number {
    return Math.floor((new Date(date).getTime() - Date.now()) / 86_400_000);
}

/**
 * An installed certificate: where it comes from, until when it is valid
 * (a custom one is never renewed, so its end is pointed out), and anything
 * the customer should know about it.
 */
function ActiveCertificate({ domain }: { domain: DomainRow }) {
    const isCustom = domain.ssl_source === 'custom';
    const days =
        domain.ssl_expires_at === null
            ? null
            : daysUntil(domain.ssl_expires_at);

    return (
        <div className="flex max-w-xs min-w-40 flex-col items-start gap-1">
            {domain.ssl_status === 'replacing' ? (
                <StatusBadge status="replacing" icon={Lock} />
            ) : (
                <StatusBadge status="active" icon={Lock} />
            )}
            <span className="text-xs text-muted-foreground">
                {isCustom
                    ? `${t('Custom certificate')}${domain.ssl_issuer ? ` · ${domain.ssl_issuer}` : ''}`
                    : domain.ssl_source === 'parent'
                      ? t('Wildcard *.:domain', {
                            domain: domain.parent_display_name ?? '',
                        })
                      : domain.ssl_wildcard
                        ? t("Let's Encrypt · includes *.:domain", {
                              domain: domain.display_name,
                          })
                        : "Let's Encrypt"}
            </span>
            {domain.ssl_expires_at && (
                <span
                    className={
                        isCustom && days !== null && days <= 14
                            ? 'text-xs font-semibold whitespace-nowrap text-destructive'
                            : 'text-xs whitespace-nowrap text-muted-foreground'
                    }
                >
                    {days !== null && days < 0
                        ? t('Expired on :date', {
                              date: formatDate(domain.ssl_expires_at),
                          })
                        : t('Valid until :date', {
                              date: formatDate(domain.ssl_expires_at),
                          })}
                </span>
            )}
            {isCustom && domain.ssl_trusted === false && (
                <Tooltip>
                    <TooltipTrigger asChild>
                        <span
                            tabIndex={0}
                            className="inline-flex cursor-help items-center gap-1 text-xs text-muted-foreground"
                        >
                            <Info className="size-3.5" />
                            {t('Not trusted by browsers')}
                        </span>
                    </TooltipTrigger>
                    <TooltipContent className="max-w-64">
                        {t(
                            "Browsers don't recognize its issuer. Fine for a Cloudflare Origin Certificate behind the Cloudflare proxy (SSL/TLS mode Full strict), but not for direct visitors.",
                        )}
                    </TooltipContent>
                </Tooltip>
            )}
            {domain.ssl_error && (
                <p className="text-xs break-words whitespace-pre-line text-destructive">
                    {t('The new certificate could not be installed: :error', {
                        error: domain.ssl_error,
                    })}
                </p>
            )}
        </div>
    );
}

const textareaClass =
    'min-h-32 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 font-mono text-xs shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

/** The PEM blocks the fields take, as their placeholders: code, not text. */
const certificatePlaceholder =
    '-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----';

const privateKeyPlaceholder =
    '-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----';

function CustomCertificateForm({
    domain,
    onSuccess,
}: {
    domain: DomainRow;
    onSuccess: () => void;
}) {
    const replaces = domain.ssl_status === 'active';

    return (
        <Form
            {...storeCertificate.form(domain.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {replaces
                                ? t('Replace the certificate of :domain', {
                                      domain: domain.display_name,
                                  })
                                : t(
                                      'Install your own certificate for :domain',
                                      {
                                          domain: domain.display_name,
                                      },
                                  )}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'A certificate you bought, or a Cloudflare Origin Certificate. It is not renewed automatically: replace it before it expires.',
                            )}
                            {replaces &&
                                ` ${t('The website keeps using the current certificate until the new one is installed.')}`}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <label
                            htmlFor="certificate"
                            className="text-sm font-semibold"
                        >
                            {t('Certificate (PEM)')}
                        </label>
                        <textarea
                            id="certificate"
                            name="certificate"
                            required
                            spellCheck={false}
                            autoComplete="off"
                            placeholder={certificatePlaceholder}
                            className={textareaClass}
                            aria-invalid={errors.certificate ? true : undefined}
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'The domain certificate first, then the intermediate certificate / CA bundle from its issuer.',
                            )}
                        </p>
                        <InputError message={errors.certificate} />
                    </div>

                    <div className="grid gap-2">
                        <label
                            htmlFor="private_key"
                            className="text-sm font-semibold"
                        >
                            {t('Private key (PEM)')}
                        </label>
                        <textarea
                            id="private_key"
                            name="private_key"
                            required={domain.certificate_request === null}
                            spellCheck={false}
                            autoComplete="off"
                            placeholder={privateKeyPlaceholder}
                            className={textareaClass}
                            aria-invalid={errors.private_key ? true : undefined}
                        />
                        <p className="text-xs text-muted-foreground">
                            {domain.certificate_request
                                ? `${t('Leave it empty to use the key of the CSR made in the panel.')} `
                                : ''}
                            {t(
                                'Without a password. It is stored only on the server and cannot be viewed again in the panel.',
                            )}
                        </p>
                        <InputError message={errors.private_key} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <FileKey />}
                            {replaces
                                ? t('Replace certificate')
                                : t('Install certificate')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/** The folder a website is served from, inside domains/ of the home. */
function DocumentRootForm({
    domain,
    onSuccess,
}: {
    domain: DomainRow;
    onSuccess: () => void;
}) {
    const ownFolder = `domains/${domain.name}/public_html`;
    const [value, setValue] = useState(domain.document_root ?? ownFolder);

    return (
        <Form
            {...updateDocumentRoot.form(domain.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Website folder of :domain', {
                                domain: domain.display_name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'A folder inside :folder in your home, for example :example. The folder is created if it does not exist; the files in the old folder are kept.',
                                {
                                    folder: <code>domains/</code>,
                                    example: (
                                        <code>
                                            domains/example.com/public_html/blog
                                        </code>
                                    ),
                                },
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Input
                            name="document_root"
                            value={value}
                            onChange={(event) => setValue(event.target.value)}
                            className="rounded-xl font-mono"
                            autoComplete="off"
                            aria-invalid={
                                errors.document_root ? true : undefined
                            }
                        />
                        <InputError message={errors.document_root} />
                        {value !== ownFolder && (
                            <button
                                type="button"
                                className="justify-self-start text-sm text-primary underline-offset-4 hover:underline"
                                onClick={() => setValue(ownFolder)}
                            >
                                {t('Use the default folder (:folder)', {
                                    folder: ownFolder,
                                })}
                            </button>
                        )}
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

function RemoveSslForm({
    domain,
    onSuccess,
}: {
    domain: DomainRow;
    onSuccess: () => void;
}) {
    return (
        <Form
            {...destroySsl.form(domain.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Remove SSL from :domain?', {
                                domain: domain.display_name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'The website goes back to HTTP only and its certificate is deleted from the server. If this domain goes through the Cloudflare proxy, first change its SSL/TLS mode to Flexible so the website still opens.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <InputError message={errors.domain} />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant="destructive"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {t('Remove SSL')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/**
 * What deleting a website takes with it besides the website itself, as the
 * lines of its confirmation; mail is the part that cannot come back.
 */
function deletedWith(
    domain: DomainRow,
): { key: string; text: string; danger?: boolean }[] {
    const deleted = domain.deleted_with;
    const lines: { key: string; text: string; danger?: boolean }[] = [];

    if (domain.children_count > 0) {
        lines.push({
            key: 'children',
            text: tc(
                'Its :count subdomain or pointer|Its :count subdomains and pointers',
                domain.children_count,
            ),
        });
    }

    if (deleted.mailboxes > 0) {
        lines.push({
            key: 'mailboxes',
            text: tc(
                ':count email account and all its mail, for good|:count email accounts and all their mail, for good',
                deleted.mailboxes,
            ),
            danger: true,
        });
    }

    if (deleted.forwarders > 0) {
        lines.push({
            key: 'forwarders',
            text: tc(
                ':count email forwarder|:count email forwarders',
                deleted.forwarders,
            ),
        });
    }

    if (deleted.dns_zone) {
        lines.push({
            key: 'dns',
            text: t('Its DNS zone with every record in it'),
        });
    }

    if (deleted.dnssec.length > 0) {
        lines.push({
            key: 'dnssec',
            text: tc(
                'The DNSSEC key of :domains. Remove its DS record at the registrar as well, or the domain will not work with another provider|The DNSSEC keys of :domains. Remove their DS records at the registrar as well, or the domains will not work with another provider',
                deleted.dnssec.length,
                { domains: deleted.dnssec.join(', ') },
            ),
            danger: true,
        });
    }

    if (deleted.ftp_accounts > 0) {
        lines.push({
            key: 'ftp',
            text: tc(
                ':count FTP account|:count FTP accounts',
                deleted.ftp_accounts,
            ),
        });
    }

    if (deleted.apps > 0) {
        lines.push({
            key: 'apps',
            text: tc(
                'The settings of :count Node.js or Python app|The settings of :count Node.js or Python apps',
                deleted.apps,
            ),
        });
    }

    if (deleted.workers > 0) {
        lines.push({
            key: 'workers',
            text: tc(
                ':count background process|:count background processes',
                deleted.workers,
            ),
        });
    }

    if (deleted.site_entries > 0) {
        lines.push({
            key: 'sites',
            text: tc(
                ':count site on the WordPress or Apps page; its files and database stay|:count sites on the WordPress and Apps pages; their files and databases stay',
                deleted.site_entries,
            ),
        });
    }

    if (deleted.routes.length > 0) {
        lines.push({
            key: 'routes',
            text: tc(
                'A path of another website that it answers: :paths|Paths of other websites that it answers: :paths',
                deleted.routes.length,
                { paths: deleted.routes.join(', ') },
            ),
            danger: true,
        });
    }

    if (domain.ssl_status === 'active') {
        lines.push({ key: 'ssl', text: t('Its SSL certificate') });
    }

    return lines;
}

function DeleteDomainForm({
    domain,
    onSuccess,
}: {
    domain: DomainRow;
    onSuccess: () => void;
}) {
    const deleted = deletedWith(domain);

    return (
        <Form
            {...destroy.form(domain.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Delete :name?', { name: domain.display_name })}
                        </DialogTitle>
                        <DialogDescription>
                            {domain.type === 'pointer'
                                ? t(
                                      'The server will no longer serve this pointer. The website of its parent domain does not change.',
                                  )
                                : t(
                                      'The server will no longer serve this website. The files in :folder stay in your home folder.',
                                      {
                                          folder: (
                                              <code className="font-mono text-xs">
                                                  {domain.document_root ??
                                                      `domains/${domain.name}/public_html`}
                                              </code>
                                          ),
                                      },
                                  )}
                        </DialogDescription>
                    </DialogHeader>

                    {deleted.length > 0 && (
                        <div className="grid gap-1 text-sm">
                            <p className="font-medium">{t('Also deleted:')}</p>
                            <ul className="grid list-disc gap-1 pl-4 text-muted-foreground">
                                {deleted.map((item) => (
                                    <li
                                        key={item.key}
                                        className={
                                            item.danger
                                                ? 'font-medium text-destructive'
                                                : undefined
                                        }
                                    >
                                        {item.text}
                                    </li>
                                ))}
                            </ul>
                        </div>
                    )}

                    <InputError message={errors.domain} />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant="destructive"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {t(deleteLabels[domain.type])}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}
