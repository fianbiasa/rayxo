import { Head, router, usePoll } from '@inertiajs/react';
import {
    Archive,
    Download,
    History,
    LoaderCircle,
    RotateCcw,
    Trash2,
} from 'lucide-react';
import { useState } from 'react';
import {
    BackupChoice,
    BackupRestoreDialog,
} from '@/components/backup-restore-dialog';
import type { InspectedBackup } from '@/components/backup-restore-dialog';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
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
import { Spinner } from '@/components/ui/spinner';
import { formatBytes, formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { destroy, restore, store } from '@/routes/backups';
import { download } from '@/routes/files';

type Backup = { name: string; size: number; modified: number };

type Props = {
    backups: Backup[];
    error: string | null;
    busy: boolean;
    counts: { databases: number; postgres_databases: number; domains: number };
    inspected?: InspectedBackup | null;
};

export default function Backups({
    backups,
    error,
    busy,
    counts,
    inspected,
}: Props) {
    const [items, setItems] = useState({
        files: true,
        databases: true,
        email: true,
    });
    const [creating, setCreating] = useState(false);
    const [createError, setCreateError] = useState<string | undefined>();
    const [restoring, setRestoring] = useState<string | null>(null);
    const [deleting, setDeleting] = useState<Backup | null>(null);

    usePoll(5000, { only: ['backups', 'busy'] }, { autoStart: busy });

    const create = () => {
        setCreating(true);
        setCreateError(undefined);
        router.post(store.url(), items, {
            preserveScroll: true,
            onError: (errors) => setCreateError(errors.items ?? errors.backup),
            onFinish: () => setCreating(false),
        });
    };

    const openRestore = (name: string) => {
        setRestoring(name);
        router.reload({ only: ['inspected'], data: { restore: name } });
    };

    return (
        <>
            <Head title={t('Backups')} />

            <PageHeader
                title={t('Backups')}
                description={t(
                    "Copies of your account's websites, databases and email, kept in the backups folder in your home.",
                )}
            />

            {busy && (
                <div className="flex items-center gap-3 rounded-2xl border border-primary/20 bg-primary/5 px-5 py-4 text-sm">
                    <LoaderCircle className="size-4 animate-spin text-primary" />
                    {t(
                        'A backup or restore is running. This page updates itself; the details are in the Tasks menu.',
                    )}
                </div>
            )}

            <Panel
                title={t('Create backup')}
                description={t(
                    "Every backup is a full copy and counts toward your account's disk quota. Delete old backups you no longer need so the disk does not fill up.",
                )}
            >
                <div className="grid gap-4">
                    <BackupChoice
                        id="backup-files"
                        checked={items.files}
                        onChange={(files) => setItems({ ...items, files })}
                        label={t('Website and home files')}
                        hint={tc(
                            'The domains folder (:count website) and the other files in home, without the backups, trash and tmp folders.|The domains folder (:count websites) and the other files in home, without the backups, trash and tmp folders.',
                            counts.domains,
                        )}
                    />
                    <BackupChoice
                        id="backup-databases"
                        checked={items.databases}
                        onChange={(databases) =>
                            setItems({ ...items, databases })
                        }
                        label={t('Databases')}
                        hint={[
                            tc(
                                ':count MariaDB database with its users.|:count MariaDB databases with their users.',
                                counts.databases,
                            ),
                            counts.postgres_databases > 0 &&
                                tc(
                                    ':count PostgreSQL database with its roles.|:count PostgreSQL databases with their roles.',
                                    counts.postgres_databases,
                                ),
                        ]
                            .filter(Boolean)
                            .join(' ')}
                    />
                    <BackupChoice
                        id="backup-email"
                        checked={items.email}
                        onChange={(email) => setItems({ ...items, email })}
                        label={t('Email')}
                        hint={t('Every email account with its contents.')}
                    />
                    <InputError message={createError} />
                    <div>
                        <Button onClick={create} disabled={creating || busy}>
                            {creating ? <Spinner /> : <Archive />}
                            {t('Create backup')}
                        </Button>
                    </div>
                </div>
            </Panel>

            <Panel
                flush
                title={t('Backup list')}
                description={t(
                    'Download a backup to keep it off the server. Backups uploaded to the backups folder through the File Manager or FTP can be restored too.',
                )}
            >
                {error && (
                    <p className="px-6 pb-4 text-sm text-destructive">
                        {error}
                    </p>
                )}
                {backups.length === 0 ? (
                    <div className="flex flex-col items-center gap-2 px-6 pt-4 pb-10 text-center text-sm text-muted-foreground">
                        <History className="size-8" />
                        {t('No backups yet.')}
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('File')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Size')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Created')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {backups.map((backup) => (
                                    <tr
                                        key={backup.name}
                                        className={tableStyles.row}
                                    >
                                        <td
                                            className={`${tableStyles.td} font-mono text-xs`}
                                        >
                                            {backup.name}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {formatBytes(backup.size)}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {formatDateTime(
                                                new Date(
                                                    backup.modified * 1000,
                                                ).toISOString(),
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex justify-end gap-1">
                                                <Button
                                                    variant="ghost"
                                                    size="sm"
                                                    asChild
                                                >
                                                    <a
                                                        href={
                                                            download({
                                                                query: {
                                                                    path: `backups/${backup.name}`,
                                                                },
                                                            }).url
                                                        }
                                                    >
                                                        <Download />{' '}
                                                        {t('Download')}
                                                    </a>
                                                </Button>
                                                <Button
                                                    variant="ghost"
                                                    size="sm"
                                                    disabled={busy}
                                                    onClick={() =>
                                                        openRestore(backup.name)
                                                    }
                                                >
                                                    <RotateCcw /> {t('Restore')}
                                                </Button>
                                                <Button
                                                    variant="ghost"
                                                    size="sm"
                                                    disabled={busy}
                                                    aria-label={t(
                                                        'Delete :name',
                                                        { name: backup.name },
                                                    )}
                                                    onClick={() =>
                                                        setDeleting(backup)
                                                    }
                                                >
                                                    <Trash2 />
                                                </Button>
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <BackupRestoreDialog
                name={restoring}
                inspected={
                    inspected && inspected.name === restoring ? inspected : null
                }
                action={restoring ? restore.url(restoring) : null}
                onClose={() => setRestoring(null)}
            />

            <Dialog
                open={deleting !== null}
                onOpenChange={(open) => !open && setDeleting(null)}
            >
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>{t('Delete backup?')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                ':name is deleted for good, not moved to the trash.',
                                { name: deleting?.name },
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
                                router.delete(destroy.url(deleting.name), {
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
