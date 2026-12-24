import { Head, Link } from '@inertiajs/react';
import { ArrowLeft } from 'lucide-react';
import { index } from '@/actions/App/Http/Controllers/Admin/DnsServer/DomainController';
import { ttlLabel } from '@/components/dns-records';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { checkedAt } from '@/lib/dns-server';
import type { CopiedDomain } from '@/lib/dns-server';
import { t } from '@/lib/i18n';

type Props = {
    domain: CopiedDomain;
    records: { name: string; type: string; ttl: number; content: string }[];
};

export default function DnsServerDomain({ domain, records }: Props) {
    return (
        <>
            <Head title={domain.name} />

            <PageHeader
                title={<span className="break-all">{domain.name}</span>}
                description={t(
                    'Copied from :server, last checked :time. To change a record, open the panel of that server.',
                    { server: domain.source, time: checkedAt(domain) },
                )}
                actions={
                    <Button asChild variant="outline">
                        <Link href={index()}>
                            <ArrowLeft /> {t('All domains')}
                        </Link>
                    </Button>
                }
            />

            <Panel flush title={t('Records')}>
                <div className="overflow-x-auto">
                    <table className={tableStyles.table}>
                        <thead className={tableStyles.head}>
                            <tr>
                                <th className={tableStyles.th}>{t('Name')}</th>
                                <th className={tableStyles.th}>{t('Type')}</th>
                                <th className={tableStyles.th}>
                                    {t('Content')}
                                </th>
                                <th className={tableStyles.th}>TTL</th>
                            </tr>
                        </thead>
                        <tbody className="divide-y">
                            {records.map((record) => (
                                <tr
                                    key={`${record.name} ${record.type} ${record.content}`}
                                    className={tableStyles.row}
                                >
                                    <td
                                        className={`${tableStyles.td} font-mono font-semibold break-all`}
                                    >
                                        {record.name}
                                    </td>
                                    <td
                                        className={`${tableStyles.td} font-mono`}
                                    >
                                        {record.type}
                                    </td>
                                    <td
                                        className={`${tableStyles.td} max-w-md font-mono text-xs break-all`}
                                    >
                                        {record.content}
                                    </td>
                                    <td
                                        className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                                    >
                                        {ttlLabel(record.ttl)}
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            </Panel>
        </>
    );
}
