import { Deferred, Form, Head, Link, router } from '@inertiajs/react';
import {
    Check,
    Copy,
    KeyRound,
    MapPin,
    Plus,
    RefreshCw,
    Server,
    ShieldAlert,
    Trash2,
    TriangleAlert,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import {
    code,
    destroy,
    renew,
    store,
    update,
} from '@/actions/App/Http/Controllers/Admin/DnsServer/ServerController';
import InputError from '@/components/input-error';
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
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { useClipboard } from '@/hooks/use-clipboard';
import { t, tc } from '@/lib/i18n';
import { index as domainsIndex } from '@/routes/admin/dns-server/domains';

type HostingServer = {
    id: number;
    name: string;
    address: string;
    added_at: string | null;
};

type ServerStatus = {
    name: string;
    reachable: boolean;
    /** Its zones were copied at least once. */
    joined: boolean;
    zones: number;
};

type Status = {
    sources: ServerStatus[];
    zones: { name: string; source: string }[];
};

type JoinCode = { server: string; code: string };

type Props = {
    servers: HostingServer[];
    /** Missing while the agent looks, null when it does not answer. */
    status?: Status | null;
};

type Action = {
    kind: 'add' | 'address' | 'renew' | 'remove';
    server: HostingServer | null;
};

export default function DnsServerServers({ servers, status }: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [joinCode, setJoinCode] = useState<JoinCode | null>(null);
    const close = () => setAction(null);

    // A join code comes once, as flash data, never with the page.
    useEffect(() => {
        return router.on('flash', (event) => {
            const flash = (event as CustomEvent).detail?.flash;

            if (flash?.dns_join_code) {
                setAction(null);
                setJoinCode(flash.dns_join_code as JoinCode);
            }
        });
    }, []);

    return (
        <>
            <Head title={t('Servers')} />

            <PageHeader
                title={t('Servers')}
                description={t(
                    'The RAYXO hosting servers this DNS server answers for. Their domains arrive by themselves, and every change follows within seconds.',
                )}
                actions={
                    <Button
                        size="lg"
                        className="rounded-xl"
                        onClick={() => setAction({ kind: 'add', server: null })}
                    >
                        <Plus /> {t('Add server')}
                    </Button>
                }
            />

            {status === null && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>
                        {t(
                            'The agent did not answer. Check that rayxod is running: systemctl status rayxod',
                        )}
                    </AlertDescription>
                </Alert>
            )}

            <Panel title={t('Hosting servers')}>
                {servers.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 py-8 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Server className="size-6" />
                        </span>
                        <p className="max-w-md text-sm text-muted-foreground">
                            {t(
                                'No servers yet. Add a hosting server to get its join code, then paste the code on the DNS cluster page of that server.',
                            )}
                        </p>
                    </div>
                ) : (
                    <ul className="divide-y">
                        {servers.map((server) => (
                            <ServerRow
                                key={server.id}
                                server={server}
                                status={status}
                                onAction={(kind) => setAction({ kind, server })}
                            />
                        ))}
                    </ul>
                )}
            </Panel>

            <Dialog
                open={action !== null}
                onOpenChange={(open) => !open && close()}
            >
                <DialogContent className="max-h-[90svh] overflow-y-auto rounded-2xl">
                    {action?.kind === 'add' && <AddForm />}
                    {action?.kind === 'address' && action.server && (
                        <AddressForm server={action.server} onSuccess={close} />
                    )}
                    {action?.kind === 'renew' && action.server && (
                        <RenewForm server={action.server} />
                    )}
                    {action?.kind === 'remove' && action.server && (
                        <RemoveForm
                            server={action.server}
                            domains={(status?.zones ?? [])
                                .filter(
                                    (zone) =>
                                        zone.source === action.server?.name,
                                )
                                .map((zone) => zone.name)}
                            onSuccess={close}
                        />
                    )}
                </DialogContent>
            </Dialog>

            <Dialog
                open={joinCode !== null}
                onOpenChange={(open) => !open && setJoinCode(null)}
            >
                <DialogContent className="max-h-[90svh] overflow-y-auto rounded-2xl sm:max-w-xl">
                    {joinCode && <CodeView joinCode={joinCode} />}
                </DialogContent>
            </Dialog>
        </>
    );
}

