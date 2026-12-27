import { Form, Head, router, usePoll } from '@inertiajs/react';
import {
    Copy,
    KeyRound,
    Pause,
    Pencil,
    Play,
    Plus,
    Repeat,
    RotateCw,
    ScrollText,
    Trash2,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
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
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { formatLogTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { cn } from '@/lib/utils';
import { destroy, restart, store, toggle, update } from '@/routes/workers';
import type { AccountLimits } from '@/types';

type Kind = 'command' | 'reverb';

type WorkerRow = {
    id: number;
    name: string;
    kind: Kind;
    command: string | null;
    folder: string;
    path: string | null;
    copies: number;
    enabled: boolean;
    status: 'pending' | 'active' | 'failed' | 'restoring';
    domain_id: number;
    domain: string;
    php_version: string;
    /** For Reverb: where the app and its visitors find it. */
    env: { host: string; port: number; scheme: string } | null;
};

/** How a process is doing on the server: its copy that does worst. */
type WorkerState = {
    state:
        | 'running'
        | 'starting'
        | 'restarting'
        | 'stopping'
        | 'stopped'
        | 'unknown';
    running: number;
    message: string;
};

type OutputLine = {
    time: string;
    copy: number;
    text: string;
    event: 'started' | 'stopped' | null;
    code: string | null;
};

type DomainOption = {
    id: number;
    name: string;
    folder: string;
    php_version: string;
};

type Props = {
    workers: WorkerRow[];
    states?: Record<string, WorkerState>;
    domains: DomainOption[];
    home: string;
    limits: AccountLimits;
    max_copies: number;
    output?: { id: number; lines: OutputLine[] | null } | null;
};

type Action =
    | { type: 'create' }
    | { type: 'edit'; worker: WorkerRow }
    | { type: 'delete'; worker: WorkerRow }
    | { type: 'env'; worker: WorkerRow }
    | { type: 'output'; worker: WorkerRow };

/** What a new process starts from; the commands are shell code. */
const templates: Record<
    string,
    { label: TranslationKey; name: string; kind: Kind; command: string }
> = {
    queue: {
        label: tk('Laravel queue worker'),
        name: 'Queue worker',
        kind: 'command',
        command: 'php artisan queue:work --sleep=3 --tries=3 --max-time=3600',
    },
    horizon: {
        label: tk('Laravel Horizon'),
        name: 'Horizon',
        kind: 'command',
        command: 'php artisan horizon',
    },
    reverb: {
        label: tk('Laravel Reverb (WebSocket)'),
        name: 'Reverb',
        kind: 'reverb',
        command: '',
    },
    custom: {
        label: tk('A command of your own'),
        name: '',
        kind: 'command',
        command: '',
    },
};

/** File names, commands and settings the texts name: code, not text to translate. */
const code = {
    artisan: 'artisan',
    background: '&',
    build: 'npm run build',
    echo: 'Echo',
    example: 'php artisan queue:work',
    reverb: 'Laravel Reverb',
};

function showErrors(errors: Record<string, string>) {
    const message = Object.values(errors)[0];

    if (message) {
        toast.error(message);
    }
}

/** Whether the process may be doing differently in a moment. */
function isUnsettled(worker: WorkerRow, state: WorkerState | undefined) {
    return (
        worker.status === 'pending' ||
        worker.status === 'restoring' ||
        (worker.enabled &&
            (state?.state === 'starting' ||
                state?.state === 'restarting' ||
                state?.state === 'stopping'))
    );
}

export default function WorkersIndex({
    workers,
    states,
    domains,
    home,
    limits,
    max_copies,
    output,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    // A process can stop at any time, so the page keeps asking; more often
    // while one is starting or stopping.
    usePoll(15000, { only: ['workers', 'states'] });

    const unsettled = workers.some((worker) =>
        isUnsettled(worker, states?.[worker.id]),
    );
    const { start, stop } = usePoll(
        3000,
        { only: ['workers', 'states'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (unsettled) {
            start();
        } else {
            stop();
        }
    }, [unsettled, start, stop]);

    const limit = limits.quotas.workers.limit;
    const used = limits.quotas.workers.used ?? 0;
    const isAtLimit = limit !== null && used >= limit;

    return (
        <>
            <Head title={t('Background processes')} />

            <PageHeader
                title={t('Background processes')}
                description={t(
                    'Commands that keep running, such as a Laravel queue worker or Reverb. They start again by themselves when they stop and when the server restarts.',
                )}
                actions={
                    <Button
                        size="lg"
                        onClick={() => openDialog({ type: 'create' })}
                        disabled={isAtLimit || domains.length === 0}
                    >
                        <Plus /> {t('Add process')}
                    </Button>
                }
            />

            <Panel
                title={t('Your processes')}
                description={t(
                    "They run as your account's user, within the CPU, memory and process limits of your package.",
                )}
                action={
                    limit !== null && (
                        <span className="shrink-0 rounded-full bg-muted px-3 py-1 text-xs font-semibold whitespace-nowrap text-muted-foreground">
                            {tc(
                                ':used of :count process|:used of :count processes',
                                limit,
                                { used },
                            )}
                        </span>
                    )
                }
                flush
            >
                {workers.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Repeat className="size-6" />
                        </span>
                        <p className="max-w-md text-sm text-muted-foreground">
                            {limit === 0
                                ? t(
                                      'Your package does not include background processes. Ask your provider for a package that does.',
                                  )
                                : t(
                                      'No background processes yet. For a command that runs now and then, use a cron job instead.',
                                  )}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Process')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Command')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {workers.map((worker) => (
                                    <WorkerRows
                                        key={worker.id}
                                        worker={worker}
                                        state={states?.[worker.id]}
                                        onAction={openDialog}
                                    />
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent
                    className={
                        action?.type === 'output'
                            ? 'max-h-[90svh] overflow-y-auto rounded-2xl sm:max-w-4xl'
                            : 'max-h-[90svh] overflow-y-auto rounded-2xl sm:max-w-2xl'
                    }
                >
                    {action?.type === 'create' && (
                        <WorkerForm
                            key="create"
                            domains={domains}
                            home={home}
                            maxCopies={max_copies}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'edit' && (
                        <WorkerForm
                            key={`edit-${action.worker.id}`}
                            worker={action.worker}
                            domains={domains}
                            home={home}
                            maxCopies={max_copies}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'env' && (
                        <ReverbSettings worker={action.worker} />
                    )}
                    {action?.type === 'output' && (
                        <Output
                            key={`output-${action.worker.id}`}
                            worker={action.worker}
                            lines={
                                output?.id === action.worker.id
                                    ? output.lines
                                    : undefined
                            }
                        />
                    )}
                    {action?.type === 'delete' && (
                        <Form
                            key={`delete-${action.worker.id}`}
                            {...destroy.form(action.worker.id)}
                            options={{ preserveScroll: true }}
                            onSuccess={closeDialog}
                            className="grid gap-4"
                        >
                            {({ processing }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t('Delete :name?', {
                                                name: action.worker.name,
                                            })}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {t(
                                                'The process stops and is removed from this list. The files of your app stay.',
                                            )}
                                        </DialogDescription>
                                    </DialogHeader>
                                    <DialogFooter className="gap-2">
                                        <DialogClose asChild>
                                            <Button
                                                type="button"
                                                variant="secondary"
                                            >
                                                {t('Cancel')}
                                            </Button>
                                        </DialogClose>
                                        <Button
                                            type="submit"
                                            variant="destructive"
                                            disabled={processing}
                                        >
                                            {processing && <Spinner />}
                                            {t('Delete process')}
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function WorkerRows({
    worker,
    state,
    onAction,
}: {
    worker: WorkerRow;
    state: WorkerState | undefined;
    onAction: (action: Action) => void;
}) {
    const send = (method: 'put' | 'post', url: string, data = {}) =>
        router.visit(url, {
            method,
            data,
            preserveScroll: true,
            onError: showErrors,
        });

    const note = workerNote(worker, state);

    return (
        <>
            <tr className={cn(tableStyles.row, note !== null && 'border-b-0')}>
                <td className={tableStyles.td}>
                    <div className="font-semibold">{worker.name}</div>
                    <div className="text-xs text-muted-foreground">
                        {worker.domain}
                    </div>
                    <div className="text-xs whitespace-nowrap text-muted-foreground">
                        PHP {worker.php_version}
                    </div>
                </td>
                <td className={cn(tableStyles.td, 'min-w-64')}>
                    <code className="font-mono text-xs wrap-anywhere">
                        {worker.kind === 'reverb'
                            ? code.reverb
                            : worker.command}
                    </code>
                    <div className="font-mono text-xs wrap-anywhere text-muted-foreground">
                        {worker.kind === 'reverb' && worker.env !== null
                            ? `${worker.env.scheme === 'https' ? 'wss' : 'ws'}://${worker.env.host}${worker.path ?? ''}/app`
                            : worker.folder}
                    </div>
                </td>
                <td className={`${tableStyles.td} whitespace-nowrap`}>
                    <WorkerBadge worker={worker} state={state} />
                    {worker.enabled &&
                        worker.copies > 1 &&
                        state !== undefined &&
                        state.state !== 'unknown' && (
                            <div className="mt-1 text-xs text-muted-foreground">
                                {t(':running of :copies running', {
                                    running: state.running,
                                    copies: worker.copies,
                                })}
                            </div>
                        )}
                </td>
                <td className={tableStyles.td}>
                    <div className="flex justify-end gap-1">
                        {worker.env !== null && (
                            <RowButton
                                label={t('Settings for your app')}
                                onClick={() =>
                                    onAction({ type: 'env', worker })
                                }
                            >
                                <KeyRound />
                            </RowButton>
                        )}
                        <RowButton
                            label={t('Output')}
                            onClick={() => onAction({ type: 'output', worker })}
                        >
                            <ScrollText />
                        </RowButton>
                        <RowButton
                            label={t('Restart')}
                            disabled={
                                !worker.enabled || worker.status === 'restoring'
                            }
                            onClick={() => send('post', restart.url(worker.id))}
                        >
                            <RotateCw />
                        </RowButton>
                        <RowButton
                            label={worker.enabled ? t('Pause') : t('Resume')}
                            disabled={worker.status === 'restoring'}
                            onClick={() =>
                                send('put', toggle.url(worker.id), {
                                    enabled: !worker.enabled,
                                })
                            }
                        >
                            {worker.enabled ? <Pause /> : <Play />}
                        </RowButton>
                        <RowButton
                            label={t('Edit')}
                            disabled={worker.status === 'restoring'}
                            onClick={() => onAction({ type: 'edit', worker })}
                        >
                            <Pencil />
                        </RowButton>
                        <RowButton
                            label={t('Delete')}
                            onClick={() => onAction({ type: 'delete', worker })}
                        >
                            <Trash2 />
                        </RowButton>
                    </div>
                </td>
            </tr>
            {note !== null && (
                <tr>
                    <td colSpan={4} className="px-5 pb-4">
                        <div
                            role="status"
                            className="grid gap-2 rounded-xl border border-warning/30 bg-warning/8 px-4 py-3 text-sm"
                        >
                            <p>{note}</p>
                            {state !== undefined && state.message !== '' && (
                                <code className="rounded-lg bg-muted px-3 py-2 font-mono text-xs break-all whitespace-pre-wrap">
                                    {state.message}
                                </code>
                            )}
                        </div>
                    </td>
                </tr>
            )}
        </>
    );
}

function RowButton({
    label,
    disabled = false,
    onClick,
    children,
}: {
    label: string;
    disabled?: boolean;
    onClick: () => void;
    children: React.ReactNode;
}) {
    return (
        <Button
            variant="ghost"
            size="icon"
            aria-label={label}
            title={label}
            disabled={disabled}
            onClick={onClick}
        >
            {children}
        </Button>
    );
}

function WorkerBadge({
    worker,
    state,
}: {
    worker: WorkerRow;
    state: WorkerState | undefined;
}) {
    if (worker.status === 'restoring') {
        return <StatusBadge status="restoring" />;
    }

    if (worker.status === 'pending') {
        return (
            <StatusBadge
                status="pending"
                label={worker.enabled ? t('Applying') : t('Stopping')}
            />
        );
    }

    if (worker.status === 'failed') {
        return <StatusBadge status="failed" />;
    }

    if (!worker.enabled) {
        return <StatusBadge status="cancelled" label={t('Paused')} />;
    }

    switch (state?.state) {
        case 'running':
            return <StatusBadge status="active" label={t('Running')} />;
        case 'starting':
            return <StatusBadge status="pending" label={t('Starting')} />;
        case 'restarting':
            return <StatusBadge status="failed" label={t('Keeps stopping')} />;
        case 'stopping':
            return (
                <StatusBadge status="pending" label={t('Finishing its job')} />
            );
        case 'stopped':
            return <StatusBadge status="failed" label={t('Not running')} />;
        case 'unknown':
            return <StatusBadge status="cancelled" label={t('Unknown')} />;
        default:
            return <StatusBadge status="pending" label={t('Checking…')} />;
    }
}

/** What is wrong with a process, if anything. */
function workerNote(
    worker: WorkerRow,
    state: WorkerState | undefined,
): string | null {
    if (worker.status === 'failed') {
        return worker.enabled
            ? t(
                  'The server could not set this process up. Check that its folder exists, then restart it.',
              )
            : t('The server could not stop this process. Pause it again.');
    }

    if (!worker.enabled || worker.status !== 'active') {
        return null;
    }

    switch (state?.state) {
        case 'restarting':
            return t(
                'The process stops soon after it starts. RAYXO keeps starting it again, so it comes back by itself once the cause is gone.',
            );
        case 'stopped':
            return t('The process is not running. Restart it.');
        case 'unknown':
            return t(
                'The server did not say how the process is doing. This page asks again by itself.',
            );
        default:
            return null;
    }
}

function WorkerForm({
    worker,
    domains,
    home,
    maxCopies,
    onSuccess,
}: {
    worker?: WorkerRow;
    domains: DomainOption[];
    home: string;
    maxCopies: number;
    onSuccess: () => void;
}) {
    const [template, setTemplate] = useState('queue');
    const [name, setName] = useState(worker?.name ?? templates.queue.name);
    const [command, setCommand] = useState(
        worker?.command ?? (worker ? '' : templates.queue.command),
    );
    const [domainId, setDomainId] = useState(
        String(worker?.domain_id ?? domains[0]?.id ?? ''),
    );
    const [folder, setFolder] = useState(
        worker?.folder ?? domains[0]?.folder ?? '',
    );
    const kind = worker?.kind ?? templates[template].kind;
    const domain = domains.find((option) => String(option.id) === domainId);
    const form = worker ? update.form(worker.id) : store.form();

    const chooseTemplate = (value: string) => {
        setTemplate(value);
        setName(templates[value].name);
        setCommand(templates[value].command);
    };

    const chooseDomain = (value: string) => {
        const next = domains.find((option) => String(option.id) === value);

        // A folder the owner typed stays.
        if (next !== undefined && folder === (domain?.folder ?? '')) {
            setFolder(next.folder);
        }

        setDomainId(value);
    };

    return (
        <Form
            {...form}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {worker ? t('Edit process') : t('Add process')}
                        </DialogTitle>
                        <DialogDescription>
                            {kind === 'reverb'
                                ? t(
                                      'Your app needs the laravel/reverb package. Visitors reach Reverb at the address of the website, over HTTPS when it has SSL.',
                                  )
                                : t(
                                      'The command keeps running in the folder, with the PHP version of the website, and starts again when it stops.',
                                  )}
                        </DialogDescription>
                    </DialogHeader>

                    <input type="hidden" name="kind" value={kind} />

                    {!worker && (
                        <div className="grid gap-2">
                            <Label htmlFor="worker-template">
                                {t('What to run')}
                            </Label>
                            <Select
                                value={template}
                                onValueChange={chooseTemplate}
                            >
                                <SelectTrigger
                                    id="worker-template"
                                    className="w-full"
                                >
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {Object.entries(templates).map(
                                        ([key, option]) => (
                                            <SelectItem key={key} value={key}>
                                                {t(option.label)}
                                            </SelectItem>
                                        ),
                                    )}
                                </SelectContent>
                            </Select>
                        </div>
                    )}

                    <div className="grid gap-4 sm:grid-cols-2">
                        <div className="grid content-start gap-2">
                            <Label htmlFor="worker-name">{t('Name')}</Label>
                            <Input
                                id="worker-name"
                                name="name"
                                value={name}
                                onChange={(event) =>
                                    setName(event.target.value)
                                }
                                maxLength={60}
                                autoComplete="off"
                                required
                            />
                            <InputError message={errors.name} />
                        </div>
                        <div className="grid content-start gap-2">
                            <Label htmlFor="worker-domain">
                                {t('Website')}
                            </Label>
                            <input
                                type="hidden"
                                name="domain_id"
                                value={domainId}
                            />
                            <Select
                                value={domainId}
                                onValueChange={chooseDomain}
                            >
                                <SelectTrigger
                                    id="worker-domain"
                                    className="w-full"
                                >
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {domains.map((option) => (
                                        <SelectItem
                                            key={option.id}
                                            value={String(option.id)}
                                        >
                                            {option.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            {domain !== undefined && (
                                <p className="text-xs text-muted-foreground">
                                    {t('Runs with PHP :version.', {
                                        version: domain.php_version,
                                    })}
                                </p>
                            )}
                            <InputError message={errors.domain_id} />
                        </div>
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="worker-folder">{t('Folder')}</Label>
                        <div className="flex items-center gap-2">
                            <span className="shrink-0 font-mono text-xs text-muted-foreground">
                                {home}/
                            </span>
                            <Input
                                id="worker-folder"
                                name="folder"
                                value={folder}
                                onChange={(event) =>
                                    setFolder(event.target.value)
                                }
                                placeholder="domains/example.com/app"
                                spellCheck={false}
                                autoComplete="off"
                                className="font-mono"
                                required
                            />
                        </div>
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'The folder of your app: for Laravel, the one that holds the :file file.',
                                { file: <code>{code.artisan}</code> },
                            )}
                        </p>
                        <InputError message={errors.folder} />
                    </div>

                    {kind === 'command' ? (
                        <>
                            <div className="grid gap-2">
                                <Label htmlFor="worker-command">
                                    {t('Command')}
                                </Label>
                                <Input
                                    id="worker-command"
                                    name="command"
                                    value={command}
                                    onChange={(event) =>
                                        setCommand(event.target.value)
                                    }
                                    maxLength={1024}
                                    placeholder={code.example}
                                    spellCheck={false}
                                    autoComplete="off"
                                    className="font-mono"
                                    required
                                />
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'Write it as you would in a terminal (one line), without :sign at its end: it has to stay in the foreground.',
                                        {
                                            sign: (
                                                <code>{code.background}</code>
                                            ),
                                        },
                                    )}
                                </p>
                                <InputError message={errors.command} />
                            </div>

                            <div className="grid gap-2">
                                <Label htmlFor="worker-copies">
                                    {t('Number of copies')}
                                </Label>
                                <Input
                                    id="worker-copies"
                                    name="copies"
                                    type="number"
                                    min={1}
                                    max={maxCopies}
                                    defaultValue={worker?.copies ?? 1}
                                    className="w-32"
                                    required
                                />
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'How many run side by side. With two, a queue handles two jobs at once. Each copy counts for your package.',
                                    )}
                                </p>
                                <InputError message={errors.copies} />
                            </div>
                        </>
                    ) : (
                        <div className="grid gap-2">
                            <input type="hidden" name="copies" value="1" />
                            <Label htmlFor="worker-path">
                                {t('Path prefix (optional)')}
                            </Label>
                            <Input
                                id="worker-path"
                                name="path"
                                defaultValue={worker?.path ?? ''}
                                maxLength={100}
                                placeholder="/reverb"
                                spellCheck={false}
                                autoComplete="off"
                                className="font-mono"
                            />
                            <p className="text-xs text-muted-foreground">
                                {t(
                                    'Reverb answers :app and :apps of the website. Enter a prefix only when the website uses one of those paths itself, like a Filament panel at :app.',
                                    {
                                        app: <code>/app</code>,
                                        apps: <code>/apps</code>,
                                    },
                                )}
                            </p>
                            <InputError
                                message={errors.path ?? errors.copies}
                            />
                        </div>
                    )}

                    <InputError
                        message={(errors as Record<string, string>).worker}
                    />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {worker ? t('Save') : t('Add process')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/**
 * The path prefix as an option of PHP's configuration. With a slash at its
 * end: without one the Pusher library leaves the prefix out of the address.
 */
const pathOption = (path: string) => ["'path'", `'${path}/',`].join(' => ');

/** What the Laravel app of a Reverb process needs in its own settings. */
function ReverbSettings({ worker }: { worker: WorkerRow }) {
    if (worker.env === null) {
        return null;
    }

    const env = [
        'BROADCAST_CONNECTION=reverb',
        `REVERB_HOST=${worker.env.host}`,
        `REVERB_PORT=${worker.env.port}`,
        `REVERB_SCHEME=${worker.env.scheme}`,
        ...(worker.path === null ? [] : [`REVERB_SERVER_PATH=${worker.path}`]),
    ].join('\n');

    return (
        <div className="grid gap-4">
            <DialogHeader>
                <DialogTitle>{t('Settings for your app')}</DialogTitle>
                <DialogDescription>
                    {t(
                        'Put these lines in the :file file of the app. Its REVERB_APP_ID, REVERB_APP_KEY and REVERB_APP_SECRET stay as they are.',
                        { file: <code>.env</code> },
                    )}
                </DialogDescription>
            </DialogHeader>
            <CodeBlock code={env} label=".env" />
            {worker.path !== null && (
                <>
                    <p className="text-sm">
                        {t(
                            'Because of the path prefix, also add it to the options of the reverb connection in :config, and to Laravel Echo:',
                            { config: <code>config/broadcasting.php</code> },
                        )}
                    </p>
                    <CodeBlock
                        code={pathOption(worker.path)}
                        label="config/broadcasting.php"
                    />
                    <CodeBlock
                        code={`wsPath: '${worker.path}',`}
                        label={code.echo}
                    />
                </>
            )}
            <p className="text-sm text-muted-foreground">
                {t(
                    'Then build the frontend again (:build), because it holds the address of Reverb, and restart your processes.',
                    { build: <code>{code.build}</code> },
                )}
            </p>
        </div>
    );
}

function CodeBlock({ code: text, label }: { code: string; label: string }) {
    return (
        <div className="relative">
            <pre className="overflow-x-auto rounded-xl bg-muted p-4 pr-14 font-mono text-xs">
                {text}
            </pre>
            <Button
                type="button"
                variant="ghost"
                size="icon"
                className="absolute top-2 right-2"
                aria-label={t('Copy :label', { label })}
                title={t('Copy :label', { label })}
                onClick={() => {
                    void navigator.clipboard?.writeText(text);
                    toast.success(t(':what copied.', { what: label }));
                }}
            >
                <Copy />
            </Button>
        </div>
    );
}

/**
 * What the process printed last. Lines are undefined while the server is
 * asked, and null when it could not say.
 */
function Output({
    worker,
    lines,
}: {
    worker: WorkerRow;
    lines: OutputLine[] | null | undefined;
}) {
    const list = useRef<HTMLOListElement>(null);
    const hasLines = lines !== undefined && lines !== null && lines.length > 0;

    usePoll(4000, { only: ['output'], data: { worker: worker.id } });

    useEffect(() => {
        router.reload({ only: ['output'], data: { worker: worker.id } });
    }, [worker.id]);

    // The last lines say how it is doing now, so the list opens at its end.
    useEffect(() => {
        if (hasLines && list.current !== null) {
            list.current.scrollTop = list.current.scrollHeight;
        }
    }, [hasLines]);

    return (
        <div className="grid min-w-0 gap-4">
            <DialogHeader>
                <DialogTitle>
                    {t('Output of :name', { name: worker.name })}
                </DialogTitle>
                <DialogDescription>
                    {t(
                        'The last lines it printed, and when it started and stopped. Laravel writes the errors of jobs to its own log, storage/logs/laravel.log.',
                    )}
                </DialogDescription>
            </DialogHeader>
            {lines === undefined ? (
                <p className="flex items-center gap-2 text-sm text-muted-foreground">
                    <Spinner /> {t('Loading…')}
                </p>
            ) : lines === null ? (
                <p className="text-sm text-muted-foreground">
                    {t('The server could not be asked. It is asked again.')}
                </p>
            ) : lines.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                    {t('It printed nothing yet.')}
                </p>
            ) : (
                <ol
                    ref={list}
                    className="max-h-[60vh] overflow-auto rounded-xl bg-muted p-4 font-mono text-xs"
                >
                    {lines.map((line, index) => (
                        <li key={index} className="flex gap-3 leading-relaxed">
                            <time
                                dateTime={line.time}
                                className="shrink-0 text-muted-foreground"
                            >
                                {formatLogTime(line.time)}
                            </time>
                            {worker.copies > 1 && (
                                <span className="shrink-0 text-muted-foreground">
                                    #{line.copy}
                                </span>
                            )}
                            <span
                                className={
                                    line.event === null
                                        ? 'min-w-0 break-all whitespace-pre-wrap'
                                        : 'min-w-0 font-semibold text-muted-foreground'
                                }
                            >
                                {line.event === 'started'
                                    ? t('Started')
                                    : line.event === 'stopped'
                                      ? line.code === null
                                          ? t('Stopped')
                                          : t('Stopped (:code)', {
                                                code: line.code,
                                            })
                                      : line.text}
                            </span>
                        </li>
                    ))}
                </ol>
            )}
        </div>
    );
}
