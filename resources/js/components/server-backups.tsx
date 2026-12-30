import { Form, router } from '@inertiajs/react';
import {
    Archive,
    Download,
    RotateCcw,
    Search,
    Trash2,
    UserPlus,
} from 'lucide-react';
import { useState } from 'react';
import { BackupRestoreDialog } from '@/components/backup-restore-dialog';
import type { InspectedBackup } from '@/components/backup-restore-dialog';
import { GeneratedPasswordInput } from '@/components/generated-password-input';
import InputError from '@/components/input-error';
import { Pagination } from '@/components/pagination';
import { Panel, tableStyles } from '@/components/panel';
import {
    FetchFromRemoteButton,
    RemoteCopyNote,
    hasRemoteCopy,
} from '@/components/remote-backups';
import type { RemoteCopy } from '@/components/remote-backups';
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
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { formatBytes, formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { backupRoutes } from '@/lib/scoped-routes';
import type { AccountScope } from '@/lib/scoped-routes';
import type { Paginated } from '@/types';

export type ServerBackup = RemoteCopy & {
    id: number;
    username: string;
    account_exists: boolean;
    name: string;
    status: 'queued' | 'running' | 'completed' | 'failed';
    files: boolean;
    email: boolean;
    databases: number;
    size: number | null;
    skipped: number;
    error: string | null;
    automatic: boolean;
    can_delete: boolean;
    created_at: string | null;
};

export type AccountRestore = {
    id: number;
    username: string;
    status: string;
    error: string | null;
    skipped: string[];
    created_at: string | null;
};

/** What a backup of a deleted account says about the account. */
type SavedAccount = {
    username: string;
    email: string | null;
    has_password: boolean;
    owner: string;
    package_id: number | null;
    packages: { id: number; name: string }[];
    domains: string[];
    /** Whether the backup holds the DNS records of the domains. */
    dns_records: boolean;
    /** Whether it holds the web settings, FTP accounts, SSH keys and redirects. */
    web_settings: boolean;
};

export type InspectedServerBackup = InspectedBackup & {
    account?: SavedAccount;
};

export type ServerBackupsProps = {
    scope: AccountScope;
    backups: Paginated<ServerBackup>;
    filters: { search: string };
    accounts: string[];
    manual_keep: number;
    restores: AccountRestore[];
    inspected?: InspectedServerBackup | null;
};

/** What a backup holds, in a few words. */
function contents(backup: ServerBackup): string {
    const parts = [
        backup.files && t('files'),
        backup.email && t('email'),
        backup.databases > 0 &&
            tc(':count database|:count databases', backup.databases),
    ].filter(Boolean);

    return parts.length > 0 ? parts.join(', ') : '–';
}

/** Back up one account now, outside the schedule. */
export function BackupNowPanel({
    scope,
    accounts,
    manualKeep,
}: {
    scope: AccountScope;
    accounts: string[];
    manualKeep: number;
}) {
    const routes = backupRoutes(scope);
    const [username, setUsername] = useState('');
    const [processing, setProcessing] = useState(false);
    const [error, setError] = useState<string | undefined>();

    const submit = () => {
        setProcessing(true);
        setError(undefined);
        router.post(
            routes.store.url(),
            { username },
            {
                preserveScroll: true,
                onSuccess: () => setUsername(''),
                onError: (errors) => setError(errors.username),
                onFinish: () => setProcessing(false),
            },
        );
    };

    return (
        <Panel
            title={t('Back up one account now')}
            description={tc(
                'A full backup (files, databases, email) outside the schedule, kept on the server disk. Each account keeps its newest :count manual backup; older ones are deleted automatically when a new backup is done.|A full backup (files, databases, email) outside the schedule, kept on the server disk. Each account keeps its newest :count manual backups; older ones are deleted automatically when a new backup is done.',
                manualKeep,
            )}
        >
            <div className="grid gap-2 sm:max-w-md">
                <Label htmlFor="backup-now-username">
                    {t('Account username')}
                </Label>
                <div className="flex gap-2">
                    <Input
                        id="backup-now-username"
                        list="backup-now-accounts"
                        value={username}
                        onChange={(event) => setUsername(event.target.value)}
                        placeholder={t('Type a username')}
                        autoComplete="off"
                        maxLength={32}
                    />
                    <datalist id="backup-now-accounts">
                        {accounts.map((account) => (
                            <option key={account} value={account} />
                        ))}
                    </datalist>
                    <Button
                        onClick={submit}
                        disabled={processing || username.trim() === ''}
                    >
                        {processing ? <Spinner /> : <Archive />}
                        {t('Back up')}
                    </Button>
                </div>
                <InputError message={error} />
            </div>
        </Panel>
    );
}

/** Accounts made again from a backup in the last week. */
export function AccountRestoresPanel({
    restores,
}: {
    restores: AccountRestore[];
}) {
    if (restores.length === 0) {
        return null;
    }

    return (
        <Panel
            flush
            title={t('Accounts recreated from backups')}
            description={t(
                'The last week. The account is created first, then its domains, databases, email and files come back.',
            )}
        >
            <div className="overflow-x-auto">
                <table className={tableStyles.table}>
                    <thead className={tableStyles.head}>
                        <tr>
                            <th className={tableStyles.th}>{t('Account')}</th>
                            <th className={tableStyles.th}>{t('Started')}</th>
                            <th className={tableStyles.th}>{t('Status')}</th>
                            <th className={tableStyles.th}>{t('Notes')}</th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {restores.map((restore) => (
                            <tr key={restore.id} className={tableStyles.row}>
                                <td className={`${tableStyles.td} font-medium`}>
                                    {restore.username}
                                </td>
                                <td
                                    className={`${tableStyles.td} whitespace-nowrap`}
                                >
                                    {restore.created_at
                                        ? formatDateTime(restore.created_at)
                                        : '–'}
                                </td>
                                <td className={tableStyles.td}>
                                    <StatusBadge status={restore.status} />
                                </td>
                                <td
                                    className={`${tableStyles.td} text-xs text-muted-foreground`}
                                >
                                    {restore.error && (
                                        <p className="text-destructive">
                                            {restore.error}
                                        </p>
                                    )}
                                    {restore.skipped.length > 0 && (
                                        <ul className="grid gap-0.5">
                                            {restore.skipped.map((item) => (
                                                <li key={item}>
                                                    {t(
                                                        'Not brought back: :item',
                                                        { item },
                                                    )}
                                                </li>
                                            ))}
                                        </ul>
                                    )}
                                    {!restore.error &&
                                        restore.skipped.length === 0 &&
                                        '–'}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        </Panel>
    );
}

/**
 * The backups the server keeps, with search, download, restore into the
 * account, making a deleted account again, and delete.
 */
export function ServerBackupsPanel({
    scope,
    backups,
    filters,
    inspected,
}: Pick<ServerBackupsProps, 'scope' | 'backups' | 'filters' | 'inspected'>) {
    const routes = backupRoutes(scope);
    const [restoring, setRestoring] = useState<ServerBackup | null>(null);
    const [deleting, setDeleting] = useState<ServerBackup | null>(null);

    const openRestore = (backup: ServerBackup) => {
        setRestoring(backup);
        router.reload({ only: ['inspected'], data: { restore: backup.id } });
    };

    const shown =
        inspected && inspected.name === restoring?.name ? inspected : null;

    return (
        <>
            <Panel
                flush
                title={t('Saved backups')}
                description={t(
                    "Download a backup to keep it off the server. Restore puts a backup's contents back into its account; for an account that was deleted, Restore creates the account again.",
                )}
                action={
                    <Form
                        {...routes.index.form()}
                        options={{ preserveState: true, replace: true }}
                        className="flex w-full max-w-sm items-center gap-2"
                    >
                        <div className="relative flex-1">
                            <Search className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-muted-foreground" />
                            <Input
                                type="search"
                                name="search"
                                defaultValue={filters.search}
                                placeholder={t('Search by username')}
                                aria-label={t('Search backups')}
                                maxLength={100}
                                className="h-10 pl-10"
                            />
                        </div>
                        <Button type="submit" variant="outline">
                            {t('Search')}
                        </Button>
                    </Form>
                }
            >
                {backups.data.length === 0 ? (
                    <div className="flex flex-col items-center gap-2 px-6 pt-4 pb-10 text-center text-sm text-muted-foreground">
                        <Archive className="size-8" />
                        {filters.search
                            ? t('No account backup matches ":search".', {
                                  search: filters.search,
                              })
                            : t('No backups yet.')}
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Account')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Created')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Contents')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Size')}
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
                                {backups.data.map((backup) => (
                                    <tr
                                        key={backup.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <div className="font-medium">
                                                {backup.username}
                                            </div>
                                            <div className="text-xs text-muted-foreground">
                                                {!backup.account_exists
                                                    ? t('Account was deleted')
                                                    : backup.automatic
                                                      ? t('Automatic')
                                                      : t('Manual')}
                                            </div>
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {backup.created_at
                                                ? formatDateTime(
                                                      backup.created_at,
                                                  )
                                                : '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {contents(backup)}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {backup.size !== null
                                                ? formatBytes(backup.size)
                                                : '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={backup.status}
                                            />
                                            {backup.error && (
                                                <p className="mt-1 max-w-xs text-xs text-destructive">
                                                    {backup.error}
                                                </p>
                                            )}
                                            {backup.skipped > 0 && (
                                                <p className="mt-1 max-w-xs text-xs text-muted-foreground">
                                                    {tc(
                                                        ':count file could not be read and was skipped.|:count files could not be read and were skipped.',
                                                        backup.skipped,
                                                    )}
                                                </p>
                                            )}
                                            <RemoteCopyNote copy={backup} />
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex justify-end gap-1">
                                                {backup.status ===
                                                    'completed' &&
                                                    !backup.on_server &&
                                                    backup.remote_status ===
                                                        'uploaded' && (
                                                        <FetchFromRemoteButton
                                                            url={
                                                                routes.fetch(
                                                                    backup.id,
                                                                ).url
                                                            }
                                                        />
                                                    )}
                                                {backup.status ===
                                                    'completed' &&
                                                    backup.on_server && (
                                                        <>
                                                            <Button
                                                                variant="ghost"
                                                                size="sm"
                                                                asChild
                                                            >
                                                                <a
                                                                    href={
                                                                        routes.download(
                                                                            backup.id,
                                                                        ).url
                                                                    }
                                                                >
                                                                    <Download />{' '}
                                                                    {t(
                                                                        'Download',
                                                                    )}
                                                                </a>
                                                            </Button>
                                                            <Button
                                                                variant="ghost"
                                                                size="sm"
                                                                onClick={() =>
                                                                    openRestore(
                                                                        backup,
                                                                    )
                                                                }
                                                            >
                                                                {backup.account_exists ? (
                                                                    <RotateCcw />
                                                                ) : (
                                                                    <UserPlus />
                                                                )}{' '}
                                                                {t('Restore')}
                                                            </Button>
                                                        </>
                                                    )}
                                                {backup.can_delete &&
                                                    backup.status !==
                                                        'running' && (
                                                        <Button
                                                            variant="ghost"
                                                            size="sm"
                                                            aria-label={t(
                                                                'Delete :name',
                                                                {
                                                                    name: backup.name,
                                                                },
                                                            )}
                                                            onClick={() =>
                                                                setDeleting(
                                                                    backup,
                                                                )
                                                            }
                                                        >
                                                            <Trash2 />
                                                        </Button>
                                                    )}
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
                <div className="px-6 py-4">
                    <Pagination page={backups} />
                </div>
            </Panel>

            {restoring?.account_exists !== false ? (
                <BackupRestoreDialog
                    name={restoring?.name ?? null}
                    inspected={shown}
                    action={restoring ? routes.restore.url(restoring.id) : null}
                    onClose={() => setRestoring(null)}
                >
                    <p className="rounded-xl border bg-muted/40 px-4 py-3 text-sm">
                        {t(
                            'Restored into the account :username. The restore runs in the backup worker; if a backup is running, the restore waits its turn.',
                            {
                                username: (
                                    <strong>{restoring?.username}</strong>
                                ),
                            },
                        )}
                    </p>
                </BackupRestoreDialog>
            ) : (
                <RestoreAccountDialog
                    backup={restoring}
                    inspected={shown}
                    action={routes.restoreAccount.url(restoring.id)}
                    onClose={() => setRestoring(null)}
                />
            )}

            <Dialog
                open={deleting !== null}
                onOpenChange={(open) => !open && setDeleting(null)}
            >
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>{t('Delete backup?')}</DialogTitle>
                        <DialogDescription>
                            {t(':name is deleted for good.', {
                                name: deleting?.name,
                            })}{' '}
                            {deleting !== null &&
                                hasRemoteCopy(deleting) &&
                                t(
                                    'Its copy on the remote destination is deleted too, as long as that destination is turned on.',
                                )}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button variant="outline">{t('Cancel')}</Button>
                        </DialogClose>
                        <Button
                            variant="destructive"
                            onClick={() =>
                                deleting &&
                                router.delete(routes.destroy.url(deleting.id), {
                                    preserveScroll: true,
                                    onFinish: () => setDeleting(null),
                                })
                            }
                        >
                            {t('Delete')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}

/** Make the deleted account of a backup again. */
function RestoreAccountDialog({
    backup,
    inspected,
    action,
    onClose,
}: {
    backup: ServerBackup;
    inspected: InspectedServerBackup | null;
    action: string;
    onClose: () => void;
}) {
    const account = inspected?.account ?? null;
    const [form, setForm] = useState<{
        for: string | null;
        email: string;
        password: string;
        package: string;
    }>({ for: null, email: '', password: '', package: 'none' });
    const [processing, setProcessing] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});

    // A newly read backup starts with what it says about the account.
    if (account && inspected && form.for !== inspected.name) {
        setForm({
            for: inspected.name,
            email: account.email ?? '',
            password: '',
            package:
                account.package_id !== null
                    ? String(account.package_id)
                    : 'none',
        });
    }

    const submit = () => {
        setProcessing(true);
        setErrors({});
        router.post(
            action,
            {
                email: form.email || null,
                password: form.password || null,
                package_id:
                    form.package === 'none' ? null : Number(form.package),
            },
            {
                preserveScroll: true,
                onSuccess: () => onClose(),
                onError: (failed) => setErrors(failed),
                onFinish: () => setProcessing(false),
            },
        );
    };

    const comesBack = {
        owner: <strong>{account?.owner}</strong>,
        domains: account?.domains.length ?? 0,
        databases:
            inspected && 'databases' in inspected
                ? inspected.databases.length +
                  inspected.postgres_databases.length
                : 0,
        mailboxes:
            inspected && 'mailboxes' in inspected
                ? inspected.mailboxes.length
                : 0,
    };

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="rounded-2xl sm:max-w-lg">
                <DialogHeader>
                    <DialogTitle>
                        {t('Recreate account :username', {
                            username: backup.username,
                        })}
                    </DialogTitle>
                    <DialogDescription className="font-mono text-xs">
                        {backup.name}
                    </DialogDescription>
                </DialogHeader>

                {inspected === null ? (
                    <div className="grid gap-3">
                        <Skeleton className="h-5 w-2/3" />
                        <Skeleton className="h-5 w-1/2" />
                        <Skeleton className="h-5 w-3/5" />
                    </div>
                ) : !account ? (
                    <p className="text-sm text-destructive">
                        {inspected.error}
                    </p>
                ) : (
                    <div className="grid gap-4">
                        <p className="rounded-xl border bg-muted/40 px-4 py-3 text-sm">
                            {account.web_settings
                                ? t(
                                      'This account was deleted. It is created again with the same username under :owner, then its domains (:domains) with their DNS records, Nginx rules, redirects and web settings, databases (:databases), email accounts (:mailboxes), forwarders, cron jobs, FTP accounts, SSH keys, files and email contents come back, and so do its Redis cache, its Node.js and Python apps and its Git repositories. DNS records that pointed at the server of the backup point at this one. The SFTP password and certificates of its own have to be set up again.',
                                      comesBack,
                                  )
                                : account.dns_records
                                  ? t(
                                        'This account was deleted. It is created again with the same username under :owner, then its domains (:domains) with their DNS records and Nginx rules, databases (:databases), email accounts (:mailboxes), forwarders, cron jobs, files and email contents come back, and so do its Node.js and Python apps and Git repositories. DNS records that pointed at the server of the backup point at this one. FTP accounts, SSH keys, redirects and web settings such as protected folders have to be set up again.',
                                        comesBack,
                                    )
                                  : t(
                                        'This account was deleted. It is created again with the same username under :owner, then its domains (:domains), databases (:databases), email accounts (:mailboxes), forwarders, cron jobs, files and email contents come back, and so do its Node.js and Python apps and Git repositories. FTP accounts, SSH keys, redirects, custom DNS records and web settings such as protected folders have to be set up again.',
                                        comesBack,
                                    )}
                        </p>

                        <div className="grid gap-2">
                            <Label htmlFor="restore-account-email">
                                {t('Email')}
                            </Label>
                            <Input
                                id="restore-account-email"
                                type="email"
                                value={form.email}
                                onChange={(event) =>
                                    setForm({
                                        ...form,
                                        email: event.target.value,
                                    })
                                }
                                aria-invalid={!!errors.email || undefined}
                            />
                            <InputError message={errors.email} />
                        </div>

                        <div className="grid gap-2">
                            <Label htmlFor="restore-account-password">
                                {t('Panel password')}
                            </Label>
                            <GeneratedPasswordInput
                                id="restore-account-password"
                                value={form.password}
                                onChange={(password) =>
                                    setForm({ ...form, password })
                                }
                                required={!account.has_password}
                                placeholder={
                                    account.has_password
                                        ? t(
                                              'Leave empty to keep the old password',
                                          )
                                        : t('New panel password')
                                }
                                invalid={!!errors.password}
                            />
                            <InputError message={errors.password} />
                        </div>

                        <div className="grid gap-2">
                            <Label htmlFor="restore-account-package">
                                {t('Package')}
                            </Label>
                            <Select
                                value={form.package}
                                onValueChange={(value) =>
                                    setForm({ ...form, package: value })
                                }
                            >
                                <SelectTrigger id="restore-account-package">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent className="rounded-xl">
                                    <SelectItem value="none">
                                        {t('No package')}
                                    </SelectItem>
                                    {account.packages.map((item) => (
                                        <SelectItem
                                            key={item.id}
                                            value={String(item.id)}
                                        >
                                            {item.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            <p className="text-xs text-muted-foreground">
                                {backup.size !== null
                                    ? t(
                                          'Make sure the package is big enough for the backup (:size compressed): what goes over its limits does not come back, except databases, which always do.',
                                          { size: formatBytes(backup.size) },
                                      )
                                    : t(
                                          'Make sure the package is big enough for the backup: what goes over its limits does not come back, except databases, which always do.',
                                      )}
                            </p>
                            <InputError
                                message={errors.package_id ?? errors.domain}
                            />
                        </div>

                        <InputError message={errors.backup ?? errors.account} />
                    </div>
                )}

                <DialogFooter className="gap-2">
                    <DialogClose asChild>
                        <Button variant="outline">{t('Cancel')}</Button>
                    </DialogClose>
                    <Button onClick={submit} disabled={!account || processing}>
                        {processing ? <Spinner /> : <UserPlus />}
                        {t('Recreate account')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