function ServerRow({
    server,
    status,
    onAction,
}: {
    server: HostingServer;
    status?: Status | null;
    onAction: (kind: Action['kind']) => void;
}) {
    const [loading, setLoading] = useState(false);
    const found = status?.sources.find((other) => other.name === server.name);

    const showCode = () =>
        router.post(
            code.url(server.id),
            {},
            {
                preserveScroll: true,
                only: ['servers'],
                onStart: () => setLoading(true),
                onFinish: () => setLoading(false),
            },
        );

    return (
        <li className="grid gap-3 py-4 first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="font-semibold break-all">{server.name}</span>
                <span className="font-mono text-xs text-muted-foreground">
                    {server.address}
                </span>
                <Deferred
                    data="status"
                    fallback={<Skeleton className="h-6 w-24 rounded-full" />}
                >
                    <ServerState status={found} />
                </Deferred>
                {found && found.zones > 0 && (
                    <Link
                        href={domainsIndex({
                            query: { server: server.name },
                        })}
                        className="text-sm font-medium text-primary hover:underline"
                    >
                        {tc(':count domain|:count domains', found.zones)}
                    </Link>
                )}
            </div>
            {found && !found.joined && (
                <p className="text-sm text-muted-foreground">
                    {t(
                        'Paste its join code on the DNS cluster page of that server. If you did, check that no firewall blocks port 53 (TCP) between the servers.',
                    )}
                </p>
            )}
            {found?.joined && !found.reachable && (
                <p className="text-sm text-muted-foreground">
                    {t(
                        'This DNS server keeps answering for its domains with the last copy, for up to 7 days.',
                    )}
                </p>
            )}
            <div className="flex flex-wrap gap-2">
                <Button
                    variant="outline"
                    size="sm"
                    disabled={loading}
                    onClick={showCode}
                >
                    {loading ? <Spinner /> : <KeyRound />}
                    {t('Join code')}
                </Button>
                <Button
                    variant="outline"
                    size="sm"
                    onClick={() => onAction('address')}
                >
                    <MapPin />
                    {t('Change address')}
                </Button>
                <Button
                    variant="outline"
                    size="sm"
                    onClick={() => onAction('renew')}
                >
                    <RefreshCw />
                    {t('New code')}
                </Button>
                <Button
                    variant="outline"
                    size="sm"
                    onClick={() => onAction('remove')}
                >
                    <Trash2 />
                    {t('Remove')}
                </Button>
            </div>
        </li>
    );
}

function ServerState({ status }: { status?: ServerStatus }) {
    if (!status) {
        return <StatusBadge status="neutral" label={t('Unknown')} />;
    }

    if (!status.joined) {
        return (
            <StatusBadge status="suspended" label={t('Waiting to connect')} />
        );
    }

    return status.reachable ? (
        <StatusBadge status="active" label={t('Connected')} />
    ) : (
        <StatusBadge status="failed" label={t('Not answering')} />
    );
}

function Buttons({
    label,
    processing,
    destructive = false,
}: {
    label: string;
    processing: boolean;
    destructive?: boolean;
}) {
    return (
        <DialogFooter>
            <DialogClose asChild>
                <Button type="button" variant="secondary">
                    {t('Cancel')}
                </Button>
            </DialogClose>
            <Button
                type="submit"
                variant={destructive ? 'destructive' : 'default'}
                disabled={processing}
            >
                {processing && <Spinner />}
                {label}
            </Button>
        </DialogFooter>
    );
}

function Field({
    id,
    label,
    error,
    hint,
    children,
}: {
    id: string;
    label: string;
    error?: string;
    hint?: string;
    children: ReactNode;
}) {
    return (
        <div className="grid gap-2">
            <Label htmlFor={id}>{label}</Label>
            {children}
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
            <InputError message={error} />
        </div>
    );
}

