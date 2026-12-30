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
} from 'lucide-react';
import { DailyBars } from '@/components/daily-bars';
import { FeatureGrid } from '@/components/feature-grid';
import type { BarTone } from '@/components/info-card';
import {
    InfoCard,
    InfoRow,
    MeterBar,
    MeterRow,
    quotaShare,
    quotaTone,
    UsedOfLimit,
} from '@/components/info-card';
import { PageHeader } from '@/components/page-header';
import { Panel, PanelLink } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { UserInfo } from '@/components/user-info';
import {
    auditActionLabel,
    formatBytes,
    formatCpuTime,
    formatMegabytes,
    formatRelative,
    formatUptime,
    percentage,
    quotaKeys,
    quotaLabel,
} from '@/lib/format';
import { useNavigation } from '@/hooks/use-navigation';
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

type PreviousLogin = { ip_address: string | null; created_at: string } | null;

/** What a hosting account needs to set up a website, FTP or a domain. */
type AccountFacts = {
    home: string;
    ip_address: string | null;
    nameservers: string[];
    main_domain: { display_name: string; ssl_active: boolean } | null;
    previous_login: PreviousLogin;
};

type ResellerFacts = { nameservers: string[]; previous_login: PreviousLogin };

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
    /** The server's main IP address, for an admin. */
    serverAddress?: string | null;
    account?: AccountFacts | ResellerFacts;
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
    serverAddress,
    account,
    limits,
    resellerLimits,
    usageHistory,
    systemInfo,
    resourceUsage,
    announcements = [],
}: Props) {
    const { auth, server_mode } = usePage().props;
    const { featureGroups } = useNavigation();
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

            <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_300px] xl:grid-rows-[auto_1fr]">
                <FeatureGrid groups={featureGroups} />

                <aside className="grid items-start gap-4 md:grid-cols-2 xl:row-span-2 xl:grid-cols-1">
                    {isAdmin && (
                        <>
                            <Deferred
                                data="systemInfo"
                                fallback={
                                    <Skeleton className="h-80 rounded-2xl" />
                                }
                            >
                                <ServerCard
                                    result={systemInfo}
                                    address={serverAddress ?? null}
                                />
                            </Deferred>
                            {stats && <SummaryCard stats={stats} />}
                            <SoftwareCard result={systemInfo} />
                        </>
                    )}

                    {isHosting && account && 'home' in account && limits && (
                        <>
                            <AccountCard
                                account={account}
                                limits={limits}
                                domains={stats?.domains}
                            />
                            <UsageCard limits={limits} />
                            <Deferred
                                data="resourceUsage"
                                fallback={
                                    <Skeleton className="h-32 rounded-2xl" />
                                }
                            >
                                <ResourceUsageNow usage={resourceUsage} />
                            </Deferred>
                        </>
                    )}

                    {isReseller && account && (
                        <ResellerCard
                            account={account}
                            accounts={stats?.accounts}
                            limits={resellerLimits}
                        />
                    )}
                </aside>

                {isAdmin && (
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
                )}

                {isHosting && usageHistory && (
                    <UsageHistoryPanel history={usageHistory} />
                )}

                {isReseller && resellerLimits && (
                    <ResellerPanel limits={resellerLimits} />
                )}
            </div>
        </>
    );
}

function UsageHistoryPanel({
    history,
}: {
    history: NonNullable<Props['usageHistory']>;
}) {
    return (
        <Panel
            title={t('Usage over the last 30 days')}
            description={t(
                "Bandwidth from your website, email and FTP logs; disk from each day's last measurement; CPU and RAM from everything your account runs (PHP, Node.js and Python apps, background processes, Redis, cron jobs and SSH sessions), measured every 5 minutes.",
            )}
        >
            <div className="grid gap-8 lg:grid-cols-2">
                <DailyBars
                    title={t('Bandwidth per day')}
                    points={history.map((point) => ({
                        date: point.date,
                        value: point.bandwidth_bytes,
                    }))}
                    format={formatBytes}
                />
                <DailyBars
                    title={t('Disk used')}
                    points={history.map((point) => ({
                        date: point.date,
                        value: point.disk_kb,
                    }))}
                    format={(kilobytes) => formatBytes(kilobytes * 1024)}
                />
                <DailyBars
                    title={t('CPU per day')}
                    points={history.map((point) => ({
                        date: point.date,
                        value: point.cpu_ms,
                    }))}
                    format={formatCpuTime}
                />
                <DailyBars
                    title={t('Peak RAM')}
                    points={history.map((point) => ({
                        date: point.date,
                        value: point.memory_peak_mb,
                    }))}
                    format={formatMegabytes}
                />
            </div>
        </Panel>
    );
}

