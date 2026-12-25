import { Form, Head, Link } from '@inertiajs/react';
import { FileCode, Search } from 'lucide-react';
import { PageHeader } from '@/components/page-header';
import { Pagination } from '@/components/pagination';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { index, show } from '@/routes/admin/website-configs';
import type { AccountStatus, Paginated } from '@/types';

type WebsiteRow = {
    id: number;
    name: string;
    account: string;
    account_status: AccountStatus;
    status: string;
    /** Whether something is added to the configuration of this server. */
    nginx: boolean;
    apache: boolean;
    changed_at: string | null;
    changed_by: string | null;
};

type Props = {
    websites: Paginated<WebsiteRow>;
    filters: { search: string };
};

/** The websites of the server, to add configuration to one of them. */
export default function WebsiteConfigsIndex({ websites, filters }: Props) {
    return (
        <>
            <Head title={t('Website Config')} />

            <PageHeader
                title={t('Website Config')}
                description={t(
                    'Nginx and Apache configuration of your own for one website, for what its owner cannot set on the page Nginx rules. It is tested before it is used and survives RAYXO updates.',
                )}
            />

            <Panel
                flush
                title={t('Websites')}
                description={tc(
                    ':count website|:count websites',
                    websites.total,
                )}
                action={
                    <Form
                        {...index.form()}
                        options={{ preserveState: true, replace: true }}
                        className="flex w-full max-w-sm items-center gap-2"
                    >
                        <div className="relative flex-1">
                            <Search className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-muted-foreground" />
                            <Input
                                type="search"
                                name="search"
                                defaultValue={filters.search}
                                placeholder={t('Search websites or usernames')}
                                aria-label={t('Search websites')}
                                maxLength={100}
                                className="h-10 pl-10"
                            />
                        </div>
                        <Button type="submit" variant="outline">
                            {t('Search')}
                        </Button>
                    </Form>
                }
            >
                {websites.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <FileCode className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {filters.search
                                ? t('No websites match ":search".', {
                                      search: filters.search,
                                  })
                                : t('There are no websites yet.')}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th
                                        className={`${tableStyles.th} min-w-60`}
                                    >
                                        {t('Website')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Account')}
                                    </th>
                                    <th
                                        className={`${tableStyles.th} whitespace-nowrap`}
                                    >
                                        {t('Added to')}
                                    </th>
                                    <th
                                        className={`${tableStyles.th} min-w-52`}
                                    >
                                        {t('Last changed')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {websites.data.map((website) => (
                                    <tr
                                        key={website.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <div className="flex flex-wrap items-center gap-2">
                                                <Link
                                                    href={show(website.id)}
                                                    className="font-semibold break-all text-primary hover:underline"
                                                >
                                                    {website.name}
                                                </Link>
                                                {website.status ===
                                                    'failed' && (
                                                    <StatusBadge
                                                        status="failed"
                                                        label={t(
                                                            'Failed to apply',
                                                        )}
                                                    />
                                                )}
                                            </div>
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex flex-wrap items-center gap-2">
                                                <code className="font-mono">
                                                    {website.account}
                                                </code>
                                                {website.account_status !==
                                                    'active' && (
                                                    <StatusBadge
                                                        status={
                                                            website.account_status
                                                        }
                                                    />
                                                )}
                                            </div>
                                        </td>
                                        <td className={tableStyles.td}>
                                            {website.nginx || website.apache ? (
                                                [
                                                    website.nginx && 'Nginx',
                                                    website.apache && 'Apache',
                                                ]
                                                    .filter(Boolean)
                                                    .join(', ')
                                            ) : (
                                                <span className="text-muted-foreground">
                                                    –
                                                </span>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-muted-foreground`}
                                        >
                                            {website.changed_at !== null &&
                                                [
                                                    formatDateTime(
                                                        website.changed_at,
                                                    ),
                                                    website.changed_by,
                                                ]
                                                    .filter(Boolean)
                                                    .join(' · ')}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}

                {websites.last_page > 1 && (
                    <div className="border-t px-6 py-4">
                        <Pagination page={websites} />
                    </div>
                )}
            </Panel>
        </>
    );
}
