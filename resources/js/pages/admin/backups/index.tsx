import { Head, router, usePoll } from '@inertiajs/react';
import {
    CalendarClock,
    HardDrive,
    History,
    LoaderCircle,
    Play,
    TriangleAlert,
} from 'lucide-react';
import { useState } from 'react';
import { BackupChoice } from '@/components/backup-restore-dialog';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import {
    AccountRestoresPanel,
    BackupNowPanel,
    ServerBackupsPanel,
} from '@/components/server-backups';
import { RemoteBackupPanel } from '@/components/remote-backups';
import type {
    RemoteListing,
    RemoteSettings,
} from '@/components/remote-backups';
import type { ServerBackupsProps } from '@/components/server-backups';
import {
    ServerRestorePanel,
    SystemBackupPanel,
} from '@/components/system-backups';
import type { SystemBackups } from '@/components/system-backups';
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
import { formatBytes, formatDateTime } from '@/lib/format';
import { t, tc, tk } from '@/lib/i18n';
import type { TranslationKey } from '@/lib/i18n';
import { cn } from '@/lib/utils';
import { run, schedule as updateSchedule } from '@/routes/admin/backups';

type Frequency = 'daily' | 'weekly' | 'monthly';

type Schedule = {
    enabled: boolean;
    frequency: Frequency;
    hour: number;
    weekday: number;
    day: number;
    keep: number;
    files: boolean;
    email: boolean;
    databases: boolean;
};

type Run = {
    id: number;
    trigger: 'schedule' | 'manual';
    status: 'running' | 'completed' | 'skipped';
    accounts: number;
    succeeded: number;
    failed: number;
    message: string | null;
    started_at: string | null;
    finished_at: string | null;
};

type Props = ServerBackupsProps & {
    schedule: Schedule;
    timezone: string;
    next_run: string | null;
    space: { total: number; free: number; reserve: number } | null;
    estimate: { accounts: number; per_run: number; stored: number };
    runs: Run[];
    running: boolean;
    system: SystemBackups;
    remote: RemoteSettings;
    remote_servers?: string[];
    remote_listing?: RemoteListing | null;
};

const frequencies: { value: Frequency; label: TranslationKey }[] = [
    { value: 'daily', label: tk('Every day') },
    { value: 'weekly', label: tk('Every week') },
    { value: 'monthly', label: tk('Every month') },
];

const weekdays = [
    tk('Sunday'),
    tk('Monday'),
    tk('Tuesday'),
    tk('Wednesday'),
    tk('Thursday'),
    tk('Friday'),
    tk('Saturday'),
];

const hours = Array.from({ length: 24 }, (_, hour) => hour);

const days = Array.from({ length: 28 }, (_, day) => day + 1);

function hourLabel(hour: number): string {
    return `${String(hour).padStart(2, '0')}:00`;
}

