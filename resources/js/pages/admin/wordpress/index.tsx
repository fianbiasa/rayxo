import { Head, Link } from '@inertiajs/react';
import { Newspaper } from 'lucide-react';
import { PageHeader } from '@/components/page-header';
import { Pagination } from '@/components/pagination';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { formatDateTime } from '@/lib/format';
import { t, tc, tk } from '@/lib/i18n';
import type { TranslationKey } from '@/lib/i18n';
import { index } from '@/routes/admin/wordpress';
import type { Paginated } from '@/types';

type SiteRow = {
    id: number;
    account: string;
    url: string;
    status: 'installing' | 'active' | 'failed' | 'deleting';
    version: string | null;
    core_update: string | null;
    extension_updates: number;
    auto_update: 'off' | 'minor' | 'all';
    is_staging: boolean;
    error: string | null;
    checked_at: string | null;
};

const autoUpdateLabels: Record<SiteRow['auto_update'], TranslationKey> = {
    off: tk('Off'),
    minor: tk('Minor releases'),
    all: tk('Everything'),
};

export default function AdminWordpressIndex({
    sites,
    outdated,
    total,
    outdated_only: outdatedOnly,
}: {
    sites: Paginated<SiteRow>;
    outdated: number;
    total: number;
    outdated_only: boolean;
}) {
    return (
        <>
            <Head title="WordPress" />

            <PageHeader
                title="WordPress"
                description={t(
                    'The WordPress sites of every account, those behind on WordPress first, as the daily check last read them.',
                )}
                actions={
                    <Button variant="outline" asChild>
                        <Link
                            href={index({
                                query: outdatedOnly ? {} : { outdated: 1 },
                            })}
                        >
                            {outdatedOnly
                                ? t('Show every site')
                                : t('Show only sites behind')}
                        </Link>
                    </Button>
                }
            />

            <Panel
                flush
                title={t('WordPress sites')}
                description={t(
                    ':outdated of :total sites are behind on WordPress',
                    { outdated, total },
                )}
            >
                {sites.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Newspaper className="size-6" />
                        </span>
                        <p className="max-w-md text-sm text-muted-foreground">
                            {outdatedOnly
                                ? t('Every site is on the newest WordPress.')
                                : t('No account has a WordPress site yet.')}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Site')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Account')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Version')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Plugins & themes')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Automatic updates')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {sites.data.map((site) => (
                                    <tr
                                        key={site.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <a
                                                href={site.url}
                                                target="_blank"
                                                rel="noreferrer noopener"
                                                className="font-semibold break-all hover:underline"
                                            >
                                                {site.url.replace(
                                                    /^https?:\/\//,
                                                    '',
                                                )}
                                            </a>
                                            {site.is_staging && (
                                                <div className="text-xs text-primary">
                                                    {t('Staging copy')}
                                                </div>
                                            )}
                                            {site.error && (
                                                <p className="mt-1 max-w-md text-xs text-destructive">
                                                    {site.error}
                                                </p>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} font-mono`}
                                        >
                                            {site.account}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                            title={
                                                site.checked_at
                                                    ? t('Checked :date', {
                                                          date: formatDateTime(
                                                              site.checked_at,
                                                          ),
                                                      })
                                                    : undefined
                                            }
                                        >
                                            <span className="font-mono">
                                                {site.version ?? '—'}
                                            </span>
                                            {site.core_update && (
                                                <div className="mt-1 text-xs font-medium text-warning-foreground">
                                                    {t(':version available', {
                                                        version:
                                                            site.core_update,
                                                    })}
                                                </div>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-muted-foreground`}
                                        >
                                            {site.extension_updates === 0
                                                ? t('Up to date')
                                                : tc(
                                                      ':count update|:count updates',
                                                      site.extension_updates,
                                                  )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-muted-foreground`}
                                        >
                                            {t(
                                                autoUpdateLabels[
                                                    site.auto_update
                                                ],
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {site.status === 'installing' ? (
                                                <StatusBadge
                                                    status="pending"
                                                    label={t('Installing')}
                                                />
                                            ) : (
                                                <StatusBadge
                                                    status={site.status}
                                                />
                                            )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                        <Pagination page={sites} />
                    </div>
                )}
            </Panel>
        </>
    );
}
