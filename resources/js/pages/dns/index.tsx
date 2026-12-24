import { Head, router, usePoll } from '@inertiajs/react';
import { Globe, Network, Plus, RotateCcw } from 'lucide-react';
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
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent } from '@/components/ui/dialog';
import { DomainSwitcher } from '@/components/domain-switcher';
import { t, tc } from '@/lib/i18n';
import { index as dnsIndex, reset as resetZone } from '@/routes/dns';
import {
    destroy as disableDnssec,
    store as enableDnssec,
} from '@/routes/dns/dnssec';
import {
    record as recordPropagation,
    zone as zonePropagation,
} from '@/routes/dns/propagation';
import { destroy, store, update } from '@/routes/dns/records';

type Zone = { id: number; name: string };

type Props = {
    zones: Zone[];
    zone: Zone | null;
    records: DnsRecordRow[];
    nameservers: string[];
    types: string[];
    max_records: number;
    sync: { pending: boolean; error: string | null };
    dnssec: Dnssec | null;
    dnssec_status?: DnssecStatus | null;
};

type Action =
    | { type: 'create' }
    | { type: 'edit'; record: DnsRecordRow }
    | { type: 'delete'; record: DnsRecordRow }
    | { type: 'reset' }
    | { type: 'propagation'; record?: DnsRecordRow };

export default function DnsIndex({
    zones,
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

    // Refresh while the agent is still writing the zone.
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

    const chooseZone = (id: string) =>
        router.get(
            dnsIndex.url({ query: { zone: id } }),
            {},
            { preserveScroll: true },
        );

    return (
        <>
            <Head title="DNS" />

            <PageHeader
                title="DNS"
                description={t(
                    'DNS records for your domains on this server: website addresses, email, and verification for other services.',
                )}
                actions={
                    zone !== null && (
                        <Button
                            size="lg"
                            onClick={() => openDialog({ type: 'create' })}
                            disabled={records.length >= max_records}
                        >
                            <Plus /> {t('Add record')}
                        </Button>
                    )
                }
            />

            {zone !== null && zones.length > 1 && (
                <DomainSwitcher
                    options={zones.map((option) => ({
                        value: String(option.id),
                        label: option.name,
                    }))}
                    value={String(zone.id)}
                    onChange={chooseZone}
                />
            )}

            <DnsSyncState sync={sync} />

            {zone === null ? (
                <Panel title={t('No DNS zones yet')}>
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Network className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {t(
                                'DNS zones are created automatically when you add a domain on the Domain names page.',
                            )}
                        </p>
                    </div>
                </Panel>
            ) : (
                <>
                    <Panel
                        title={t('Nameservers')}
                        description={t(
                            'The records below are used only if the nameservers of :domain at the domain registrar point to this server.',
                            { domain: zone.name },
                        )}
                        action={
                            <Button
                                variant="outline"
                                onClick={() =>
                                    openDialog({ type: 'propagation' })
                                }
                            >
                                <Globe /> {t('Check')}
                            </Button>
                        }
                    >
                        <div className="grid gap-3 text-sm">
                            <ul className="grid gap-1 font-mono font-semibold">
                                {nameservers.map((nameserver) => (
                                    <li key={nameserver} className="break-all">
                                        {nameserver}
                                    </li>
                                ))}
                            </ul>
                            <p className="text-muted-foreground">
                                {t(
                                    'If the domain uses another DNS service, such as Cloudflare, set its records there; the records here are not used.',
                                )}
                            </p>
                        </div>
                    </Panel>

                    <Panel
                        title={t('Records for :zone', { zone: zone.name })}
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

                    {dnssec !== null && (
                        <DnssecPanel
                            key={zone.id}
                            domain={zone.name}
                            dnssec={dnssec}
                            status={dnssec_status ?? undefined}
                            syncing={sync.pending}
                            enable={enableDnssec.form(zone.id)}
                            disable={disableDnssec.form(zone.id)}
                        />
                    )}
                </>
            )}

            {zone !== null && (
                <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                    <DialogContent className="max-h-[90dvh] overflow-y-auto rounded-2xl sm:max-w-xl">
                        {(action?.type === 'create' ||
                            action?.type === 'edit') && (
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
                                description={t('In the :zone zone.', {
                                    zone: (
                                        <span className="font-mono">
                                            {zone.name}
                                        </span>
                                    ),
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
                                        ? recordPropagation.url(
                                              action.record.id,
                                          )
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
                                    'All records will be replaced with the default records, the subdomain records and the email records the panel manages (DKIM, DMARC, and the MX and SPF of Google Workspace or Zoho). Records you added yourself, such as those of another email service, are removed and have to be added again.',
                                )}
                                confirm={t('Reset zone')}
                                onSuccess={closeDialog}
                            />
                        )}
                    </DialogContent>
                </Dialog>
            )}
        </>
    );
}
