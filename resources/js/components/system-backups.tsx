import { router } from '@inertiajs/react';
import {
    CloudDownload,
    DatabaseBackup,
    Download,
    FolderSearch,
    RotateCcw,
    Server,
    Trash2,
} from 'lucide-react';
import { useState } from 'react';
import { BackupChoice } from '@/components/backup-restore-dialog';
import InputError from '@/components/input-error';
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
import { Spinner } from '@/components/ui/spinner';
import { formatBytes, formatDateTime } from '@/lib/format';
import { t } from '@/lib/i18n';
import { restoreAll, scan } from '@/routes/admin/backups';
import { fetchNewest } from '@/routes/admin/backups/remote';
import {
    destroy,
    download,
    fetch as fetchFromRemote,
    settings as updateSettings,
    store,
} from '@/routes/admin/backups/system';

export type SystemBackup = RemoteCopy & {
    id: number;
    name: string;
    status: 'queued' | 'running' | 'completed' | 'failed';
    size: number | null;
    error: string | null;
    created_at: string | null;
};

export type SystemBackups = {
    settings: { enabled: boolean; keep: number };
    keep_max: number;
    backups: SystemBackup[];
};

/** The daily backups of the panel itself. */
export function SystemBackupPanel({ system }: { system: SystemBackups }) {
    const [form, setForm] = useState(system.settings);
    const [saving, setSaving] = useState(false);
    const [starting, setStarting] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [deleting, setDeleting] = useState<SystemBackup | null>(null);
    const dirty = JSON.stringify(form) !== JSON.stringify(system.settings);
    const busy = system.backups.some(
        (backup) => backup.status === 'queued' || backup.status === 'running',
    );

    const save = () => {
        setSaving(true);
        setErrors({});
        router.put(updateSettings.url(), form, {
            preserveScroll: true,
            onError: (failed) => setErrors(failed),
            onFinish: () => setSaving(false),
        });
    };

    const start = () => {
        setStarting(true);
        router.post(
            store.url(),
            {},
            {
                preserveScroll: true,
                onError: (failed) => setErrors(failed),
                onFinish: () => setStarting(false),
            },
        );
    };

    return (
        <>
            <Panel
                title={t('Panel system backup')}
                description={t(
                    "The panel's database (accounts, packages, domains, DNS, email, settings), the /etc/rayxo configuration with the key that opens the panel's encrypted data, the SSL certificates, the DKIM keys, and uploaded files (ticket attachments, logo). It is small. With this backup the panel can be restored on a new server. Its contents are secret: on the server only root can read it, so keep the download somewhere safe.",
                )}
            >
                <div className="grid gap-5">
                    <BackupChoice
                        id="system-enabled"
                        checked={form.enabled}
                        onChange={(enabled) => setForm({ ...form, enabled })}
                        label={t('Daily system backup')}
                        hint={t(
                            'On by default. Made once a day by the backup worker, separately from account backups.',
                        )}
                    />
                    <div className="grid gap-2 sm:max-w-xs">
                        <Label htmlFor="system-keep">
                            {t('Number of system backups to keep')}
                        </Label>
                        <Input
                            id="system-keep"
                            type="number"
                            min={1}
                            max={system.keep_max}
                            value={form.keep}
                            onChange={(event) =>
                                setForm({
                                    ...form,
                                    keep: Math.max(
                                        1,
                                        Math.min(
                                            system.keep_max,
                                            Number(event.target.value) || 1,
                                        ),
                                    ),
                                })
                            }
                        />
                        <InputError message={errors.keep} />
                    </div>
                    <InputError message={errors.system} />
                    <div className="flex flex-wrap gap-3">
                        <Button onClick={save} disabled={saving || !dirty}>
                            {saving && <Spinner />}
                            {t('Save')}
                        </Button>
                        <Button
                            variant="outline"
                            onClick={start}
                            disabled={starting || busy}
                        >
                            {starting ? <Spinner /> : <DatabaseBackup />}
                            {t('Back up the system now')}
                        </Button>
                    </div>
                </div>
            </Panel>

            {system.backups.length > 0 && (
                <Panel flush title={t('Saved system backups')}>
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('File')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Created')}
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
                                {system.backups.map((backup) => (
                                    <tr
                                        key={backup.id}
                                        className={tableStyles.row}
                                    >
                                        <td
                                            className={`${tableStyles.td} font-mono text-xs`}
                                        >
                                            {backup.name}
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
                                                                fetchFromRemote(
                                                                    backup.id,
                                                                ).url
                                                            }
                                                        />
                                                    )}
                                                {backup.status ===
                                                    'completed' &&
                                                    backup.on_server && (
                                                        <Button
                                                            variant="ghost"
                                                            size="sm"
                                                            asChild
                                                        >
                                                            <a
                                                                href={
                                                                    download(
                                                                        backup.id,
                                                                    ).url
                                                                }
                                                            >
                                                                <Download />{' '}
                                                                {t('Download')}
                                                            </a>
                                                        </Button>
                                                    )}
                                                {backup.status !==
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
                                                            setDeleting(backup)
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
                </Panel>
            )}

            <Dialog
                open={deleting !== null}
                onOpenChange={(open) => !open && setDeleting(null)}
            >
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>{t('Delete system backup?')}</DialogTitle>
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
                                router.delete(destroy.url(deleting.id), {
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

/** One command, in a box it can be copied from. */
function Command({ children }: { children: string }) {
    return (
        <pre className="overflow-x-auto rounded-lg bg-muted px-3 py-2 font-mono text-xs">
            {children}
        </pre>
    );
}

/** The installer's command that brings the panel back from a system backup. */
const restoreSystemCommand =
    'bash setup.sh --restore-system /root/rayxo-system-NAME.tar.gz';

/** The commands that give copied account backups the owner the panel reads. */
const backupOwnerCommands =
    'chown root:rayxo /var/lib/rayxo/backups/*.tar.gz\nchmod 640 /var/lib/rayxo/backups/*.tar.gz';

/**
 * How the panel comes back on a new server, and restoring every account
 * from its newest backup that can be read once it did.
 */
export function ServerRestorePanel({
    remoteEnabled,
}: {
    remoteEnabled: boolean;
}) {
    const [confirming, setConfirming] = useState(false);
    const [processing, setProcessing] = useState(false);
    const [scanning, setScanning] = useState(false);
    const [fetching, setFetching] = useState(false);

    const restore = () => {
        setProcessing(true);
        router.post(
            restoreAll.url(),
            {},
            {
                preserveScroll: true,
                onFinish: () => {
                    setProcessing(false);
                    setConfirming(false);
                },
            },
        );
    };

    return (
        <Panel
            title={t('Move to a new server')}
            description={t(
                'If this server breaks or is replaced, the panel and everything in it can be restored on a new server from the system backup and the account backups. Keep both off this server: download them regularly, or copy them automatically to a remote destination.',
            )}
        >
            <ol className="grid list-decimal gap-4 pl-5 text-sm">
                <li className="grid gap-2">
                    {t(
                        'On the new server (a clean Ubuntu 24.04), copy the newest system backup to /root, then install RAYXO with it. The panel comes back with its admin and reseller accounts, packages and settings; hosting accounts, domains, databases and email are created again (still empty).',
                    )}
                    <Command>{restoreSystemCommand}</Command>
                    <p className="text-muted-foreground">
                        {t(
                            "Is the system backup on the remote destination? Install RAYXO as usual on the new server, set up the same remote destination, click Browse the remote, choose the old server's folder, then Fetch its system backup. The file goes to /var/lib/rayxo/backups/system; run the command above with that path.",
                        )}
                    </p>
                </li>
                {remoteEnabled && (
                    <li className="grid gap-2">
                        {t(
                            "Fetch the newest backup of every account from the remote destination (the destination's settings come back with the system backup):",
                        )}
                        <div>
                            <Button
                                variant="outline"
                                disabled={fetching}
                                onClick={() => {
                                    setFetching(true);
                                    router.post(
                                        fetchNewest.url(),
                                        {},
                                        {
                                            preserveScroll: true,
                                            onFinish: () => setFetching(false),
                                        },
                                    );
                                }}
                            >
                                {fetching ? <Spinner /> : <CloudDownload />}
                                {t('Fetch the newest backups from the remote')}
                            </Button>
                        </div>
                    </li>
                )}
                <li className="grid gap-2">
                    {remoteEnabled
                        ? t(
                              "Account backups that are not on the remote: copy them to the new server's backup folder, then make them owned by root and the rayxo group:",
                          )
                        : t(
                              "Copy the account backups to the new server's backup folder, then make them owned by root and the rayxo group:",
                          )}
                    <Command>{backupOwnerCommands}</Command>
                    {t('then register those files with the panel:')}
                    <div>
                        <Button
                            variant="outline"
                            disabled={scanning}
                            onClick={() => {
                                setScanning(true);
                                router.post(
                                    scan.url(),
                                    {},
                                    {
                                        preserveScroll: true,
                                        onFinish: () => setScanning(false),
                                    },
                                );
                            }}
                        >
                            {scanning ? <Spinner /> : <FolderSearch />}
                            {t('Scan the backup folder')}
                        </Button>
                    </div>
                </li>
                <li className="grid gap-2">
                    {t(
                        'Sign in to the panel on the new server with the old admin login, open the Backups menu, then restore every account: each active account gets its files, email and database contents from its newest backup that can be read.',
                    )}
                    <div>
                        <Button
                            variant="outline"
                            onClick={() => setConfirming(true)}
                        >
                            <RotateCcw /> {t('Restore all accounts')}
                        </Button>
                    </div>
                </li>
            </ol>

            <Dialog open={confirming} onOpenChange={setConfirming}>
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>{t('Restore all accounts?')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                "Every active account with a backup on this server is restored from its newest one that can be read: files and email in the backup replace the current versions, and database contents are replaced with the backup's. Use this after moving to a new server, not on a server that is in use.",
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button variant="outline">{t('Cancel')}</Button>
                        </DialogClose>
                        <Button onClick={restore} disabled={processing}>
                            {processing ? <Spinner /> : <Server />}
                            {t('Restore all')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </Panel>
    );
}
