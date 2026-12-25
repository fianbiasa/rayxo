import { Deferred, Form, Head } from '@inertiajs/react';
import {
    CircleArrowUp,
    Download,
    Puzzle,
    RefreshCw,
    ShieldAlert,
    Trash2,
    TriangleAlert,
} from 'lucide-react';
import { useState } from 'react';
import type { ReactNode } from 'react';
import {
    checkPhp,
    installPhp,
    removePhp,
    updateExtensions,
    updateIonCube,
    updatePhp,
} from '@/actions/App/Http/Controllers/Admin/SoftwareController';
import InputError from '@/components/input-error';
import type { AgentJob } from '@/components/job-panel';
import { jobError, JobPanel, useFollowJob } from '@/components/job-panel';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';

type PhpVersion = {
    version: string;
    release: string;
    installed: boolean;
    /**
     * What an update brings: the same release when only a build or an
     * extension is newer, empty when there is none.
     */
    update_release: string;
    update_packages: number;
    /** The panel itself runs on it. */
    panel: boolean;
    /** New websites get it. */
    default: boolean;
    /** php.net no longer fixes security holes in it. */
    outdated: boolean;
    websites: number;
    /** Cron jobs and deploy commands that call it by name. */
    commands: number;
    extensions: { name: string; installed: boolean }[];
};

type IonCube = {
    enabled: boolean;
    versions: string[];
    missing: string[];
    loader: string | null;
};

type Overview = {
    php: PhpVersion[];
    command_line: string;
    ioncube: IonCube;
    software: { name: string; version: string }[];
};

type Job = AgentJob & {
    operation:
        | 'php_install'
        | 'php_remove'
        | 'php_extensions'
        | 'php_update'
        | 'php_check';
    /** Empty for a check, and for an update of every version. */
    php_version: string;
    extensions: string[];
};

type Props = {
    job: Job | null;
    /** Missing while the agent looks it up, null when it does not answer. */
    overview?: Overview | null;
};

type Pending =
    | { action: 'install' | 'remove' | 'extensions'; php: PhpVersion }
    | { action: 'update'; versions: PhpVersion[] };

/** What each extension is for, next to its name. */
const extensionLabels: Record<string, TranslationKey> = {
    amqp: tk('RabbitMQ message queues'),
    apcu: tk('Cache in the memory of PHP'),
    bz2: tk('bzip2 archives'),
    gmp: tk('Calculations with very large numbers'),
    imap: tk('Reading mailboxes over IMAP'),
    ldap: tk('LDAP and Active Directory sign-in'),
    mailparse: tk('Reading email messages'),
    maxminddb: tk('GeoIP lookups in MaxMind databases'),
    mcrypt: tk('Old encryption, for old applications'),
    memcache: tk('Memcached client, the older one'),
    memcached: tk('Memcached client'),
    mongodb: tk('MongoDB client'),
    oauth: tk('Sign-in with OAuth 1'),
    odbc: tk('Databases over ODBC'),
    pspell: tk('Spell checking'),
    snmp: tk('Monitoring network devices'),
    ssh2: tk('SSH and SFTP connections'),
    sybase: tk('Microsoft SQL Server client (pdo_dblib)'),
    tidy: tk('Repairing HTML'),
    uploadprogress: tk('Progress of file uploads'),
    uuid: tk('Unique identifiers'),
    xmlrpc: tk('XML-RPC, for old applications'),
    yaml: tk('YAML files'),
};

