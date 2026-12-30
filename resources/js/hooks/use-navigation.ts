import { usePage } from '@inertiajs/react';
import {
    Archive,
    ArrowLeftRight,
    Activity,
    Blocks,
    BrickWall,
    Bug,
    ChartColumn,
    Boxes,
    Clock,
    GitBranch,
    Cpu,
    FileCode,
    FileCog,
    Database,
    DatabaseBackup,
    DatabaseZap,
    FolderOpen,
    FolderUp,
    Globe,
    History,
    House,
    LifeBuoy,
    Megaphone,
    Milestone,
    ListChecks,
    Mail,
    MailSearch,
    MailWarning,
    Network,
    Newspaper,
    Package,
    PackageOpen,
    Palette,
    Repeat,
    ScrollText,
    SearchCheck,
    Server,
    Settings,
    ShieldBan,
    ShieldCheck,
    SlidersHorizontal,
    SquareTerminal,
    Terminal,
    Users,
    Waypoints,
} from 'lucide-react';
import { t } from '@/lib/i18n';
import { dashboard } from '@/routes';
import { index as appsIndex } from '@/routes/apps';
import { index as backupsIndex } from '@/routes/backups';
import { index as cronJobsIndex } from '@/routes/cron-jobs';
import { index as workersIndex } from '@/routes/workers';
import { index as gitIndex } from '@/routes/git';
import { index as databasesIndex } from '@/routes/databases';
import { index as postgresIndex } from '@/routes/postgres';
import { index as redisIndex } from '@/routes/redis';
import { index as dnsIndex } from '@/routes/dns';
import { index as accountsIndex } from '@/routes/admin/accounts';
import { index as auditLogsIndex } from '@/routes/admin/audit-logs';
import { index as bruteForceIndex } from '@/routes/admin/brute-force';
import { index as firewallIndex } from '@/routes/admin/firewall';
import { index as serverBackupsIndex } from '@/routes/admin/backups';
import { index as transfersIndex } from '@/routes/admin/transfers';
import { index as adminWordpressIndex } from '@/routes/admin/wordpress';
import { index as ipAddressesIndex } from '@/routes/admin/ip-addresses';
import { index as loginHistoryIndex } from '@/routes/admin/login-history';
import { index as adminDnsIndex } from '@/routes/admin/dns';
import { index as dnsClusterIndex } from '@/routes/admin/dns-cluster';
import { check as dnsServerCheck } from '@/routes/admin/dns-server';
import { index as dnsServerDomainsIndex } from '@/routes/admin/dns-server/domains';
import { index as dnsServerServersIndex } from '@/routes/admin/dns-server/servers';
import { index as mailQueueIndex } from '@/routes/admin/mail-queue';
import { index as adminEmailDeliveryIndex } from '@/routes/admin/email-delivery';
import { index as packagesIndex } from '@/routes/admin/packages';
import { index as processesIndex } from '@/routes/admin/processes';
import { index as resellerPackagesIndex } from '@/routes/admin/reseller-packages';
import { index as serverSettingsIndex } from '@/routes/admin/server-settings';
import { index as antivirusIndex } from '@/routes/admin/antivirus';
import { index as securityAuditIndex } from '@/routes/admin/security-audit';
import { index as softwareIndex } from '@/routes/admin/software';
import { index as servicesIndex } from '@/routes/admin/services';
import { index as statisticsIndex } from '@/routes/admin/statistics';
import { index as systemFilesIndex } from '@/routes/admin/system-files';
import { index as websiteConfigsIndex } from '@/routes/admin/website-configs';
import { index as tasksIndex } from '@/routes/admin/tasks';
import { index as resellerAccountsIndex } from '@/routes/reseller/accounts';
import { index as resellerBackupsIndex } from '@/routes/reseller/backups';
import { edit as resellerBrandingEdit } from '@/routes/reseller/branding';
import { index as resellerDnsTemplateIndex } from '@/routes/reseller/dns-template';
import { index as resellerIpAddressesIndex } from '@/routes/reseller/ip-addresses';
import { index as resellerLoginHistoryIndex } from '@/routes/reseller/login-history';
import { index as resellerEmailDeliveryIndex } from '@/routes/reseller/email-delivery';
import { index as resellerOwnPackagesIndex } from '@/routes/reseller/packages';
import { index as resellerStatisticsIndex } from '@/routes/reseller/statistics';
import { index as domainsIndex } from '@/routes/domains';
import { index as emailIndex } from '@/routes/email';
import { index as emailDeliveryIndex } from '@/routes/email-delivery';
import { index as announcementsIndex } from '@/routes/announcements';
import { index as filesIndex } from '@/routes/files';
import { index as ftpIndex } from '@/routes/ftp';
import { edit as profileEdit } from '@/routes/profile';
import { index as redirectsIndex } from '@/routes/redirects';
import { index as sshIndex } from '@/routes/ssh';
import { index as terminalIndex } from '@/routes/terminal';
import { index as ticketsIndex } from '@/routes/tickets';
import { index as wordpressIndex } from '@/routes/wordpress';
import type { NavItem } from '@/types';

