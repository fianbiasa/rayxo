import { Deferred, Head, Link, usePage } from '@inertiajs/react';
import type { LucideIcon } from 'lucide-react';
import {
    AlertTriangle,
    CircleCheck,
    Cpu,
    Globe,
    HardDrive,
    KeyRound,
    ListChecks,
    Lock,
    LockOpen,
    LogIn,
    Gauge,
    Package,
    PackageCheck,
    PackagePlus,
    PackageX,
    Plus,
    Server,
    ShieldOff,
    ShieldCheck,
    Trash2,
    UserMinus,
    UserPlus,
    Users,
} from 'lucide-react';
import { DailyBars } from '@/components/daily-bars';
import { PageHeader } from '@/components/page-header';
import { Panel, PanelLink } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
    auditActionLabel,
    formatBytes,
    formatCpuTime,
    formatMegabytes,
    formatQuota,
    formatRelative,
    formatUptime,
    percentage,
    quotaKeys,
    quotaLabel,
} from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { intlLocale, t, tc, tk } from '@/lib/i18n';
import { cn } from '@/lib/utils';
import { create as accountsCreate } from '@/routes/admin/accounts';
import {
    create as resellerAccountsCreate,
    index as resellerAccountsIndex,
} from '@/routes/reseller/accounts';
import { index as auditLogsIndex } from '@/routes/admin/audit-logs';
import { index as dnsServersIndex } from '@/routes/admin/dns-server/servers';
import { index as tasksIndex } from '@/routes/admin/tasks';
import { index as announcementsIndex } from '@/routes/announcements';
import { index as domainsIndex } from '@/routes/domains';
import type {
    AccountLimits,
    QuotaKey,
    ResellerLimits,
    ResellerQuotaKey,
} from '@/types';

type SystemInfo = {
    hostname: string;
    os: { name: string; version: string; kernel: string };
    cpu: { model: string; cores: number };
    load: [number, number, number];
    memory: { total_mb: number; used_mb: number };
    disk: { mount: string; total_gb: number; used_gb: number };
    uptime_seconds: number;
    agent_version: string;
    /** The server programs RAYXO runs and their versions. */
    software?: { name: string; version: string }[];
    simulated?: boolean;
};

type SystemInfoResult = { data: SystemInfo | null; error: string | null };

type StatusCounts = Record<string, number> & { total: number };

type Activity = {
    id: number;
    action: string;
    actor: string | null;
    created_at: string | null;
};

type DomainSummary = {
    id: number;
    name: string;
    display_name: string;
    status: string;
    php_version: string;
    is_primary: boolean;
    ssl_active: boolean;
};

/** What a DNS server answers for. */
type DnsServerStats =
    | {
          servers: number;
          /** Added, but its zones never arrived. */
          waiting: number;
          silent: number;
          domains: number;
          clashes: number;
      }
    | { error: string };

type Props = {
    dnsServer?: DnsServerStats;
    stats?: {
        accounts?: StatusCounts;
        domains?: StatusCounts;
        tasks?: { active: number; failed_24h: number; total_24h: number };
    };
    recentActivity?: Activity[];
    domains?: DomainSummary[];
    limits?: AccountLimits;
    resellerLimits?: ResellerLimits;
    usageHistory?: {
        date: string;
        bandwidth_bytes: number;
        disk_kb: number | null;
        cpu_ms: number;
        memory_peak_mb: number | null;
    }[];
    systemInfo?: SystemInfoResult;
    resourceUsage?: ResourceUsage | null;
    announcements?: {
        id: number;
        subject: string;
        body: string;
        created_at: string | null;
    }[];
};

/** What the account's processes use right now. */
type ResourceUsage = {
    processes: number;
    cpu: number;
    memory: number;
    cpus: number;
    memory_total: number;
};