export default function Software({ job, overview }: Props) {
    const running = useFollowJob(job, ['overview']);
    const [pending, setPending] = useState<Pending | null>(null);

    return (
        <>
            <Head title={t('Software')} />

            <PageHeader
                title={t('Software')}
                description={t(
                    'The PHP versions websites can use and their extensions, the ionCube Loader, and the versions of the other software on this server.',
                )}
            />

            {job !== null && <JobPanel job={job} text={jobText(job)} />}

            <Deferred data="overview" fallback={<OverviewSkeleton />}>
                {overview ? (
                    <>
                        <InstalledPanel
                            overview={overview}
                            disabled={running}
                            onAction={setPending}
                        />
                        <AvailablePanel
                            versions={overview.php.filter(
                                (php) => !php.installed,
                            )}
                            disabled={running}
                            onInstall={(php) =>
                                setPending({ action: 'install', php })
                            }
                        />
                        <IonCubePanel
                            ioncube={overview.ioncube}
                            disabled={running}
                        />
                        <OtherSoftwarePanel software={overview.software} />
                    </>
                ) : (
                    <Alert variant="destructive">
                        <ShieldAlert />
                        <AlertDescription>
                            {t(
                                'The agent did not answer. Check that rayxod is running: systemctl status rayxod',
                            )}
                        </AlertDescription>
                    </Alert>
                )}
            </Deferred>

            <Dialog
                open={pending !== null}
                onOpenChange={(open) => !open && setPending(null)}
            >
                <DialogContent className="max-h-[90svh] overflow-y-auto rounded-2xl sm:max-w-xl">
                    {pending?.action === 'install' && (
                        <InstallForm
                            php={pending.php}
                            onSuccess={() => setPending(null)}
                        />
                    )}
                    {pending?.action === 'remove' && (
                        <RemoveForm
                            php={pending.php}
                            onSuccess={() => setPending(null)}
                        />
                    )}
                    {pending?.action === 'update' && (
                        <UpdateForm
                            versions={pending.versions}
                            onSuccess={() => setPending(null)}
                        />
                    )}
                    {pending?.action === 'extensions' && (
                        <ExtensionsForm
                            php={pending.php}
                            onSuccess={() => setPending(null)}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function OverviewSkeleton() {
    return (
        <Panel title={t('PHP versions')}>
            <div className="space-y-3">
                {[0, 1, 2, 3].map((row) => (
                    <Skeleton key={row} className="h-10 w-full" />
                ))}
            </div>
        </Panel>
    );
}

/** What a change is doing, did, or failed to do. */
function jobText(job: Job): string {
    const version = job.php_version;

    if (job.running) {
        switch (job.operation) {
            case 'php_install':
                return t('Installing PHP :version…', { version });
            case 'php_remove':
                return t('Removing PHP :version…', { version });
            case 'php_update':
                return version
                    ? t('Updating PHP :version…', { version })
                    : t('Updating every PHP version…');
            case 'php_check':
                return t('Checking for PHP updates…');
            default:
                return t('Changing the extensions of PHP :version…', {
                    version,
                });
        }
    }

    if (job.exit_code === 0) {
        switch (job.operation) {
            case 'php_install':
                return t(
                    'PHP :version is installed. Websites can use it now.',
                    {
                        version,
                    },
                );
            case 'php_remove':
                return t('PHP :version has been removed.', { version });
            case 'php_update':
                return version
                    ? t('PHP :version is up to date.', { version })
                    : t('Every PHP version is up to date.');
            case 'php_check':
                return t(
                    'The check for PHP updates is done; what it found is shown below.',
                );
            default:
                return t('The extensions of PHP :version have been changed.', {
                    version,
                });
        }
    }

    const error = jobError(job);

    switch (job.operation) {
        case 'php_install':
            return t('PHP :version could not be installed: :error', {
                version,
                error,
            });
        case 'php_remove':
            return t('PHP :version could not be removed: :error', {
                version,
                error,
            });
        case 'php_update':
            return version
                ? t('PHP :version could not be updated: :error', {
                      version,
                      error,
                  })
                : t('Not every PHP version could be updated: :error', {
                      error,
                  });
        case 'php_check':
            return t('The check for PHP updates failed: :error', { error });
        default:
            return t(
                'The extensions of PHP :version could not be changed: :error',
                { version, error },
            );
    }
}

function InstalledPanel({
    overview,
    disabled,
    onAction,
}: {
    overview: Overview;
    disabled: boolean;
    onAction: (pending: Pending) => void;
}) {
    const updates = overview.php.filter((php) => php.update_packages > 0);

    return (
        <Panel
            title={t('PHP versions')}
            description={t(
                'Accounts choose one of these versions for each website.',
            )}
            action={
                <div className="flex shrink-0 flex-wrap justify-end gap-2">
                    <Form
                        {...checkPhp.form()}
                        options={{ preserveScroll: true, only: ['job'] }}
                    >
                        {({ processing }) => (
                            <Button
                                type="submit"
                                variant="outline"
                                size="sm"
                                disabled={processing || disabled}
                            >
                                {processing ? <Spinner /> : <RefreshCw />}
                                <span className="max-sm:sr-only">
                                    {t('Check for updates')}
                                </span>
                            </Button>
                        )}
                    </Form>
                    {updates.length > 1 && (
                        <Button
                            size="sm"
                            disabled={disabled}
                            onClick={() =>
                                onAction({
                                    action: 'update',
                                    versions: updates,
                                })
                            }
                        >
                            <CircleArrowUp />
                            <span className="max-sm:sr-only">
                                {t('Update all')}
                            </span>
                        </Button>
                    )}
                </div>
            }
            flush
        >
            <div className="overflow-x-auto">
                <table className={tableStyles.table}>
                    <thead className={tableStyles.head}>
                        <tr>
                            <th className={tableStyles.th}>{t('Version')}</th>
                            <th
                                className={`${tableStyles.th} hidden sm:table-cell`}
                            >
                                {t('Websites')}
                            </th>
                            <th className={tableStyles.th}>
                                <span className="sr-only">{t('Actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {overview.php
                            .filter((php) => php.installed)
                            .map((php) => (
                                <InstalledRow
                                    key={php.version}
                                    php={php}
                                    commandLine={
                                        php.version === overview.command_line
                                    }
                                    disabled={disabled}
                                    onAction={onAction}
                                />
                            ))}
                    </tbody>
                </table>
            </div>
        </Panel>
    );
}

/** What an update of a PHP version would bring. */
function updateText(php: PhpVersion): string {
    return php.update_release === php.release
        ? tc(
              ':count newer package of the same release|:count newer packages of the same release',
              php.update_packages,
          )
        : t('Update available: :release', { release: php.update_release });
}

function InstalledRow({
    php,
    commandLine,
    disabled,
    onAction,
}: {
    php: PhpVersion;
    commandLine: boolean;
    disabled: boolean;
    onAction: (pending: Pending) => void;
}) {
    const added = php.extensions.filter((extension) => extension.installed);
    const websites = tc(':count website|:count websites', php.websites);

    return (
        <tr className={tableStyles.row}>
            <td className={tableStyles.td}>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                    <span className="font-semibold">
                        {t('PHP :version', { version: php.version })}
                    </span>
                    <span className="font-mono text-xs text-muted-foreground">
                        {php.release}
                    </span>
                    {php.outdated && (
                        <StatusBadge
                            status="suspended"
                            label={t('No more security fixes')}
                        />
                    )}
                    {php.panel && (
                        <StatusBadge
                            status="neutral"
                            label={t('Runs the panel')}
                        />
                    )}
                    {php.default && (
                        <StatusBadge
                            status="neutral"
                            label={t('New websites')}
                        />
                    )}
                    {commandLine && (
                        <StatusBadge
                            status="neutral"
                            label={t('Command line')}
                        />
                    )}
                </div>
                {php.update_packages > 0 && (
                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5">
                        <Button
                            size="sm"
                            className="h-8 px-3 text-xs"
                            disabled={disabled}
                            onClick={() =>
                                onAction({ action: 'update', versions: [php] })
                            }
                        >
                            <CircleArrowUp />
                            {t('Update')}
                        </Button>
                        <span className="text-xs font-medium text-primary">
                            {updateText(php)}
                        </span>
                    </div>
                )}
                <p className="mt-1.5 text-xs text-muted-foreground sm:hidden">
                    {websites}
                </p>
                {added.length > 0 && (
                    <p className="mt-1.5 text-xs text-muted-foreground">
                        {t('Extra extensions: :names', {
                            names: (
                                <span className="font-mono">
                                    {added
                                        .map((extension) => extension.name)
                                        .join(', ')}
                                </span>
                            ),
                        })}
                    </p>
                )}
            </td>
            <td
                className={`${tableStyles.td} hidden whitespace-nowrap sm:table-cell`}
            >
                {websites}
            </td>
            <td className={tableStyles.td}>
                <div className="flex justify-end gap-2 max-sm:flex-col max-sm:items-end">
                    <Button
                        variant="outline"
                        size="sm"
                        disabled={disabled}
                        onClick={() => onAction({ action: 'extensions', php })}
                    >
                        <Puzzle />
                        <span className="max-sm:sr-only">
                            {t('Extensions')}
                        </span>
                    </Button>
                    {!php.panel && !php.default && (
                        <Button
                            variant="outline"
                            size="sm"
                            disabled={disabled || php.websites > 0}
                            title={
                                php.websites > 0
                                    ? t(
                                          'Websites still use this version. Choose another one for them first.',
                                      )
                                    : undefined
                            }
                            onClick={() => onAction({ action: 'remove', php })}
                        >
                            <Trash2 />
                            <span className="max-sm:sr-only">
                                {t('Remove')}
                            </span>
                        </Button>
                    )}
                </div>
            </td>
        </tr>
    );
}

function AvailablePanel({
    versions,
    disabled,
    onInstall,
}: {
    versions: PhpVersion[];
    disabled: boolean;
    onInstall: (php: PhpVersion) => void;
}) {
    if (versions.length === 0) {
        return null;
    }

    return (
        <Panel
            title={t('Add a PHP version')}
            description={t(
                'Versions the package repository offers for this server.',
            )}
        >
            <ul className="divide-y">
                {versions.map((php) => (
                    <li
                        key={php.version}
                        className="flex flex-wrap items-center gap-x-3 gap-y-2 py-3 text-sm first:pt-0 last:pb-0"
                    >
                        <span className="font-semibold">
                            {t('PHP :version', { version: php.version })}
                        </span>
                        <span className="font-mono text-xs text-muted-foreground">
                            {php.release}
                        </span>
                        {php.outdated && (
                            <StatusBadge
                                status="suspended"
                                label={t('No more security fixes')}
                            />
                        )}
                        <Button
                            variant="outline"
                            size="sm"
                            className="ml-auto"
                            disabled={disabled}
                            onClick={() => onInstall(php)}
                        >
                            <Download />
                            {t('Install')}
                        </Button>
                    </li>
                ))}
            </ul>
        </Panel>
    );
}

/** Something to know before confirming. */
function Warning({ children }: { children: ReactNode }) {
    return (
        <Alert>
            <TriangleAlert />
            <AlertDescription>{children}</AlertDescription>
        </Alert>
    );
}

function DialogButtons({
    label,
    processing,
    disabled = false,
    destructive = false,
}: {
    label: string;
    processing: boolean;
    disabled?: boolean;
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
                disabled={processing || disabled}
            >
                {processing && <Spinner />}
                {label}
            </Button>
        </DialogFooter>
    );
}

function InstallForm({
    php,
    onSuccess,
}: {
    php: PhpVersion;
    onSuccess: () => void;
}) {
    const version = php.version;

    return (
        <Form
            {...installPhp.form()}
            options={{ preserveScroll: true, only: ['job'] }}
            transform={() => ({ version })}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Install PHP :version?', { version })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'The server downloads PHP :release with the extensions every version has. This takes a minute or two, and websites keep running.',
                                { release: php.release },
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    {php.outdated && (
                        <Warning>
                            {t(
                                'The makers of PHP no longer fix security holes in PHP :version. Install it only for a website that cannot run on a newer version.',
                                { version },
                            )}
                        </Warning>
                    )}
                    <InputError message={errors.version} />
                    <DialogButtons
                        label={t('Install')}
                        processing={processing}
                    />
                </>
            )}
        </Form>
    );
}

function UpdateForm({
    versions,
    onSuccess,
}: {
    versions: PhpVersion[];
    onSuccess: () => void;
}) {
    const only = versions.length === 1 ? versions[0] : null;

    return (
        <Form
            {...updatePhp.form()}
            options={{ preserveScroll: true, only: ['job'] }}
            transform={() => ({ version: only?.version ?? null })}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {only
                                ? t('Update PHP :version?', {
                                      version: only.version,
                                  })
                                : tc(
                                      'Update :count PHP version?|Update :count PHP versions?',
                                      versions.length,
                                  )}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'This takes about half a minute for each version. Websites keep running, and move to the new PHP once the server has seen it start.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <ul className="divide-y rounded-xl border text-sm">
                        {versions.map((php) => (
                            <li
                                key={php.version}
                                className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-4 py-2.5"
                            >
                                <span className="font-semibold">
                                    {t('PHP :version', {
                                        version: php.version,
                                    })}
                                </span>
                                <span className="text-xs text-muted-foreground">
                                    {php.update_release === php.release ? (
                                        updateText(php)
                                    ) : (
                                        <span className="font-mono">
                                            {php.release} → {php.update_release}
                                        </span>
                                    )}
                                </span>
                            </li>
                        ))}
                    </ul>
                    <p className="text-xs text-muted-foreground">
                        {t(
                            'A page that is still loading when its website moves, such as a large upload, stops and has to be tried again. The package repository only keeps the newest release, so there is no way back to the old one.',
                        )}
                    </p>
                    {versions.some((php) => php.panel) && (
                        <Warning>
                            {t(
                                'The panel runs on this PHP too, and stops answering for a moment.',
                            )}
                        </Warning>
                    )}
                    <InputError message={errors.version} />
                    <DialogButtons
                        label={t('Update')}
                        processing={processing}
                    />
                </>
            )}
        </Form>
    );
}

function RemoveForm({
    php,
    onSuccess,
}: {
    php: PhpVersion;
    onSuccess: () => void;
}) {
    const version = php.version;

    return (
        <Form
            {...removePhp.form(version)}
            options={{ preserveScroll: true, only: ['job'] }}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Remove PHP :version?', { version })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Websites can no longer choose it. Its settings in :folder stay on the server, and you can install it again later.',
                                { folder: `/etc/php/${version}` },
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    {php.commands > 0 && (
                        <Warning>
                            {tc(
                                ':count cron job or deploy command of an account calls :program by name and will stop working.|:count cron jobs and deploy commands of accounts call :program by name and will stop working.',
                                php.commands,
                                { program: `php${version}` },
                            )}
                        </Warning>
                    )}
                    <InputError message={errors.version} />
                    <DialogButtons
                        label={t('Remove')}
                        processing={processing}
                        destructive
                    />
                </>
            )}
        </Form>
    );
}

