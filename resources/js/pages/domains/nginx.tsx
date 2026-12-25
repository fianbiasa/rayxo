import { Form, Head, Link, usePoll } from '@inertiajs/react';
import { ArrowLeft, Plus, Trash2 } from 'lucide-react';
import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { t, tc } from '@/lib/i18n';
import { index as domainsIndex } from '@/routes/domains';
import { update as updateHeaders } from '@/routes/domains/nginx/headers';
import { update as updateLimits } from '@/routes/domains/nginx/limits';
import { update as updateRoutes } from '@/routes/domains/nginx/routes';
import { update as updateStaticFolders } from '@/routes/domains/nginx/static-folders';
import { show as showWebSettings } from '@/routes/domains/web';
import { index as ticketsIndex } from '@/routes/tickets';

type HeaderRule = { path: string; name: string; value: string };

type Route = { path: string; target_id: number | null };

type StaticFolder = { path: string; folder: string; cache_seconds: number };

type Limits = {
    max_body_mb: number | null;
    timeout: number | null;
    streaming: boolean;
};

type Website = {
    id: number;
    name: string;
    display_name: string;
    status: string;
    document_root: string;
    app: 'node' | 'python' | null;
};

type Options = {
    max_headers: number;
    max_routes: number;
    max_static_folders: number;
    cache_seconds: number[];
    body_sizes: number[];
    default_body_mb: number;
    default_timeout: number;
    min_timeout: number;
    max_timeout: number;
};

type Props = {
    domain: Website;
    headers: HeaderRule[];
    routes: Route[];
    targets: { id: number; name: string }[];
    static_folders: StaticFolder[];
    limits: Limits;
    has_admin_config: boolean;
    options: Options;
};

const exampleHeader = 'Access-Control-Allow-Origin';

/** The headers most websites want, which say nothing about the website. */
const securityHeaders: HeaderRule[] = [
    { path: '/', name: 'X-Content-Type-Options', value: 'nosniff' },
    { path: '/', name: 'X-Frame-Options', value: 'SAMEORIGIN' },
    {
        path: '/',
        name: 'Referrer-Policy',
        value: 'strict-origin-when-cross-origin',
    },
];

/** Where well-known frameworks put the files their pages load. */
const frameworks: {
    name: string;
    app: 'node' | 'python';
    folder: StaticFolder;
}[] = [
    {
        name: 'Next.js',
        app: 'node',
        folder: {
            path: '/_next/static',
            folder: '.next/static',
            cache_seconds: 31536000,
        },
    },
    {
        name: 'Nuxt',
        app: 'node',
        folder: {
            path: '/_nuxt',
            folder: '.output/public/_nuxt',
            cache_seconds: 31536000,
        },
    },
    {
        name: 'Django',
        app: 'python',
        folder: {
            path: '/static',
            folder: 'staticfiles',
            cache_seconds: 86400,
        },
    },
];

function cacheLabel(seconds: number): string {
    switch (seconds) {
        case 0:
            return t('Not set');
        case 3600:
            return t('1 hour');
        case 86400:
            return t('1 day');
        case 2592000:
            return t('30 days');
        case 31536000:
            return t('1 year, never checked again');
        default:
            return String(seconds);
    }
}