export default function Dashboard({
    dnsServer,
    stats,
    recentActivity = [],
    domains = [],
    limits,
    resellerLimits,
    usageHistory,
    systemInfo,
    resourceUsage,
    announcements = [],
}: Props) {
    const { auth, server_mode } = usePage().props;
    const firstName = auth.user.name.split(' ')[0];

    if (server_mode === 'dns-server') {
        return (
            <DnsServerDashboard
                name={firstName}
                stats={dnsServer}
                systemInfo={systemInfo}
                recentActivity={recentActivity}
            />
        );
    }

    const isAdmin = auth.user.role === 'admin';
    const isHosting = auth.user.role === 'user';
    const isReseller = auth.user.role === 'reseller';

    return (
        <>
            <Head title={t('Dashboard')} />

            <PageHeader
                title={<>{t('Hello, :name', { name: firstName })} 👋</>}
                description={
                    isAdmin
                        ? t(
                              "Here's an overview of the server and services on RAYXO.",
                          )
                        : isReseller
                          ? t(
                                "Here's an overview of your hosting accounts and reseller allowance.",
                            )
                          : t("Here's an overview of your websites on RAYXO.")
                }
                actions={
                    isAdmin ? (
                        <Button asChild size="lg" className="rounded-xl">
                            <Link href={accountsCreate()}>
                                <Plus /> {t('Create account')}
                            </Link>
                        </Button>
                    ) : isReseller ? (
                        <Button asChild size="lg" className="rounded-xl">
                            <Link href={resellerAccountsCreate()}>
                                <Plus /> {t('Create account')}
                            </Link>
                        </Button>
                    ) : isHosting ? (
                        <Button asChild size="lg" className="rounded-xl">
                            <Link href={domainsIndex()}>
                                <Plus /> {t('Add domain')}
                            </Link>
                        </Button>
                    ) : null
                }
            />

            {announcements.length > 0 && (
                <Panel
                    title={t('Announcements')}
                    action={
                        <PanelLink href={announcementsIndex()}>
                            {t('View all')}
                        </PanelLink>
                    }
                >
                    <div className="grid gap-4">
                        {announcements.map((announcement) => (
                            <article
                                key={announcement.id}
                                className="grid gap-1"
                            >
                                <h3 className="font-semibold">
                                    {announcement.subject}
                                </h3>
                                {announcement.created_at && (
                                    <p className="text-xs text-muted-foreground">
                                        {formatRelative(
                                            announcement.created_at,
                                        )}
                                    </p>
                                )}
                                <p className="line-clamp-4 text-sm whitespace-pre-wrap">
                                    {announcement.body}
                                </p>
                            </article>
                        ))}
                    </div>
                </Panel>
            )}

            {isAdmin && stats?.accounts && stats.domains && stats.tasks && (
                <>
                    <section className="grid grid-cols-2 gap-3 sm:gap-5 xl:grid-cols-4">
                        <StatCard
                            icon={Users}
                            tone="blue"
                            value={stats.accounts.total}
                            label={t('Hosting Accounts')}
                            footer={t(':active active · :suspended suspended', {
                                active: stats.accounts.active ?? 0,
                                suspended: stats.accounts.suspended ?? 0,
                            })}
                            ratio={ratio(
                                stats.accounts.active,
                                stats.accounts.total,
                            )}
                        />
                        <StatCard
                            icon={Globe}
                            tone="purple"
                            value={stats.domains.total}
                            label={t('Total Domains')}
                            footer={t(':active active · :failed failed', {
                                active: stats.domains.active ?? 0,
                                failed: stats.domains.failed ?? 0,
                            })}
                            ratio={ratio(
                                stats.domains.active,
                                stats.domains.total,
                            )}
                        />
                        <StatCard
                            icon={ListChecks}
                            tone="teal"
                            value={stats.tasks.active}
                            label={t('Running Tasks')}
                            footer={tc(
                                ':count task in the last 24 hours|:count tasks in the last 24 hours',
                                stats.tasks.total_24h,
                            )}
                        />
                        <StatCard
                            icon={AlertTriangle}
                            tone="orange"
                            value={stats.tasks.failed_24h}
                            label={t('Failed Tasks (24 hours)')}
                            footer={
                                stats.tasks.failed_24h === 0
                                    ? t('All tasks are running smoothly')
                                    : t('Check the details on the Tasks page')
                            }
                            footerTone={
                                stats.tasks.failed_24h === 0 ? 'good' : 'bad'
                            }
                        />
                    </section>

                    <section className="grid gap-5 xl:grid-cols-3">
                        <Panel
                            title={t('Server')}
                            className="xl:col-span-2"
                            action={
                                <PanelLink href={tasksIndex()}>
                                    {t('View tasks')}
                                </PanelLink>
                            }
                        >
                            <Deferred
                                data="systemInfo"
                                fallback={<ServerSkeleton />}
                            >
                                <ServerPanel result={systemInfo} />
                            </Deferred>
                        </Panel>

                        <Panel
                            title={t('Recent Activity')}
                            action={
                                <PanelLink href={auditLogsIndex()}>
                                    {t('View all')}
                                </PanelLink>
                            }
                        >
                            <ActivityList items={recentActivity} />
                        </Panel>
                    </section>
                </>
            )}

            {isHosting && stats?.domains && (
                <>
                    <section className="grid grid-cols-2 gap-3 sm:gap-5 xl:grid-cols-4">
                        <StatCard
                            icon={Globe}
                            tone="blue"
                            value={stats.domains.total}
                            label={t('Total Domains')}
                        />
                        <StatCard
                            icon={CircleCheck}
                            tone="teal"
                            value={stats.domains.active ?? 0}
                            label={t('Active Domains')}
                            ratio={ratio(
                                stats.domains.active,
                                stats.domains.total,
                            )}
                        />
                        <StatCard
                            icon={Server}
                            tone="purple"
                            value={stats.domains.pending ?? 0}
                            label={t('Being Set Up')}
                        />
                        <StatCard
                            icon={AlertTriangle}
                            tone="orange"
                            value={stats.domains.failed ?? 0}
                            label={t('Failed')}
                        />
                    </section>

                    <section className="grid gap-5 xl:grid-cols-3">
                        <Panel
                            title={t('Your Domains')}
                            className="xl:col-span-2"
                            action={
                                <PanelLink href={domainsIndex()}>
                                    {t('Manage domains')}
                                </PanelLink>
                            }
                        >
                            <DomainList domains={domains} />
                        </Panel>

                        {limits && (
                            <Panel title={t('Your package')}>
                                <PackageUsage limits={limits} />
                                <Deferred
                                    data="resourceUsage"
                                    fallback={
                                        <Skeleton className="mt-5 h-20 w-full rounded-xl" />
                                    }
                                >
                                    <ResourceUsageNow usage={resourceUsage} />
                                </Deferred>
                            </Panel>
                        )}
                    </section>

                    {usageHistory && (
                        <Panel
                            title={t('Usage over the last 30 days')}
                            description={t(
                                "Bandwidth from your website, email and FTP logs; disk from each day's last measurement; CPU and RAM from your PHP, cron jobs and SSH sessions, measured every 5 minutes.",
                            )}
                        >
                            <div className="grid gap-8 lg:grid-cols-2">
                                <DailyBars
                                    title={t('Bandwidth per day')}
                                    points={usageHistory.map((point) => ({
                                        date: point.date,
                                        value: point.bandwidth_bytes,
                                    }))}
                                    format={formatBytes}
                                />
                                <DailyBars
                                    title={t('Disk used')}
                                    points={usageHistory.map((point) => ({
                                        date: point.date,
                                        value: point.disk_kb,
                                    }))}
                                    format={(kilobytes) =>
                                        formatBytes(kilobytes * 1024)
                                    }
                                />
                                <DailyBars
                                    title={t('CPU per day')}
                                    points={usageHistory.map((point) => ({
                                        date: point.date,
                                        value: point.cpu_ms,
                                    }))}
                                    format={formatCpuTime}
                                />
                                <DailyBars
                                    title={t('Peak RAM')}
                                    points={usageHistory.map((point) => ({
                                        date: point.date,
                                        value: point.memory_peak_mb,
                                    }))}
                                    format={formatMegabytes}
                                />
                            </div>
                        </Panel>
                    )}
                </>
            )}

            {isReseller && resellerLimits && (
                <Panel
                    title={t('Reseller allowance')}
                    description={
                        resellerLimits.package === null
                            ? t(
                                  'No reseller package: you can create accounts and give out quota without limits.',
                              )
                            : resellerLimits.oversell
                              ? t(
                                    'Package :package · overselling on: account packages may add up to more than the allowance.',
                                    { package: resellerLimits.package },
                                )
                              : t('Package :package.', {
                                    package: resellerLimits.package,
                                })
                    }
                    action={
                        <PanelLink href={resellerAccountsIndex()}>
                            {t('Manage accounts')}
                        </PanelLink>
                    }
                >
                    <ResellerUsage limits={resellerLimits} />
                </Panel>
            )}
        </>
    );
}

