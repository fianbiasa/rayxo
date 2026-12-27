import { Form, Head, router, usePoll } from '@inertiajs/react';
import {
    Copy,
    GitBranch,
    KeyRound,
    Pencil,
    Plus,
    RefreshCw,
    Rocket,
    ScrollText,
    Trash2,
    Webhook,
} from 'lucide-react';
import { useEffect, useState } from 'react';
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
import { formatDateTime, formatRelative } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { deploy, destroy, store, update } from '@/routes/git';
import { replace as replaceKey } from '@/routes/git/key';
import { renew as renewWebhook } from '@/routes/git/webhook';

type Deployment = {
    id: number;
    trigger: 'manual' | 'webhook';
    status: 'running' | 'success' | 'failed';
    commit: string | null;
    subject: string | null;
    actor: string | null;
    created_at: string | null;
    finished_at: string | null;
};

type Repository = {
    id: number;
    url: string;
    branch: string;
    folder: string;
    post_deploy_command: string | null;
    domain_id: number | null;
    domain: string | null;
    uses_ssh: boolean;
    public_key: string | null;
    key_error: string | null;
    status: 'new' | 'deploying' | 'active' | 'failed';
    redeploy: boolean;
    last_commit: string | null;
    last_subject: string | null;
    last_deployed_at: string | null;
    webhook_url: string;
    webhook_secret: string;
    deployments: Deployment[];
};

type DomainOption = { id: number; name: string; folder: string };

type Props = {
    repositories: Repository[];
    domains: DomainOption[];
    home: string;
    max_repositories: number;
    log?: { id: number; log: string | null } | null;
};

type Action =
    | { type: 'create' }
    | { type: 'edit'; repository: Repository }
    | { type: 'delete'; repository: Repository }
    | { type: 'log'; deployment: Deployment };

/** A post-deploy command, as an example: shell code, not text to translate. */
const commandExample =
    'composer install --no-dev --optimize-autoloader\nphp artisan migrate --force';

const textareaClass =
    'min-h-24 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 font-mono text-xs shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

function copy(value: string, what: string) {
    void navigator.clipboard?.writeText(value);
    toast.success(t(':what copied.', { what }));
}

function showErrors(errors: Record<string, string>) {
    const message = Object.values(errors)[0];

    if (message) {
        toast.error(message);
    }
}

/** Whether the page waits for the agent: a deploy or a deploy key. */
function isBusy(repository: Repository): boolean {
    return (
        repository.status === 'deploying' ||
        (repository.uses_ssh &&
            repository.public_key === null &&
            repository.key_error === null)
    );
}

