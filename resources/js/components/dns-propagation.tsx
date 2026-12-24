import { useHttp } from '@inertiajs/react';
import { RotateCw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import {
    DialogClose,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Spinner } from '@/components/ui/spinner';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';

type Server = {
    name: string;
    /** Null for a nameserver that public DNS gives no address of. */
    address: string | null;
    /** A nameserver of the domain here, not a public resolver. */
    own: boolean;
    state: 'same' | 'different' | 'missing' | 'silent';
    values: string[];
    /** The seconds a resolver still keeps its answer. */
    ttl: number;
};

type Propagation = {
    name: string;
    type: string;
    expected: string[];
    servers: Server[];
};

const states: Record<
    Server['state'],
    { status: string; label: TranslationKey }
> = {
    same: { status: 'active', label: tk('Up to date') },
    different: { status: 'suspended', label: tk('Other answer') },
    missing: { status: 'suspended', label: tk('Not found') },
    silent: { status: 'cancelled', label: tk('No answer') },
};

/**
 * What the domain's nameservers and public resolvers answer for one record,
 * next to what the panel has: the contents of a dialog, which asks as soon as
 * it opens.
 */
export function DnsPropagation({ url }: { url: string }) {
    const http = useHttp<Record<string, never>, Propagation>({});
    const [result, setResult] = useState<Propagation | null>(null);
    const [failed, setFailed] = useState(false);

    const check = async () => {
        setFailed(false);

        try {
            const answer = await http.get(url);

            if (answer) {
                setResult(answer);
            }
        } catch {
            setFailed(true);
        }
    };

    useEffect(() => {
        void check();
        // Once for this record; the button below asks again.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [url]);

    const resolvers = result?.servers.filter((server) => !server.own) ?? [];

    return (
        <div className="grid min-w-0 gap-4 text-sm">
            <DialogHeader>
                <DialogTitle>{t('DNS propagation')}</DialogTitle>
                <DialogDescription>
                    {t(
                        'Whether the internet has this record as the panel has it. After a change, resolvers keep the old answer until its TTL ends.',
                    )}
                </DialogDescription>
            </DialogHeader>

            {failed && (
                <p className="text-destructive-foreground">
                    {t('The check did not finish. Try again in a moment.')}
                </p>
            )}

            {result === null ? (
                !failed && (
                    <p className="flex items-center gap-2 text-muted-foreground">
                        <Spinner />
                        {t('Asking public DNS…')}
                    </p>
                )
            ) : (
                <>
                    <div className="rounded-xl border p-4">
                        <p className="font-mono font-semibold break-all">
                            {result.type} {result.name}
                        </p>
                        <Values values={result.expected} />
                    </div>
                    <p>{summary(result)}</p>
                    <Servers
                        title={t('Nameservers of the domain here')}
                        servers={result.servers.filter((server) => server.own)}
                    />
                    <Servers
                        title={t('Public resolvers')}
                        servers={resolvers}
                    />
                </>
            )}

            <DialogFooter className="gap-2">
                <Button
                    type="button"
                    variant="outline"
                    disabled={http.processing}
                    onClick={check}
                >
                    {http.processing ? <Spinner /> : <RotateCw />}
                    {t('Check again')}
                </Button>
                <DialogClose asChild>
                    <Button type="button" variant="secondary">
                        {t('Close')}
                    </Button>
                </DialogClose>
            </DialogFooter>
        </div>
    );
}

function summary({ servers, type }: Propagation): string {
    const own = servers.filter((server) => server.own);
    const resolvers = servers.filter((server) => !server.own);
    const answered = resolvers.filter((server) => server.state !== 'silent');
    const same = answered.filter((server) => server.state === 'same');

    if (answered.length === 0) {
        return t(
            'No public resolver answered. This server may not be allowed to ask them.',
        );
    }

    if (same.length === answered.length) {
        return t('Every resolver that answered has the record as it is here.');
    }

    const count = tc(
        ':same of :count resolver has the record as it is here.|:same of :count resolvers have the record as it is here.',
        answered.length,
        { same: same.length },
    );

    if (type === 'NS') {
        return `${count} ${t('If the others stay different, set these nameservers at the registrar of the domain.')}`;
    }

    return own.length > 0 && own.every((server) => server.state === 'same')
        ? `${count} ${t('The nameservers here have the new answer, so the others follow by themselves. If they stay different, the domain uses other nameservers.')}`
        : `${count} ${t('Not every nameserver here has the new answer yet. Check again in a minute.')}`;
}

function Servers({ title, servers }: { title: string; servers: Server[] }) {
    if (servers.length === 0) {
        return null;
    }

    return (
        <div className="grid gap-1">
            <p className="font-medium">{title}</p>
            <ul className="divide-y">
                {servers.map((server) => (
                    <li
                        key={`${server.name} ${server.address}`}
                        className="grid gap-1 py-2"
                    >
                        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                            <span className="break-all">
                                {server.name}{' '}
                                <span className="font-mono text-xs text-muted-foreground">
                                    {server.address}
                                </span>
                            </span>
                            <StatusBadge
                                status={states[server.state].status}
                                label={t(states[server.state].label)}
                            />
                        </div>
                        {server.state === 'different' && (
                            <>
                                <Values values={server.values} />
                                {!server.own && server.ttl > 0 && (
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            'Keeps this answer for at most :time.',
                                            { time: remaining(server.ttl) },
                                        )}
                                    </p>
                                )}
                            </>
                        )}
                    </li>
                ))}
            </ul>
        </div>
    );
}

function Values({ values }: { values: string[] }) {
    return (
        <ul className="grid gap-0.5 font-mono text-xs text-muted-foreground">
            {values.map((value) => (
                <li key={value} className="break-all">
                    {value}
                </li>
            ))}
        </ul>
    );
}

/** Seconds in the largest unit that fits, rounded up. */
function remaining(seconds: number): string {
    if (seconds < 60) {
        return tc(':count second|:count seconds', seconds);
    }

    return seconds < 3600
        ? tc(':count minute|:count minutes', Math.ceil(seconds / 60))
        : tc(':count hour|:count hours', Math.ceil(seconds / 3600));
}
