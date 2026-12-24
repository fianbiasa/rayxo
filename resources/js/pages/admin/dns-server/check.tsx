import { Form, Head } from '@inertiajs/react';
import { CircleCheck, Search, TriangleAlert } from 'lucide-react';
import { check } from '@/actions/App/Http/Controllers/Admin/DnsServer/DomainController';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';

type Answer = {
    name: string;
    address: string;
    /** "synced" when it answers for the domain, "missing" or "silent". */
    state: string;
    serial: number;
};

type Props = {
    domain: string | null;
    result: {
        /** This DNS server first, then the server the domain comes from. */
        servers: Answer[];
        nameservers: string[];
        source: string | null;
        /**
         * Whether one of the nameservers leads to this server, by whatever
         * name; null when that could not be looked up.
         */
        asked: boolean | null;
    } | null;
};

export default function DnsServerCheck({ domain, result }: Props) {
    return (
        <>
            <Head title={t('Check a domain')} />

            <PageHeader
                title={t('Check a domain')}
                description={t(
                    'What this DNS server, the server a domain comes from and the internet say about it.',
                )}
            />

            <Panel>
                <Form
                    {...check.form()}
                    options={{ preserveState: true, replace: true }}
                    className="grid gap-2"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="flex max-w-xl items-center gap-2">
                                <Input
                                    name="domain"
                                    defaultValue={domain ?? ''}
                                    required
                                    maxLength={253}
                                    autoComplete="off"
                                    autoCapitalize="none"
                                    spellCheck={false}
                                    placeholder="example.com"
                                    aria-label={t('Domain')}
                                    aria-invalid={
                                        errors.domain ? true : undefined
                                    }
                                    className="h-10 font-mono"
                                />
                                <Button type="submit" disabled={processing}>
                                    {processing ? <Spinner /> : <Search />}
                                    {t('Check')}
                                </Button>
                            </div>
                            <InputError message={errors.domain} />
                        </>
                    )}
                </Form>
            </Panel>

            {domain !== null && result !== null && (
                <Panel
                    title={<span className="break-all">{domain}</span>}
                    description={
                        result.source === null
                            ? t('No server here has this domain.')
                            : t('Comes from :server.', {
                                  server: result.source,
                              })
                    }
                >
                    <div className="grid gap-5">
                        <Verdict result={result} />
                        <ul className="divide-y text-sm">
                            {result.servers.map((server) => (
                                <li
                                    key={server.address}
                                    className="flex flex-wrap items-center gap-x-3 gap-y-2 py-3 first:pt-0"
                                >
                                    <span className="font-semibold break-all">
                                        {server.name}
                                    </span>
                                    <span className="font-mono text-xs text-muted-foreground">
                                        {server.address}
                                    </span>
                                    <AnswerState answer={server} />
                                    {server.serial > 0 && (
                                        <span className="font-mono text-xs text-muted-foreground">
                                            {t('version :serial', {
                                                serial: server.serial,
                                            })}
                                        </span>
                                    )}
                                </li>
                            ))}
                            <li className="flex flex-wrap items-center gap-x-3 gap-y-2 py-3 last:pb-0">
                                <span className="font-semibold">
                                    {t('Nameservers on the internet')}
                                </span>
                                <span className="font-mono text-xs break-all text-muted-foreground">
                                    {result.nameservers.join(', ') || '—'}
                                </span>
                            </li>
                        </ul>
                    </div>
                </Panel>
            )}
        </>
    );
}

function AnswerState({ answer }: { answer: Answer }) {
    switch (answer.state) {
        case 'synced':
            return <StatusBadge status="active" label={t('Answers')} />;
        case 'silent':
            return <StatusBadge status="failed" label={t('Not answering')} />;
        default:
            return (
                <StatusBadge
                    status="suspended"
                    label={t('Does not have the domain')}
                />
            );
    }
}

/** The one thing to do about the domain, or that it is fine. */
function Verdict({ result }: { result: NonNullable<Props['result']> }) {
    const [here, source] = result.servers;
    let problem: string | null = null;

    if (here.state === 'silent') {
        problem = t(
            'This DNS server does not answer on its public address. Check that PowerDNS runs (systemctl status pdns) and that no firewall blocks port 53.',
        );
    } else if (here.state !== 'synced') {
        problem = t(
            'This DNS server does not have the domain. Add it to a hosting server that is connected here.',
        );
    } else if (source?.state === 'synced' && source.serial !== here.serial) {
        problem = t(
            'This DNS server does not have the newest version yet; it follows within a minute.',
        );
    } else if (result.nameservers.length === 0) {
        problem = t(
            'The internet knows no nameservers for this domain. Set them at its registrar.',
        );
    } else if (result.asked === null) {
        problem = t(
            'Public DNS did not tell whether the nameservers of the domain lead to this DNS server. Check again in a moment.',
        );
    } else if (!result.asked) {
        problem = t(
            'None of the nameservers of the domain leads to :name. Change the nameservers at its registrar, or point their A records to :address.',
            { name: here.name, address: here.address },
        );
    }

    return (
        <Alert>
            {problem === null ? <CircleCheck /> : <TriangleAlert />}
            <AlertDescription>
                {problem ??
                    t(
                        'All good: this DNS server has the domain, and the internet asks it.',
                    )}
            </AlertDescription>
        </Alert>
    );
}
