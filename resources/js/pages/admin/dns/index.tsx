import { Form, Head, Link } from '@inertiajs/react';
import { Network, Search } from 'lucide-react';
import type { DnsRecordRow } from '@/components/dns-records';
import { DnsTemplatePanel } from '@/components/dns-template-panel';
import type { DnssecState } from '@/components/dnssec';
import { DnssecBadge } from '@/components/dnssec';
import { PageHeader } from '@/components/page-header';
import { Pagination } from '@/components/pagination';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { t, tc } from '@/lib/i18n';
import { index } from '@/routes/admin/dns';
import {
    destroy as destroyTemplate,
    reset as resetTemplate,
    store as storeTemplate,
    update as updateTemplate,
} from '@/routes/admin/dns/template';
import { show as showZone } from '@/routes/admin/dns/zones';
import type { AccountStatus, Paginated } from '@/types';

type ZoneRow = {
    id: number;
    name: string;
    account: string;
    account_status: AccountStatus;
    records: number;
    /** What the last check found; null while DNSSEC is off. */
    dnssec: DnssecState | 'on' | null;
};

type Props = {
    zones: Paginated<ZoneRow>;
    filters: { search: string };
    template: DnsRecordRow[];
    nameservers: string[];
    types: string[];
};

export default function AdminDnsIndex({
    zones,
    filters,
    template,
    nameservers,
    types,
}: Props) {
    return (
        <>
            <Head title="DNS" />

            <PageHeader
                title="DNS"
                description={t(
                    'All DNS zones on this server and the template for new zones. Nameservers: :nameservers.',
                    { nameservers: nameservers.join(', ') },
                )}
            />

            <Panel
                flush
                title={t('Zones')}
                description={tc(':count zone|:count zones', zones.total)}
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
                                placeholder={t('Search zones or usernames')}
                                aria-label={t('Search zones')}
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
                {zones.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Network className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {filters.search
                                ? t('No zones match ":search".', {
                                      search: filters.search,
                                  })
                                : t(
                                      'No zones yet. Zones are created automatically when a domain is added.',
                                  )}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Zone')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Account')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Records')}
                                    </th>
                                    <th className={tableStyles.th}>DNSSEC</th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {zones.data.map((zone) => (
                                    <tr
                                        key={zone.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <Link
                                                href={showZone(zone.id)}
                                                className="font-mono font-semibold break-all text-primary hover:underline"
                                            >
                                                {zone.name}
                                            </Link>
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex flex-wrap items-center gap-2">
                                                <code className="font-mono">
                                                    {zone.account}
                                                </code>
                                                {zone.account_status !==
                                                    'active' && (
                                                    <StatusBadge
                                                        status={
                                                            zone.account_status
                                                        }
                                                    />
                                                )}
                                            </div>
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-muted-foreground`}
                                        >
                                            {zone.records}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {zone.dnssec !== null && (
                                                <DnssecBadge
                                                    state={zone.dnssec}
                                                />
                                            )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}

                {zones.last_page > 1 && (
                    <div className="border-t px-6 py-4">
                        <Pagination page={zones} />
                    </div>
                )}
            </Panel>

            <DnsTemplatePanel
                title={t('New zone template')}
                description={t(
                    "The records every new or reset zone starts with. {domain} is replaced by the domain name and {ip} by the server's IP address. Existing zones do not change. Resellers can use their own template for their accounts.",
                )}
                template={template}
                types={types}
                routes={{
                    store: storeTemplate,
                    update: updateTemplate,
                    destroy: destroyTemplate,
                    reset: resetTemplate,
                }}
                reset={{
                    label: t('Restore defaults'),
                    title: t('Restore the default template?'),
                    description: t(
                        "The template will go back to RAYXO's default: A for @, www, mail and ftp, MX to mail, and SPF. Changes to the template will be lost; existing zones will not change.",
                    ),
                }}
            />
        </>
    );
}