function ExtensionsForm({
    php,
    onSuccess,
}: {
    php: PhpVersion;
    onSuccess: () => void;
}) {
    const version = php.version;
    const before = php.extensions
        .filter((extension) => extension.installed)
        .map((extension) => extension.name);
    const [chosen, setChosen] = useState<string[]>(before);
    const changed =
        chosen.length !== before.length ||
        chosen.some((name) => !before.includes(name));

    return (
        <Form
            {...updateExtensions.form(version)}
            options={{ preserveScroll: true, only: ['job'] }}
            transform={() => ({ extensions: chosen })}
            onSuccess={onSuccess}
            className="space-y-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Extensions of PHP :version', { version })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Every website on this version gets them. The usual ones, such as MySQL, GD, Imagick, Intl and Redis, are always there.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <ul className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
                        {php.extensions.map(({ name }) => (
                            <li key={name} className="flex items-start gap-3">
                                <Checkbox
                                    id={`extension-${name}`}
                                    checked={chosen.includes(name)}
                                    onCheckedChange={(checked) =>
                                        setChosen((names) =>
                                            checked === true
                                                ? [...names, name]
                                                : names.filter(
                                                      (other) => other !== name,
                                                  ),
                                        )
                                    }
                                    className="mt-0.5"
                                />
                                <div className="grid gap-0.5">
                                    <Label
                                        htmlFor={`extension-${name}`}
                                        className="font-mono"
                                    >
                                        {name}
                                    </Label>
                                    {extensionLabels[name] && (
                                        <p className="text-xs text-muted-foreground">
                                            {t(extensionLabels[name])}
                                        </p>
                                    )}
                                </div>
                            </li>
                        ))}
                    </ul>
                    <p className="text-xs text-muted-foreground">
                        {t(
                            'Clients only connect: a Memcached, MongoDB or RabbitMQ server is not installed. The server may also bring this PHP version up to its newest release, and then reloads the websites on it.',
                        )}
                    </p>
                    <InputError message={errors.version ?? errors.extensions} />
                    <DialogButtons
                        label={t('Save')}
                        processing={processing}
                        disabled={!changed}
                    />
                </>
            )}
        </Form>
    );
}