export default function DomainNginxRules({
    domain,
    headers,
    routes,
    targets,
    static_folders,
    limits,
    has_admin_config,
    options,
}: Props) {
    const isBusy = domain.status === 'pending';
    const { start, stop } = usePoll(
        3000,
        { only: ['domain'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (isBusy) {
            start();
        } else {
            stop();
        }
    }, [isBusy, start, stop]);

    return (
        <>
            <Head
                title={t('Nginx rules for :domain', {
                    domain: domain.display_name,
                })}
            />

            <div className="flex flex-wrap gap-2">
                <Button variant="ghost" size="sm" asChild className="-ml-2">
                    <Link href={domainsIndex()}>
                        <ArrowLeft /> {t('Domain names')}
                    </Link>
                </Button>
                <Button variant="ghost" size="sm" asChild>
                    <Link href={showWebSettings(domain.id)}>
                        {t('Web settings')}
                    </Link>
                </Button>
            </div>

            <PageHeader
                title={t('Nginx rules')}
                description={t(
                    'How Nginx, the web server in front of :domain, answers its visitors. Every change is tested before it is used.',
                    {
                        domain: (
                            <span className="font-semibold text-foreground">
                                {domain.display_name}
                            </span>
                        ),
                    },
                )}
                actions={
                    <StatusBadge
                        status={domain.status}
                        label={
                            isBusy
                                ? t('Being applied')
                                : domain.status === 'failed'
                                  ? t('Failed to apply')
                                  : undefined
                        }
                    />
                }
            />

            {has_admin_config && (
                <div className="rounded-2xl border bg-muted/40 px-5 py-4 text-sm">
                    <span className="font-semibold">
                        {t(
                            'The administrator added configuration of their own to this website.',
                        )}
                    </span>{' '}
                    {t(
                        'It comes before the rules on this page. Ask them if something does not work the way you set it here.',
                    )}
                </div>
            )}

            <HeadersPanel
                domain={domain}
                headers={headers}
                max={options.max_headers}
            />

            <RoutesPanel
                domain={domain}
                routes={routes}
                targets={targets}
                max={options.max_routes}
            />

            {domain.app !== null && (
                <>
                    <StaticFoldersPanel
                        domain={domain}
                        app={domain.app}
                        folders={static_folders}
                        cacheSeconds={options.cache_seconds}
                        max={options.max_static_folders}
                    />
                    <LimitsPanel
                        domain={domain}
                        limits={limits}
                        options={options}
                    />
                </>
            )}

            <Panel title={t('Something else?')}>
                <p className="text-sm text-muted-foreground">
                    {t(
                        'If your app needs a setting that is not here, open a ticket with the part of the configuration its documentation asks for. The administrator can add it to this website.',
                    )}
                </p>
                <div className="mt-4">
                    <Button variant="outline" asChild>
                        <Link href={ticketsIndex()}>{t('Open a ticket')}</Link>
                    </Button>
                </div>
            </Panel>
        </>
    );
}

/** The rows of a list that is saved as a whole. */
function useRows<Row>(initial: Row[]) {
    const [rows, setRows] = useState<Row[]>(initial);

    return {
        rows,
        change: (index: number, row: Partial<Row>) =>
            setRows((current) =>
                current.map((value, i) =>
                    i === index ? { ...value, ...row } : value,
                ),
            ),
        add: (...added: Row[]) => setRows((current) => [...current, ...added]),
        remove: (index: number) =>
            setRows((current) => current.filter((_, i) => i !== index)),
    };
}

/** The first error of a row, whichever of its fields it is about. */
function rowError(
    errors: Record<string, string>,
    field: string,
    index: number,
): string | undefined {
    return Object.entries(errors).find(([key]) =>
        key.startsWith(`${field}.${index}.`),
    )?.[1];
}

function Field({ label, children }: { label: string; children: ReactNode }) {
    return (
        <label className="grid min-w-0 gap-1 text-xs font-medium text-muted-foreground">
            {label}
            {children}
        </label>
    );
}

function RemoveButton({ onClick }: { onClick: () => void }) {
    return (
        <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t('Delete row')}
            onClick={onClick}
        >
            <Trash2 />
        </Button>
    );
}

function SaveBar({
    processing,
    children,
}: {
    processing: boolean;
    children: ReactNode;
}) {
    return (
        <div className="flex flex-wrap gap-2">
            {children}
            <Button disabled={processing}>
                {processing && <Spinner />}
                {t('Save')}
            </Button>
        </div>
    );
}