function ResellerPanel({ limits }: { limits: ResellerLimits }) {
    return (
        <Panel
            title={t('Reseller allowance')}
            description={
                limits.package === null
                    ? t(
                          'No reseller package: you can create accounts and give out quota without limits.',
                      )
                    : limits.oversell
                      ? t(
                            'Package :package · overselling on: account packages may add up to more than the allowance.',
                            { package: limits.package },
                        )
                      : t('Package :package.', { package: limits.package })
            }
            action={
                <PanelLink href={resellerAccountsIndex()}>
                    {t('Manage accounts')}
                </PanelLink>
            }
        >
            <ResellerUsage limits={limits} />
        </Panel>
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
                label={t('Not answering')}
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
                label={t('On two servers')}
                footer={
                    stats.clashes === 0
                        ? t('Every domain has one server')
                        : t('Choose which one answers')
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
    workers: tk('Background processes'),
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

const toneStyles = {
    blue: 'bg-chart-1/12 text-chart-1',
    purple: 'bg-chart-2/12 text-chart-2',
    teal: 'bg-chart-3/12 text-chart-3',
    orange: 'bg-chart-4/12 text-chart-4',
};

function StatCard({
    icon: Icon,
    tone,
    value,
    label,
    footer,
    footerTone,
}: {
    icon: LucideIcon;
    tone: keyof typeof toneStyles;
    value: number;
    label: string;
    footer?: string;
    footerTone?: 'good' | 'bad';
}) {
    return (
        <article className="flex flex-col gap-4 rounded-2xl border bg-card p-4 shadow-card sm:p-5">
            <div className="flex flex-col items-start gap-3 sm:flex-row sm:items-center sm:gap-4">
                <span
                    className={cn(
                        'flex size-11 shrink-0 items-center justify-center rounded-full sm:size-14',
                        toneStyles[tone],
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
            {footer !== undefined && (
                <p
                    className={cn(
                        'truncate text-[13px] font-medium',
                        footerTone === 'good' && 'text-success',
                        footerTone === 'bad' && 'text-destructive-foreground',
                        footerTone === undefined && 'text-muted-foreground',
                    )}
                >
                    {footer}
                </p>
            )}
        </article>
    );
}

function ServerUnavailable({ error }: { error: string | null }) {
    return (
        <div className="flex items-start gap-3 rounded-xl bg-destructive/8 p-4 text-sm">
            <AlertTriangle className="mt-0.5 size-5 shrink-0 text-destructive-foreground" />
            <div>
                <p className="font-semibold text-destructive-foreground">
                    {t('Server info unavailable')}
                </p>
                <p className="text-muted-foreground">
                    {error ?? t('The agent sent no data.')}
                </p>
            </div>
        </div>
    );
}

/** The load of the last minute, in percent of what the cores can do. */
function cpuLoad(info: SystemInfo): number {
    return Math.min(
        100,
        Math.round((info.load[0] / Math.max(1, info.cpu.cores)) * 100),
    );
}

/** CPU, memory and disk of the server: they need attention sooner than a quota. */
function resourceTone(share: number): BarTone {
    return share >= 90 ? 'danger' : share >= 75 ? 'warning' : 'normal';
}

/** The server at a glance, beside an administrator's features. */
function ServerCard({
    result,
    address,
}: {
    result?: SystemInfoResult;
    address: string | null;
}) {
    if (!result) {
        return null;
    }

    if (result.error !== null || result.data === null) {
        return <ServerUnavailable error={result.error} />;
    }

    const info = result.data;
    const cpu = cpuLoad(info);

    return (
        <InfoCard
            title={t('Server')}
            footer={
                info.simulated &&
                t(
                    'Simulated data: the agent is running in local development mode.',
                )
            }
        >
            <InfoRow label={t('Hostname')}>{info.hostname}</InfoRow>
            {address && <InfoRow label={t('IP address')}>{address}</InfoRow>}
            <InfoRow
                label={t('System')}
                title={t('kernel :version', { version: info.os.kernel })}
            >
                {info.os.name} {info.os.version}
            </InfoRow>
            <InfoRow label="RAYXO">{info.agent_version}</InfoRow>
            <InfoRow label={t('Uptime')}>
                {formatUptime(info.uptime_seconds)}
            </InfoRow>
            <MeterRow label="CPU" share={cpu} tone={resourceTone}>
                {cpu}%{' '}
                <span className="font-normal text-muted-foreground">
                    {tc('of :count CPU|of :count CPUs', info.cpu.cores)}
                </span>
            </MeterRow>
            <MeterRow
                label={t('Memory')}
                share={quotaShare(info.memory.used_mb, info.memory.total_mb)}
                tone={resourceTone}
            >
                <UsedOfLimit
                    used={info.memory.used_mb}
                    limit={info.memory.total_mb}
                    format={formatMegabytes}
                />
            </MeterRow>
            <MeterRow
                label={t('Disk :mount', { mount: info.disk.mount })}
                share={quotaShare(info.disk.used_gb, info.disk.total_gb)}
                tone={resourceTone}
            >
                <UsedOfLimit
                    used={info.disk.used_gb * 1024}
                    limit={info.disk.total_gb * 1024}
                    format={formatMegabytes}
                />
            </MeterRow>
        </InfoCard>
    );
}

/** Accounts, domains and tasks of the whole server. */
function SummaryCard({ stats }: { stats: NonNullable<Props['stats']> }) {
    const { accounts, domains, tasks } = stats;

    return (
        <InfoCard title={t('Summary')}>
            {accounts && (
                <InfoRow label={t('Accounts')}>
                    {t(':active active · :suspended suspended', {
                        active: accounts.active ?? 0,
                        suspended: accounts.suspended ?? 0,
                    })}
                </InfoRow>
            )}
            {domains && (
                <InfoRow label={t('Domains')}>
                    {t(':active active · :failed failed', {
                        active: domains.active ?? 0,
                        failed: domains.failed ?? 0,
                    })}
                </InfoRow>
            )}
            {tasks && (
                <>
                    <InfoRow label={t('Running Tasks')}>
                        {tasks.active.toLocaleString(intlLocale())}
                    </InfoRow>
                    <InfoRow label={t('Failed Tasks (24 hours)')}>
                        <Link
                            href={tasksIndex()}
                            className={cn(
                                'hover:underline',
                                tasks.failed_24h === 0
                                    ? 'text-success'
                                    : 'text-destructive-foreground',
                            )}
                        >
                            {tasks.failed_24h.toLocaleString(intlLocale())}
                        </Link>
                    </InfoRow>
                </>
            )}
        </InfoCard>
    );
}

/** The server programs RAYXO runs and their versions. */
function SoftwareCard({ result }: { result?: SystemInfoResult }) {
    const software = result?.data?.software ?? [];

    if (software.length === 0) {
        return null;
    }

    return (
        <InfoCard title={t('Software')}>
            {software.map((program) => (
                <InfoRow key={program.name} label={program.name}>
                    {program.version}
                </InfoRow>
            ))}
        </InfoCard>
    );
}

function PreviousLoginRow({ login }: { login: PreviousLogin }) {
    if (!login) {
        return null;
    }

    return (
        <InfoRow label={t('Previous login')}>
            {login.ip_address}
            <time
                dateTime={login.created_at}
                className="block text-xs font-normal text-muted-foreground"
            >
                {formatRelative(login.created_at)}
            </time>
        </InfoRow>
    );
}

function NameserversRow({ nameservers }: { nameservers: string[] }) {
    return (
        <InfoRow label={t('Nameservers')}>
            {nameservers.map((nameserver) => (
                <span key={nameserver} className="block">
                    {nameserver}
                </span>
            ))}
        </InfoRow>
    );
}

/** The facts of a hosting account. */
function AccountCard({
    account,
    limits,
    domains,
}: {
    account: AccountFacts;
    limits: AccountLimits;
    domains?: StatusCounts;
}) {
    const { auth } = usePage().props;
    const domain = account.main_domain;
    const failed = domains?.failed ?? 0;
    const pending = domains?.pending ?? 0;

    return (
        <InfoCard
            title={t('Account information')}
            header={<UserInfo user={auth.user} showEmail />}
        >
            <InfoRow label={t('Main domain')}>
                {domain ? domain.display_name : t('None yet')}
            </InfoRow>
            {failed > 0 && (
                <InfoRow label={t('Domains')}>
                    <Link
                        href={domainsIndex()}
                        className="text-destructive-foreground hover:underline"
                    >
                        {t(':active active · :failed failed', {
                            active: domains?.active ?? 0,
                            failed,
                        })}
                    </Link>
                </InfoRow>
            )}
            {pending > 0 && (
                <InfoRow label={t('Being Set Up')}>
                    {pending.toLocaleString(intlLocale())}
                </InfoRow>
            )}
            <InfoRow label="SSL">
                {domain?.ssl_active ? (
                    <span className="text-success">{t('Active')}</span>
                ) : limits.ssl ? (
                    t('None yet')
                ) : (
                    t('Not included')
                )}
            </InfoRow>
            {account.ip_address && (
                <InfoRow label={t('IP address')}>{account.ip_address}</InfoRow>
            )}
            <NameserversRow nameservers={account.nameservers} />
            <InfoRow label={t('Home folder')}>{account.home}</InfoRow>
            <PreviousLoginRow login={account.previous_login} />
        </InfoCard>
    );
}

/** The facts of a reseller. */
function ResellerCard({
    account,
    accounts,
    limits,
}: {
    account: ResellerFacts;
    accounts?: StatusCounts;
    limits?: ResellerLimits;
}) {
    const { auth } = usePage().props;

    return (
        <InfoCard
            title={t('Account information')}
            header={<UserInfo user={auth.user} showEmail />}
        >
            {accounts && (
                <InfoRow label={t('Accounts')}>
                    {t(':active active · :suspended suspended', {
                        active: accounts.active ?? 0,
                        suspended: accounts.suspended ?? 0,
                    })}
                </InfoRow>
            )}
            {limits && (
                <InfoRow label={t('Package')}>
                    {limits.package ?? t('Unlimited')}
                </InfoRow>
            )}
            <NameserversRow nameservers={account.nameservers} />
            <PreviousLoginRow login={account.previous_login} />
        </InfoCard>
    );
}

function ServerPanel({ result }: { result?: SystemInfoResult }) {
    if (!result) {
        return null;
    }

    if (result.error !== null || result.data === null) {
        return <ServerUnavailable error={result.error} />;
    }

    const info = result.data;
    const cpu = cpuLoad(info);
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
        <InfoCard title={t('Right now')}>
            <InfoRow label="CPU">
                {usage.cpu.toLocaleString(intlLocale())}%{' '}
                <span className="font-normal text-muted-foreground">
                    {tc('of :count CPU|of :count CPUs', usage.cpus)}
                </span>
            </InfoRow>
            <InfoRow label="RAM">{formatBytes(usage.memory)}</InfoRow>
            <InfoRow label={t('Processes')}>{usage.processes}</InfoRow>
        </InfoCard>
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
    'domain.ssl_missing': LockOpen,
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

/** What the usage card always shows; the rest only while the package limits it. */
const mainQuotas: QuotaKey[] = [
    'disk_mb',
    'bandwidth_mb',
    'domains',
    'email_accounts',
    'databases',
];

/**
 * What the account uses of its package. The server measures disk space and
 * inodes periodically, and only once disk quotas are enabled on it.
 */
function UsageCard({ limits }: { limits: AccountLimits }) {
    const quotaInactive = limits.quota_enabled === false;
    const keys = quotaKeys.filter(
        (key) => mainQuotas.includes(key) || limits.quotas[key].limit !== null,
    );

    return (
        <InfoCard
            title={
                limits.package === null
                    ? t('Usage')
                    : t('Usage · :package', { package: limits.package })
            }
            footer={
                quotaInactive
                    ? t(
                          'Disk quotas are not active on this server yet; usage is not measured.',
                      )
                    : limits.measured_at
                      ? t('Disk measured :time', {
                            time: formatRelative(limits.measured_at),
                        })
                      : t('Disk usage has not been measured yet.')
            }
        >
            {keys.map((key) => {
                const onDisk = key === 'disk_mb' || key === 'inodes';
                const { limit } = limits.quotas[key];
                const used =
                    onDisk && quotaInactive ? null : limits.quotas[key].used;

                return (
                    <MeterRow
                        key={key}
                        label={quotaLabel(key)}
                        share={quotaShare(used, limit)}
                        // Only disk space and inodes are worth a warning
                        // before they run out: the server refuses writes.
                        tone={onDisk ? quotaTone : reachedTone}
                    >
                        <UsedOfLimit
                            used={used}
                            limit={limit}
                            format={
                                key === 'disk_mb' || key === 'bandwidth_mb'
                                    ? formatMegabytes
                                    : undefined
                            }
                        />
                    </MeterRow>
                );
            })}
        </InfoCard>
    );
}

/** A quantity the account may use up: marked once there is no room left. */
function reachedTone(share: number): BarTone {
    return share >= 100 ? 'warning' : 'normal';
}

/** A quantity of the reseller's allowance, with a bar while it is limited. */
function UsageBar({
    label,
    used,
    limit,
    format,
}: {
    label: string;
    used: number | null;
    limit: number | null;
    format?: (value: number) => string;
}) {
    const share = quotaShare(used, limit);

    return (
        <div className="space-y-2">
            <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="font-medium">{label}</span>
                <span className="font-semibold">
                    <UsedOfLimit used={used} limit={limit} format={format} />
                </span>
            </div>
            {share !== undefined && (
                <MeterBar label={label} share={share} tone={quotaTone(share)} />
            )}
        </div>
    );
}