function IonCubePanel({
    ioncube,
    disabled,
}: {
    ioncube: IonCube;
    disabled: boolean;
}) {
    return (
        <Panel
            title={t('ionCube Loader')}
            description={t(
                'Needed by PHP applications encoded with ionCube, such as WHMCS. ionCube Loader is free but closed-source software from ionCube Ltd; when turned on, the server downloads it from ioncube.com and installs it for every PHP version ionCube supports.',
            )}
        >
            <Form
                {...updateIonCube.form()}
                options={{ preserveScroll: true, only: ['overview'] }}
                transform={() => ({ enabled: !ioncube.enabled })}
                className="flex flex-wrap items-center gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <StatusBadge
                            status={ioncube.enabled ? 'active' : 'neutral'}
                            label={
                                ioncube.enabled
                                    ? ioncube.loader
                                        ? t('Active (v:version)', {
                                              version: ioncube.loader,
                                          })
                                        : t('Active')
                                    : t('Off')
                            }
                        />
                        <Button
                            type="submit"
                            variant={ioncube.enabled ? 'outline' : 'default'}
                            disabled={processing || disabled}
                        >
                            {processing && <Spinner />}
                            {ioncube.enabled
                                ? t('Turn off ionCube')
                                : t('Turn on ionCube')}
                        </Button>
                        <p className="w-full text-xs text-muted-foreground">
                            {ioncube.enabled
                                ? [
                                      t('Used by PHP :versions.', {
                                          versions: ioncube.versions.join(', '),
                                      }),
                                      ioncube.missing.length > 0 &&
                                          t(
                                              'Not available for PHP :versions.',
                                              {
                                                  versions:
                                                      ioncube.missing.join(
                                                          ', ',
                                                      ),
                                              },
                                          ),
                                      t(
                                          'A PHP version you add gets it as well.',
                                      ),
                                  ]
                                      .filter(Boolean)
                                      .join(' ')
                                : t(
                                      'This downloads about 29 MB (21 MB on ARM64) and reloads every PHP pool, so it can take about a minute.',
                                  )}
                        </p>
                        <InputError message={errors.enabled} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function OtherSoftwarePanel({ software }: { software: Overview['software'] }) {
    return (
        <Panel
            title={t('Other software')}
            description={t(
                'Most of it is updated with the packages of the server itself; Composer, WP-CLI, phpMyAdmin and Roundcube are updated along with the panel.',
            )}
        >
            <dl className="grid gap-x-8 sm:grid-cols-2 lg:grid-cols-3">
                {software.map(({ name, version }) => (
                    <div
                        key={name}
                        className="flex items-baseline justify-between gap-4 border-b py-2.5 text-sm"
                    >
                        <dt className="font-medium">{name}</dt>
                        <dd className="font-mono text-xs text-muted-foreground">
                            {version}
                        </dd>
                    </div>
                ))}
            </dl>
        </Panel>
    );
}