/** The dashboard of a server that only answers DNS. */
function DnsServerDashboard({
    name,
    stats,
    systemInfo,
    recentActivity,
}: {
    name: string;
    stats?: DnsServerStats;
    systemInfo?: SystemInfoResult;
    recentActivity: Activity[];
}) {
    return (
        <>
            <Head title={t('Dashboard')} />

            <PageHeader
                title={<>{t('Hello, :name', { name })} 👋</>}
                description={t(
                    'This DNS server answers for the domains of the hosting servers connected to it.',
                )}
                actions={
                    <Button asChild size="lg" className="rounded-xl">
                        <Link href={dnsServersIndex()}>
                            <Server /> {t('Servers')}
                        </Link>
                    </Button>
                }
            />

            <Deferred
                data="dnsServer"
                fallback={<Skeleton className="h-36 w-full rounded-2xl" />}
            >
                <DnsServerCards stats={stats} />
            </Deferred>

            <section className="grid gap-5 xl:grid-cols-3">
                <Panel title={t('Server')} className="xl:col-span-2">
                    <Deferred data="systemInfo" fallback={<ServerSkeleton />}>
                        <ServerPanel result={systemInfo} />
                    </Deferred>
                </Panel>
                <Panel
                    title={t('Recent Activity')}
                    action={
                        <PanelLink href={auditLogsIndex()}>
                            {t('View all')}
                        </PanelLink>
                    }
                >
                    <ActivityList items={recentActivity} />
                </Panel>
            </section>
        </>
    );
}

