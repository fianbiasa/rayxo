import { Deferred, Form, Head, Link, usePoll } from '@inertiajs/react';
import {
    ArrowLeft,
    FileWarning,
    FolderLock,
    KeyRound,
    Plus,
    Trash2,
    UserPlus,
} from 'lucide-react';
import type { Dispatch, ReactNode, SetStateAction } from 'react';
import { useEffect, useState } from 'react';
import type { AppState } from '@/components/app-state';
import {
    appStateBadge,
    appStateChanges,
    AppStateNote,
} from '@/components/app-state';
import { ConfirmButton, ConfirmForm } from '@/components/confirm-button';
import { GeneratedPasswordInput } from '@/components/generated-password-input';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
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
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { index as domainsIndex } from '@/routes/domains';
import {
    destroy as destroyErrorPage,
    update as updateErrorPage,
} from '@/routes/domains/error-pages';
import { formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { currentLanguage, intlLocale, t, tk } from '@/lib/i18n';
import { update as updateCgi } from '@/routes/domains/cgi';
import { update as updateLimits } from '@/routes/domains/limits';
import { update as updateModSecurity } from '@/routes/domains/modsecurity';
import {
    destroy as disableNodeApp,
    restart as restartNodeApp,
    store as enableNodeApp,
    update as updateNodeApp,
} from '@/routes/domains/node-app';
import {
    destroy as disablePythonApp,
    packages as installPythonPackages,
    restart as restartPythonApp,
    store as enablePythonApp,
    update as updatePythonApp,
} from '@/routes/domains/python-app';
import { update as updateHotlink } from '@/routes/domains/hotlink';
import { show as showNginxRules } from '@/routes/domains/nginx';
import { update as updateMimeTypes } from '@/routes/domains/mime-types';
import { update as updatePhpExtensions } from '@/routes/domains/php-extensions';
import { update as updateProcOpen } from '@/routes/domains/proc-open';
import {
    destroy as destroyDirectory,
    store as storeDirectory,
} from '@/routes/domains/protected-directories';
import {
    destroy as destroyLogin,
    store as storeLogin,
    update as updateLogin,
} from '@/routes/domains/protected-directories/logins';

type Login = { id: number; username: string };

type ProtectedDirectory = {
    id: number;
    path: string;
    realm: string;
    logins: Login[];
};

type Hotlink = {
    extensions: string[];
    domains: string[];
    allow_direct: boolean;
    redirect_to: string | null;
};

type MimeType = { extension: string; type: string };

type EnvVar = { name: string; value: string };

type NodeApp = {
    enabled: boolean;
    status: string | null;
    entry: string;
    env: EnvVar[];
};

type PythonApp = {
    enabled: boolean;
    status: 'preparing' | 'pending' | 'active' | 'failed' | 'restoring' | null;
    type: 'wsgi' | 'asgi';
    module: string;
    env: EnvVar[];
};

type Props = {
    domain: {
        id: number;
        name: string;
        display_name: string;
        status: string;
        php_enabled: boolean;
        document_root: string;
        aliases: string[];
    };
    error_pages: number[];
    error_page_contents?: Record<string, string | null>;
    protected_directories: ProtectedDirectory[];
    hotlink: Hotlink | null;
    mime_types: MimeType[];
    php_extensions: string[];
    cgi: { enabled: boolean; allowed: boolean };
    proc_open: { enabled: boolean; allowed: boolean };
    modsecurity: {
        mode: 'inherit' | 'off' | 'detection' | 'on';
        global: 'off' | 'detection' | 'on';
    };
    node_app: NodeApp;
    python_app: PythonApp;
    /** Null without an app that is on; undefined until the server answered. */
    app_state?: AppState | null;
    limits: {
        bandwidth_limit_mb: number | null;
        disk_limit_mb: number | null;
        bandwidth_used_mb: number;
        disk_used_mb: number | null;
        disk_measured_at: string | null;
        reached: 'bandwidth' | 'disk' | null;
    };
    options: {
        error_page_statuses: number[];
        static_extensions: string[];
        default_hotlink_extensions: string[];
        max_protected_directories: number;
        max_protected_logins: number;
        max_mime_types: number;
        max_php_extensions: number;
        max_node_env: number;
        max_python_env: number;
    };
};

const statusTitles: Record<number, TranslationKey> = {
    400: tk('Bad request'),
    401: tk('Login required'),
    403: tk('Access denied'),
    404: tk('Page not found'),
    500: tk('Server error'),
    503: tk('Temporarily unavailable'),
};

const textareaClass =
    'w-full rounded-xl border border-input bg-card px-3.5 py-2.5 font-mono text-xs shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

/** A plain page to start from when a website has no page of its own yet. */
function defaultErrorPage(status: number, domain: string): string {
    const title = t(statusTitles[status] ?? tk('Something went wrong'));

    return `<!doctype html>
<html lang="${currentLanguage()}">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>${status} - ${title}</title>
</head>
<body style="font-family: sans-serif; max-width: 36rem; margin: 15vh auto; padding: 0 1rem; color: #333">
    <h1>${title}</h1>
    <p>${t('Back to :domain.', { domain: `<a href="/">${domain}</a>` })}</p>
</body>
</html>
`;
}

/** The first error of a list field: the list's own, or one of its items'. */
function listError(
    errors: Record<string, string>,
    field: string,
): string | undefined {
    return (
        errors[field] ??
        Object.entries(errors).find(([key]) => key.startsWith(`${field}.`))?.[1]
    );
}

export default function DomainWebSettings({
    domain,
    error_pages,
    error_page_contents,
    protected_directories,
    hotlink,
    mime_types,
    php_extensions,
    cgi,
    proc_open,
    modsecurity,
    node_app,
    python_app,
    app_state,
    limits,
    options,
}: Props) {
    const isBusy = domain.status === 'pending';
    // Setting up an app takes a while: the page follows it, and an app that
    // may stop or come back in a moment.
    const appBusy =
        appStateChanges(app_state) ||
        node_app.status === 'pending' ||
        python_app.status === 'preparing' ||
        python_app.status === 'pending';
    const runningApp = node_app.enabled
        ? 'Node.js'
        : python_app.enabled
          ? 'Python'
          : null;
    const { start, stop } = usePoll(
        3000,
        { only: ['domain', 'node_app', 'python_app', 'app_state'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (isBusy || appBusy) {
            start();
        } else {
            stop();
        }
    }, [isBusy, appBusy, start, stop]);

    const domainName = (
        <span className="font-semibold text-foreground">
            {domain.display_name}
        </span>
    );

    return (
        <>
            <Head
                title={t('Web settings for :domain', {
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
                    <Link href={showNginxRules(domain.id)}>
                        {t('Nginx rules')}
                    </Link>
                </Button>
            </div>

            <PageHeader
                title={t('Web settings')}
                description={
                    domain.aliases.length > 0
                        ? t(
                              'Error pages, protected folders, hotlink protection, MIME types and PHP extensions for :domain, and for its aliases too: :aliases.',
                              {
                                  domain: domainName,
                                  aliases: domain.aliases.join(', '),
                              },
                          )
                        : t(
                              'Error pages, protected folders, hotlink protection, MIME types and PHP extensions for :domain.',
                              { domain: domainName },
                          )
                }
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

            {limits.reached !== null && (
                <div className="rounded-2xl border border-amber-300 bg-amber-50 px-5 py-4 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-100">
                    <span className="font-semibold">
                        {t('The website is stopped:')}
                    </span>{' '}
                    {limits.reached === 'bandwidth'
                        ? t(
                              "this month's bandwidth limit is used up. The website runs again at the start of next month, or once its limit is raised.",
                          )
                        : t(
                              'the website folder is larger than its disk limit. The website runs again once files are removed (checked every hour) or its limit is raised.',
                          )}{' '}
                    {t('Visitors see a “temporarily unavailable” page.')}
                </div>
            )}

            {runningApp !== null && (
                <div className="rounded-2xl border bg-muted/40 px-5 py-4 text-sm">
                    <span className="font-semibold">
                        {t('This domain runs a :runtime app.', {
                            runtime: runningApp,
                        })}
                    </span>{' '}
                    {t(
                        'Visitors reach the app directly, so only protected folders, website limits and the Nginx rules apply to it. The other settings are kept and work again once the app is off: error pages, hotlink protection, MIME types, PHP extensions, CGI, proc_open, ModSecurity and URL redirects.',
                    )}
                </div>
            )}

            <ErrorPagesPanel
                domain={domain}
                enabled={error_pages}
                contents={error_page_contents}
                statuses={options.error_page_statuses}
            />

            <ProtectedDirectoriesPanel
                domain={domain}
                directories={protected_directories}
                app={runningApp !== null}
                maxDirectories={options.max_protected_directories}
                maxLogins={options.max_protected_logins}
            />

            <HotlinkPanel
                key={JSON.stringify(hotlink)}
                domain={domain}
                hotlink={hotlink}
                staticExtensions={options.static_extensions}
                defaultExtensions={options.default_hotlink_extensions}
            />

            <div className="grid gap-6 xl:grid-cols-2">
                <MimeTypesPanel
                    key={JSON.stringify(mime_types)}
                    domain={domain}
                    mimeTypes={mime_types}
                    max={options.max_mime_types}
                />
                <PhpExtensionsPanel
                    key={php_extensions.join(',')}
                    domain={domain}
                    extensions={php_extensions}
                    max={options.max_php_extensions}
                />
            </div>

            <div className="grid gap-6 xl:grid-cols-2">
                <LimitsPanel
                    key={`${limits.bandwidth_limit_mb}-${limits.disk_limit_mb}`}
                    domain={domain}
                    limits={limits}
                />
                <CgiPanel domain={domain} cgi={cgi} />
                <ProcOpenPanel domain={domain} procOpen={proc_open} />
                <ModSecurityPanel
                    key={modsecurity.mode}
                    app={runningApp !== null}
                    domain={domain}
                    modsecurity={modsecurity}
                />
            </div>

            <NodeAppPanel
                key={`${node_app.enabled}-${node_app.entry}-${node_app.env.length}`}
                domain={domain}
                nodeApp={node_app}
                state={app_state}
                otherApp={python_app.status !== null}
                maxEnv={options.max_node_env}
            />

            <PythonAppPanel
                key={`${python_app.enabled}-${python_app.type}-${python_app.module}-${python_app.env.length}`}
                domain={domain}
                pythonApp={python_app}
                state={app_state}
                otherApp={node_app.status !== null}
                maxEnv={options.max_python_env}
            />
        </>
    );
}

function ErrorPagesPanel({
    domain,
    enabled,
    contents,
    statuses,
}: {
    domain: Props['domain'];
    enabled: number[];
    contents: Props['error_page_contents'];
    statuses: number[];
}) {
    const [editing, setEditing] = useState<number | null>(null);
    const [resetting, setResetting] = useState<number | null>(null);

    return (
        <Panel
            title={t('Error pages')}
            description={t(
                'Show your own page when an error occurs. Saved in the :folder folder.',
                { folder: `${domain.document_root}/.errors/` },
            )}
            flush
        >
            <div className="overflow-x-auto">
                <table className={tableStyles.table}>
                    <thead className={tableStyles.head}>
                        <tr>
                            <th className={tableStyles.th}>{t('Code')}</th>
                            <th className={tableStyles.th}>{t('Page')}</th>
                            <th className={tableStyles.th}>
                                <span className="sr-only">{t('Actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {statuses.map((status) => {
                            const isEnabled = enabled.includes(status);

                            return (
                                <tr key={status} className={tableStyles.row}>
                                    <td className={tableStyles.td}>
                                        <div className="font-semibold">
                                            {status}
                                        </div>
                                        <div className="text-xs text-muted-foreground">
                                            {t(statusTitles[status])}
                                            {status === 503 &&
                                                ` ${t('(also 502 and 504)')}`}
                                        </div>
                                    </td>
                                    <td className={tableStyles.td}>
                                        {isEnabled ? (
                                            <StatusBadge
                                                status="active"
                                                label={t('Custom page')}
                                            />
                                        ) : (
                                            <span className="text-sm text-muted-foreground">
                                                {t("The server's default")}
                                            </span>
                                        )}
                                    </td>
                                    <td className={tableStyles.td}>
                                        <div className="flex justify-end gap-2">
                                            {isEnabled && (
                                                <Button
                                                    variant="ghost"
                                                    size="sm"
                                                    onClick={() =>
                                                        setResetting(status)
                                                    }
                                                >
                                                    {t('Use default')}
                                                </Button>
                                            )}
                                            <Button
                                                variant="outline"
                                                size="sm"
                                                onClick={() =>
                                                    setEditing(status)
                                                }
                                            >
                                                <FileWarning />
                                                {isEnabled
                                                    ? t('Edit page')
                                                    : t('Create page')}
                                            </Button>
                                        </div>
                                    </td>
                                </tr>
                            );
                        })}
                    </tbody>
                </table>
            </div>

            <Dialog
                open={editing !== null}
                onOpenChange={(open) => !open && setEditing(null)}
            >
                <DialogContent className="rounded-2xl sm:max-w-3xl">
                    {editing !== null && (
                        <Deferred
                            data="error_page_contents"
                            fallback={<Skeleton className="h-80 w-full" />}
                        >
                            <ErrorPageForm
                                key={editing}
                                domain={domain}
                                status={editing}
                                content={
                                    enabled.includes(editing)
                                        ? (contents?.[editing] ?? null)
                                        : null
                                }
                                onSuccess={() => setEditing(null)}
                            />
                        </Deferred>
                    )}
                </DialogContent>
            </Dialog>

            <Dialog
                open={resetting !== null}
                onOpenChange={(open) => !open && setResetting(null)}
            >
                <DialogContent className="rounded-2xl">
                    {resetting !== null && (
                        <ConfirmForm
                            form={destroyErrorPage.form({
                                domain: domain.id,
                                status: resetting,
                            })}
                            title={t('Use the default :status page?', {
                                status: resetting,
                            })}
                            description={t(
                                'The server shows its default page again. Your page file stays in the .errors folder.',
                            )}
                            confirm={t('Use default')}
                            onSuccess={() => setResetting(null)}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

function ErrorPageForm({
    domain,
    status,
    content,
    onSuccess,
}: {
    domain: Props['domain'];
    status: number;
    content: string | null;
    onSuccess: () => void;
}) {
    const [value, setValue] = useState(
        () => content ?? defaultErrorPage(status, domain.display_name),
    );

    return (
        <Form
            {...updateErrorPage.form({ domain: domain.id, status })}
            options={{ preserveScroll: true }}
            transform={() => ({ content: value })}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t(':status page: :title', {
                                status,
                                title: t(statusTitles[status]),
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'The HTML that visitors of :domain see when a :status error occurs, saved as .errors/:status.html. Load its images and CSS from another folder of the website, or write them straight into the HTML.',
                                { domain: domain.display_name, status },
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Label htmlFor="content">HTML</Label>
                        <textarea
                            id="content"
                            value={value}
                            onChange={(event) => setValue(event.target.value)}
                            required
                            spellCheck={false}
                            className={`${textareaClass} min-h-72`}
                            aria-invalid={errors.content ? true : undefined}
                        />
                        <InputError message={errors.content} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button variant="secondary">{t('Cancel')}</Button>
                        </DialogClose>
                        <Button disabled={processing}>
                            {processing && <Spinner />}
                            {t('Save')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

type DirectoryAction =
    | { type: 'unprotect'; directory: ProtectedDirectory }
    | { type: 'add-login'; directory: ProtectedDirectory }
    | { type: 'password'; directory: ProtectedDirectory; login: Login }
    | { type: 'remove-login'; directory: ProtectedDirectory; login: Login };

function ProtectedDirectoriesPanel({
    domain,
    directories,
    app,
    maxDirectories,
    maxLogins,
}: {
    domain: Props['domain'];
    directories: ProtectedDirectory[];
    app: boolean;
    maxDirectories: number;
    maxLogins: number;
}) {
    const [action, setAction] = useState<DirectoryAction | null>(null);
    const close = () => setAction(null);

    return (
        <Panel
            title={t('Protected folders')}
            description={t(
                'Visitors must sign in before they can open these folders. At most :folders folders, :logins logins per folder.',
                { folders: maxDirectories, logins: maxLogins },
            )}
        >
            <div className="grid gap-6">
                {app && (
                    <p className="text-sm text-muted-foreground">
                        {t(
                            "For an app, a folder is an address of the app: /admin asks for a login at /admin and everything below it. Addresses elsewhere that serve the same data, such as an API, are not covered, so keep the app's own login too.",
                        )}
                    </p>
                )}
                <Form
                    {...storeDirectory.form(domain.id)}
                    options={{ preserveScroll: true }}
                    resetOnSuccess={['path']}
                    className="grid gap-3 sm:grid-cols-[1fr_1fr_auto] sm:items-start"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-2">
                                <Label htmlFor="path">{t('Folder')}</Label>
                                <Input
                                    id="path"
                                    name="path"
                                    required
                                    placeholder={t(
                                        '/admin (or / for the whole website)',
                                    )}
                                    aria-invalid={
                                        errors.path ? true : undefined
                                    }
                                />
                                <InputError message={errors.path} />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="realm">
                                    {t('Text in the login window')}
                                </Label>
                                <Input
                                    id="realm"
                                    name="realm"
                                    required
                                    maxLength={64}
                                    defaultValue={t('Restricted area')}
                                    aria-invalid={
                                        errors.realm ? true : undefined
                                    }
                                />
                                <InputError message={errors.realm} />
                            </div>
                            <Button
                                disabled={processing}
                                className="sm:mt-[1.625rem]"
                            >
                                {processing ? <Spinner /> : <FolderLock />}
                                {t('Protect')}
                            </Button>
                        </>
                    )}
                </Form>

                {directories.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                        {t('No protected folders yet.')}
                    </p>
                ) : (
                    <ul className="grid gap-4">
                        {directories.map((directory) => (
                            <li
                                key={directory.id}
                                className="rounded-xl border p-4"
                            >
                                <div className="flex flex-wrap items-start justify-between gap-3">
                                    <div>
                                        <div className="font-semibold break-all">
                                            {domain.display_name}
                                            <span className="text-primary">
                                                {directory.path}
                                            </span>
                                        </div>
                                        <div className="text-xs text-muted-foreground">
                                            “{directory.realm}”
                                        </div>
                                    </div>
                                    <div className="flex gap-2">
                                        <Button
                                            variant="outline"
                                            size="sm"
                                            onClick={() =>
                                                setAction({
                                                    type: 'add-login',
                                                    directory,
                                                })
                                            }
                                        >
                                            <UserPlus /> {t('Add login')}
                                        </Button>
                                        <Button
                                            variant="ghost"
                                            size="icon"
                                            aria-label={t('Unprotect :path', {
                                                path: directory.path,
                                            })}
                                            onClick={() =>
                                                setAction({
                                                    type: 'unprotect',
                                                    directory,
                                                })
                                            }
                                        >
                                            <Trash2 />
                                        </Button>
                                    </div>
                                </div>

                                {directory.logins.length === 0 ? (
                                    <p className="mt-3 text-sm text-amber-700 dark:text-amber-400">
                                        {t(
                                            'No logins yet, so nobody can open this folder.',
                                        )}
                                    </p>
                                ) : (
                                    <ul className="mt-3 divide-y rounded-lg border">
                                        {directory.logins.map((login) => (
                                            <li
                                                key={login.id}
                                                className="flex items-center justify-between gap-3 px-3 py-2"
                                            >
                                                <span className="font-mono text-sm">
                                                    {login.username}
                                                </span>
                                                <div className="flex gap-1">
                                                    <Button
                                                        variant="ghost"
                                                        size="sm"
                                                        onClick={() =>
                                                            setAction({
                                                                type: 'password',
                                                                directory,
                                                                login,
                                                            })
                                                        }
                                                    >
                                                        <KeyRound />{' '}
                                                        {t(
                                                            'Change login password',
                                                        )}
                                                    </Button>
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Delete login :username',
                                                            {
                                                                username:
                                                                    login.username,
                                                            },
                                                        )}
                                                        onClick={() =>
                                                            setAction({
                                                                type: 'remove-login',
                                                                directory,
                                                                login,
                                                            })
                                                        }
                                                    >
                                                        <Trash2 />
                                                    </Button>
                                                </div>
                                            </li>
                                        ))}
                                    </ul>
                                )}
                            </li>
                        ))}
                    </ul>
                )}
            </div>

            <Dialog
                open={action !== null}
                onOpenChange={(open) => !open && close()}
            >
                <DialogContent className="rounded-2xl">
                    {action?.type === 'add-login' && (
                        <LoginForm
                            domain={domain}
                            directory={action.directory}
                            onSuccess={close}
                        />
                    )}
                    {action?.type === 'password' && (
                        <LoginForm
                            domain={domain}
                            directory={action.directory}
                            login={action.login}
                            onSuccess={close}
                        />
                    )}
                    {action?.type === 'unprotect' && (
                        <ConfirmForm
                            form={destroyDirectory.form({
                                domain: domain.id,
                                protectedDirectory: action.directory.id,
                            })}
                            title={t('Unprotect :path?', {
                                path: action.directory.path,
                            })}
                            description={t(
                                'Everyone can open this folder again, and all its logins are deleted.',
                            )}
                            confirm={t('Make public')}
                            onSuccess={close}
                        />
                    )}
                    {action?.type === 'remove-login' && (
                        <ConfirmForm
                            form={destroyLogin.form({
                                domain: domain.id,
                                protectedDirectory: action.directory.id,
                                login: action.login.id,
                            })}
                            title={t('Delete login :username?', {
                                username: action.login.username,
                            })}
                            description={t(
                                'This login can no longer open :path.',
                                { path: action.directory.path },
                            )}
                            confirm={t('Delete login')}
                            onSuccess={close}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </Panel>
    );
}

function LoginForm({
    domain,
    directory,
    login,
    onSuccess,
}: {
    domain: Props['domain'];
    directory: ProtectedDirectory;
    login?: Login;
    onSuccess: () => void;
}) {
    const [password, setPassword] = useState('');
    const form = login
        ? updateLogin.form({
              domain: domain.id,
              protectedDirectory: directory.id,
              login: login.id,
          })
        : storeLogin.form({
              domain: domain.id,
              protectedDirectory: directory.id,
          });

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
                            {login
                                ? t('New password for :username', {
                                      username: login.username,
                                  })
                                : t('New login for :path', {
                                      path: directory.path,
                                  })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                "Typed into the browser's login window when opening :url. Keep a copy of the password; the panel cannot show it again.",
                                {
                                    url: `${domain.display_name}${directory.path}`,
                                },
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    {!login && (
                        <div className="grid gap-2">
                            <Label htmlFor="username">{t('Login name')}</Label>
                            <Input
                                id="username"
                                name="username"
                                required
                                maxLength={64}
                                autoComplete="off"
                                aria-invalid={
                                    errors.username ? true : undefined
                                }
                            />
                            <InputError message={errors.username} />
                        </div>
                    )}

                    <div className="grid gap-2">
                        <Label htmlFor="password">{t('Login password')}</Label>
                        <GeneratedPasswordInput
                            id="password"
                            value={password}
                            onChange={setPassword}
                            required
                            placeholder={t('At least 12 characters')}
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button variant="secondary">{t('Cancel')}</Button>
                        </DialogClose>
                        <Button disabled={processing}>
                            {processing && <Spinner />}
                            {login
                                ? t('Change login password')
                                : t('Add login')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function HotlinkPanel({
    domain,
    hotlink,
    staticExtensions,
    defaultExtensions,
}: {
    domain: Props['domain'];
    hotlink: Hotlink | null;
    staticExtensions: string[];
    defaultExtensions: string[];
}) {
    const [enabled, setEnabled] = useState(hotlink !== null);
    const [extensions, setExtensions] = useState<string[]>(
        hotlink?.extensions ?? defaultExtensions,
    );
    const [domains, setDomains] = useState((hotlink?.domains ?? []).join('\n'));
    const [allowDirect, setAllowDirect] = useState(
        hotlink?.allow_direct ?? true,
    );
    const [redirectTo, setRedirectTo] = useState(hotlink?.redirect_to ?? '');

    const toggleExtension = (extension: string, checked: boolean) =>
        setExtensions((current) =>
            checked
                ? [...current, extension]
                : current.filter((value) => value !== extension),
        );

    return (
        <Panel
            title={t('Hotlink protection')}
            description={t(
                'Stop other websites from showing files from :domain, such as images, on their pages and using up your bandwidth.',
                { domain: domain.display_name },
            )}
        >
            <Form
                {...updateHotlink.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({
                    enabled,
                    extensions,
                    domains,
                    allow_direct: allowDirect,
                    redirect_to: redirectTo,
                })}
                className="grid gap-5"
            >
                {({ processing, errors }) => (
                    <>
                        <Field
                            label={t('Turn on hotlink protection')}
                            htmlFor="hotlink-enabled"
                        >
                            <Checkbox
                                id="hotlink-enabled"
                                checked={enabled}
                                onCheckedChange={(checked) =>
                                    setEnabled(checked === true)
                                }
                            />
                        </Field>

                        {enabled && (
                            <>
                                <div className="grid gap-2">
                                    <Label>{t('Protected files')}</Label>
                                    <div className="grid grid-cols-3 gap-2 sm:grid-cols-6 lg:grid-cols-10">
                                        {staticExtensions.map((extension) => (
                                            <label
                                                key={extension}
                                                className="flex items-center gap-2 text-sm"
                                            >
                                                <Checkbox
                                                    checked={extensions.includes(
                                                        extension,
                                                    )}
                                                    onCheckedChange={(
                                                        checked,
                                                    ) =>
                                                        toggleExtension(
                                                            extension,
                                                            checked === true,
                                                        )
                                                    }
                                                />
                                                .{extension}
                                            </label>
                                        ))}
                                    </div>
                                    <InputError
                                        message={listError(
                                            errors,
                                            'extensions',
                                        )}
                                    />
                                </div>

                                <div className="grid gap-5 lg:grid-cols-2 lg:gap-6">
                                    <div className="grid content-start gap-2">
                                        <Label htmlFor="hotlink-domains">
                                            {t('Other websites allowed')}
                                        </Label>
                                        <textarea
                                            id="hotlink-domains"
                                            value={domains}
                                            onChange={(event) =>
                                                setDomains(event.target.value)
                                            }
                                            spellCheck={false}
                                            placeholder={
                                                'my-partner.com\ncdn.example.net'
                                            }
                                            className={`${textareaClass} min-h-24`}
                                            aria-invalid={
                                                listError(errors, 'domains')
                                                    ? true
                                                    : undefined
                                            }
                                        />
                                        <p className="text-xs text-muted-foreground">
                                            {t(
                                                'One domain per line, its subdomains included. :domain and its subdomains are always allowed.',
                                                { domain: domain.display_name },
                                            )}
                                        </p>
                                        <InputError
                                            message={listError(
                                                errors,
                                                'domains',
                                            )}
                                        />
                                    </div>

                                    <div className="grid content-start gap-4">
                                        <Field
                                            label={t('Allow direct access')}
                                            description={t(
                                                'File addresses typed in by hand, bookmarks or apps (no referrer).',
                                            )}
                                            htmlFor="hotlink-direct"
                                        >
                                            <Checkbox
                                                id="hotlink-direct"
                                                checked={allowDirect}
                                                onCheckedChange={(checked) =>
                                                    setAllowDirect(
                                                        checked === true,
                                                    )
                                                }
                                            />
                                        </Field>

                                        <div className="grid gap-2">
                                            <Label htmlFor="hotlink-redirect">
                                                {t('Redirect to (optional)')}
                                            </Label>
                                            <Input
                                                id="hotlink-redirect"
                                                value={redirectTo}
                                                onChange={(event) =>
                                                    setRedirectTo(
                                                        event.target.value,
                                                    )
                                                }
                                                placeholder="https://other-website.com/forbidden.png"
                                                aria-invalid={
                                                    errors.redirect_to
                                                        ? true
                                                        : undefined
                                                }
                                            />
                                            <p className="text-xs text-muted-foreground">
                                                {t(
                                                    'Leave empty to answer with 403 (access denied).',
                                                )}
                                            </p>
                                            <InputError
                                                message={errors.redirect_to}
                                            />
                                        </div>
                                    </div>
                                </div>
                            </>
                        )}

                        <InputError message={errors.hotlink} />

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

function MimeTypesPanel({
    domain,
    mimeTypes,
    max,
}: {
    domain: Props['domain'];
    mimeTypes: MimeType[];
    max: number;
}) {
    const [rows, setRows] = useState<MimeType[]>(mimeTypes);

    const setRow = (index: number, row: Partial<MimeType>) =>
        setRows((current) =>
            current.map((value, i) =>
                i === index ? { ...value, ...row } : value,
            ),
        );

    return (
        <Panel
            title={t('MIME types')}
            description={t(
                'Set the Content-Type sent for particular file extensions.',
            )}
        >
            <Form
                {...updateMimeTypes.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ mime_types: rows })}
                className="grid gap-4"
            >
                {({ processing, errors }) => {
                    const fieldErrors = errors as Record<string, string>;

                    return (
                        <>
                            {rows.length === 0 && (
                                <p className="text-sm text-muted-foreground">
                                    {t(
                                        "None yet; all files use the server's default types.",
                                    )}
                                </p>
                            )}
                            {rows.map((row, index) => {
                                const extensionError =
                                    fieldErrors[
                                        `mime_types.${index}.extension`
                                    ];
                                const typeError =
                                    fieldErrors[`mime_types.${index}.type`];

                                return (
                                    <div key={index} className="grid gap-1">
                                        <div className="grid grid-cols-[7rem_1fr_auto] gap-2">
                                            <Input
                                                value={row.extension}
                                                onChange={(event) =>
                                                    setRow(index, {
                                                        extension:
                                                            event.target.value,
                                                    })
                                                }
                                                placeholder={t('extension')}
                                                aria-label={t('Extension')}
                                                className="font-mono"
                                                aria-invalid={
                                                    extensionError
                                                        ? true
                                                        : undefined
                                                }
                                            />
                                            <Input
                                                value={row.type}
                                                onChange={(event) =>
                                                    setRow(index, {
                                                        type: event.target
                                                            .value,
                                                    })
                                                }
                                                placeholder="application/x-example"
                                                aria-label={t('MIME type')}
                                                className="font-mono"
                                                aria-invalid={
                                                    typeError ? true : undefined
                                                }
                                            />
                                            <Button
                                                type="button"
                                                variant="ghost"
                                                size="icon"
                                                aria-label={t('Delete row')}
                                                onClick={() =>
                                                    setRows((current) =>
                                                        current.filter(
                                                            (_, i) =>
                                                                i !== index,
                                                        ),
                                                    )
                                                }
                                            >
                                                <Trash2 />
                                            </Button>
                                        </div>
                                        <InputError
                                            message={
                                                extensionError ?? typeError
                                            }
                                        />
                                    </div>
                                );
                            })}
                            <InputError message={errors.mime_types} />

                            <div className="flex flex-wrap gap-2">
                                <Button
                                    type="button"
                                    variant="outline"
                                    disabled={rows.length >= max}
                                    onClick={() =>
                                        setRows((current) => [
                                            ...current,
                                            { extension: '', type: '' },
                                        ])
                                    }
                                >
                                    <Plus /> {t('Add')}
                                </Button>
                                <Button disabled={processing}>
                                    {processing && <Spinner />}
                                    {t('Save')}
                                </Button>
                            </div>
                        </>
                    );
                }}
            </Form>
        </Panel>
    );
}

function PhpExtensionsPanel({
    domain,
    extensions,
    max,
}: {
    domain: Props['domain'];
    extensions: string[];
    max: number;
}) {
    const [value, setValue] = useState(extensions.join(' '));
    const list = value
        .split(/[\s,]+/)
        .map((extension) => extension.trim())
        .filter((extension) => extension !== '');

    return (
        <Panel
            title={t('PHP extensions')}
            description={t(
                'Run files with other extensions as PHP too, such as .html. Files ending in .php and .phtml always run as PHP.',
            )}
        >
            <Form
                {...updatePhpExtensions.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ php_extensions: list })}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        {!domain.php_enabled && (
                            <p className="text-sm text-amber-700 dark:text-amber-400">
                                {t(
                                    'PHP is turned off for this website, so these extensions only take effect once PHP is turned on again.',
                                )}
                            </p>
                        )}
                        <div className="grid gap-2">
                            <Label htmlFor="php-extensions">
                                {t('Extensions')}
                            </Label>
                            <Input
                                id="php-extensions"
                                value={value}
                                onChange={(event) =>
                                    setValue(event.target.value)
                                }
                                placeholder={t('html htm')}
                                className="font-mono"
                                aria-invalid={
                                    listError(errors, 'php_extensions')
                                        ? true
                                        : undefined
                                }
                            />
                            <p className="text-xs text-muted-foreground">
                                {t(
                                    'Separate them with spaces, :max at most. Images, CSS, JS and other static files cannot run as PHP.',
                                    { max },
                                )}
                            </p>
                            <InputError
                                message={listError(errors, 'php_extensions')}
                            />
                        </div>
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

function LimitsPanel({
    domain,
    limits,
}: {
    domain: Props['domain'];
    limits: Props['limits'];
}) {
    return (
        <Panel
            title={t('Website limits')}
            description={t(
                "Usage limits for this website only, within the limits of the account's package. Leave empty for no limit.",
            )}
        >
            <Form
                {...updateLimits.form(domain.id)}
                options={{ preserveScroll: true }}
                className="grid gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-2">
                                <Label htmlFor="bandwidth_limit_mb">
                                    {t('Bandwidth per month (MB)')}
                                </Label>
                                <Input
                                    id="bandwidth_limit_mb"
                                    name="bandwidth_limit_mb"
                                    type="number"
                                    min={1}
                                    defaultValue={
                                        limits.bandwidth_limit_mb ?? ''
                                    }
                                    placeholder={t('Unlimited')}
                                    aria-invalid={
                                        errors.bandwidth_limit_mb
                                            ? true
                                            : undefined
                                    }
                                />
                                <p className="text-xs text-muted-foreground">
                                    {t('Used this month: :used MB.', {
                                        used: limits.bandwidth_used_mb.toLocaleString(
                                            intlLocale(),
                                        ),
                                    })}
                                </p>
                                <InputError
                                    message={errors.bandwidth_limit_mb}
                                />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="disk_limit_mb">
                                    {t('Disk (MB)')}
                                </Label>
                                <Input
                                    id="disk_limit_mb"
                                    name="disk_limit_mb"
                                    type="number"
                                    min={1}
                                    defaultValue={limits.disk_limit_mb ?? ''}
                                    placeholder={t('Unlimited')}
                                    aria-invalid={
                                        errors.disk_limit_mb ? true : undefined
                                    }
                                />
                                <p className="text-xs text-muted-foreground">
                                    {limits.disk_used_mb !== null &&
                                    limits.disk_measured_at
                                        ? t(
                                              'Used: :used MB (measured :time).',
                                              {
                                                  used: limits.disk_used_mb.toLocaleString(
                                                      intlLocale(),
                                                  ),
                                                  time: formatDateTime(
                                                      limits.disk_measured_at,
                                                  ),
                                              },
                                          )
                                        : t(
                                              'The website folder is measured every hour once its limit is set.',
                                          )}
                                </p>
                                <InputError message={errors.disk_limit_mb} />
                            </div>
                        </div>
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

function CgiPanel({
    domain,
    cgi,
}: {
    domain: Props['domain'];
    cgi: Props['cgi'];
}) {
    return (
        <Panel
            title="CGI"
            description={t(
                'Run scripts in the :folder folder (Perl, Python, shell and more) as your account. Scripts must be executable (chmod 755) and must not be writable by others.',
                { folder: `${domain.document_root}/cgi-bin` },
            )}
        >
            <Form
                {...updateCgi.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ cgi_enabled: !cgi.enabled })}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <StatusBadge
                            status={
                                cgi.enabled && cgi.allowed
                                    ? 'active'
                                    : 'neutral'
                            }
                            label={
                                cgi.enabled && cgi.allowed
                                    ? t('On')
                                    : cgi.enabled
                                      ? t(
                                            'Stopped: the package does not include CGI',
                                        )
                                      : t('Off')
                            }
                        />
                        {(cgi.allowed || cgi.enabled) && (
                            <Button
                                variant={cgi.enabled ? 'outline' : 'default'}
                                disabled={processing}
                            >
                                {processing && <Spinner />}
                                {cgi.enabled
                                    ? t('Turn off CGI')
                                    : t('Turn on CGI')}
                            </Button>
                        )}
                        {!cgi.allowed && (
                            <p className="text-sm text-muted-foreground">
                                {t('CGI is not included in your package.')}
                            </p>
                        )}
                        <InputError message={errors.cgi_enabled} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function ProcOpenPanel({
    domain,
    procOpen,
}: {
    domain: Props['domain'];
    procOpen: Props['proc_open'];
}) {
    return (
        <Panel
            title="proc_open"
            description={t(
                'Let PHP start other programs with proc_open, as your account. Laravel, Symfony and Composer use it, for example to run queues and updates. exec, shell_exec, system, passthru and popen stay off.',
            )}
        >
            <Form
                {...updateProcOpen.form(domain.id)}
                options={{ preserveScroll: true }}
                transform={() => ({ proc_open_enabled: !procOpen.enabled })}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <StatusBadge
                            status={
                                procOpen.enabled && procOpen.allowed
                                    ? 'active'
                                    : 'neutral'
                            }
                            label={
                                procOpen.enabled && procOpen.allowed
                                    ? t('On')
                                    : procOpen.enabled
                                      ? t(
                                            'Stopped: the package does not include proc_open',
                                        )
                                      : t('Off')
                            }
                        />
                        {(procOpen.allowed || procOpen.enabled) && (
                            <Button
                                variant={
                                    procOpen.enabled ? 'outline' : 'default'
                                }
                                disabled={processing}
                            >
                                {processing && <Spinner />}
                                {procOpen.enabled
                                    ? t('Turn off proc_open')
                                    : t('Turn on proc_open')}
                            </Button>
                        )}
                        {!procOpen.allowed && (
                            <p className="text-sm text-muted-foreground">
                                {t(
                                    'proc_open is not included in your package.',
                                )}
                            </p>
                        )}
                        <InputError message={errors.proc_open_enabled} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function ModSecurityPanel({
    app,
    domain,
    modsecurity,
}: {
    app: boolean;
    domain: Props['domain'];
    modsecurity: Props['modsecurity'];
}) {
    const [mode, setMode] = useState(modsecurity.mode);

    const globalLabel: Record<string, string> = {
        off: t('off'),
        detection: t('detection only'),
        on: t('on'),
    };

    const options: { value: Props['modsecurity']['mode']; label: string }[] = [
        {
            value: 'inherit',
            label: t('Follow the server (:mode)', {
                mode: globalLabel[modsecurity.global] ?? modsecurity.global,
            }),
        },
        { value: 'off', label: t('Off') },
        { value: 'detection', label: t("Detection only (log, don't block)") },
        { value: 'on', label: t('On (block)') },
    ];

    return (
        <Panel
            title={t('ModSecurity (WAF)')}
            description={t(
                "Web application firewall (OWASP CRS) for this website: protection against SQLi, XSS and common attacks. Follow the server's setting or choose your own; matched requests show in the 'ModSecurity (WAF)' log on the Logs & statistics page.",
            )}
            action={
                app && (
                    <StatusBadge
                        status="neutral"
                        label={t('Not used by the app')}
                    />
                )
            }
        >
            <Form
                {...updateModSecurity.form(domain.id)}
                options={{ preserveScroll: true }}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <input type="hidden" name="mode" value={mode} />
                        <Select
                            value={mode}
                            onValueChange={(value) =>
                                setMode(value as Props['modsecurity']['mode'])
                            }
                        >
                            <SelectTrigger
                                id="modsecurity-mode"
                                aria-invalid={errors.mode ? true : undefined}
                                className="w-72 rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {options.map((option) => (
                                    <SelectItem
                                        key={option.value}
                                        value={option.value}
                                    >
                                        {option.label}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <Button
                            type="submit"
                            disabled={processing || mode === modsecurity.mode}
                        >
                            {processing && <Spinner />}
                            {t('Save')}
                        </Button>
                        <InputError message={errors.mode} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function NodeAppPanel({
    domain,
    nodeApp,
    state,
    otherApp,
    maxEnv,
}: {
    domain: Props['domain'];
    nodeApp: NodeApp;
    state: Props['app_state'];
    otherApp: boolean;
    maxEnv: number;
}) {
    const [entry, setEntry] = useState(nodeApp.entry);
    const [rows, setRows] = useState<EnvVar[]>(nodeApp.env);

    // A restore brought the app back; it is turned on once its files are.
    const restoring = nodeApp.status === 'restoring';

    // Its last start went well; the server knows how it is doing now.
    const started = nodeApp.enabled && nodeApp.status === 'active';
    const live = appStateBadge(state);

    const statusLabel = restoring
        ? t('Waiting for the restore')
        : !nodeApp.enabled
          ? t('Off')
          : started
            ? live.label
            : nodeApp.status === 'failed'
              ? t('Failed to start')
              : t('Starting');

    const statusTone = restoring
        ? 'pending'
        : !nodeApp.enabled
          ? 'neutral'
          : started
            ? live.status
            : nodeApp.status === 'failed'
              ? 'failed'
              : 'pending';

    const description = t(
        'Run a Node.js app (Nuxt, Next, Express and more) for :domain. Build the app yourself over SSH, then RAYXO runs the build as a service and points the domain to the app. While Node.js is on, this domain no longer uses PHP/Apache.',
        { domain: domain.display_name },
    );

    // A domain runs one kind of app.
    if (otherApp && nodeApp.status === null) {
        return (
            <Panel title={t('Node.js app')} description={description}>
                <p className="text-sm text-muted-foreground">
                    {t(
                        'This domain runs a Python app. Turn it off to run a Node.js app here.',
                    )}
                </p>
            </Panel>
        );
    }

    return (
        <Panel title={t('Node.js app')} description={description}>
            <div className="grid gap-5">
                <div className="flex flex-wrap items-center gap-3">
                    <StatusBadge status={statusTone} label={statusLabel} />
                    {nodeApp.enabled && (
                        <div className="ml-auto flex flex-wrap gap-2">
                            <Form
                                {...restartNodeApp.form(domain.id)}
                                options={{ preserveScroll: true }}
                            >
                                {({ processing }) => (
                                    <Button
                                        variant="outline"
                                        size="sm"
                                        disabled={processing}
                                    >
                                        {processing && <Spinner />}
                                        {t('Restart')}
                                    </Button>
                                )}
                            </Form>
                            <ConfirmButton
                                form={disableNodeApp.form(domain.id)}
                                title={t('Turn off the Node.js app?')}
                                description={t(
                                    "The app stops and :domain is served by PHP/Apache again. RAYXO forgets its entry file and environment variables, so copy the ones you still need first. The app's files stay.",
                                    { domain: domain.display_name },
                                )}
                                confirm={t('Turn off')}
                                variant="outline"
                                size="sm"
                            >
                                {t('Turn off')}
                            </ConfirmButton>
                        </div>
                    )}
                </div>

                {(started || nodeApp.status === 'failed') && (
                    <AppStateNote state={state} />
                )}

                <Form
                    {...(nodeApp.enabled
                        ? updateNodeApp.form(domain.id)
                        : enableNodeApp.form(domain.id))}
                    options={{ preserveScroll: true }}
                    transform={() => ({ entry, env: rows })}
                    className="grid gap-4"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-1.5">
                                <Label htmlFor="node-entry">
                                    {t('Entry file')}
                                </Label>
                                <Input
                                    id="node-entry"
                                    value={entry}
                                    onChange={(event) =>
                                        setEntry(event.target.value)
                                    }
                                    placeholder=".output/server/index.mjs"
                                    className="font-mono"
                                    aria-invalid={
                                        errors.entry ? true : undefined
                                    }
                                />
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'Path to the file that node runs, relative to :folder.',
                                        { folder: domain.document_root },
                                    )}
                                </p>
                                <InputError message={errors.entry} />
                            </div>

                            <EnvVarsField
                                rows={rows}
                                setRows={setRows}
                                errors={errors as Record<string, string>}
                                max={maxEnv}
                                namePlaceholder="DATABASE_URL"
                                emptyHint={t(
                                    'None yet. RAYXO always sets NODE_ENV, and sets PORT, NITRO_UNIX_SOCKET and RAYXO_NODE_SOCKET to the unix socket the app listens on.',
                                )}
                            />

                            <InputError message={errors.node_app} />

                            <div>
                                <Button disabled={processing}>
                                    {processing && <Spinner />}
                                    {nodeApp.enabled
                                        ? t('Save & apply')
                                        : t('Turn on Node.js')}
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            </div>
        </Panel>
    );
}

function PythonAppPanel({
    domain,
    pythonApp,
    state,
    otherApp,
    maxEnv,
}: {
    domain: Props['domain'];
    pythonApp: PythonApp;
    state: Props['app_state'];
    otherApp: boolean;
    maxEnv: number;
}) {
    const [type, setType] = useState(pythonApp.type);
    const [appObject, setAppObject] = useState(pythonApp.module);
    const [rows, setRows] = useState<EnvVar[]>(pythonApp.env);

    const exists = pythonApp.status !== null;
    // The agent is setting the app up or starting it, or it waits for its
    // restore: no other change of it until it is done.
    const busy =
        pythonApp.status === 'preparing' ||
        pythonApp.status === 'pending' ||
        pythonApp.status === 'restoring';

    // Its last start went well; the server knows how it is doing now.
    const started = pythonApp.enabled && pythonApp.status === 'active';
    const live = appStateBadge(state);

    const statusLabel =
        pythonApp.status === 'restoring'
            ? t('Waiting for the restore')
            : pythonApp.status === 'preparing'
              ? t('Installing packages')
              : pythonApp.status === 'pending'
                ? t('Starting')
                : pythonApp.status === 'failed'
                  ? t('Failed')
                  : started
                    ? live.label
                    : t('Off');

    const statusTone = busy
        ? 'pending'
        : pythonApp.status === 'failed'
          ? 'failed'
          : started
            ? live.status
            : 'neutral';

    const types: { value: PythonApp['type']; label: string }[] = [
        { value: 'wsgi', label: t('WSGI (Flask, Django)') },
        { value: 'asgi', label: t('ASGI (FastAPI, Starlette)') },
    ];

    const description = t(
        'Run a Python app (Flask, Django, FastAPI and more) for :domain. Upload the app with its requirements.txt to :folder; RAYXO makes a virtualenv in .venv there, installs the requirements with gunicorn, runs the app as a service and points the domain to it once it answers. While Python is on, this domain no longer uses PHP/Apache.',
        { domain: domain.display_name, folder: domain.document_root },
    );

    // A domain runs one kind of app.
    if (otherApp && !exists) {
        return (
            <Panel title={t('Python app')} description={description}>
                <p className="text-sm text-muted-foreground">
                    {t(
                        'This domain runs a Node.js app. Turn it off to run a Python app here.',
                    )}
                </p>
            </Panel>
        );
    }

    return (
        <Panel title={t('Python app')} description={description}>
            <div className="grid gap-5">
                <div className="flex flex-wrap items-center gap-3">
                    <StatusBadge status={statusTone} label={statusLabel} />
                    {exists && (
                        <div className="ml-auto flex flex-wrap gap-2">
                            {pythonApp.enabled && (
                                <>
                                    <Form
                                        {...restartPythonApp.form(domain.id)}
                                        options={{ preserveScroll: true }}
                                    >
                                        {({ processing }) => (
                                            <Button
                                                variant="outline"
                                                size="sm"
                                                disabled={processing || busy}
                                            >
                                                {processing && <Spinner />}
                                                {t('Restart')}
                                            </Button>
                                        )}
                                    </Form>
                                    <Form
                                        {...installPythonPackages.form(
                                            domain.id,
                                        )}
                                        options={{ preserveScroll: true }}
                                    >
                                        {({ processing }) => (
                                            <Button
                                                variant="outline"
                                                size="sm"
                                                disabled={processing || busy}
                                            >
                                                {processing && <Spinner />}
                                                {t('Install packages')}
                                            </Button>
                                        )}
                                    </Form>
                                </>
                            )}
                            <ConfirmButton
                                form={disablePythonApp.form(domain.id)}
                                title={t('Turn off the Python app?')}
                                description={t(
                                    "The app stops and :domain is served by PHP/Apache again. RAYXO forgets its type, app object and environment variables, so copy the ones you still need first. The app's files and its .venv stay.",
                                    { domain: domain.display_name },
                                )}
                                confirm={t('Turn off')}
                                variant="outline"
                                size="sm"
                            >
                                {t('Turn off')}
                            </ConfirmButton>
                        </div>
                    )}
                </div>

                {(pythonApp.status === 'preparing' ||
                    pythonApp.status === 'pending') && (
                    <p className="text-sm text-muted-foreground">
                        {t(
                            'RAYXO is setting up the app; installing its packages may take a few minutes. This page follows along by itself.',
                        )}
                    </p>
                )}

                {(started || pythonApp.status === 'failed') && (
                    <AppStateNote state={state} />
                )}

                <Form
                    {...(pythonApp.enabled
                        ? updatePythonApp.form(domain.id)
                        : enablePythonApp.form(domain.id))}
                    options={{ preserveScroll: true }}
                    transform={() => ({ type, module: appObject, env: rows })}
                    className="grid gap-4"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-4 md:grid-cols-[18rem_1fr]">
                                <div className="grid content-start gap-1.5">
                                    <Label htmlFor="python-type">
                                        {t('App type')}
                                    </Label>
                                    <Select
                                        value={type}
                                        onValueChange={(value) =>
                                            setType(value as PythonApp['type'])
                                        }
                                    >
                                        <SelectTrigger
                                            id="python-type"
                                            aria-invalid={
                                                errors.type ? true : undefined
                                            }
                                            className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                                        >
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            {types.map((option) => (
                                                <SelectItem
                                                    key={option.value}
                                                    value={option.value}
                                                >
                                                    {option.label}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                    <InputError message={errors.type} />
                                </div>
                                <div className="grid content-start gap-1.5">
                                    <Label htmlFor="python-module">
                                        {t('App object')}
                                    </Label>
                                    <Input
                                        id="python-module"
                                        value={appObject}
                                        onChange={(event) =>
                                            setAppObject(event.target.value)
                                        }
                                        placeholder={
                                            type === 'asgi'
                                                ? 'main:app'
                                                : 'app:app'
                                        }
                                        className="font-mono"
                                        aria-invalid={
                                            errors.module ? true : undefined
                                        }
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            'The module and the object gunicorn serves: app:app for an app object in app.py, or mysite.wsgi:application for Django.',
                                        )}
                                    </p>
                                    <InputError message={errors.module} />
                                </div>
                            </div>

                            <EnvVarsField
                                rows={rows}
                                setRows={setRows}
                                errors={errors as Record<string, string>}
                                max={maxEnv}
                                namePlaceholder="SECRET_KEY"
                                emptyHint={t(
                                    'None yet. RAYXO sets PYTHONUNBUFFERED, WEB_CONCURRENCY (the number of workers: 2 unless you set it), VIRTUAL_ENV, PATH and RAYXO_PYTHON_SOCKET.',
                                )}
                            />

                            <div className="grid gap-1 text-xs text-muted-foreground">
                                <p>
                                    {t(
                                        'This server has no C compiler, so pip installs only packages that come ready-built: choose those, such as PyMySQL instead of mysqlclient, or psycopg2-binary instead of psycopg2.',
                                    )}
                                </p>
                                <p>
                                    {t(
                                        'Over SSH, install packages yourself with .venv/bin/pip, then restart the app.',
                                    )}
                                </p>
                            </div>

                            <InputError message={errors.python_app} />

                            <div>
                                <Button disabled={processing || busy}>
                                    {processing && <Spinner />}
                                    {pythonApp.enabled
                                        ? t('Save & apply')
                                        : t('Turn on Python')}
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            </div>
        </Panel>
    );
}

/** An app's own environment variables, edited as name/value rows. */
function EnvVarsField({
    rows,
    setRows,
    errors,
    max,
    namePlaceholder,
    emptyHint,
}: {
    rows: EnvVar[];
    setRows: Dispatch<SetStateAction<EnvVar[]>>;
    errors: Record<string, string>;
    max: number;
    namePlaceholder: string;
    emptyHint: string;
}) {
    const setRow = (index: number, row: Partial<EnvVar>) =>
        setRows((current) =>
            current.map((value, i) =>
                i === index ? { ...value, ...row } : value,
            ),
        );

    return (
        <div className="grid gap-2">
            <Label>{t('Environment')}</Label>
            {rows.length === 0 && (
                <p className="text-sm text-muted-foreground">{emptyHint}</p>
            )}
            {rows.map((row, index) => {
                const nameError = errors[`env.${index}.name`];
                const valueError = errors[`env.${index}.value`];

                return (
                    <div key={index} className="grid gap-1">
                        <div className="grid grid-cols-[12rem_1fr_auto] gap-2">
                            <Input
                                value={row.name}
                                onChange={(event) =>
                                    setRow(index, { name: event.target.value })
                                }
                                placeholder={namePlaceholder}
                                aria-label={t('Variable name')}
                                className="font-mono"
                                aria-invalid={nameError ? true : undefined}
                            />
                            <Input
                                value={row.value}
                                onChange={(event) =>
                                    setRow(index, {
                                        value: event.target.value,
                                    })
                                }
                                placeholder={t('value')}
                                aria-label={t('Variable value')}
                                className="font-mono"
                                aria-invalid={valueError ? true : undefined}
                            />
                            <Button
                                type="button"
                                variant="ghost"
                                size="icon"
                                aria-label={t('Delete row')}
                                onClick={() =>
                                    setRows((current) =>
                                        current.filter((_, i) => i !== index),
                                    )
                                }
                            >
                                <Trash2 />
                            </Button>
                        </div>
                        <InputError message={nameError ?? valueError} />
                    </div>
                );
            })}
            <InputError message={errors.env} />
            <div>
                <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={rows.length >= max}
                    onClick={() =>
                        setRows((current) => [
                            ...current,
                            { name: '', value: '' },
                        ])
                    }
                >
                    <Plus /> {t('Add variable')}
                </Button>
            </div>
        </div>
    );
}

function Field({
    label,
    description,
    htmlFor,
    children,
}: {
    label: string;
    description?: string;
    htmlFor: string;
    children: ReactNode;
}) {
    return (
        <div className="flex items-start gap-3">
            <div className="pt-0.5">{children}</div>
            <div className="grid gap-0.5">
                <Label htmlFor={htmlFor}>{label}</Label>
                {description && (
                    <p className="text-xs text-muted-foreground">
                        {description}
                    </p>
                )}
            </div>
        </div>
    );
}
