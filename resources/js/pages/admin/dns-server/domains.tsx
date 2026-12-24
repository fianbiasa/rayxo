import { Form, Head, Link } from '@inertiajs/react';
import { Globe, Search, ShieldAlert } from 'lucide-react';
import {
    claim,
    index,
    show,
} from '@/actions/App/Http/Controllers/Admin/DnsServer/DomainController';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Pagination } from '@/components/pagination';
import { Panel, tableStyles } from '@/components/panel';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { checkedAt } from '@/lib/dns-server';
import type { CopiedDomain } from '@/lib/dns-server';
import { t, tc } from '@/lib/i18n';
import type { Paginated } from '@/types';

type Clash = { zone: string; owner: string; source: string };

type Props = {
    /** Whether the agent answered. */
    available: boolean;
    domains: Paginated<CopiedDomain>;
    clashes: Clash[];
    servers: string[];
    filters: { search: string; server: string };
};

export default function DnsServerDomains({
    available,
    domains,
    clashes,
    servers,
    filters,
}: Props) {
    return (
        <>
            <Head title={t('Domain names')} />

            <PageHeader
                title={t('Domain names')}
                description={t(
                    'Every domain this DNS server answers for. Records are changed in the panel of the server a domain comes from.',
                )}
            />

            {!available && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>
                        {t(
                            'The agent did not answer. Check that rayxod is running: systemctl status rayxod',
                        )}
                    </AlertDescription>
                </Alert>
            )}

            {clashes.length > 0 && <ClashPanel clashes={clashes} />}

            <Panel
                flush
                title={t('Domain names')}
                description={tc(':count domain|:count domains', domains.total)}
            >
                <Form
                    {...index.form()}
                    options={{ preserveState: true, replace: true }}
                    className="flex flex-wrap items-center gap-2 px-6 pt-3 pb-4"
                >
                    <div className="relative min-w-48 flex-1">
                        <Search className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-muted-foreground" />
                        <Input
                            type="search"
                            name="search"
                            defaultValue={filters.search}
                            placeholder={t('Search domains')}
                            aria-label={t('Search domains')}
                            maxLength={253}
                            className="h-10 pl-10"
                        />
                    </div>
                    {servers.length > 1 && (
                        <select
                            name="server"
                            defaultValue={filters.server}
                            aria-label={t('Server')}
                            className="h-10 max-w-full rounded-xl border border-input bg-card px-3 text-sm shadow-xs outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50"
                        >
                            <option value="">{t('All servers')}</option>
                            {servers.map((server) => (
                                <option key={server} value={server}>
                                    {server}
                                </option>
                            ))}
                        </select>
                    )}
                    <Button type="submit" variant="outline">
                        {t('Search')}
                    </Button>
                </Form>
                {domains.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Globe className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {filters.search !== '' || filters.server !== ''
                                ? t('No domains match.')
                                : t(
                                      'No domains yet. They arrive within a minute after a hosting server connects.',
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
                                        {t('Server')}
                                    </th>
                                    <th
                                        className={`${tableStyles.th} hidden md:table-cell`}
                                    >
                                        {t('Version')}
                                    </th>
                                    <th
                                        className={`${tableStyles.th} hidden sm:table-cell`}
                                    >
                                        {t('Last checked')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {domains.data.map((domain) => (
                                    <tr
                                        key={domain.name}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <Link
                                                href={show(domain.name)}
                                                className="font-semibold break-all hover:underline"
                                            >
                                                {domain.name}
                                            </Link>
                                        </td>
                                        <td
                                            className={`${tableStyles.td} break-all text-muted-foreground`}
                                        >
                                            {domain.source}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} hidden font-mono text-xs text-muted-foreground md:table-cell`}
                                        >
                                            {domain.serial || '—'}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} hidden whitespace-nowrap text-muted-foreground sm:table-cell`}
                                        >
                                            {checkedAt(domain)}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <Pagination page={domains} />
        </>
    );
}

/** Domains that two servers have: only one copy can be answered. */
function ClashPanel({ clashes }: { clashes: Clash[] }) {
    return (
        <Panel
            title={t('Domains on two servers')}
            description={t(
                'The first server that had a domain is answered. Delete the domain on the server that no longer hosts it, or use the other copy.',
            )}
        >
            <ul className="divide-y">
                {clashes.map((clash) => (
                    <li
                        key={`${clash.zone} ${clash.source}`}
                        className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0"
                    >
                        <div className="min-w-0 flex-1 basis-60 text-sm">
                            <p className="font-semibold break-all">
                                {clash.zone}
                            </p>
                            <p className="text-muted-foreground">
                                {t('Answered from :owner, also on :source', {
                                    owner: clash.owner,
                                    source: clash.source,
                                })}
                            </p>
                        </div>
                        <Form
                            {...claim.form(clash.zone)}
                            options={{ preserveScroll: true }}
                            transform={() => ({ server: clash.source })}
                        >
                            {({ processing, errors }) => (
                                <div className="grid gap-1">
                                    <Button
                                        type="submit"
                                        variant="outline"
                                        size="sm"
                                        disabled={processing}
                                    >
                                        {processing && <Spinner />}
                                        {t('Use the copy of :name', {
                                            name: clash.source,
                                        })}
                                    </Button>
                                    <InputError message={errors.server} />
                                </div>
                            )}
                        </Form>
                    </li>
                ))}
            </ul>
        </Panel>
    );
}
