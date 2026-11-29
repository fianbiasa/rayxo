import { Head } from '@inertiajs/react';
import { DailyBars } from '@/components/daily-bars';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { formatBytes, formatCpuTime, formatMegabytes } from '@/lib/format';
import { intlLocale, t } from '@/lib/i18n';
import type { AccountScope } from '@/lib/scoped-routes';

type HistoryPoint = {
    date: string;
    bandwidth_bytes: number;
    disk_kb: number | null;
    cpu_ms: number;
    memory_peak_mb: number | null;
};

type Props = {
    scope: AccountScope;
    totals: { bandwidth_bytes: number; disk_kb: number; accounts: number };
    history: HistoryPoint[];
    topBandwidth: {
        id: number;
        username: string;
        bytes: number;
        limit_mb: number | null;
    }[];
    topDisk: {
        id: number;
        username: string;
        disk_kb: number;
        limit_mb: number | null;
    }[];
};

const formatKilobytes = (kilobytes: number) => formatBytes(kilobytes * 1024);

export default function Statistics({
    scope,
    totals,
    history,
    topBandwidth,
    topDisk,
}: Props) {
    return (
        <>
            <Head title={t('Statistics')} />

            <PageHeader
                title={t('Statistics')}
                description={
                    scope === 'admin'
                        ? t(
                              'Bandwidth, disk, CPU and RAM usage of every hosting account on this server.',
                          )
                        : t(
                              'Bandwidth, disk, CPU and RAM usage of your hosting accounts.',
                          )
                }
            />

            <section className="grid gap-3 sm:grid-cols-3 sm:gap-5">
                <Stat
                    label={t('Bandwidth this month')}
                    value={formatBytes(totals.bandwidth_bytes)}
                />
                <Stat
                    label={t('Disk used')}
                    value={formatKilobytes(totals.disk_kb)}
                />
                <Stat
                    label={t('Hosting accounts')}
                    value={totals.accounts.toLocaleString(intlLocale())}
                />
            </section>

            <Panel
                title={t('Last 30 days')}
                description={t(
                    "Bandwidth from the website, email and FTP logs; disk from each day's last measurement; CPU and RAM from PHP, cron jobs and SSH sessions, measured every 5 minutes. Peak RAM is each account's peak, added up.",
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
                        format={formatKilobytes}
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

            <div className="grid gap-6 lg:grid-cols-2">
                <Panel flush title={t('Top bandwidth this month')}>
                    <Ranking
                        rows={topBandwidth.map((row) => ({
                            id: row.id,
                            username: row.username,
                            value: formatBytes(row.bytes),
                            limit:
                                row.limit_mb === null
                                    ? null
                                    : formatMegabytes(row.limit_mb),
                            over:
                                row.limit_mb !== null &&
                                row.bytes > row.limit_mb * 1048576,
                        }))}
                        empty={t('No bandwidth recorded this month yet.')}
                    />
                </Panel>
                <Panel flush title={t('Top disk usage')}>
                    <Ranking
                        rows={topDisk.map((row) => ({
                            id: row.id,
                            username: row.username,
                            value: formatKilobytes(row.disk_kb),
                            limit:
                                row.limit_mb === null
                                    ? null
                                    : formatMegabytes(row.limit_mb),
                            over:
                                row.limit_mb !== null &&
                                row.disk_kb > row.limit_mb * 1024,
                        }))}
                        empty={t("Disk usage hasn't been measured yet.")}
                    />
                </Panel>
            </div>
        </>
    );
}

function Stat({ label, value }: { label: string; value: string }) {
    return (
        <article className="rounded-2xl border bg-card p-5 shadow-card">
            <div className="text-[26px] leading-none font-extrabold tracking-tight">
                {value}
            </div>
            <div className="mt-2 text-sm text-muted-foreground">{label}</div>
        </article>
    );
}

function Ranking({
    rows,
    empty,
}: {
    rows: {
        id: number;
        username: string;
        value: string;
        limit: string | null;
        over: boolean;
    }[];
    empty: string;
}) {
    if (rows.length === 0) {
        return (
            <p className="px-6 pt-2 pb-6 text-sm text-muted-foreground">
                {empty}
            </p>
        );
    }

    return (
        <div className="overflow-x-auto">
            <table className={tableStyles.table}>
                <thead className={tableStyles.head}>
                    <tr>
                        <th className={`${tableStyles.th} w-10`}>#</th>
                        <th className={tableStyles.th}>{t('Account')}</th>
                        <th className={tableStyles.th}>{t('Usage')}</th>
                        <th className={tableStyles.th}>{t('Limit')}</th>
                    </tr>
                </thead>
                <tbody className="divide-y">
                    {rows.map((row, index) => (
                        <tr key={row.id} className={tableStyles.row}>
                            <td
                                className={`${tableStyles.td} text-muted-foreground`}
                            >
                                {index + 1}
                            </td>
                            <td className={tableStyles.td}>
                                <code className="font-mono">
                                    {row.username}
                                </code>
                            </td>
                            <td
                                className={`${tableStyles.td} font-semibold whitespace-nowrap`}
                            >
                                {row.value}
                                {row.over && (
                                    <span className="ml-2 text-xs font-medium text-destructive">
                                        {t('over the limit')}
                                    </span>
                                )}
                            </td>
                            <td
                                className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                            >
                                {row.limit ?? t('Unlimited')}
                            </td>
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    );
}
