import { Head, Link, usePoll } from '@inertiajs/react';
import { ArrowLeft, Globe, Plus, RotateCcw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { DnsPropagation } from '@/components/dns-propagation';
import type { DnsRecordRow } from '@/components/dns-records';
import {
    DnsConfirmForm,
    DnsRecordForm,
    DnsRecordsTable,
    DnsSyncState,
} from '@/components/dns-records';
import type { Dnssec, DnssecStatus } from '@/components/dnssec';
import { DnssecPanel } from '@/components/dnssec';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent } from '@/components/ui/dialog';
import { t, tc } from '@/lib/i18n';
import { index, reset as resetZone } from '@/routes/admin/dns';
import {
    destroy as disableDnssec,
    store as enableDnssec,
} from '@/routes/admin/dns/dnssec';
import {
    record as recordPropagation,
    zone as zonePropagation,
} from '@/routes/admin/dns/propagation';
import { destroy, store, update } from '@/routes/admin/dns/records';
import type { AccountStatus } from '@/types';

type Props = {
    zone: {
        id: number;
        name: string;
        account: string;
        account_status: AccountStatus;
    };
    records: DnsRecordRow[];
    nameservers: string[];
    types: string[];
    max_records: number;
    sync: { pending: boolean; error: string | null };
    dnssec: Dnssec;
    dnssec_status?: DnssecStatus;
};

type Action =
    | { type: 'create' }
    | { type: 'edit'; record: DnsRecordRow }
    | { type: 'delete'; record: DnsRecordRow }
    | { type: 'reset' }
    | { type: 'propagation'; record?: DnsRecordRow };

export default function AdminDnsZone({
    zone,
    records,
    nameservers,
    types,
    max_records,
    sync,
    dnssec,
    dnssec_status,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    const { start, stop } = usePoll(
        3000,
        { only: ['sync'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (sync.pending) {
            start();
        } else {
            stop();
        }
    }, [sync.pending, start, stop]);

    return (
        <>
            <Head title={`DNS ${zone.name}`} />

            <div>
                <Button asChild variant="ghost" size="sm">
                    <Link href={index()}>
                        <ArrowLeft /> {t('All zones')}
                    </Link>
                </Button>
            </div>

            <PageHeader
                title={zone.name}
                description={t(
                    'Zone of the :account account. Nameservers: :nameservers.',
                    {
                        account: zone.account,
                        nameservers: nameservers.join(', '),
                    },
                )}
                actions={
                    <>
                        <Button
                            variant="outline"
                            size="lg"
                            onClick={() => openDialog({ type: 'propagation' })}
                        >
                            <Globe /> {t('Check nameservers')}
                        </Button>
                        <Button
                            size="lg"
                            onClick={() => openDialog({ type: 'create' })}
                            disabled={records.length >= max_records}
                        >
                            <Plus /> {t('Add record')}
                        </Button>
                    </>
                }
            />

            {zone.account_status !== 'active' && (
                <p className="flex items-center gap-2 text-sm text-muted-foreground">
                    <StatusBadge status={zone.account_status} />{' '}
                    {t(
                        'This account is not active; administrators can still edit its records while it is suspended.',
                    )}
                </p>
            )}

            <DnsSyncState sync={sync} />

            <Panel
                title={t('Records')}
                description={tc(
                    ':used of :count record|:used of :count records',
                    max_records,
                    { used: records.length },
                )}
                action={
                    <Button
                        variant="outline"
                        onClick={() => openDialog({ type: 'reset' })}
                    >
                        <RotateCcw /> {t('Reset')}
                    </Button>
                }
                flush
            >
                {records.length === 0 ? (
                    <p className="px-6 pt-2 pb-8 text-sm text-muted-foreground">
                        {t('This zone has no records yet.')}
                    </p>
                ) : (
                    <DnsRecordsTable
                        records={records}
                        onCheck={(record) =>
                            openDialog({ type: 'propagation', record })
                        }
                        onEdit={(record) =>
                            openDialog({ type: 'edit', record })
                        }
                        onDelete={(record) =>
                            openDialog({ type: 'delete', record })
                        }
                    />
                )}
            </Panel>

            <DnssecPanel
                domain={zone.name}
                dnssec={dnssec}
                status={dnssec_status}
                syncing={sync.pending}
                enable={enableDnssec.form(zone.id)}
                disable={disableDnssec.form(zone.id)}
            />

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="max-h-[90dvh] overflow-y-auto rounded-2xl sm:max-w-xl">
                    {(action?.type === 'create' || action?.type === 'edit') && (
                        <DnsRecordForm
                            key={
                                action.type === 'edit'
                                    ? `edit-${action.record.id}`
                                    : 'create'
                            }
                            form={
                                action.type === 'edit'
                                    ? update.form(action.record.id)
                                    : store.form(zone.id)
                            }
                            title={
                                action.type === 'edit'
                                    ? t('Edit record')
                                    : t('Add record')
                            }
                            description={t('In the :zone zone of :account.', {
                                zone: (
                                    <span className="font-mono">
                                        {zone.name}
                                    </span>
                                ),
                                account: zone.account,
                            })}
                            suffix={`.${zone.name}`}
                            nameHelp={t(
                                'Leave it empty or enter @ for :zone itself.',
                                { zone: zone.name },
                            )}
                            types={types}
                            record={
                                action.type === 'edit'
                                    ? action.record
                                    : undefined
                            }
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <DnsConfirmForm
                            key={`delete-${action.record.id}`}
                            form={destroy.form(action.record.id)}
                            title={t('Delete :type record :name?', {
                                type: action.record.type,
                                name: action.record.name,
                            })}
                            description={t(
                                'This record will be removed from the :zone zone.',
                                { zone: zone.name },
                            )}
                            confirm={t('Delete record')}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'propagation' && (
                        <DnsPropagation
                            key={action.record?.id ?? 'zone'}
                            url={
                                action.record
                                    ? recordPropagation.url(action.record.id)
                                    : zonePropagation.url(zone.id)
                            }
                        />
                    )}
                    {action?.type === 'reset' && (
                        <DnsConfirmForm
                            key="reset"
                            form={resetZone.form(zone.id)}
                            title={t('Reset the :zone zone?', {
                                zone: zone.name,
                            })}
                            description={t(
                                'All records will be replaced with the template, the subdomain records and the email records the panel manages (DKIM, DMARC, and the MX and SPF of Google Workspace or Zoho). Records added by hand, such as those of another email service, are removed and have to be added again.',
                            )}
                            confirm={t('Reset zone')}
                            onSuccess={closeDialog}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}
