import { Head, Link, router } from '@inertiajs/react';
import {
    ArrowLeft,
    ChartColumn,
    Download,
    ExternalLink,
    RefreshCw,
    Search,
} from 'lucide-react';
import type { FormEvent } from 'react';
import { useState } from 'react';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { formatBytes, formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import { index as domainsIndex, statistics } from '@/routes/domains';
import { download, show } from '@/routes/domains/logs';

type Kind = 'access' | 'error' | 'apache-error' | 'modsec_audit';

type Log = {
    lines: string[];
    size: number;
    modified_at: string | null;
    partial: boolean;
    error: string | null;
};

type Props = {
    domain: { id: number; name: string; display_name: string; status: string };
    kind: Kind;
    lines: number;
    filter: string;
    log: Log;
    options: { kinds: Kind[]; line_choices: number[]; max_filter: number };
};

const kindLabels: Record<
    Kind,
    { title: TranslationKey; description: TranslationKey }
> = {
    access: {
        title: tk('Access'),
        description: tk('Every visit: IP, time, page, status and browser.'),
    },
    error: {
        title: tk('Error'),
        description: tk(
            'Errors from Nginx: refused requests, trouble reaching Apache and connection problems. Pages that are not found are logged in the access log with status 404.',
        ),
    },
    'apache-error': {
        title: tk('PHP error'),
        description: tk(
            'Errors from Apache and PHP: error messages, warnings and failing scripts.',
        ),
    },
    modsec_audit: {
        title: tk('ModSecurity (WAF)'),
        description: tk(
            'Requests matched by the WAF rules (OWASP CRS): the blocked ones, or the ones only logged in detection mode. Empty when ModSecurity is off for this domain.',
        ),
    },
};

export default function DomainLogs({
    domain,
    kind,
    lines,
    filter,
    log,
    options,
}: Props) {
    const [search, setSearch] = useState(filter);
    const [loading, setLoading] = useState(false);

    const visit = (next: { kind?: Kind; lines?: number; filter?: string }) => {
        const query = { kind, lines, filter: search, ...next };

        router.get(
            show.url(domain.id),
            {
                kind: query.kind,
                lines: query.lines,
                ...(query.filter !== '' ? { filter: query.filter } : {}),
            },
            {
                only: ['kind', 'lines', 'filter', 'log'],
                preserveState: true,
                preserveScroll: true,
                replace: true,
                onStart: () => setLoading(true),
                onFinish: () => setLoading(false),
            },
        );
    };

    const submitFilter = (event: FormEvent) => {
        event.preventDefault();
        visit({ filter: search.trim() });
    };

    return (
        <>
            <Head
                title={t('Logs for :domain', { domain: domain.display_name })}
            />

            <div>
                <Button variant="ghost" size="sm" asChild className="-ml-2">
                    <Link href={domainsIndex()}>
                        <ArrowLeft /> {t('Domain names')}
                    </Link>
                </Button>
            </div>

            <PageHeader
                title={t('Logs & statistics')}
                description={t(
                    'Website logs of :domain from the last 14 days, and its visitor report.',
                    {
                        domain: (
                            <span className="font-semibold text-foreground">
                                {domain.display_name}
                            </span>
                        ),
                    },
                )}
            />

            <Panel
                title={t('Visitor statistics')}
                description={t(
                    'A GoAccess report from the last 14 days of access logs: visitors, pages, referrers, countries, browsers and errors. It is made when you open it, so it can take a few seconds for a busy website.',
                )}
            >
                <div>
                    <Button asChild>
                        <a
                            href={statistics.url(domain.id)}
                            target="_blank"
                            rel="noopener noreferrer"
                        >
                            <ChartColumn /> {t('Open report')}{' '}
                            <ExternalLink className="size-3.5" />
                        </a>
                    </Button>
                </div>
            </Panel>

            <Panel
                title={t('Logs')}
                description={t(kindLabels[kind].description)}
                action={
                    <Button variant="outline" size="sm" asChild>
                        <a href={download.url(domain.id, { query: { kind } })}>
                            <Download /> {t('Download 14 days')}
                        </a>
                    </Button>
                }
            >
                <div className="grid gap-4">
                    <div className="flex flex-wrap items-center gap-2">
                        {options.kinds.map((option) => (
                            <Button
                                key={option}
                                size="sm"
                                variant={
                                    option === kind ? 'default' : 'outline'
                                }
                                onClick={() => visit({ kind: option })}
                            >
                                {t(kindLabels[option].title)}
                            </Button>
                        ))}
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        <form
                            onSubmit={submitFilter}
                            className="flex min-w-64 flex-1 items-center gap-2"
                        >
                            <Input
                                value={search}
                                onChange={(event) =>
                                    setSearch(event.target.value)
                                }
                                maxLength={options.max_filter}
                                placeholder={t(
                                    'Filter, for example an IP, /wp-login.php or 404',
                                )}
                                aria-label={t('Filter lines')}
                                className="font-mono"
                            />
                            <Button
                                type="submit"
                                variant="outline"
                                size="icon"
                                aria-label={t('Filter')}
                            >
                                <Search />
                            </Button>
                        </form>
                        <Select
                            value={String(lines)}
                            onValueChange={(value) =>
                                visit({ lines: Number(value) })
                            }
                        >
                            <SelectTrigger
                                className="w-40"
                                aria-label={t('Number of lines')}
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                {options.line_choices.map((choice) => (
                                    <SelectItem
                                        key={choice}
                                        value={String(choice)}
                                    >
                                        {t('Last :number lines', {
                                            number: choice,
                                        })}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <Button
                            variant="outline"
                            size="icon"
                            aria-label={t('Reload')}
                            disabled={loading}
                            onClick={() => visit({})}
                        >
                            <RefreshCw
                                className={loading ? 'animate-spin' : undefined}
                            />
                        </Button>
                    </div>

                    {log.error !== null ? (
                        <p className="rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-100">
                            {log.error}
                        </p>
                    ) : log.lines.length === 0 ? (
                        <p className="text-sm text-muted-foreground">
                            {filter !== ''
                                ? t('No lines contain “:filter”.', { filter })
                                : t('This log is still empty.')}
                        </p>
                    ) : (
                        <pre className="max-h-[32rem] overflow-auto rounded-xl border bg-muted/40 p-4 font-mono text-xs leading-relaxed whitespace-pre">
                            {log.lines.join('\n')}
                        </pre>
                    )}

                    {log.modified_at && (
                        <p className="text-xs text-muted-foreground">
                            {t("Today's log is :size, last written :time.", {
                                size: formatBytes(log.size),
                                time: formatDateTime(log.modified_at),
                            })}
                            {log.partial &&
                                ` ${t('Only the last 4 MB was searched; download the log to see all of it.')}`}
                        </p>
                    )}
                </div>
            </Panel>
        </>
    );
}