function HeadersPanel({
    domain,
    headers,
    max,
}: {
    domain: Website;
    headers: HeaderRule[];
    max: number;
}) {
    const { rows, change, add, remove } = useRows(headers);
    const missing = securityHeaders.filter(
        (header) =>
            !rows.some(
                (row) =>
                    row.name.toLowerCase() === header.name.toLowerCase() &&
                    row.path === header.path,
            ),
    );

    return (
        <Panel
            title={t('Response headers')}
            description={t(
                'Sent with every answer below the path, also with images, styles and scripts, which .htaccess does not reach. Each replaces the header of that name your website sends itself. Leave the value empty to remove that header.',
            )}
        >
            <Form
                {...updateHeaders.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ headers: rows })}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        {rows.length === 0 && (
                            <p className="text-sm text-muted-foreground">
                                {t(
                                    'None yet; visitors get the headers your website sends.',
                                )}
                            </p>
                        )}
                        {rows.map((row, index) => (
                            <div key={index} className="grid gap-1">
                                <div className="grid grid-cols-[1fr_auto] items-end gap-2 md:grid-cols-[9rem_16rem_1fr_auto]">
                                    <div className="grid gap-2 md:contents">
                                        <Field label={t('Path')}>
                                            <Input
                                                value={row.path}
                                                onChange={(event) =>
                                                    change(index, {
                                                        path: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder="/"
                                                className="font-mono text-foreground"
                                            />
                                        </Field>
                                        <Field label={t('Header')}>
                                            <Input
                                                value={row.name}
                                                onChange={(event) =>
                                                    change(index, {
                                                        name: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder={exampleHeader}
                                                className="font-mono text-foreground"
                                            />
                                        </Field>
                                        <Field label={t('Value')}>
                                            <Input
                                                value={row.value}
                                                onChange={(event) =>
                                                    change(index, {
                                                        value: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder={t(
                                                    'Empty: removed',
                                                )}
                                                className="font-mono text-foreground"
                                            />
                                        </Field>
                                    </div>
                                    <RemoveButton
                                        onClick={() => remove(index)}
                                    />
                                </div>
                                <InputError
                                    message={rowError(errors, 'headers', index)}
                                />
                            </div>
                        ))}
                        <InputError message={errors.headers} />

                        <SaveBar processing={processing}>
                            <Button
                                type="button"
                                variant="outline"
                                disabled={rows.length >= max}
                                onClick={() =>
                                    add({ path: '/', name: '', value: '' })
                                }
                            >
                                <Plus /> {t('Add')}
                            </Button>
                            {missing.length > 0 &&
                                rows.length + missing.length <= max && (
                                    <Button
                                        type="button"
                                        variant="outline"
                                        onClick={() => add(...missing)}
                                    >
                                        <Plus /> {t('Usual security headers')}
                                    </Button>
                                )}
                        </SaveBar>
                    </>
                )}
            </Form>
        </Panel>
    );
}

function RoutesPanel({
    domain,
    routes,
    targets,
    max,
}: {
    domain: Website;
    routes: Route[];
    targets: Props['targets'];
    max: number;
}) {
    const { rows, change, add, remove } = useRows(routes);

    return (
        <Panel
            title={t('Paths answered by another website')}
            description={t(
                'Send a path such as /api, and everything below it, to another domain, subdomain or app of this account. Visitors stay at :domain, and the other website gets the address unchanged: /api/users stays /api/users.',
                { domain: domain.display_name },
            )}
        >
            <Form
                {...updateRoutes.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ routes: rows })}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        {rows.length === 0 && (
                            <p className="text-sm text-muted-foreground">
                                {targets.length === 0
                                    ? t(
                                          'This account has no other website yet. Add a subdomain for the part that should answer the path, such as api.:domain.',
                                          { domain: domain.display_name },
                                      )
                                    : t(
                                          'None yet; this website answers every path itself.',
                                      )}
                            </p>
                        )}
                        {rows.map((row, index) => (
                            <div key={index} className="grid gap-1">
                                <div className="grid grid-cols-[1fr_auto] items-end gap-2 md:grid-cols-[16rem_1fr_auto]">
                                    <div className="grid gap-2 md:contents">
                                        <Field label={t('Path')}>
                                            <Input
                                                value={row.path}
                                                onChange={(event) =>
                                                    change(index, {
                                                        path: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder="/api"
                                                className="font-mono text-foreground"
                                            />
                                        </Field>
                                        <Field label={t('Answered by')}>
                                            <Select
                                                value={
                                                    row.target_id === null
                                                        ? ''
                                                        : String(row.target_id)
                                                }
                                                onValueChange={(value) =>
                                                    change(index, {
                                                        target_id:
                                                            Number(value),
                                                    })
                                                }
                                            >
                                                <SelectTrigger
                                                    aria-label={t(
                                                        'Answered by',
                                                    )}
                                                    className="w-full text-foreground"
                                                >
                                                    <SelectValue
                                                        placeholder={t(
                                                            'Choose a website',
                                                        )}
                                                    />
                                                </SelectTrigger>
                                                <SelectContent>
                                                    {targets.map((target) => (
                                                        <SelectItem
                                                            key={target.id}
                                                            value={String(
                                                                target.id,
                                                            )}
                                                        >
                                                            {target.name}
                                                        </SelectItem>
                                                    ))}
                                                </SelectContent>
                                            </Select>
                                        </Field>
                                    </div>
                                    <RemoveButton
                                        onClick={() => remove(index)}
                                    />
                                </div>
                                <InputError
                                    message={rowError(errors, 'routes', index)}
                                />
                            </div>
                        ))}
                        <InputError message={errors.routes} />

                        {(targets.length > 0 || routes.length > 0) && (
                            <SaveBar processing={processing}>
                                <Button
                                    type="button"
                                    variant="outline"
                                    disabled={
                                        rows.length >= max ||
                                        targets.length === 0
                                    }
                                    onClick={() =>
                                        add({
                                            path: '',
                                            target_id:
                                                targets.length === 1
                                                    ? targets[0].id
                                                    : null,
                                        })
                                    }
                                >
                                    <Plus /> {t('Add')}
                                </Button>
                            </SaveBar>
                        )}
                    </>
                )}
            </Form>
        </Panel>
    );
}

function StaticFoldersPanel({
    domain,
    app,
    folders,
    cacheSeconds,
    max,
}: {
    domain: Website;
    app: 'node' | 'python';
    folders: StaticFolder[];
    cacheSeconds: number[];
    max: number;
}) {
    const { rows, change, add, remove } = useRows(folders);
    const presets = frameworks.filter(
        (framework) =>
            framework.app === app &&
            !rows.some((row) => row.path === framework.folder.path),
    );

    return (
        <Panel
            title={t('Static folders')}
            description={t(
                'Nginx sends the files of these folders straight from disk, without asking your app: faster, and also while the app restarts. The folders are inside :folder. PHP files in them are never sent.',
                {
                    folder: (
                        <code className="font-mono">
                            {domain.document_root}
                        </code>
                    ),
                },
            )}
        >
            <Form
                {...updateStaticFolders.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ static_folders: rows })}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        {rows.length === 0 && (
                            <p className="text-sm text-muted-foreground">
                                {t('None yet; your app sends every file.')}
                            </p>
                        )}
                        {rows.map((row, index) => (
                            <div key={index} className="grid gap-1">
                                <div className="grid grid-cols-[1fr_auto] items-end gap-2 md:grid-cols-[1fr_1fr_15rem_auto]">
                                    <div className="grid gap-2 md:contents">
                                        <Field label={t('Path')}>
                                            <Input
                                                value={row.path}
                                                onChange={(event) =>
                                                    change(index, {
                                                        path: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder="/static"
                                                className="font-mono text-foreground"
                                            />
                                        </Field>
                                        <Field label={t('Folder')}>
                                            <Input
                                                value={row.folder}
                                                onChange={(event) =>
                                                    change(index, {
                                                        folder: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder="dist/static"
                                                className="font-mono text-foreground"
                                            />
                                        </Field>
                                        <Field label={t('Browsers keep them')}>
                                            <Select
                                                value={String(
                                                    row.cache_seconds,
                                                )}
                                                onValueChange={(value) =>
                                                    change(index, {
                                                        cache_seconds:
                                                            Number(value),
                                                    })
                                                }
                                            >
                                                <SelectTrigger
                                                    aria-label={t(
                                                        'Browsers keep them',
                                                    )}
                                                    className="w-full text-foreground"
                                                >
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent>
                                                    {cacheSeconds.map(
                                                        (seconds) => (
                                                            <SelectItem
                                                                key={seconds}
                                                                value={String(
                                                                    seconds,
                                                                )}
                                                            >
                                                                {cacheLabel(
                                                                    seconds,
                                                                )}
                                                            </SelectItem>
                                                        ),
                                                    )}
                                                </SelectContent>
                                            </Select>
                                        </Field>
                                    </div>
                                    <RemoveButton
                                        onClick={() => remove(index)}
                                    />
                                </div>
                                <InputError
                                    message={rowError(
                                        errors,
                                        'static_folders',
                                        index,
                                    )}
                                />
                            </div>
                        ))}
                        <InputError message={errors.static_folders} />
                        <p className="text-sm text-muted-foreground">
                            {t(
                                'Only choose a year for files whose name changes with their content, as build tools make them.',
                            )}
                        </p>

                        <SaveBar processing={processing}>
                            <Button
                                type="button"
                                variant="outline"
                                disabled={rows.length >= max}
                                onClick={() =>
                                    add({
                                        path: '',
                                        folder: '',
                                        cache_seconds: 0,
                                    })
                                }
                            >
                                <Plus /> {t('Add')}
                            </Button>
                            {rows.length < max &&
                                presets.map((framework) => (
                                    <Button
                                        key={framework.name}
                                        type="button"
                                        variant="outline"
                                        onClick={() => add(framework.folder)}
                                    >
                                        <Plus /> {framework.name}
                                    </Button>
                                ))}
                        </SaveBar>
                    </>
                )}
            </Form>
        </Panel>
    );
}

function LimitsPanel({
    domain,
    limits,
    options,
}: {
    domain: Website;
    limits: Limits;
    options: Options;
}) {
    const [size, setSize] = useState(limits.max_body_mb);
    const [timeout, setTimeout] = useState(
        limits.timeout === null ? '' : String(limits.timeout),
    );
    const [streaming, setStreaming] = useState(limits.streaming);
    // A size the server no longer allows stays visible until it is changed.
    const sizes =
        size === null || options.body_sizes.includes(size)
            ? options.body_sizes
            : [...options.body_sizes, size];

    return (
        <Panel
            title={t('App limits')}
            description={t(
                'What Nginx lets your app receive, and how long it waits for its answer.',
            )}
        >
            <Form
                {...updateLimits.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({
                    max_body_mb: size,
                    timeout: timeout.trim() === '' ? null : timeout,
                    streaming,
                })}
                className="grid gap-5"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-5 sm:grid-cols-2">
                            <div className="grid content-start gap-2">
                                <Label htmlFor="max-body">
                                    {t('Largest upload')}
                                </Label>
                                <Select
                                    value={
                                        size === null ? 'default' : String(size)
                                    }
                                    onValueChange={(value) =>
                                        setSize(
                                            value === 'default'
                                                ? null
                                                : Number(value),
                                        )
                                    }
                                >
                                    <SelectTrigger
                                        id="max-body"
                                        className="w-full"
                                    >
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="default">
                                            {t('Default (:size MB)', {
                                                size: options.default_body_mb,
                                            })}
                                        </SelectItem>
                                        {sizes.map((value) => (
                                            <SelectItem
                                                key={value}
                                                value={String(value)}
                                            >
                                                {value} MB
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                                <InputError message={errors.max_body_mb} />
                            </div>
                            <div className="grid content-start gap-2">
                                <Label htmlFor="app-timeout">
                                    {t('Time to answer (seconds)')}
                                </Label>
                                <Input
                                    id="app-timeout"
                                    type="number"
                                    inputMode="numeric"
                                    min={options.min_timeout}
                                    max={options.max_timeout}
                                    value={timeout}
                                    onChange={(event) =>
                                        setTimeout(event.target.value)
                                    }
                                    placeholder={String(
                                        options.default_timeout,
                                    )}
                                />
                                <p className="text-xs text-muted-foreground">
                                    {tc(
                                        'Empty is :count second. A WebSocket that stays silent this long is closed too.|Empty is :count seconds. A WebSocket that stays silent this long is closed too.',
                                        options.default_timeout,
                                    )}
                                </p>
                                <InputError message={errors.timeout} />
                            </div>
                        </div>
                        <div className="flex items-start gap-3">
                            <Checkbox
                                id="streaming"
                                checked={streaming}
                                onCheckedChange={(checked) =>
                                    setStreaming(checked === true)
                                }
                                className="mt-0.5"
                            />
                            <div className="grid gap-1">
                                <Label htmlFor="streaming">
                                    {t('Send answers on as they come')}
                                </Label>
                                <p className="text-sm text-muted-foreground">
                                    {t(
                                        'For apps that send an answer in pieces, such as server-sent events or the text of an AI. Otherwise Nginx collects it first.',
                                    )}
                                </p>
                            </div>
                        </div>
                        <InputError message={errors.app} />
                        <div>
                            <Button disabled={processing}>
                                {processing && <Spinner />}
                                {t('Save')}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </Panel>
    );
}