export type NavSection = {
    label: string;
    items: NavItem[];
};

/** The color of a group's icons on the dashboard. */
export type FeatureTone =
    | 'blue'
    | 'purple'
    | 'teal'
    | 'orange'
    | 'pink'
    | 'neutral';

/** Pages that belong together, as the dashboard shows them: a card of icons. */
export type FeatureGroup = {
    label: string;
    tone: FeatureTone;
    /** How many icons fit side by side; the groups of a row add up to 6. */
    columns: 2 | 3 | 4 | 6;
    /** For a group with more icons side by side than its width has columns. */
    iconsPerRow?: 4 | 5;
    items: NavItem[];
};

/**
 * The menu for the signed-in account's role, or of a DNS server, which has
 * only its administrator. The sidebar, the dock and the
 * search all read it, so they always offer the same pages, in the same
 * order. Only pages that exist are listed; new features add their entry here,
 * and to the group of the dashboard they belong to.
 */
export function useNavigation(): {
    sections: NavSection[];
    featureGroups: FeatureGroup[];
    dockItems: NavItem[];
    allItems: NavItem[];
} {
    const { auth, server_mode } = usePage().props;
    const role = auth.user.role;

    const dashboardItem: NavItem = {
        title: t('Dashboard'),
        href: dashboard(),
        icon: House,
    };

    const ticketsItem: NavItem = {
        title: t('Tickets'),
        href: ticketsIndex(),
        icon: LifeBuoy,
    };

    const announcementsItem: NavItem = {
        title: t('Mass messages'),
        href: announcementsIndex(),
        icon: Megaphone,
    };

    const settingsItem: NavItem = {
        title: t('Account settings'),
        href: profileEdit(),
        icon: Settings,
    };

    const sections: NavSection[] = [];
    const featureGroups: FeatureGroup[] = [];

    if (server_mode === 'dns-server') {
        sections.push(
            {
                label: t('Menu'),
                items: [
                    dashboardItem,
                    {
                        title: t('Servers'),
                        href: dnsServerServersIndex(),
                        icon: Server,
                    },
                    {
                        title: t('Domain names'),
                        href: dnsServerDomainsIndex(),
                        icon: Globe,
                    },
                    {
                        title: t('Check a domain'),
                        href: dnsServerCheck(),
                        icon: SearchCheck,
                    },
                ],
            },
            {
                label: t('Server'),
                items: [
                    {
                        title: t('Server Settings'),
                        href: serverSettingsIndex(),
                        icon: SlidersHorizontal,
                    },
                    {
                        title: t('Audit Log'),
                        href: auditLogsIndex(),
                        icon: ScrollText,
                    },
                    {
                        title: t('Login History'),
                        href: loginHistoryIndex(),
                        icon: History,
                    },
                ],
            },
        );
    } else if (role === 'admin') {
        const accounts: NavItem = {
            title: t('Accounts'),
            href: accountsIndex(),
            icon: Users,
        };
        const adminDns: NavItem = {
            title: 'DNS',
            href: adminDnsIndex(),
            icon: Network,
        };
        const dnsCluster: NavItem = {
            title: t('DNS cluster'),
            href: dnsClusterIndex(),
            icon: Waypoints,
        };
        const packages: NavItem = {
            title: t('Packages'),
            href: packagesIndex(),
            icon: Package,
        };
        const resellerPackages: NavItem = {
            title: t('Reseller Packages'),
            href: resellerPackagesIndex(),
            icon: Boxes,
        };
        const statistics: NavItem = {
            title: t('Statistics'),
            href: statisticsIndex(),
            icon: ChartColumn,
        };
        const tasks: NavItem = {
            title: t('Tasks'),
            href: tasksIndex(),
            icon: ListChecks,
        };
        const auditLog: NavItem = {
            title: t('Audit Log'),
            href: auditLogsIndex(),
            icon: ScrollText,
        };
        const loginHistory: NavItem = {
            title: t('Login History'),
            href: loginHistoryIndex(),
            icon: History,
        };
        const services: NavItem = {
            title: t('Services'),
            href: servicesIndex(),
            icon: Activity,
        };
        const processes: NavItem = {
            title: t('Processes'),
            href: processesIndex(),
            icon: Cpu,
        };
        const bruteForce: NavItem = {
            title: t('Brute-force'),
            href: bruteForceIndex(),
            icon: ShieldBan,
        };
        const firewall: NavItem = {
            title: t('Firewall'),
            href: firewallIndex(),
            icon: BrickWall,
        };
        const antivirus: NavItem = {
            title: t('Antivirus'),
            href: antivirusIndex(),
            icon: Bug,
        };
        const securityAudit: NavItem = {
            title: t('Security audit'),
            href: securityAuditIndex(),
            icon: ShieldCheck,
        };
        const software: NavItem = {
            title: t('Software'),
            href: softwareIndex(),
            icon: PackageOpen,
        };
        const mailQueue: NavItem = {
            title: t('Mail Queue'),
            href: mailQueueIndex(),
            icon: MailWarning,
        };
        const emailDelivery: NavItem = {
            title: t('Email Delivery'),
            href: adminEmailDeliveryIndex(),
            icon: MailSearch,
        };
        const ipAddresses: NavItem = {
            title: t('IP addresses'),
            href: ipAddressesIndex(),
            icon: Network,
        };
        const websiteConfigs: NavItem = {
            title: t('Website Config'),
            href: websiteConfigsIndex(),
            icon: FileCode,
        };
        const systemFiles: NavItem = {
            title: t('Config Files'),
            href: systemFilesIndex(),
            icon: FileCog,
        };
        const serverSettings: NavItem = {
            title: t('Server Settings'),
            href: serverSettingsIndex(),
            icon: SlidersHorizontal,
        };
        const serverBackups: NavItem = {
            title: t('Backups'),
            href: serverBackupsIndex(),
            icon: Archive,
        };
        const transfers: NavItem = {
            title: t('Transfers'),
            href: transfersIndex(),
            icon: ArrowLeftRight,
        };
        const adminWordpress: NavItem = {
            title: 'WordPress',
            href: adminWordpressIndex(),
            icon: Newspaper,
        };

        sections.push(
            {
                label: t('Menu'),
                items: [
                    dashboardItem,
                    accounts,
                    packages,
                    resellerPackages,
                    adminDns,
                    statistics,
                    adminWordpress,
                    ticketsItem,
                    announcementsItem,
                ],
            },
            {
                label: t('Server'),
                items: [
                    services,
                    processes,
                    bruteForce,
                    firewall,
                    antivirus,
                    securityAudit,
                    software,
                    mailQueue,
                    emailDelivery,
                    ipAddresses,
                    dnsCluster,
                    serverBackups,
                    transfers,
                    serverSettings,
                    websiteConfigs,
                    systemFiles,
                    tasks,
                    auditLog,
                    loginHistory,
                ],
            },
        );

        featureGroups.push(
            {
                label: t('Accounts & customers'),
                tone: 'blue',
                columns: 6,
                items: [
                    accounts,
                    packages,
                    resellerPackages,
                    statistics,
                    ticketsItem,
                    announcementsItem,
                ],
            },
            {
                label: t('Server'),
                tone: 'purple',
                columns: 6,
                items: [
                    services,
                    processes,
                    software,
                    mailQueue,
                    emailDelivery,
                    serverSettings,
                    websiteConfigs,
                    systemFiles,
                ],
            },
            {
                label: t('Security'),
                tone: 'orange',
                columns: 3,
                iconsPerRow: 4,
                items: [firewall, bruteForce, antivirus, securityAudit],
            },
            {
                label: t('Network'),
                tone: 'teal',
                columns: 3,
                items: [adminDns, dnsCluster, ipAddresses],
            },
            {
                label: t('Websites & data'),
                tone: 'pink',
                columns: 3,
                items: [adminWordpress, serverBackups, transfers],
            },
            {
                label: t('History'),
                tone: 'neutral',
                columns: 3,
                items: [tasks, auditLog, loginHistory],
            },
        );
    } else if (role === 'user') {
        const domains: NavItem = {
            title: t('Domain names'),
            href: domainsIndex(),
            icon: Globe,
        };

        const dns: NavItem = {
            title: 'DNS',
            href: dnsIndex(),
            icon: Network,
        };
        const email: NavItem = {
            title: t('Email'),
            href: emailIndex(),
            icon: Mail,
        };
        const emailDelivery: NavItem = {
            title: t('Email Delivery'),
            href: emailDeliveryIndex(),
            icon: MailSearch,
        };
        const databases: NavItem = {
            title: t('MariaDB databases'),
            href: databasesIndex(),
            icon: Database,
        };
        const redis: NavItem = {
            title: 'Redis',
            href: redisIndex(),
            icon: DatabaseZap,
        };
        const postgres: NavItem = {
            title: 'PostgreSQL',
            href: postgresIndex(),
            icon: DatabaseBackup,
        };
        const files: NavItem = {
            title: t('File Manager'),
            href: filesIndex(),
            icon: FolderOpen,
        };
        const wordpress: NavItem = {
            title: 'WordPress',
            href: wordpressIndex(),
            icon: Newspaper,
        };
        const apps: NavItem = {
            title: t('Apps'),
            href: appsIndex(),
            icon: Blocks,
        };
        const ftp: NavItem = {
            title: 'FTP',
            href: ftpIndex(),
            icon: FolderUp,
        };
        const ssh: NavItem = {
            title: 'SSH',
            href: sshIndex(),
            icon: SquareTerminal,
        };
        const terminal: NavItem = {
            title: t('Terminal'),
            href: terminalIndex(),
            icon: Terminal,
        };
        const git: NavItem = {
            title: 'Git',
            href: gitIndex(),
            icon: GitBranch,
        };
        const cronJobs: NavItem = {
            title: t('Cron Jobs'),
            href: cronJobsIndex(),
            icon: Clock,
        };
        const workers: NavItem = {
            title: t('Background processes'),
            href: workersIndex(),
            icon: Repeat,
        };
        const redirects: NavItem = {
            title: t('Redirects'),
            href: redirectsIndex(),
            icon: Milestone,
        };
        const backups: NavItem = {
            title: t('Backups'),
            href: backupsIndex(),
            icon: Archive,
        };

        sections.push({
            label: t('Menu'),
            items: [
                dashboardItem,
                domains,
                dns,
                email,
                emailDelivery,
                files,
                wordpress,
                apps,
                git,
                databases,
                redis,
                postgres,
                ftp,
                ssh,
                // The account's SSH shell, so only while it has one.
                ...(auth.terminal ? [terminal] : []),
                cronJobs,
                workers,
                redirects,
                backups,
                ticketsItem,
            ],
        });

        featureGroups.push(
            {
                label: t('Websites & domains'),
                tone: 'blue',
                columns: 6,
                items: [domains, dns, wordpress, apps, git, redirects],
            },
            {
                label: t('Files & email'),
                tone: 'orange',
                columns: 4,
                iconsPerRow: 5,
                items: [files, ftp, backups, email, emailDelivery],
            },
            {
                label: t('Help'),
                tone: 'pink',
                columns: 2,
                items: [ticketsItem, settingsItem],
            },
            {
                label: t('Databases'),
                tone: 'teal',
                columns: 3,
                items: [{ ...databases, title: 'MariaDB' }, postgres, redis],
            },
            {
                label: t('Advanced'),
                tone: 'purple',
                columns: 3,
                iconsPerRow: 4,
                items: [
                    ...(auth.terminal ? [terminal] : []),
                    ssh,
                    cronJobs,
                    workers,
                ],
            },
        );
    } else if (role === 'reseller') {
        const accounts: NavItem = {
            title: t('Accounts'),
            href: resellerAccountsIndex(),
            icon: Users,
        };
        const packages: NavItem = {
            title: t('Packages'),
            href: resellerOwnPackagesIndex(),
            icon: Package,
        };
        const statistics: NavItem = {
            title: t('Statistics'),
            href: resellerStatisticsIndex(),
            icon: ChartColumn,
        };
        const backups: NavItem = {
            title: t('Backups'),
            href: resellerBackupsIndex(),
            icon: Archive,
        };
        const ipAddresses: NavItem = {
            title: t('IP addresses'),
            href: resellerIpAddressesIndex(),
            icon: Network,
        };
        const branding: NavItem = {
            title: t('Branding'),
            href: resellerBrandingEdit(),
            icon: Palette,
        };
        const dnsTemplate: NavItem = {
            title: t('DNS template'),
            href: resellerDnsTemplateIndex(),
            icon: Network,
        };
        const loginHistory: NavItem = {
            title: t('Login History'),
            href: resellerLoginHistoryIndex(),
            icon: History,
        };
        const emailDelivery: NavItem = {
            title: t('Email Delivery'),
            href: resellerEmailDeliveryIndex(),
            icon: MailSearch,
        };

        sections.push({
            label: t('Menu'),
            items: [
                dashboardItem,
                accounts,
                packages,
                statistics,
                backups,
                ipAddresses,
                branding,
                dnsTemplate,
                emailDelivery,
                loginHistory,
                ticketsItem,
                announcementsItem,
            ],
        });

        featureGroups.push(
            {
                label: t('Accounts & customers'),
                tone: 'blue',
                columns: 6,
                items: [
                    accounts,
                    packages,
                    statistics,
                    backups,
                    ticketsItem,
                    announcementsItem,
                ],
            },
            {
                label: t('Brand & network'),
                tone: 'purple',
                columns: 3,
                items: [branding, dnsTemplate, ipAddresses],
            },
            {
                label: t('Account'),
                tone: 'neutral',
                columns: 3,
                items: [emailDelivery, loginHistory, settingsItem],
            },
        );
    } else {
        sections.push({ label: t('Menu'), items: [dashboardItem] });
    }

    // A page that is in the menu but in no group is still on the dashboard.
    const grouped = new Set(
        featureGroups.flatMap((group) => group.items.map((item) => item.href)),
    );
    const ungrouped = sections
        .flatMap((section) => section.items)
        .filter((item) => item !== dashboardItem && !grouped.has(item.href));

    if (featureGroups.length > 0 && ungrouped.length > 0) {
        featureGroups.push({
            label: t('More'),
            tone: 'neutral',
            columns: 6,
            items: ungrouped,
        });
    }

    sections.push({ label: t('Account'), items: [settingsItem] });

    const allItems = sections.flatMap((section) => section.items);

    return { sections, featureGroups, dockItems: allItems, allItems };
}