function DnsServerCards({ stats }: { stats?: DnsServerStats }) {
    // Without an answer, the server card below says why.
    if (!stats || 'error' in stats) {
        return null;
    }

    return (
        <section className="grid grid-cols-2 gap-3 sm:gap-5 xl:grid-cols-4">
            <StatCard
                icon={Server}
                tone="blue"
                value={stats.servers}
                label={t('Hosting servers')}
                footer={
                    stats.waiting > 0
                        ? t(':count waiting to connect', {
                              count: stats.waiting,
                          })
                        : undefined
                }
            />
            <StatCard
                icon={Globe}
                tone="purple"
                value={stats.domains}
                label={t('Total Domains')}
            />
            <StatCard
                icon={AlertTriangle}
                tone="orange"
                value={stats.silent}
                label={t('Servers not answering')}
                footer={
                    stats.silent === 0
                        ? t('All servers answer')
                        : t('Check them on the Servers page')
                }
                footerTone={stats.silent === 0 ? 'good' : 'bad'}
            />
            <StatCard
                icon={ListChecks}
                tone="teal"
                value={stats.clashes}
                label={t('Domains on two servers')}
                footer={
                    stats.clashes === 0
                        ? t('Every domain has one server')
                        : t('Choose a copy on the Domain names page')
                }
                footerTone={stats.clashes === 0 ? 'good' : 'bad'}
            />
        </section>
    );
}

const resellerQuotaLabels: Record<ResellerQuotaKey, TranslationKey> = {
    accounts: tk('Hosting accounts'),
    disk_mb: tk('Disk'),
    inodes: tk('Inodes'),
    bandwidth_mb: tk('Bandwidth'),
    domains: tk('Domains'),
    subdomains: tk('Subdomains'),
    pointers: tk('Domain pointers'),
    email_accounts: tk('Email accounts'),
    email_forwarders: tk('Email forwarders'),
    databases: tk('Databases'),
    ftp_accounts: tk('FTP accounts'),
    cron_jobs: tk('Cron jobs'),
};

/**
 * What the reseller's accounts use together against its reseller package,
 * and what their packages give out ("dibagikan"), which without
 * overselling may not go over the package.
 */
function ResellerUsage({ limits }: { limits: ResellerLimits }) {
    const keys = Object.keys(resellerQuotaLabels) as ResellerQuotaKey[];

    return (
        <div className="grid gap-x-8 gap-y-5 md:grid-cols-2">
            {keys.map((key) => {
                const quota = limits.quotas[key];
                const format =
                    key === 'disk_mb' || key === 'bandwidth_mb'
                        ? formatMegabytes
                        : (value: number) => value.toLocaleString(intlLocale());

                return (
                    <div key={key} className="space-y-1.5">
                        <UsageBar
                            label={t(resellerQuotaLabels[key])}
                            used={quota.used}
                            limit={quota.limit}
                            format={format}
                            tone={quotaTone}
                        />
                        {key !== 'accounts' && (
                            <p className="text-xs text-muted-foreground">
                                {t('Given out through packages: :amount', {
                                    amount:
                                        quota.allocated === null
                                            ? t('unlimited')
                                            : format(quota.allocated),
                                })}
                            </p>
                        )}
                    </div>
                );
            })}
        </div>
    );
}