export default function GitIndex({
    repositories,
    domains,
    home,
    max_repositories,
    log,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    const busy = repositories.some(isBusy);
    const { start, stop } = usePoll(
        3000,
        { only: ['repositories'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (busy) {
            start();
        } else {
            stop();
        }
    }, [busy, start, stop]);

    const openLog = (deployment: Deployment) => {
        openDialog({ type: 'log', deployment });
        router.reload({
            only: ['log'],
            data: { deployment: deployment.id },
        });
    };

    const post = (url: string) =>
        router.post(url, {}, { preserveScroll: true, onError: showErrors });

    const isAtLimit = repositories.length >= max_repositories;

    return (
        <>
            <Head title="Git" />

            <PageHeader
                title="Git"
                description={t(
                    'Deploy a website from a Git repository: when you ask, or on every push through a webhook.',
                )}
                actions={
                    <Button
                        size="lg"
                        onClick={() => openDialog({ type: 'create' })}
                        disabled={isAtLimit}
                    >
                        <Plus /> {t('Add repository')}
                    </Button>
                }
            />

            {repositories.length === 0 ? (
                <Panel title={t('Repositories')}>
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <GitBranch className="size-6" />
                        </span>
                        <p className="max-w-md text-sm text-muted-foreground">
                            {t(
                                'No repositories yet. Add one to deploy its branch into one of your website folders.',
                            )}
                        </p>
                    </div>
                </Panel>
            ) : (
                repositories.map((repository) => (
                    <RepositoryPanel
                        key={repository.id}
                        repository={repository}
                        onDeploy={() => post(deploy.url(repository.id))}
                        onEdit={() => openDialog({ type: 'edit', repository })}
                        onDelete={() =>
                            openDialog({ type: 'delete', repository })
                        }
                        onRenewWebhook={() =>
                            post(renewWebhook.url(repository.id))
                        }
                        onReplaceKey={() => post(replaceKey.url(repository.id))}
                        onLog={openLog}
                    />
                ))
            )}

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl sm:max-w-2xl">
                    {action?.type === 'create' && (
                        <RepositoryForm
                            key="create"
                            domains={domains}
                            home={home}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'edit' && (
                        <RepositoryForm
                            key={`edit-${action.repository.id}`}
                            repository={action.repository}
                            domains={domains}
                            home={home}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <Form
                            key={`delete-${action.repository.id}`}
                            {...destroy.form(action.repository.id)}
                            options={{ preserveScroll: true }}
                            onSuccess={closeDialog}
                            className="grid gap-4"
                        >
                            {({ processing }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t('Remove repository?')}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {t(
                                                'It no longer deploys and its deploy key is deleted. The files stay in :folder.',
                                                {
                                                    folder: (
                                                        <span className="font-mono">
                                                            {
                                                                action
                                                                    .repository
                                                                    .folder
                                                            }
                                                        </span>
                                                    ),
                                                },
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
                                            {t('Remove repository')}
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    )}
                    {action?.type === 'log' && (
                        <div className="grid gap-4">
                            <DialogHeader>
                                <DialogTitle>{t('Deploy log')}</DialogTitle>
                                <DialogDescription>
                                    {action.deployment.subject ??
                                        t('No commit was checked out.')}
                                </DialogDescription>
                            </DialogHeader>
                            {log?.id === action.deployment.id ? (
                                <pre className="max-h-[60vh] overflow-auto rounded-xl bg-muted p-4 font-mono text-xs whitespace-pre-wrap">
                                    {log.log ?? t('This deploy has no log.')}
                                </pre>
                            ) : (
                                <p className="flex items-center gap-2 text-sm text-muted-foreground">
                                    <Spinner /> {t('Loading…')}
                                </p>
                            )}
                        </div>
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function RepositoryStatus({ repository }: { repository: Repository }) {
    switch (repository.status) {
        case 'deploying':
            return <StatusBadge status="running" label={t('Deploying')} />;
        case 'active':
            return <StatusBadge status="active" label={t('Deployed')} />;
        case 'failed':
            return <StatusBadge status="failed" label={t('Deploy failed')} />;
        default:
            return (
                <StatusBadge status="cancelled" label={t('Not deployed yet')} />
            );
    }
}

function DeploymentStatus({ deployment }: { deployment: Deployment }) {
    switch (deployment.status) {
        case 'running':
            return <StatusBadge status="running" label={t('Deploying')} />;
        case 'success':
            return <StatusBadge status="success" />;
        default:
            return <StatusBadge status="failed" />;
    }
}

function RepositoryPanel({
    repository,
    onDeploy,
    onEdit,
    onDelete,
    onRenewWebhook,
    onReplaceKey,
    onLog,
}: {
    repository: Repository;
    onDeploy: () => void;
    onEdit: () => void;
    onDelete: () => void;
    onRenewWebhook: () => void;
    onReplaceKey: () => void;
    onLog: (deployment: Deployment) => void;
}) {
    const keyMissing = repository.uses_ssh && repository.public_key === null;

    return (
        <Panel
            title={
                <span className="font-mono text-base break-all">
                    {repository.url}
                </span>
            }
            description={t('Branch :branch into :folder', {
                branch: <span className="font-mono">{repository.branch}</span>,
                folder: <span className="font-mono">{repository.folder}</span>,
            })}
            action={<RepositoryStatus repository={repository} />}
        >
            <div className="grid gap-6">
                <div className="flex flex-wrap items-center gap-2">
                    <Button
                        onClick={onDeploy}
                        disabled={keyMissing || repository.redeploy}
                    >
                        {repository.status === 'deploying' ? (
                            <Spinner />
                        ) : (
                            <Rocket />
                        )}
                        {t('Deploy now')}
                    </Button>
                    <Button
                        variant="secondary"
                        onClick={onEdit}
                        disabled={repository.status === 'deploying'}
                    >
                        <Pencil /> {t('Edit')}
                    </Button>
                    <Button variant="ghost" onClick={onDelete}>
                        <Trash2 /> {t('Remove')}
                    </Button>
                    {repository.redeploy && (
                        <span className="text-xs text-muted-foreground">
                            {t('It deploys again once this deploy is done.')}
                        </span>
                    )}
                </div>

                {repository.last_commit !== null && (
                    <p className="text-sm text-muted-foreground">
                        {t('Last deployed :when: :commit :subject', {
                            when:
                                repository.last_deployed_at !== null
                                    ? formatRelative(
                                          repository.last_deployed_at,
                                      )
                                    : '',
                            commit: (
                                <code className="font-mono text-xs">
                                    {repository.last_commit.slice(0, 12)}
                                </code>
                            ),
                            subject: repository.last_subject ?? '',
                        })}
                    </p>
                )}

                {repository.uses_ssh && (
                    <section className="grid gap-2">
                        <h3 className="flex items-center gap-2 text-sm font-semibold">
                            <KeyRound className="size-4" /> {t('Deploy key')}
                        </h3>
                        {repository.public_key !== null ? (
                            <>
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'Add this key to the repository as a deploy key (read access is enough), then deploy.',
                                    )}
                                </p>
                                <div className="flex items-start gap-2">
                                    <code className="min-w-0 flex-1 rounded-md bg-muted px-2 py-1 font-mono text-xs break-all">
                                        {repository.public_key}
                                    </code>
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        onClick={() =>
                                            copy(
                                                repository.public_key ?? '',
                                                t('Deploy key'),
                                            )
                                        }
                                        aria-label={t('Copy the deploy key')}
                                    >
                                        <Copy className="size-4" />
                                    </Button>
                                </div>
                                <div>
                                    <Button
                                        variant="ghost"
                                        size="sm"
                                        onClick={onReplaceKey}
                                        disabled={
                                            repository.status === 'deploying'
                                        }
                                    >
                                        <RefreshCw /> {t('New deploy key')}
                                    </Button>
                                </div>
                            </>
                        ) : repository.key_error !== null ? (
                            <div className="grid gap-2">
                                <p className="text-sm text-destructive-foreground">
                                    {repository.key_error}
                                </p>
                                <div>
                                    <Button
                                        variant="secondary"
                                        size="sm"
                                        onClick={onReplaceKey}
                                    >
                                        <RefreshCw /> {t('Try again')}
                                    </Button>
                                </div>
                            </div>
                        ) : (
                            <p className="flex items-center gap-2 text-sm text-muted-foreground">
                                <Spinner /> {t('The deploy key is being made…')}
                            </p>
                        )}
                    </section>
                )}

                <section className="grid gap-2">
                    <h3 className="flex items-center gap-2 text-sm font-semibold">
                        <Webhook className="size-4" /> {t('Webhook')}
                    </h3>
                    <p className="text-xs text-muted-foreground">
                        {t(
                            'Add a webhook to the repository with this address and secret (content type application/json) and every push to :branch deploys it. GitHub, GitLab, Gitea, Forgejo and Bitbucket are supported.',
                            {
                                branch: (
                                    <span className="font-mono">
                                        {repository.branch}
                                    </span>
                                ),
                            },
                        )}
                    </p>
                    <dl className="grid gap-3 sm:grid-cols-2">
                        <CopyRow
                            label={t('Payload URL')}
                            value={repository.webhook_url}
                        />
                        <CopyRow
                            label={t('Secret')}
                            value={repository.webhook_secret}
                            hidden
                        />
                    </dl>
                    <div>
                        <Button
                            variant="ghost"
                            size="sm"
                            onClick={onRenewWebhook}
                        >
                            <RefreshCw /> {t('New address and secret')}
                        </Button>
                    </div>
                </section>

                <section className="grid gap-2">
                    <h3 className="text-sm font-semibold">
                        {t('Deploy history')}
                    </h3>
                    {repository.deployments.length === 0 ? (
                        <p className="text-sm text-muted-foreground">
                            {t('No deploys yet.')}
                        </p>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className={tableStyles.table}>
                                <thead className={tableStyles.head}>
                                    <tr>
                                        <th className={tableStyles.th}>
                                            {t('Status')}
                                        </th>
                                        <th className={tableStyles.th}>
                                            {t('Commit')}
                                        </th>
                                        <th className={tableStyles.th}>
                                            {t('Started by')}
                                        </th>
                                        <th className={tableStyles.th}>
                                            {t('When')}
                                        </th>
                                        <th className={tableStyles.th}>
                                            <span className="sr-only">
                                                {t('Actions')}
                                            </span>
                                        </th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {repository.deployments.map(
                                        (deployment) => (
                                            <DeploymentRow
                                                key={deployment.id}
                                                deployment={deployment}
                                                onLog={onLog}
                                            />
                                        ),
                                    )}
                                </tbody>
                            </table>
                        </div>
                    )}
                </section>
            </div>
        </Panel>
    );
}

function DeploymentRow({
    deployment,
    onLog,
}: {
    deployment: Deployment;
    onLog: (deployment: Deployment) => void;
}) {
    return (
        <tr className={tableStyles.row}>
            <td className={tableStyles.td}>
                <DeploymentStatus deployment={deployment} />
            </td>
            <td className={tableStyles.td}>
                {deployment.commit !== null ? (
                    <>
                        <code className="font-mono text-xs">
                            {deployment.commit.slice(0, 12)}
                        </code>{' '}
                        <span className="text-sm">{deployment.subject}</span>
                    </>
                ) : (
                    <span className="text-muted-foreground">—</span>
                )}
            </td>
            <td className={`${tableStyles.td} whitespace-nowrap`}>
                {deployment.trigger === 'webhook'
                    ? t('Webhook')
                    : (deployment.actor ?? '—')}
            </td>
            <td
                className={`${tableStyles.td} whitespace-nowrap`}
                title={
                    deployment.created_at !== null
                        ? formatDateTime(deployment.created_at)
                        : undefined
                }
            >
                {deployment.created_at !== null
                    ? formatRelative(deployment.created_at)
                    : ''}
            </td>
            <td className={tableStyles.td}>
                <div className="flex justify-end">
                    <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => onLog(deployment)}
                        disabled={deployment.status === 'running'}
                    >
                        <ScrollText /> {t('Log')}
                    </Button>
                </div>
            </td>
        </tr>
    );
}

function CopyRow({
    label,
    value,
    hidden = false,
}: {
    label: string;
    value: string;
    hidden?: boolean;
}) {
    const [shown, setShown] = useState(!hidden);

    return (
        <div className="min-w-0 space-y-1">
            <dt className="text-xs font-medium text-muted-foreground">
                {label}
            </dt>
            <dd className="flex items-center gap-1">
                <code className="min-w-0 flex-1 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs">
                    {shown ? value : '•'.repeat(24)}
                </code>
                {hidden && (
                    <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => setShown(!shown)}
                    >
                        {shown ? t('Hide') : t('Show')}
                    </Button>
                )}
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => copy(value, label)}
                    aria-label={t('Copy :label', { label })}
                >
                    <Copy className="size-4" />
                </Button>
            </dd>
        </div>
    );
}

function RepositoryForm({
    repository,
    domains,
    home,
    onSuccess,
}: {
    repository?: Repository;
    domains: DomainOption[];
    home: string;
    onSuccess: () => void;
}) {
    const [domainId, setDomainId] = useState(
        repository?.domain_id != null ? String(repository.domain_id) : 'none',
    );
    const [folder, setFolder] = useState(repository?.folder ?? '');
    const form = repository ? update.form(repository.id) : store.form();

    const chooseDomain = (value: string) => {
        setDomainId(value);

        const domain = domains.find((option) => String(option.id) === value);

        if (domain !== undefined && repository === undefined) {
            setFolder(domain.folder);
        }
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
                            {repository
                                ? t('Edit repository')
                                : t('Add repository')}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'An HTTPS address works for a public repository. For a private one, use its SSH address: the panel makes a deploy key to add to the repository.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Label htmlFor="git-url">
                            {t('Repository address')}
                        </Label>
                        <Input
                            id="git-url"
                            name="url"
                            defaultValue={repository?.url ?? ''}
                            placeholder="git@github.com:owner/repo.git"
                            spellCheck={false}
                            autoComplete="off"
                            required
                        />
                        <InputError message={errors.url} />
                    </div>

                    <div className="grid gap-4 sm:grid-cols-2">
                        <div className="grid gap-2">
                            <Label htmlFor="git-branch">{t('Branch')}</Label>
                            <Input
                                id="git-branch"
                                name="branch"
                                defaultValue={repository?.branch ?? 'main'}
                                spellCheck={false}
                                autoComplete="off"
                                required
                            />
                            <InputError message={errors.branch} />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="git-domain">{t('Domain')}</Label>
                            <input
                                type="hidden"
                                name="domain_id"
                                value={domainId === 'none' ? '' : domainId}
                            />
                            <Select
                                value={domainId}
                                onValueChange={chooseDomain}
                            >
                                <SelectTrigger id="git-domain">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="none">
                                        {t('None')}
                                    </SelectItem>
                                    {domains.map((domain) => (
                                        <SelectItem
                                            key={domain.id}
                                            value={String(domain.id)}
                                        >
                                            {domain.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            <InputError message={errors.domain_id} />
                        </div>
                    </div>
                    <p className="-mt-3 text-xs text-muted-foreground">
                        {t(
                            "After each deploy, the domain's Node.js or Python app and its background processes restart.",
                        )}
                    </p>

                    <div className="grid gap-2">
                        <Label htmlFor="git-folder">{t('Folder')}</Label>
                        <div className="flex items-center gap-2">
                            <span className="shrink-0 font-mono text-xs text-muted-foreground">
                                {home}/
                            </span>
                            <Input
                                id="git-folder"
                                name="folder"
                                value={folder}
                                onChange={(event) =>
                                    setFolder(event.target.value)
                                }
                                placeholder="domains/example.com/public_html"
                                spellCheck={false}
                                autoComplete="off"
                                className="font-mono"
                                required
                            />
                        </div>
                        <p className="text-xs text-muted-foreground">
                            {t(
                                "A folder inside domains/. It must be empty or hold only the panel's default page; later deploys overwrite the files the repository tracks.",
                            )}
                        </p>
                        <InputError message={errors.folder} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="git-command">
                            {t('Post-deploy command')}
                        </Label>
                        <textarea
                            id="git-command"
                            name="post_deploy_command"
                            defaultValue={repository?.post_deploy_command ?? ''}
                            placeholder={commandExample}
                            spellCheck={false}
                            className={textareaClass}
                        />
                        <p className="text-xs text-muted-foreground">
                            {tc(
                                "Runs in the folder as your account's user after each deploy, for at most :count minute. Leave it empty to run nothing.|Runs in the folder as your account's user after each deploy, for at most :count minutes. Leave it empty to run nothing.",
                                15,
                            )}
                        </p>
                        <InputError message={errors.post_deploy_command} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {repository ? t('Save') : t('Add repository')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}
