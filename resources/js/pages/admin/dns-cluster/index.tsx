import { Deferred, Form, Head, router, usePoll } from '@inertiajs/react';
import {
    CircleCheck,
    Link2,
    Network,
    RotateCw,
    ShieldAlert,
    Trash2,
    TriangleAlert,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import {
    destroy,
    retry,
    store,
} from '@/actions/App/Http/Controllers/Admin/DnsClusterController';
import { updateNameservers } from '@/actions/App/Http/Controllers/Admin/ServerSettingController';
import InputError from '@/components/input-error';
import type { CheckedNameserver } from '@/components/nameserver-check';
import {
    NameserverCheck,
    SaveNameserversAnyway,
} from '@/components/nameserver-check';
import { PageHeader } from '@/components/page-header';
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
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';

type Node = {
    id: number;
    name: string;
    address: string;
    joined_at: string | null;
};

type Problem = {
    zone: string;
    state: string;
};

type NodeStatus = {
    name: string;
    reachable: boolean;
    synced: number;
    problems: Problem[];
    problem_count: number;
};

type Status = { zones: number; nodes: NodeStatus[] };

type Props = {
    server_name: string;
    public_ip: string | null;
    nameservers: string[];
    /** Missing while public DNS is asked, null without DNS servers. */
    nameserver_check?: CheckedNameserver[] | null;
    nodes: Node[];
    max_nodes: number;
    /** The change of the DNS servers under way, or why it failed. */
    change: { status: string; error: string | null } | null;
    /** Missing while the agent looks, null without DNS servers or agent. */
    status?: Status | null;
};

const installCommand =
    'sudo bash setup.sh --admin-email you@example.com --mode dns-server';

/** What is wrong with a domain on a DNS server. */
const problemLabels: Record<string, TranslationKey> = {
    missing: tk('not there yet'),
    behind: tk('older version'),
    different: tk('comes from another server'),
    silent: tk('no answer'),
};

export default function DnsCluster({
    server_name,
    public_ip,
    nameservers,
    nameserver_check,
    nodes,
    max_nodes,
    change,
    status,
}: Props) {
    const busy = change !== null && change.status !== 'failed';
    const wasBusy = useRef(busy);
    const [removing, setRemoving] = useState<Node | null>(null);
    const { start, stop } = usePoll(
        2_000,
        { only: ['change'] },
        { autoStart: false },
    );

    // Follow a change until it is done, then ask the DNS servers again.
    useEffect(() => {
        if (busy) {
            start();
        } else {
            stop();

            if (wasBusy.current) {
                router.reload({ only: ['status'] });
            }
        }

        wasBusy.current = busy;
    }, [busy, start, stop]);

    return (
        <>
            <Head title={t('DNS cluster')} />

            <PageHeader
                title={t('DNS cluster')}
                description={t(
                    'Separate DNS servers that answer for the domains of this server too, so the domains stay reachable when this server is down. Optional: without them, this server answers for its domains itself.',
                )}
            />

            {busy && (
                <Alert>
                    <Spinner />
                    <AlertDescription>
                        {t('Setting up the DNS servers…')}
                    </AlertDescription>
                </Alert>
            )}
            {change?.status === 'failed' && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription className="break-words">
                        {t('The DNS servers could not be set up: :error', {
                            error: change.error ?? '—',
                        })}
                        <Form
                            {...retry.form()}
                            options={{ preserveScroll: true }}
                        >
                            {({ processing }) => (
                                <Button
                                    type="submit"
                                    variant="secondary"
                                    size="sm"
                                    disabled={processing}
                                    className="mt-1"
                                >
                                    {processing ? <Spinner /> : <RotateCw />}
                                    {t('Try again')}
                                </Button>
                            )}
                        </Form>
                    </AlertDescription>
                </Alert>
            )}

            {nodes.length > 0 && (
                <>
                    <Panel
                        title={t('DNS servers')}
                        description={t(
                            'Every DNS change on this server reaches them within seconds.',
                        )}
                    >
                        <ul className="divide-y">
                            {nodes.map((node) => (
                                <NodeRow
                                    key={node.id}
                                    node={node}
                                    status={status}
                                    onRemove={() => setRemoving(node)}
                                />
                            ))}
                        </ul>
                    </Panel>
                    <NameserverPanel
                        nodes={nodes}
                        nameservers={nameservers}
                        checked={nameserver_check}
                    />
                </>
            )}

            {nodes.length < max_nodes && (
                <JoinPanel
                    first={nodes.length === 0}
                    serverName={server_name}
                    publicIp={public_ip}
                    disabled={busy}
                />
            )}

            <Dialog
                open={removing !== null}
                onOpenChange={(open) => !open && setRemoving(null)}
            >
                <DialogContent className="rounded-2xl">
                    {removing && (
                        <RemoveForm
                            node={removing}
                            named={
                                nameservers.includes(removing.name) ||
                                (nameserver_check ?? []).some((nameserver) =>
                                    nameserver.addresses.includes(
                                        removing.address,
                                    ),
                                )
                            }
                            onSuccess={() => setRemoving(null)}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function NodeRow({
    node,
    status,
    onRemove,
}: {
    node: Node;
    status?: Status | null;
    onRemove: () => void;
}) {
    const found = status?.nodes.find((other) => other.name === node.name);

    return (
        <li className="grid gap-3 py-4 first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="font-semibold break-all">{node.name}</span>
                <span className="font-mono text-xs text-muted-foreground">
                    {node.address}
                </span>
                <Deferred
                    data="status"
                    fallback={<Skeleton className="h-6 w-24 rounded-full" />}
                >
                    <NodeState status={found} zones={status?.zones ?? 0} />
                </Deferred>
                <Button
                    variant="outline"
                    size="sm"
                    className="ml-auto"
                    onClick={onRemove}
                >
                    <Trash2 />
                    <span className="max-sm:sr-only">{t('Remove')}</span>
                </Button>
            </div>
            <NodeProblems status={found} />
        </li>
    );
}

function NodeState({ status, zones }: { status?: NodeStatus; zones: number }) {
    if (!status) {
        return <StatusBadge status="neutral" label={t('Unknown')} />;
    }

    if (!status.reachable) {
        return <StatusBadge status="failed" label={t('Not answering')} />;
    }

    if (status.problem_count > 0) {
        return (
            <StatusBadge
                status="suspended"
                label={t(':synced of :total domains', {
                    synced: status.synced,
                    total: zones,
                })}
            />
        );
    }

    return (
        <StatusBadge
            status="active"
            label={tc(
                'In sync · :count domain|In sync · :count domains',
                status.synced,
            )}
        />
    );
}

function NodeProblems({ status }: { status?: NodeStatus }) {
    if (!status) {
        return null;
    }

    if (!status.reachable) {
        return (
            <p className="text-sm text-muted-foreground">
                {t(
                    'It does not answer on port 53. Check that the server is on, and that no firewall in front of it blocks port 53 (UDP and TCP).',
                )}
            </p>
        );
    }

    if (status.problem_count === 0) {
        return null;
    }

    return (
        <details className="text-sm">
            <summary className="cursor-pointer text-muted-foreground">
                {tc(
                    ':count domain is not the same there|:count domains are not the same there',
                    status.problem_count,
                )}
            </summary>
            <p className="mt-2 text-xs text-muted-foreground">
                {t(
                    'A new or changed domain catches up within a minute. A domain that stays here may exist on another server of the cluster too.',
                )}
            </p>
            <ul className="mt-2 max-h-60 divide-y overflow-y-auto rounded-xl border">
                {status.problems.map((problem) => (
                    <li
                        key={problem.zone}
                        className="flex flex-wrap items-center justify-between gap-2 px-3 py-2"
                    >
                        <span className="font-mono text-xs break-all">
                            {problem.zone}
                        </span>
                        <span className="text-xs text-muted-foreground">
                            {problemLabels[problem.state]
                                ? t(problemLabels[problem.state])
                                : problem.state}
                        </span>
                    </li>
                ))}
            </ul>
        </details>
    );
}

/**
 * The nameservers of the domains must lead to the DNS servers, under
 * whatever name, or nobody asks them.
 */
function NameserverPanel({
    nodes,
    nameservers,
    checked,
}: {
    nodes: Node[];
    nameservers: string[];
    checked: CheckedNameserver[] | null | undefined;
}) {
    const names = nodes.map((node) => node.name);
    const wanted = names.slice(0, 2);
    const named = nameservers.every((name) => names.includes(name));
    // Until public DNS has answered, the names tell.
    const used = checked
        ? checked.every(
              ({ name, status }) =>
                  status === 'ok' ||
                  (status === 'unknown' && names.includes(name)),
          )
        : named;

    return (
        <Panel
            title={t('Nameservers')}
            description={t(
                'The names every domain of this server lists as its nameservers: :nameservers.',
                { nameservers: nameservers.join(', ') || '—' },
            )}
        >
            <div className="grid grid-cols-1 gap-4">
                {used && (
                    <Alert>
                        <CircleCheck />
                        <AlertDescription>
                            {t(
                                'The domains use the DNS servers of the cluster. Set the same nameservers at the registrar of each domain.',
                            )}
                        </AlertDescription>
                    </Alert>
                )}
                {!used && (named || checked !== undefined) && (
                    <Alert>
                        <TriangleAlert />
                        <AlertDescription>
                            {named
                                ? t(
                                      'The domains name the DNS servers, but the internet finds other addresses for these names. Correct their A records.',
                                  )
                                : t(
                                      'The nameservers of the domains do not lead to the DNS servers yet. When every DNS server above is in sync, use their names, and change the nameservers at the registrar of each domain to the same names. Or keep your own names and point their A records and glue records to the addresses of the DNS servers.',
                                  )}
                        </AlertDescription>
                    </Alert>
                )}
                <NameserverCheck checked={checked} prop="nameserver_check" />
                {!used && !named && (
                    <Form
                        {...updateNameservers.form()}
                        options={{ preserveScroll: true }}
                        transform={(data) => ({
                            ...data,
                            ns1: wanted[0],
                            ns2: wanted[1],
                        })}
                    >
                        {({ processing, errors }) => (
                            <div className="grid gap-3">
                                <div>
                                    <Button
                                        type="submit"
                                        disabled={processing}
                                        className="h-auto min-h-9 text-left whitespace-normal"
                                    >
                                        {processing && <Spinner />}
                                        {t('Use :nameservers', {
                                            nameservers: wanted.join(', '),
                                        })}
                                    </Button>
                                </div>
                                <InputError message={errors.ns1} />
                                <InputError message={errors.ns2} />
                                <SaveNameserversAnyway
                                    message={errors.save_anyway}
                                    processing={processing}
                                />
                            </div>
                        )}
                    </Form>
                )}
            </div>
        </Panel>
    );
}

function JoinPanel({
    first,
    serverName,
    publicIp,
    disabled,
}: {
    first: boolean;
    serverName: string;
    publicIp: string | null;
    disabled: boolean;
}) {
    return (
        <Panel
            title={first ? t('Connect a DNS server') : t('Add a DNS server')}
            description={t(
                'Paste the join code the panel of the DNS server gives for this server. A new code for a DNS server above replaces its old one.',
            )}
        >
            <div className="grid gap-5">
                {first && (
                    <div className="grid gap-2 rounded-xl bg-muted/60 p-4 text-sm">
                        <p>
                            {t(
                                'A DNS server is a separate small VPS, installed with the same setup.sh in its own mode:',
                            )}
                        </p>
                        <code className="font-mono text-xs break-all">
                            {installCommand}
                        </code>
                        <p className="text-muted-foreground">
                            {t(
                                'Two of them, best at different locations, can answer for any number of RAYXO servers.',
                            )}
                        </p>
                    </div>
                )}
                <ol className="list-decimal space-y-1 pl-5 text-sm">
                    <li>
                        {t(
                            'Open the panel of the DNS server and choose Servers, then Add server.',
                        )}
                    </li>
                    <li>
                        {t('Enter the name :name and the address :address.', {
                            name: (
                                <span className="font-mono font-semibold break-all">
                                    {serverName}
                                </span>
                            ),
                            address: (
                                <span className="font-mono font-semibold">
                                    {publicIp ?? '—'}
                                </span>
                            ),
                        })}
                    </li>
                    <li>
                        {t('Copy the join code it shows and paste it here.')}
                    </li>
                </ol>
                <Form
                    {...store.form()}
                    options={{ preserveScroll: true }}
                    resetOnSuccess
                >
                    {({ processing, errors }) => (
                        <div className="grid gap-3">
                            <Label htmlFor="join-code">{t('Join code')}</Label>
                            <textarea
                                id="join-code"
                                name="code"
                                required
                                rows={4}
                                maxLength={2000}
                                autoComplete="off"
                                spellCheck={false}
                                aria-invalid={errors.code ? true : undefined}
                                className="min-h-24 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 font-mono text-xs break-all shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20"
                            />
                            <InputError message={errors.code} />
                            <div>
                                <Button
                                    type="submit"
                                    disabled={processing || disabled}
                                >
                                    {processing ? <Spinner /> : <Link2 />}
                                    {t('Connect')}
                                </Button>
                            </div>
                        </div>
                    )}
                </Form>
            </div>
        </Panel>
    );
}

function RemoveForm({
    node,
    named,
    onSuccess,
}: {
    node: Node;
    /** The domains still name it as a nameserver. */
    named: boolean;
    onSuccess: () => void;
}) {
    return (
        <Form
            {...destroy.form(node.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Stop sharing DNS zones with :name?', {
                                name: node.name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'It gets no more changes from this server. It keeps answering with its last copy until you remove this server in its panel too.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    {named && (
                        <Alert>
                            <Network />
                            <AlertDescription>
                                {t(
                                    'The domains of this server still name it as a nameserver. Change the nameservers in Server Settings and at the registrars first.',
                                )}
                            </AlertDescription>
                        </Alert>
                    )}
                    <DialogFooter>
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
                            {t('Remove')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}