function ratio(part: number | undefined, total: number): number | undefined {
    return total > 0 ? Math.round(((part ?? 0) / total) * 100) : undefined;
}

const toneStyles = {
    blue: { icon: 'bg-chart-1/12 text-chart-1', bar: 'bg-chart-1' },
    purple: { icon: 'bg-chart-2/12 text-chart-2', bar: 'bg-chart-2' },
    teal: { icon: 'bg-chart-3/12 text-chart-3', bar: 'bg-chart-3' },
    orange: { icon: 'bg-chart-4/12 text-chart-4', bar: 'bg-chart-4' },
};

function StatCard({
    icon: Icon,
    tone,
    value,
    label,
    footer,
    footerTone,
    ratio: share,
}: {
    icon: LucideIcon;
    tone: keyof typeof toneStyles;
    value: number;
    label: string;
    footer?: string;
    footerTone?: 'good' | 'bad';
    ratio?: number;
}) {
    return (
        <article className="flex flex-col gap-4 rounded-2xl border bg-card p-4 shadow-card sm:p-5">
            <div className="flex flex-col items-start gap-3 sm:flex-row sm:items-center sm:gap-4">
                <span
                    className={cn(
                        'flex size-11 shrink-0 items-center justify-center rounded-full sm:size-14',
                        toneStyles[tone].icon,
                    )}
                >
                    <Icon className="size-6" strokeWidth={1.8} />
                </span>
                <div className="min-w-0">
                    <div className="text-[28px] leading-none font-extrabold tracking-tight">
                        {value.toLocaleString(intlLocale())}
                    </div>
                    <div className="mt-1.5 truncate text-sm text-muted-foreground">
                        {label}
                    </div>
                </div>
            </div>
            {(footer !== undefined || share !== undefined) && (
                <div className="space-y-2">
                    {share !== undefined && (
                        <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                            <div
                                className={cn(
                                    'h-full rounded-full',
                                    toneStyles[tone].bar,
                                )}
                                style={{ width: `${share}%` }}
                            />
                        </div>
                    )}
                    {footer && (
                        <p
                            className={cn(
                                'truncate text-[13px] font-medium',
                                footerTone === 'good' && 'text-success',
                                footerTone === 'bad' &&
                                    'text-destructive-foreground',
                                footerTone === undefined &&
                                    'text-muted-foreground',
                            )}
                        >
                            {footer}
                        </p>
                    )}
                </div>
            )}
        </article>
    );
}

function ServerPanel({ result }: { result?: SystemInfoResult }) {
    if (!result) {
        return null;
    }

    if (result.error !== null || result.data === null) {
        return (
            <div className="flex items-start gap-3 rounded-xl bg-destructive/8 p-4 text-sm">
                <AlertTriangle className="mt-0.5 size-5 shrink-0 text-destructive-foreground" />
                <div>
                    <p className="font-semibold text-destructive-foreground">
                        {t('Server info unavailable')}
                    </p>
                    <p className="text-muted-foreground">
                        {result.error ?? t('The agent sent no data.')}
                    </p>
                </div>
            </div>
        );
    }

    const info = result.data;
    const cpu = Math.min(
        100,
        Math.round((info.load[0] / Math.max(1, info.cpu.cores)) * 100),
    );
    const memory = percentage(info.memory.used_mb, info.memory.total_mb);
    const disk = percentage(info.disk.used_gb, info.disk.total_gb);

    return (
        <div className="flex flex-col gap-6">
            <dl className="grid grid-cols-2 gap-x-6 gap-y-4 rounded-xl bg-muted/60 p-4 text-sm md:grid-cols-4">
                <Fact label={t('Hostname')} value={info.hostname} />
                <Fact
                    label={t('System')}
                    value={`${info.os.name} ${info.os.version}`}
                    title={t('kernel :version', { version: info.os.kernel })}
                />
                <Fact
                    label={t('Uptime')}
                    value={formatUptime(info.uptime_seconds)}
                />
                <Fact label={t('Agent')} value={info.agent_version} />
            </dl>

            {info.software && info.software.length > 0 && (
                <div className="grid gap-2 text-sm">
                    <p className="text-muted-foreground">{t('Software')}</p>
                    <ul className="flex flex-wrap gap-2">
                        {info.software.map((program) => (
                            <li
                                key={program.name}
                                className="rounded-lg bg-muted/60 px-2.5 py-1"
                            >
                                <span className="font-medium">
                                    {program.name}
                                </span>{' '}
                                <span className="font-mono text-muted-foreground">
                                    {program.version}
                                </span>
                            </li>
                        ))}
                    </ul>
                </div>
            )}

            <div className="grid gap-4 sm:grid-cols-3">
                <ResourceRing
                    icon={Cpu}
                    label="CPU"
                    value={cpu}
                    detail={tc(
                        ':count core · load :load|:count cores · load :load',
                        info.cpu.cores,
                        { load: info.load[0].toFixed(2) },
                    )}
                />
                <ResourceRing
                    icon={Gauge}
                    label={t('Memory')}
                    value={memory}
                    detail={`${(info.memory.used_mb / 1024).toFixed(1)} / ${(info.memory.total_mb / 1024).toFixed(1)} GB`}
                />
                <ResourceRing
                    icon={HardDrive}
                    label={t('Disk :mount', { mount: info.disk.mount })}
                    value={disk}
                    detail={`${info.disk.used_gb} / ${info.disk.total_gb} GB`}
                />
            </div>

            {info.simulated && (
                <p className="text-xs text-muted-foreground">
                    {t(
                        'Simulated data: the agent is running in local development mode.',
                    )}
                </p>
            )}
        </div>
    );
}