function AddForm() {
    return (
        <Form
            {...store.form()}
            options={{ preserveScroll: true }}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{t('Add server')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                'The DNS cluster page of the hosting server shows the name and address to enter here.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <Field
                        id="server-name"
                        label={t('Server name')}
                        error={errors.name}
                    >
                        <Input
                            id="server-name"
                            name="name"
                            required
                            maxLength={150}
                            autoComplete="off"
                            autoCapitalize="none"
                            spellCheck={false}
                            placeholder="server1.example.com"
                            className="font-mono"
                            aria-invalid={errors.name ? true : undefined}
                        />
                    </Field>
                    <Field
                        id="server-address"
                        label={t('IPv4 address')}
                        error={errors.address}
                    >
                        <Input
                            id="server-address"
                            name="address"
                            required
                            maxLength={15}
                            autoComplete="off"
                            spellCheck={false}
                            placeholder="203.0.113.10"
                            className="font-mono"
                            aria-invalid={errors.address ? true : undefined}
                        />
                    </Field>
                    <Buttons label={t('Add server')} processing={processing} />
                </>
            )}
        </Form>
    );
}

function AddressForm({
    server,
    onSuccess,
}: {
    server: HostingServer;
    onSuccess: () => void;
}) {
    return (
        <Form
            {...update.form(server.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Change the address of :name', {
                                name: server.name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'After the hosting server moved to another IP address. Its join code stays the same.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <Field
                        id="new-address"
                        label={t('IPv4 address')}
                        error={errors.address}
                    >
                        <Input
                            id="new-address"
                            name="address"
                            required
                            maxLength={15}
                            defaultValue={server.address}
                            autoComplete="off"
                            spellCheck={false}
                            className="font-mono"
                            aria-invalid={errors.address ? true : undefined}
                        />
                    </Field>
                    <Buttons label={t('Save')} processing={processing} />
                </>
            )}
        </Form>
    );
}

function RenewForm({ server }: { server: HostingServer }) {
    return (
        <Form
            {...renew.form(server.id)}
            options={{ preserveScroll: true }}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Make a new join code for :name?', {
                                name: server.name,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'The old code stops working at once. This DNS server keeps answering for its domains, but gets no changes until you paste the new code on that server.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <InputError message={errors.code} />
                    <Buttons
                        label={t('Make a new code')}
                        processing={processing}
                    />
                </>
            )}
        </Form>
    );
}

function RemoveForm({
    server,
    domains,
    onSuccess,
}: {
    server: HostingServer;
    domains: string[];
    onSuccess: () => void;
}) {
    return (
        <Form
            {...destroy.form(server.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Remove :name?', { name: server.name })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'This DNS server stops answering for its domains at once. The domains on the hosting server itself stay as they are.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    {domains.length > 0 && (
                        <Alert>
                            <TriangleAlert />
                            <AlertDescription>
                                <p>
                                    {tc(
                                        ':count domain goes from this DNS server:|:count domains go from this DNS server:',
                                        domains.length,
                                    )}
                                </p>
                                <p className="max-h-40 overflow-y-auto font-mono text-xs break-all">
                                    {domains.join(', ')}
                                </p>
                            </AlertDescription>
                        </Alert>
                    )}
                    <InputError message={errors.server} />
                    <Buttons
                        label={t('Remove')}
                        processing={processing}
                        destructive
                    />
                </>
            )}
        </Form>
    );
}

function CodeView({ joinCode }: { joinCode: JoinCode }) {
    const [copied, copy] = useClipboard();

    return (
        <div className="space-y-4">
            <DialogHeader>
                <DialogTitle>
                    {t('Join code for :name', { name: joinCode.server })}
                </DialogTitle>
                <DialogDescription>
                    {t(
                        'Paste it in the panel of :name, on the DNS cluster page. Keep it as safe as a password: with it, someone could read the DNS zones of that server.',
                        { name: joinCode.server },
                    )}
                </DialogDescription>
            </DialogHeader>
            <code className="block rounded-xl border bg-muted/40 px-3 py-2.5 font-mono text-xs break-all">
                {joinCode.code}
            </code>
            <DialogFooter>
                <DialogClose asChild>
                    <Button type="button" variant="secondary">
                        {t('Close')}
                    </Button>
                </DialogClose>
                <Button type="button" onClick={() => copy(joinCode.code)}>
                    {copied ? <Check /> : <Copy />}
                    {copied ? t('Copied') : t('Copy')}
                </Button>
            </DialogFooter>
        </div>
    );
}
