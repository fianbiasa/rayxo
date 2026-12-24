import { router } from '@inertiajs/react';
import { RotateCw } from 'lucide-react';
import { useState } from 'react';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';

/** Where a nameserver leads on the internet (NameserverCheckService). */
export type CheckedNameserver = {
    name: string;
    status: 'ok' | 'self' | 'wrong' | 'missing' | 'unknown';
    addresses: string[];
    /** The names of the servers it leads to, of those the panel knows. */
    servers: string[];
};

/**
 * Where the saved nameservers lead, once public DNS has answered. `prop` is
 * the page's deferred prop, so it can be asked again.
 */
export function NameserverCheck({
    checked,
    prop,
}: {
    checked: CheckedNameserver[] | null | undefined;
    prop: string;
}) {
    const [checking, setChecking] = useState(false);

    if (checked === null) {
        return null;
    }

    return (
        <div className="grid gap-3 rounded-xl border p-4 text-sm">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="font-medium">
                    {t('Where the saved nameservers lead now')}
                </p>
                <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    disabled={checking || checked === undefined}
                    onClick={() =>
                        router.reload({
                            only: [prop],
                            onStart: () => setChecking(true),
                            onFinish: () => setChecking(false),
                        })
                    }
                >
                    {checking ? <Spinner /> : <RotateCw />}
                    {t('Check again')}
                </Button>
            </div>
            {checked === undefined ? (
                <p className="flex items-center gap-2 text-muted-foreground">
                    <Spinner />
                    {t('Asking public DNS…')}
                </p>
            ) : (
                <ul className="divide-y">
                    {checked.map((nameserver) => (
                        <li
                            key={nameserver.name}
                            className="grid gap-1 py-3 first:pt-0 last:pb-0"
                        >
                            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                                <span className="font-mono break-all">
                                    {nameserver.name}
                                </span>
                                <NameserverStatus nameserver={nameserver} />
                            </div>
                            <p className="break-words text-muted-foreground">
                                {explain(nameserver)}
                            </p>
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}

function NameserverStatus({ nameserver }: { nameserver: CheckedNameserver }) {
    switch (nameserver.status) {
        case 'ok':
            return <StatusBadge status="active" label={t('Correct')} />;
        case 'self':
            return (
                <StatusBadge
                    status="suspended"
                    label={t('Not on a DNS server')}
                />
            );
        case 'wrong':
            return <StatusBadge status="failed" label={t('Wrong server')} />;
        case 'missing':
            return <StatusBadge status="failed" label={t('No A record')} />;
        default:
            return <StatusBadge status="cancelled" label={t('Unknown')} />;
    }
}

function explain({ status, addresses, servers }: CheckedNameserver): string {
    const values = {
        addresses: addresses.join(', '),
        servers: servers.join(', '),
    };

    switch (status) {
        case 'ok':
            return t('Points to :addresses (:servers).', values);
        case 'self':
            return t(
                'Points to :addresses, this server itself. The domains work, but not while this server is down.',
                values,
            );
        case 'wrong':
            return t(
                'Points to :addresses, which does not have the domains of this server. Correct its A record.',
                values,
            );
        case 'missing':
            return t(
                'The internet does not find this name, so it cannot answer for any domain. Add its A record.',
            );
        default:
            return t(
                'Public DNS gave no answer for this name. If that stays so, check its own domain at the registrar.',
            );
    }
}

/**
 * Why nameservers were not saved, with the choice to save them anyway: a
 * submit button of the form around it. It must follow the form's own, as
 * the Enter key presses the first.
 */
export function SaveNameserversAnyway({
    message,
    processing,
}: {
    message: string | undefined;
    processing: boolean;
}) {
    return message ? (
        <Alert variant="destructive">
            <AlertDescription className="grid justify-items-start gap-3">
                {message}
                <Button
                    type="submit"
                    name="save_anyway"
                    value="1"
                    variant="secondary"
                    size="sm"
                    disabled={processing}
                >
                    {t('Save anyway')}
                </Button>
            </AlertDescription>
        </Alert>
    ) : null;
}