function Fact({
    label,
    value,
    title,
}: {
    label: string;
    value: string;
    title?: string;
}) {
    return (
        <div className="min-w-0">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="truncate font-semibold" title={title ?? value}>
                {value}
            </dd>
        </div>
    );
}

function ResourceRing({
    icon: Icon,
    label,
    value,
    detail,
}: {
    icon: LucideIcon;
    label: string;
    value: number;
    detail: string;
}) {
    const radius = 42;
    const circumference = 2 * Math.PI * radius;
    const color =
        value >= 90
            ? 'text-destructive'
            : value >= 75
              ? 'text-warning'
              : 'text-primary';

    return (
        <div className="flex flex-col items-center gap-3 rounded-xl border p-5 text-center">
            <div className="relative size-28 shrink-0">
                <svg
                    viewBox="0 0 100 100"
                    className="size-full -rotate-90"
                    role="meter"
                    aria-label={label}
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={value}
                >
                    <circle
                        cx="50"
                        cy="50"
                        r={radius}
                        fill="none"
                        strokeWidth="10"
                        className="stroke-muted"
                    />
                    <circle
                        cx="50"
                        cy="50"
                        r={radius}
                        fill="none"
                        strokeWidth="10"
                        strokeLinecap="round"
                        stroke="currentColor"
                        strokeDasharray={circumference}
                        strokeDashoffset={circumference * (1 - value / 100)}
                        className={cn(
                            'transition-[stroke-dashoffset] duration-700',
                            color,
                        )}
                    />
                </svg>
                <span className="absolute inset-0 flex items-center justify-center text-xl font-extrabold">
                    {value}%
                </span>
            </div>
            <div className="w-full min-w-0 space-y-0.5">
                <p className="flex items-center justify-center gap-1.5 font-semibold">
                    <Icon className="size-4 text-muted-foreground" />
                    {label}
                </p>
                <p
                    className="truncate text-xs text-muted-foreground"
                    title={detail}
                >
                    {detail}
                </p>
            </div>
        </div>
    );
}

/** CPU and RAM the account's processes use right now: PHP, cron jobs and SSH. */
function ResourceUsageNow({ usage }: { usage?: ResourceUsage | null }) {
    if (!usage) {
        return null;
    }

    return (
        <dl className="mt-5 grid grid-cols-[1fr_auto] gap-x-4 gap-y-1.5 border-t pt-4 text-sm">
            <dt className="col-span-2 font-semibold">{t('Right now')}</dt>
            <dt className="text-muted-foreground">CPU</dt>
            <dd className="text-right font-mono">
                {usage.cpu.toLocaleString(intlLocale())}%{' '}
                <span className="text-xs text-muted-foreground">
                    {tc('of :count CPU|of :count CPUs', usage.cpus)}
                </span>
            </dd>
            <dt className="text-muted-foreground">RAM</dt>
            <dd className="text-right font-mono">
                {formatBytes(usage.memory)}
            </dd>
            <dt className="text-muted-foreground">{t('Processes')}</dt>
            <dd className="text-right">{usage.processes}</dd>
        </dl>
    );
}