export default function ServerBackups({
    schedule,
    timezone,
    next_run,
    space,
    estimate,
    runs,
    running,
    scope,
    backups,
    filters,
    accounts,
    manual_keep,
    restores,
    inspected,
    system,
    remote,
    remote_servers,
    remote_listing,
}: Props) {
    const [form, setForm] = useState<Schedule>(schedule);
    const [saving, setSaving] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [confirmRun, setConfirmRun] = useState(false);
    const [starting, setStarting] = useState(false);
    const busy =
        running ||
        system.backups.some(
            (backup) =>
                backup.status === 'queued' || backup.status === 'running',
        ) ||
        backups.data.some(
            (backup) =>
                backup.status === 'queued' ||
                backup.status === 'running' ||
                backup.remote_status === 'uploading' ||
                backup.remote_status === 'fetching',
        ) ||
        system.backups.some(
            (backup) =>
                backup.remote_status === 'uploading' ||
                backup.remote_status === 'fetching',
        );

    usePoll(
        5000,
        {
            only: [
                'runs',
                'running',
                'backups',
                'estimate',
                'space',
                'restores',
                'system',
            ],
        },
        { autoStart: busy },
    );

    const dirty = JSON.stringify(form) !== JSON.stringify(schedule);

    const save = () => {
        setSaving(true);
        setErrors({});
        router.put(updateSchedule.url(), form, {
            preserveScroll: true,
            onError: (failed) => setErrors(failed),
            onFinish: () => setSaving(false),
        });
    };

    const startRun = () => {
        setStarting(true);
        router.post(
            run.url(),
            {},
            {
                preserveScroll: true,
                onFinish: () => {
                    setStarting(false);
                    setConfirmRun(false);
                },
            },
        );
    };

    // Each backup is a full copy; old ones go only after a new one is done,
    // so at the peak the disk holds one more than is kept.
    const kept = estimate.per_run * form.keep;
    const peak = estimate.per_run * (form.keep + 1);
    const room = space ? space.free + estimate.stored - space.reserve : null;
    const tight = room !== null && peak > room;

    return (
        <>
            <Head title={t('Backups')} />

            <PageHeader
                title={t('Backups')}
                description={t(
                    "Automatic backups of every hosting account, kept on this server's disk.",
                )}
            />

            {running && (
                <div className="flex items-center gap-3 rounded-2xl border border-primary/20 bg-primary/5 px-5 py-4 text-sm">
                    <LoaderCircle className="size-4 animate-spin text-primary" />
                    {t(
                        'A backup of every account is running, one account at a time. This page updates itself.',
                    )}
                </div>
            )}

            <Panel
                title={t('Automatic backups')}
                description={t(
                    "When this is on, the panel backs up every hosting account on a schedule: website and home files, databases and email. Backups are kept on the server disk (/var/lib/rayxo/backups), outside the account's home, so they do not use the account's quota and the account owner cannot change them. Accounts are backed up one at a time by a separate worker, so the panel stays usable while a backup runs.",
                )}
            >
                <div className="grid gap-6">
                    <BackupChoice
                        id="backup-enabled"
                        checked={form.enabled}
                        onChange={(enabled) => setForm({ ...form, enabled })}
                        label={t('Turn on automatic backups')}
                        hint={t(
                            'Off by default. Turning it off does not delete existing backups.',
                        )}
                    />

                    <div
                        className={cn(
                            'grid gap-6',
                            !form.enabled && 'pointer-events-none opacity-60',
                        )}
                        aria-disabled={!form.enabled}
                    >
                        <div className="grid gap-4 sm:grid-cols-3">
                            <div className="grid gap-2">
                                <Label htmlFor="backup-frequency">
                                    {t('How often')}
                                </Label>
                                <Select
                                    value={form.frequency}
                                    onValueChange={(frequency) =>
                                        setForm({
                                            ...form,
                                            frequency: frequency as Frequency,
                                        })
                                    }
                                >
                                    <SelectTrigger id="backup-frequency">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className="rounded-xl">
                                        {frequencies.map((option) => (
                                            <SelectItem
                                                key={option.value}
                                                value={option.value}
                                            >
                                                {t(option.label)}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>

                            {form.frequency === 'weekly' && (
                                <div className="grid gap-2">
                                    <Label htmlFor="backup-weekday">
                                        {t('Day of the week')}
                                    </Label>
                                    <Select
                                        value={String(form.weekday)}
                                        onValueChange={(weekday) =>
                                            setForm({
                                                ...form,
                                                weekday: Number(weekday),
                                            })
                                        }
                                    >
                                        <SelectTrigger id="backup-weekday">
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            {weekdays.map((name, day) => (
                                                <SelectItem
                                                    key={name}
                                                    value={String(day)}
                                                >
                                                    {t(name)}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                            )}

                            {form.frequency === 'monthly' && (
                                <div className="grid gap-2">
                                    <Label htmlFor="backup-day">
                                        {t('Date')}
                                    </Label>
                                    <Select
                                        value={String(form.day)}
                                        onValueChange={(day) =>
                                            setForm({
                                                ...form,
                                                day: Number(day),
                                            })
                                        }
                                    >
                                        <SelectTrigger id="backup-day">
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="max-h-72 rounded-xl">
                                            {days.map((day) => (
                                                <SelectItem
                                                    key={day}
                                                    value={String(day)}
                                                >
                                                    {day}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                            )}

                            <div className="grid gap-2">
                                <Label htmlFor="backup-hour">{t('Hour')}</Label>
                                <Select
                                    value={String(form.hour)}
                                    onValueChange={(hour) =>
                                        setForm({ ...form, hour: Number(hour) })
                                    }
                                >
                                    <SelectTrigger id="backup-hour">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className="max-h-72 rounded-xl">
                                        {hours.map((hour) => (
                                            <SelectItem
                                                key={hour}
                                                value={String(hour)}
                                            >
                                                {hourLabel(hour)}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>
                        </div>
                        <p className="-mt-3 text-xs text-muted-foreground">
                            {t(
                                "The hour follows the server's timezone (:timezone). Pick a quiet hour, such as early morning: a backup reads the account's whole disk and uses CPU to compress it.",
                                { timezone },
                            )}
                        </p>

                        <div className="grid gap-2 sm:max-w-xs">
                            <Label htmlFor="backup-keep">
                                {t('Number of backups to keep per account')}
                            </Label>
                            <Input
                                id="backup-keep"
                                type="number"
                                min={1}
                                max={30}
                                value={form.keep}
                                onChange={(event) =>
                                    setForm({
                                        ...form,
                                        keep: Math.max(
                                            1,
                                            Math.min(
                                                30,
                                                Number(event.target.value) || 1,
                                            ),
                                        ),
                                    })
                                }
                            />
                            <p className="text-xs text-muted-foreground">
                                {t(
                                    'Rotation: once a new backup is done, the oldest backups beyond this number are deleted automatically. For example, 3 with a daily schedule keeps the backups of the last 3 days.',
                                )}
                            </p>
                            <InputError message={errors.keep} />
                        </div>

                        <div className="grid gap-4">
                            <p className="text-sm font-medium">
                                {t('Backup contents')}
                            </p>
                            <BackupChoice
                                id="backup-files"
                                checked={form.files}
                                onChange={(files) =>
                                    setForm({ ...form, files })
                                }
                                label={t('Website and home files')}
                                hint={t(
                                    'The domains folder and the other files in home, without the backups, trash and tmp folders.',
                                )}
                            />
                            <BackupChoice
                                id="backup-databases"
                                checked={form.databases}
                                onChange={(databases) =>
                                    setForm({ ...form, databases })
                                }
                                label={t('Databases')}
                                hint={t(
                                    'Every MariaDB database of the account, with its users and their passwords.',
                                )}
                            />
                            <BackupChoice
                                id="backup-email"
                                checked={form.email}
                                onChange={(email) =>
                                    setForm({ ...form, email })
                                }
                                label={t('Email')}
                                hint={t(
                                    'The contents of every email account, with the accounts and their passwords.',
                                )}
                            />
                            <InputError message={errors.items} />
                        </div>
                    </div>

                    <div
                        className={cn(
                            'grid gap-2 rounded-xl border px-4 py-3 text-sm',
                            tight
                                ? 'border-destructive/30 bg-destructive/5'
                                : 'border-warning/30 bg-warning/5',
                        )}
                    >
                        <p className="flex items-center gap-2 font-semibold">
                            <HardDrive className="size-4" />
                            {t('Impact on the server disk')}
                        </p>
                        <p className="text-muted-foreground">
                            {t(
                                'Every backup is a full copy, so the server disk grows by about the size of all accounts × the number of backups kept.',
                            )}{' '}
                            {tc(
                                'One run for :count account takes about :size; with :backups kept, about :kept, plus one more run while the new backup is made before the old one is deleted (:peak at its peak).|One run for :count accounts takes about :size; with :backups kept, about :kept, plus one more run while the new backups are made before the old ones are deleted (:peak at its peak).',
                                estimate.accounts,
                                {
                                    size: (
                                        <strong className="text-foreground">
                                            {formatBytes(estimate.per_run)}
                                        </strong>
                                    ),
                                    backups: tc(
                                        ':count backup|:count backups',
                                        form.keep,
                                    ),
                                    kept: (
                                        <strong className="text-foreground">
                                            {formatBytes(kept)}
                                        </strong>
                                    ),
                                    peak: formatBytes(peak),
                                },
                            )}{' '}
                            {t(
                                "The estimate uses each account's last backup size, or its disk and database usage if it was never backed up.",
                            )}
                        </p>
                        {space && (
                            <p className="text-muted-foreground">
                                {t(
                                    'Free space now: :free of :total; stored backups use :stored. RAYXO always leaves :reserve for websites, email and databases: the free space is checked before every backup, and when there is not enough, the backup is skipped and the admin is notified.',
                                    {
                                        free: formatBytes(space.free),
                                        total: formatBytes(space.total),
                                        stored: formatBytes(estimate.stored),
                                        reserve: formatBytes(space.reserve),
                                    },
                                )}
                            </p>
                        )}
                        {tight && (
                            <p className="flex items-start gap-2 font-medium text-destructive">
                                <TriangleAlert className="mt-0.5 size-4 shrink-0" />
                                {tc(
                                    'The disk may not have room for :count backup per account. Keep fewer backups, or add disk space to the server.|The disk may not have room for :count backups per account. Keep fewer backups, or add disk space to the server.',
                                    form.keep,
                                )}
                            </p>
                        )}
                    </div>

                    <InputError message={errors.backup} />

                    <div className="flex flex-wrap items-center gap-3">
                        <Button onClick={save} disabled={saving || !dirty}>
                            {saving && <Spinner />}
                            {t('Save')}
                        </Button>
                        <Button
                            variant="outline"
                            disabled={running || estimate.accounts === 0}
                            onClick={() => setConfirmRun(true)}
                        >
                            <Play /> {t('Back up all accounts now')}
                        </Button>
                        {schedule.enabled && next_run && (
                            <span className="flex items-center gap-2 text-sm text-muted-foreground">
                                <CalendarClock className="size-4" />
                                {t('Next backup :time (:timezone)', {
                                    time: next_run,
                                    timezone,
                                })}
                            </span>
                        )}
                    </div>
                </div>
            </Panel>

            <Panel
                flush
                title={t('Automatic backup history')}
                description={t(
                    'The last five runs, from the schedule or started by an admin.',
                )}
            >
                {runs.length === 0 ? (
                    <div className="flex flex-col items-center gap-2 px-6 pt-4 pb-10 text-center text-sm text-muted-foreground">
                        <History className="size-8" />
                        {t('Has not run yet.')}
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Started')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('From')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Result')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {runs.map((item) => (
                                    <tr
                                        key={item.id}
                                        className={tableStyles.row}
                                    >
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {item.started_at
                                                ? formatDateTime(
                                                      item.started_at,
                                                  )
                                                : '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {item.trigger === 'schedule'
                                                ? t('Schedule')
                                                : t('Admin')}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge status={item.status} />
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-muted-foreground`}
                                        >
                                            {item.status === 'skipped'
                                                ? item.message
                                                : item.failed > 0
                                                  ? tc(
                                                        ':succeeded of :count account backed up, :failed failed|:succeeded of :count accounts backed up, :failed failed',
                                                        item.accounts,
                                                        {
                                                            succeeded:
                                                                item.succeeded,
                                                            failed: item.failed,
                                                        },
                                                    )
                                                  : tc(
                                                        ':succeeded of :count account backed up|:succeeded of :count accounts backed up',
                                                        item.accounts,
                                                        {
                                                            succeeded:
                                                                item.succeeded,
                                                        },
                                                    )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <SystemBackupPanel system={system} />

            <RemoteBackupPanel
                remote={remote}
                servers={remote_servers}
                listing={remote_listing}
            />

            <BackupNowPanel
                scope={scope}
                accounts={accounts}
                manualKeep={manual_keep}
            />

            <AccountRestoresPanel restores={restores} />

            <ServerBackupsPanel
                scope={scope}
                backups={backups}
                filters={filters}
                inspected={inspected}
            />

            <ServerRestorePanel remoteEnabled={remote.enabled} />

            <Dialog open={confirmRun} onOpenChange={setConfirmRun}>
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>
                            {t('Back up all accounts now?')}
                        </DialogTitle>
                        <DialogDescription>
                            {tc(
                                ':count account is backed up with the contents and rotation of the saved settings. This needs about :size of disk space.|:count accounts are backed up one at a time, with the contents and rotation of the saved settings. This needs about :size of disk space.',
                                estimate.accounts,
                                { size: formatBytes(estimate.per_run) },
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button variant="outline">{t('Cancel')}</Button>
                        </DialogClose>
                        <Button onClick={startRun} disabled={starting}>
                            {starting ? <Spinner /> : <Play />}
                            {t('Start backup')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}
