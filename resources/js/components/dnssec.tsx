import { Form, router, usePoll } from '@inertiajs/react';
import { Copy, RotateCw, ShieldCheck, ShieldOff } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import InputError from '@/components/input-error';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Spinner } from '@/components/ui/spinner';
import { useClipboard } from '@/hooks/use-clipboard';
import { formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import type { RouteFormDefinition } from '@/wayfinder';

export type DnssecState =
    | 'off'
    | 'stray'
    | 'signing'
    | 'settling'
    | 'ready'
    | 'active'
    | 'mismatch'
    | 'broken'
    | 'elsewhere'
    | 'unregistered'
    | 'unknown';

/** What the panel knows without asking the internet (DnssecService::describe). */
export type Dnssec = {
    enabled: boolean;
    /** The zone of this server it is under; only that one can be signed. */
    above: string | null;
    ds: {
        key_tag: number;
        algorithm: number;
        digest_type: number;
        digest: string;
        record: string;
        flags: number;
        protocol: number;
        public_key: string;
    } | null;
};

/** Where the domain stands on the internet (DnssecService::status). */
export type DnssecStatus = {
    state: DnssecState;
    checked_at: string;
    /** From when the DS record can go to the registrar, while `settling`. */
    ready_at: string | null;
    nameservers: {
        name: string;
        address: string | null;
        state:
            | 'signed'
            | 'unsigned'
            | 'other_key'
            | 'broken'
            | 'missing'
            | 'silent';
    }[];
    ds: string[] | null;
};

/** The badge of each state; "on" is a zone that was not checked yet. */
const states: Record<
    DnssecState | 'on',
    { status: string; label: TranslationKey }
> = {
    on: { status: 'pending', label: tk('On') },
    off: { status: 'cancelled', label: tk('Off') },
    stray: { status: 'failed', label: tk('Broken') },
    signing: { status: 'pending', label: tk('Being signed') },
    settling: { status: 'pending', label: tk('Almost ready') },
    ready: { status: 'suspended', label: tk('Waiting for the DS record') },
    active: { status: 'active', label: tk('Protected') },
    mismatch: { status: 'failed', label: tk('Wrong DS record') },
    broken: { status: 'failed', label: tk('Broken') },
    elsewhere: { status: 'suspended', label: tk('Other nameservers') },
    unregistered: { status: 'suspended', label: tk('No nameservers') },
    unknown: { status: 'cancelled', label: tk('Unknown') },
};

export function DnssecBadge({ state }: { state: DnssecState | 'on' }) {
    return (
        <StatusBadge
            status={states[state].status}
            label={t(states[state].label)}
        />
    );
}

/**
 * DNSSEC of one zone: whether it is on, what is left to do, and the DS record
 * for the registrar. `status` is the page's deferred `dnssec_status`, so it
 * can be asked again.
 */
export function DnssecPanel({
    domain,
    dnssec,
    status,
    syncing,
    enable,
    disable,
}: {
    domain: string;
    dnssec: Dnssec;
    status: DnssecStatus | undefined;
    /** Whether the server is still applying a change of the zone. */
    syncing: boolean;
    enable: RouteFormDefinition<'post'>;
    disable: RouteFormDefinition<'post'>;
}) {
    const [checking, setChecking] = useState(false);
    const [turningOff, setTurningOff] = useState(false);

    const checkAgain = () =>
        router.reload({
            only: ['dnssec_status'],
            data: { fresh: 1 },
            preserveUrl: true,
            onStart: () => setChecking(true),
            onFinish: () => setChecking(false),
        });

    // The answer from before a change says nothing about it.
    const wasSyncing = useRef(syncing);

    useEffect(() => {
        if (wasSyncing.current && !syncing) {
            checkAgain();
        }

        wasSyncing.current = syncing;
    }, [syncing]);

    // Every nameserver signs within a minute or two, and the answers from
    // before are gone after their TTL; follow that.
    const waiting =
        dnssec.enabled &&
        (status?.state === 'signing' || status?.state === 'settling');
    const { start, stop } = usePoll(
        31000,
        { only: ['dnssec_status'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (waiting) {
            start();
        } else {
            stop();
        }
    }, [waiting, start, stop]);

    const busy = checking || syncing || status === undefined;

    return (
        <Panel
            title="DNSSEC"
            description={t(
                'Signs the DNS answers of :domain, so that nobody can forge them on the way to a visitor. It takes effect once the domain registrar has the DS record.',
                { domain },
            )}
        >
            <div className="grid gap-4 text-sm">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-2">
                        {busy ? (
                            <p className="flex items-center gap-2 text-muted-foreground">
                                <Spinner />
                                {syncing
                                    ? t(
                                          'Changes are being applied to the DNS server…',
                                      )
                                    : t('Asking public DNS…')}
                            </p>
                        ) : (
                            <DnssecBadge state={status.state} />
                        )}
                    </div>
                    <div className="flex flex-wrap gap-2">
                        <Button
                            type="button"
                            variant="secondary"
                            size="sm"
                            disabled={busy}
                            onClick={checkAgain}
                        >
                            <RotateCw /> {t('Check again')}
                        </Button>
                        {dnssec.enabled && (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                onClick={() => setTurningOff(true)}
                            >
                                <ShieldOff /> {t('Turn off')}
                            </Button>
                        )}
                    </div>
                </div>

                {!busy && <Explanation domain={domain} status={status} />}

                {dnssec.ds !== null && (
                    <DsRecord
                        // Open while it is what the owner has to do next.
                        key={status?.state}
                        ds={dnssec.ds}
                        open={
                            status?.state === 'ready' ||
                            status?.state === 'mismatch'
                        }
                    />
                )}

                {dnssec.above !== null && (
                    <p className="text-muted-foreground">
                        {t(
                            ':domain is under :above, which is on this server too. DNSSEC can only be turned on for :above.',
                            { domain, above: dnssec.above },
                        )}
                    </p>
                )}

                {!dnssec.enabled && dnssec.above === null && (
                    <Form
                        {...enable}
                        options={{ preserveScroll: true }}
                        className="grid justify-items-start gap-2"
                    >
                        {({ processing, errors }) => (
                            <>
                                <Button type="submit" disabled={processing}>
                                    {processing ? <Spinner /> : <ShieldCheck />}
                                    {t('Turn on DNSSEC')}
                                </Button>
                                <InputError
                                    message={errors.dnssec ?? errors.name}
                                />
                            </>
                        )}
                    </Form>
                )}
            </div>

            <Dialog open={turningOff} onOpenChange={setTurningOff}>
                <DialogContent className="rounded-2xl sm:max-w-xl">
                    <TurnOffForm
                        domain={domain}
                        form={disable}
                        onSuccess={() => setTurningOff(false)}
                    />
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

const explanations: Record<DnssecState, TranslationKey> = {
    off: tk(
        'The domain works without DNSSEC. Turn it on for extra protection; a wrong DS record at the registrar makes a domain unreachable, so follow the steps this page shows.',
    ),
    stray: tk(
        'The registrar of :domain has a DS record, probably of its previous DNS provider, but the domain is not signed here. Many resolvers therefore refuse it, and its website and email do not work there. Remove the DS record at the registrar, or turn on DNSSEC here and replace it by the one this page then shows.',
    ),
    signing: tk(
        'Not every nameserver answers with signatures yet. This usually takes a minute or two. Do not add the DS record at the registrar before this is done.',
    ),
    settling: tk(
        'Every nameserver answers with signatures, but resolvers may still keep answers from before, without them. With the DS record they would refuse :domain. Add it at the registrar from :time on.',
    ),
    ready: tk(
        'Every nameserver answers with signatures. One step is left: add the DS record below at the registrar of :domain. It can take a few hours before the internet sees it.',
    ),
    active: tk(
        'The DS record at the registrar fits the signatures. Visitors whose resolver checks DNSSEC only accept the real answers of :domain.',
    ),
    mismatch: tk(
        'The DS record at the registrar is of another key, so many resolvers refuse :domain, and its website and email do not work there. Replace it by the one below.',
    ),
    broken: tk(
        'The registrar has the DS record, but not every nameserver answers with signatures that fit it. Many resolvers therefore refuse :domain. If this stays so for more than a few minutes, remove the DS record at the registrar until the nameservers below are right.',
    ),
    elsewhere: tk(
        'The nameservers of :domain at its registrar are not those of this server, so its answers come from elsewhere. Do not add the DS record below while that is so: the domain would stop working.',
    ),
    unregistered: tk(
        'The internet knows no nameservers for :domain. Set them at its registrar first.',
    ),
    unknown: tk(
        'Public DNS or the nameservers gave no answer. Check again in a moment.',
    ),
};

const nameserverProblems: Record<
    Exclude<DnssecStatus['nameservers'][number]['state'], 'signed'>,
    TranslationKey
> = {
    unsigned: tk(
        'answers without signatures. If that stays so, RAYXO on that server may need an update.',
    ),
    other_key: tk('answers with the signatures of another key.'),
    broken: tk('answers with signatures that do not hold.'),
    missing: tk('does not know the domain.'),
    silent: tk('does not answer.'),
};

function Explanation({
    domain,
    status,
}: {
    domain: string;
    status: DnssecStatus;
}) {
    const text = t(explanations[status.state], {
        domain,
        time: status.ready_at === null ? '' : formatDateTime(status.ready_at),
    });
    const problems = status.nameservers.flatMap(({ state, ...nameserver }) =>
        state === 'signed' ? [] : [{ ...nameserver, state }],
    );

    return (
        <>
            {states[status.state].status === 'failed' ? (
                <Alert variant="destructive">
                    <AlertDescription>{text}</AlertDescription>
                </Alert>
            ) : (
                <p className="text-muted-foreground">{text}</p>
            )}
            {problems.length > 0 && (
                <ul className="grid gap-1">
                    {problems.map((nameserver) => (
                        <li
                            key={`${nameserver.name} ${nameserver.address}`}
                            className="break-words"
                        >
                            <span className="font-mono font-semibold break-all">
                                {nameserver.name}
                            </span>
                            {nameserver.address !== null &&
                                ` (${nameserver.address})`}{' '}
                            {t(nameserverProblems[nameserver.state])}
                        </li>
                    ))}
                </ul>
            )}
        </>
    );
}

function DsRecord({
    ds,
    open,
}: {
    ds: NonNullable<Dnssec['ds']>;
    open: boolean;
}) {
    return (
        <details className="rounded-xl border p-4" open={open}>
            <summary className="cursor-pointer font-medium">
                {t('DS record for the registrar')}
            </summary>
            <div className="mt-3 grid gap-4">
                <dl className="grid gap-3">
                    <Value field={t('Key Tag')} value={String(ds.key_tag)} />
                    <Value
                        field={t('Algorithm')}
                        value={String(ds.algorithm)}
                        note="ECDSAP256SHA256"
                    />
                    <Value
                        field={t('Digest Type')}
                        value={String(ds.digest_type)}
                        note="SHA-256"
                    />
                    <Value field={t('Digest')} value={ds.digest} />
                    <Value field="DS" value={ds.record} />
                </dl>
                <p className="text-muted-foreground">
                    {t(
                        'Some registrars ask for the key itself (DNSKEY) instead and make the DS record of it:',
                    )}
                </p>
                <dl className="grid gap-3">
                    <Value
                        field={t('Flags')}
                        value={String(ds.flags)}
                        note="KSK"
                    />
                    <Value field={t('Protocol')} value={String(ds.protocol)} />
                    <Value field={t('Public Key')} value={ds.public_key} />
                </dl>
            </div>
        </details>
    );
}

/**
 * One field of the registrar's form, under the name that registrars give it in
 * every language.
 */
function Value({
    field,
    value,
    note,
}: {
    field: string;
    value: string;
    note?: string;
}) {
    const [, copy] = useClipboard();

    return (
        <div className="grid gap-1 sm:grid-cols-[8rem_1fr] sm:items-center">
            <dt className="text-muted-foreground">{field}</dt>
            <dd className="flex min-w-0 items-center gap-2">
                <span className="min-w-0 font-mono text-xs break-all">
                    {value}
                </span>
                {note && (
                    <span className="text-xs whitespace-nowrap text-muted-foreground">
                        ({note})
                    </span>
                )}
                <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="size-7 shrink-0"
                    aria-label={t('Copy :label', { label: field })}
                    onClick={async () => {
                        if (await copy(value)) {
                            toast.success(t(':what copied.', { what: field }));
                        }
                    }}
                >
                    <Copy />
                </Button>
            </dd>
        </div>
    );
}

function TurnOffForm({
    domain,
    form,
    onSuccess,
}: {
    domain: string;
    form: RouteFormDefinition<'post'>;
    onSuccess: () => void;
}) {
    return (
        <Form
            {...form}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Turn off DNSSEC of :domain?', { domain })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'If the DS record is at the registrar, remove it there first and wait a day. Resolvers that still know it refuse a domain without signatures: its website and email stop working for many visitors.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant="destructive"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {t('Turn off DNSSEC')}
                        </Button>
                    </DialogFooter>
                    <InputError message={errors.name} />
                    {errors.dnssec && (
                        <Alert variant="destructive">
                            <AlertDescription className="grid justify-items-start gap-3">
                                {errors.dnssec}
                                {/* After the form's own button, as the Enter key presses the first. */}
                                <Button
                                    type="submit"
                                    name="anyway"
                                    value="1"
                                    variant="secondary"
                                    size="sm"
                                    disabled={processing}
                                >
                                    {t('Turn off anyway')}
                                </Button>
                            </AlertDescription>
                        </Alert>
                    )}
                </>
            )}
        </Form>
    );
}