function ServerSkeleton() {
    return (
        <div className="flex flex-col gap-6">
            <Skeleton className="h-[76px] rounded-xl" />
            <div className="grid gap-4 sm:grid-cols-3">
                {[0, 1, 2].map((index) => (
                    <Skeleton key={index} className="h-32 rounded-xl" />
                ))}
            </div>
        </div>
    );
}

const activityIcons: Record<string, LucideIcon> = {
    'account.created': UserPlus,
    'account.deleted': UserMinus,
    'account.suspended': ShieldOff,
    'account.unsuspended': ShieldCheck,
    'account.password_reset': KeyRound,
    'auth.login': LogIn,
    'domain.created': Globe,
    'domain.deleted': Trash2,
    'domain.ssl_requested': Lock,
    'domain.ssl_fell_back': Lock,
    'domain.ssl_removed': LockOpen,
    'domain.ssl_cancelled': LockOpen,
    'domain.https_forced': Lock,
    'domain.https_unforced': LockOpen,
    'account.package_changed': PackageCheck,
    'package.created': PackagePlus,
    'package.updated': Package,
    'package.deleted': PackageX,
};

function ActivityList({ items }: { items: Activity[] }) {
    if (items.length === 0) {
        return (
            <p className="py-6 text-center text-sm text-muted-foreground">
                {t('No activity yet.')}
            </p>
        );
    }

    return (
        <ul className="-my-1 divide-y">
            {items.map((item) => {
                const Icon = activityIcons[item.action] ?? CircleCheck;

                return (
                    <li key={item.id} className="flex items-center gap-3 py-3">
                        <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Icon className="size-4" />
                        </span>
                        <div className="min-w-0 flex-1">
                            <p className="truncate text-sm font-medium">
                                {auditActionLabel(item.action)}
                            </p>
                            <p className="truncate text-xs text-muted-foreground">
                                {t('by :actor', {
                                    actor: item.actor ?? t('system'),
                                })}
                            </p>
                        </div>
                        {item.created_at && (
                            <time
                                dateTime={item.created_at}
                                className="shrink-0 text-xs text-muted-foreground"
                            >
                                {formatRelative(item.created_at)}
                            </time>
                        )}
                    </li>
                );
            })}
        </ul>
    );
}

/** Quantities whose usage the dashboard shows as a bar rather than a plain limit. */
const measuredQuotas: QuotaKey[] = ['domains', 'disk_mb', 'inodes'];

/**
 * The account's package: domain, disk and inode usage against their limits,
 * and the other limits as plain values (the panel cannot measure their
 * usage yet). The server measures disk space and inodes periodically, and
 * only once disk quotas are enabled on it.
 */
function PackageUsage({ limits }: { limits: AccountLimits }) {
    const { domains, disk_mb: disk, inodes } = limits.quotas;
    const quotaInactive = limits.quota_enabled === false;

    return (
        <div className="flex flex-col gap-5">
            <div className="flex items-center gap-3">
                <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent text-accent-foreground">
                    <Package className="size-4" />
                </span>
                <div className="min-w-0">
                    <p className="text-xs text-muted-foreground">
                        {t('Package')}
                    </p>
                    <p className="truncate font-semibold">
                        {limits.package ?? t('Unlimited')}
                    </p>
                </div>
            </div>

            <UsageBar
                label={t('Domains')}
                used={domains.used ?? 0}
                limit={domains.limit}
                tone={(share) => (share >= 100 ? 'warning' : 'normal')}
            />

            <div className="flex flex-col gap-3">
                <UsageBar
                    label={t('Disk')}
                    used={quotaInactive ? null : disk.used}
                    limit={disk.limit}
                    format={formatMegabytes}
                    tone={quotaTone}
                />
                {inodes.limit !== null && (
                    <UsageBar
                        label={t('Inodes')}
                        used={quotaInactive ? null : inodes.used}
                        limit={inodes.limit}
                        tone={quotaTone}
                    />
                )}
                <p className="text-xs text-muted-foreground">
                    {quotaInactive
                        ? t(
                              'Disk quotas are not active on this server yet; usage is not measured.',
                          )
                        : limits.measured_at
                          ? t('Updated :time', {
                                time: (
                                    <time dateTime={limits.measured_at}>
                                        {formatRelative(limits.measured_at)}
                                    </time>
                                ),
                            })
                          : t('Disk usage has not been measured yet.')}
                </p>
            </div>

            {limits.package === null ? (
                <p className="text-sm text-muted-foreground">
                    {t('Your account is not limited by a package.')}
                </p>
            ) : (
                <>
                    <dl className="grid grid-cols-2 gap-x-6 gap-y-4 rounded-xl bg-muted/60 p-4 text-sm">
                        {quotaKeys
                            .filter((key) => !measuredQuotas.includes(key))
                            .map((key) => (
                                <Fact
                                    key={key}
                                    label={quotaLabel(key)}
                                    value={formatQuota(
                                        key,
                                        limits.quotas[key].limit,
                                    )}
                                />
                            ))}
                        <Fact
                            label="SSL"
                            value={
                                limits.ssl ? t('Included') : t('Not included')
                            }
                        />
                    </dl>
                </>
            )}
        </div>
    );
}

type BarTone = 'normal' | 'warning' | 'danger';

const barToneStyles: Record<BarTone, string> = {
    normal: 'bg-chart-1',
    warning: 'bg-warning',
    danger: 'bg-destructive',
};

/** Disk space and inodes: warn from 80%; at 100% the server refuses writes. */
function quotaTone(share: number): BarTone {
    if (share >= 100) {
        return 'danger';
    }

    return share >= 80 ? 'warning' : 'normal';
}

/**
 * "120 MB / 1 GB" with a bar while the quantity is limited. `used` is null
 * while it has not been measured.
 */
function UsageBar({
    label,
    used,
    limit,
    format = (value) => value.toLocaleString(intlLocale()),
    tone,
}: {
    label: string;
    used: number | null;
    limit: number | null;
    format?: (value: number) => string;
    tone: (share: number) => BarTone;
}) {
    const share =
        used === null || limit === null
            ? undefined
            : limit === 0
              ? 100
              : (used / limit) * 100;

    return (
        <div className="space-y-2">
            <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="font-medium">{label}</span>
                <span className="text-muted-foreground">
                    <span className="font-semibold text-foreground">
                        {used === null ? '—' : format(used)}
                    </span>{' '}
                    / {limit === null ? t('Unlimited') : format(limit)}
                </span>
            </div>
            {share !== undefined && (
                <div
                    className="h-1.5 overflow-hidden rounded-full bg-muted"
                    role="meter"
                    aria-label={label}
                    aria-valuemin={0}
                    aria-valuemax={limit ?? undefined}
                    aria-valuenow={used ?? undefined}
                >
                    <div
                        className={cn(
                            'h-full rounded-full',
                            barToneStyles[tone(share)],
                        )}
                        style={{ width: `${Math.min(100, share)}%` }}
                    />
                </div>
            )}
        </div>
    );
}

function DomainList({ domains }: { domains: DomainSummary[] }) {
    if (domains.length === 0) {
        return (
            <div className="flex flex-col items-center gap-3 py-8 text-center">
                <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                    <Globe className="size-6" />
                </span>
                <p className="text-sm text-muted-foreground">
                    {t(
                        'No domains yet. Add your first domain to start building a website.',
                    )}
                </p>
                <Button asChild className="rounded-xl">
                    <Link href={domainsIndex()}>
                        <Plus /> {t('Add domain')}
                    </Link>
                </Button>
            </div>
        );
    }

    return (
        <ul className="-my-1 divide-y">
            {domains.map((domain) => (
                <li key={domain.id} className="flex items-center gap-3 py-3">
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent text-accent-foreground">
                        <Globe className="size-4" />
                    </span>
                    <div className="min-w-0 flex-1">
                        <p className="truncate text-sm font-semibold">
                            {domain.display_name}
                            {domain.ssl_active && (
                                <span title={t('SSL active')}>
                                    <Lock
                                        className="ml-1.5 inline size-3.5 -translate-y-px text-success"
                                        aria-hidden
                                    />
                                    <span className="sr-only">
                                        {t('SSL active')}
                                    </span>
                                </span>
                            )}
                            {domain.is_primary && (
                                <span className="ml-2 text-xs font-medium text-muted-foreground">
                                    {t('primary')}
                                </span>
                            )}
                        </p>
                        <p className="text-xs text-muted-foreground">
                            PHP {domain.php_version}
                        </p>
                    </div>
                    <StatusBadge status={domain.status} />
                </li>
            ))}
        </ul>
    );
}
