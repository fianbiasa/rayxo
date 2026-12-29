import { Form, Head, usePoll } from '@inertiajs/react';
import { RotateCcw, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import InputError from '@/components/input-error';
import type { Malware } from '@/components/malware-check';
import { MalwarePanel } from '@/components/malware-check';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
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
import { formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import {
    deleteMethod as deleteQuarantine,
    restore as restoreQuarantine,
    scan as clamavScan,
    update as updateClamav,
} from '@/actions/App/Http/Controllers/Admin/AntivirusController';

/**
 * The last scan of all accounts. Times are Unix seconds (0 when not known);
 * infected is -1 when not known. Failed holds the accounts that were not
 * scanned to the end, and error is why the first was not.
 */
type ScanRun = {
    state:
        | 'never'
        | 'running'
        | 'retrying'
        | 'succeeded'
        | 'failed'
        | 'unknown';
    started_at: number;
    finished_at: number;
    infected: number;
    accounts: number;
    done: number;
    failed: string[];
    error: string;
};

type Status = {
    enabled: boolean;
    running: boolean;
    database: boolean;
    email: boolean;
    on_access: boolean;
    scheduled: boolean;
    scan: ScanRun;
};

type Settings = Pick<Status, 'enabled' | 'email' | 'on_access' | 'scheduled'>;

type QuarantineEntry = {
    id: string;
    original_path: string;
    owner: string;
    virus: string;
    quarantined_at: string;
    source: string;
};

const sourceLabels: Record<string, TranslationKey> = {
    'on-demand': tk('Manual'),
    scheduled: tk('Scheduled'),
    'on-access': tk('On-access'),
    restore: tk('After a restore'),
    'malware-check': tk('Malware check'),
};

export default function Antivirus({
    status,
    quarantine,
    malware,
}: {
    status: Status;
    quarantine: QuarantineEntry[];
    /** Null when the agent does not answer. */
    malware: Malware | null;
}) {
    return (
        <>
            <Head title={t('Antivirus')} />

            <PageHeader
                title={t('Antivirus')}
                description={t(
                    'ClamAV for viruses in files and email, the malware check for hacked websites, and the quarantine both share.',
                )}
            />

            <StatusPanel status={status} />
            {status.enabled && <ScanPanel />}
            <MalwarePanel malware={malware} />
            <QuarantinePanel entries={quarantine} />
        </>
    );
}

function StatusPanel({ status }: { status: Status }) {
    const base: Settings = {
        enabled: status.enabled,
        email: status.email,
        on_access: status.on_access,
        scheduled: status.scheduled,
    };

    const scanning = ['running', 'retrying'].includes(status.scan.state);
    const { start, stop } = usePoll(
        10_000,
        { only: ['status', 'quarantine'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (scanning) {
            start();
        } else {
            stop();
        }
    }, [scanning, start, stop]);

    return (
        <Panel
            title="ClamAV"
            description={t(
                'clamd loads a large signature database into memory, so it stays off until you turn it on.',
            )}
        >
            <div className="flex flex-wrap items-center gap-2">
                <StatusBadge
                    status={status.enabled ? 'active' : 'neutral'}
                    label={status.enabled ? t('Active') : t('Off')}
                />
                {status.enabled && !status.running && (
                    <StatusBadge
                        status="failed"
                        label={t('clamd is not running')}
                    />
                )}
                {status.enabled && !status.database && (
                    <StatusBadge
                        status="suspended"
                        label={t('Signature database not ready yet')}
                    />
                )}
            </div>

            <Form
                {...updateClamav.form()}
                options={{ preserveScroll: true }}
                transform={() => ({ ...base, enabled: !status.enabled })}
                className="mt-4"
            >
                {({ processing }) => (
                    <>
                        <Button
                            type="submit"
                            variant={status.enabled ? 'outline' : 'default'}
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {status.enabled
                                ? t('Turn off ClamAV')
                                : t('Turn on ClamAV')}
                        </Button>
                        <p className="mt-2 text-xs text-muted-foreground">
                            {t(
                                'Turning it on downloads the signature database (~300 MB) and starts clamd (needs ~1–2 GB of RAM); this can take a few minutes.',
                            )}
                        </p>
                    </>
                )}
            </Form>

            {status.enabled && (
                <div className="mt-5 space-y-3 border-t pt-5">
                    <SubToggle
                        label={t('Scan email attachments')}
                        description={t(
                            'Scans incoming and outgoing attachments through Rspamd; email with a virus is rejected.',
                        )}
                        field="email"
                        base={base}
                    />
                    <SubToggle
                        label={t('Scheduled scan')}
                        description={t(
                            'Scans every account in /home each night from between 03:30 and 04:00 (server time), and an account that was just imported or restored right away. Infected files are moved to quarantine. An account whose scan stops with an error is scanned once more 15 minutes after the others.',
                        )}
                        field="scheduled"
                        base={base}
                    />
                    {(status.scheduled || status.scan.state !== 'never') && (
                        <LastScan scan={status.scan} />
                    )}
                    <SubToggle
                        label={t('On-access scan')}
                        description={t(
                            'Scans every file opened in /home (clamonacc). Heavy for a busy server.',
                        )}
                        field="on_access"
                        base={base}
                    />
                </div>
            )}
        </Panel>
    );
}

/** When a Unix time (seconds) was, the way the reader's language writes it. */
function scanTime(seconds: number): string {
    return formatDateTime(new Date(seconds * 1000).toISOString());
}

/** The names of at most 20 accounts, as one text. */
function accountNames(names: string[]): string {
    return names.slice(0, 20).join(', ') + (names.length > 20 ? ', …' : '');
}

/**
 * How the last scan of all accounts went: running, waiting for the second try
 * of some, finished (with the files it quarantined) or not done.
 */
function LastScan({ scan }: { scan: ScanRun }) {
    if (scan.state === 'unknown') {
        return null;
    }

    const time = scanTime(
        scan.finished_at > 0 ? scan.finished_at : scan.started_at,
    );
    const accounts = accountNames(scan.failed);
    const found =
        scan.infected > 0
            ? tc(
                  'It found :count infected file and moved it to quarantine.|It found :count infected files and moved them to quarantine.',
                  scan.infected,
              )
            : null;
    let badge: ReactNode;
    let text: string;

    switch (scan.state) {
        case 'never':
            badge = <StatusBadge status="neutral" label={t('Not run yet')} />;
            text = t('No scheduled scan has run since the server started.');
            break;
        case 'running':
            badge = <StatusBadge status="running" />;
            text =
                scan.accounts > 0
                    ? t(
                          'Scanning /home since :time; :done of :total accounts are done.',
                          { time, done: scan.done, total: scan.accounts },
                      )
                    : t('Scanning /home since :time.', { time });
            break;
        case 'retrying':
            badge = <StatusBadge status="suspended" label={t('Retrying')} />;
            text = t(
                'These accounts were not scanned to the end and are scanned once more 15 minutes after the others: :accounts. The first error was: :error',
                { accounts, error: scan.error },
            );
            break;
        case 'failed':
            badge = <StatusBadge status="failed" />;
            text =
                scan.failed.length > 0
                    ? t(
                          'The scan at :time could not scan these accounts to the end, also on a second try: :accounts. The others were scanned. The first error was: :error',
                          { time, accounts, error: scan.error },
                      )
                    : t('The scan at :time stopped before it was done.', {
                          time,
                      });
            break;
        default:
            badge = <StatusBadge status="completed" />;
            text =
                scan.infected === 0
                    ? t('The scan at :time found no viruses.', { time })
                    : t('The scan at :time finished.', { time });
    }

    return (
        <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/50 px-3 py-2 text-xs">
            {badge}
            <span className="min-w-0 break-words text-muted-foreground">
                {found === null ? text : `${text} ${found}`}
            </span>
        </div>
    );
}

function SubToggle({
    label,
    description,
    field,
    base,
}: {
    label: string;
    description: string;
    field: 'email' | 'on_access' | 'scheduled';
    base: Settings;
}) {
    const on = base[field];

    return (
        <Form
            {...updateClamav.form()}
            options={{ preserveScroll: true }}
            transform={() => ({ ...base, [field]: !on })}
        >
            {({ processing }) => (
                <div className="flex items-start justify-between gap-4">
                    <div>
                        <p className="text-sm font-medium">{label}</p>
                        <p className="text-xs text-muted-foreground">
                            {description}
                        </p>
                    </div>
                    <Button
                        type="submit"
                        variant="outline"
                        size="sm"
                        disabled={processing}
                    >
                        {processing && <Spinner />}
                        {on ? t('Turn off') : t('Turn on')}
                    </Button>
                </div>
            )}
        </Form>
    );
}

function ScanPanel() {
    return (
        <Panel
            title={t('Scan now')}
            description={t(
                'Scan a path in /home. Infected files are moved to quarantine right away. All of /home is scanned in the background, one account after the other.',
            )}
        >
            <Form
                {...clamavScan.form()}
                options={{ preserveScroll: true }}
                className="flex flex-wrap items-end gap-3"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="space-y-1.5">
                            <Label htmlFor="scan_path">
                                {t('Path (in /home)')}
                            </Label>
                            <Input
                                id="scan_path"
                                name="path"
                                defaultValue="/home"
                                className="w-72"
                            />
                        </div>
                        <Button
                            type="submit"
                            variant="outline"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {t('Scan')}
                        </Button>
                        <InputError message={errors.path} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function QuarantinePanel({ entries }: { entries: QuarantineEntry[] }) {
    const [action, setAction] = useState<{
        type: 'restore' | 'delete';
        entry: QuarantineEntry;
    } | null>(null);

    return (
        <Panel
            title={t('Quarantine')}
            description={t(
                'Infected files that ClamAV or you moved here. Restore them to where they were, or delete them for good.',
            )}
        >
            {entries.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                    {t('No files in quarantine.')}
                </p>
            ) : (
                <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                        <thead>
                            <tr className="border-b text-left text-xs text-muted-foreground">
                                <th className="py-2 pr-4 font-medium">
                                    {t('File')}
                                </th>
                                <th className="py-2 pr-4 font-medium">
                                    {t('Account')}
                                </th>
                                <th className="py-2 pr-4 font-medium">
                                    {t('Virus')}
                                </th>
                                <th className="py-2 pr-4 font-medium">
                                    {t('Time')}
                                </th>
                                <th className="py-2 pr-4 font-medium">
                                    {t('Source')}
                                </th>
                                <th className="py-2" />
                            </tr>
                        </thead>
                        <tbody>
                            {entries.map((entry) => (
                                <tr
                                    key={entry.id}
                                    className="border-b last:border-0"
                                >
                                    <td className="py-2 pr-4 font-mono text-xs break-all">
                                        {entry.original_path || (
                                            <span className="text-muted-foreground italic">
                                                {t('origin unknown')}
                                            </span>
                                        )}
                                    </td>
                                    <td className="py-2 pr-4">
                                        {entry.owner || '—'}
                                    </td>
                                    <td className="py-2 pr-4 font-mono text-xs break-all">
                                        {entry.virus}
                                    </td>
                                    <td className="py-2 pr-4 whitespace-nowrap text-muted-foreground">
                                        {entry.quarantined_at
                                            ? formatDateTime(
                                                  entry.quarantined_at,
                                              )
                                            : '—'}
                                    </td>
                                    <td className="py-2 pr-4">
                                        <StatusBadge
                                            status="neutral"
                                            label={
                                                sourceLabels[entry.source] ===
                                                undefined
                                                    ? entry.source
                                                    : t(
                                                          sourceLabels[
                                                              entry.source
                                                          ],
                                                      )
                                            }
                                        />
                                    </td>
                                    <td className="py-2">
                                        <div className="flex justify-end gap-2">
                                            <Button
                                                variant="outline"
                                                size="sm"
                                                disabled={!entry.original_path}
                                                onClick={() =>
                                                    setAction({
                                                        type: 'restore',
                                                        entry,
                                                    })
                                                }
                                            >
                                                <RotateCcw className="size-4" />
                                                {t('Restore')}
                                            </Button>
                                            <Button
                                                variant="outline"
                                                size="sm"
                                                onClick={() =>
                                                    setAction({
                                                        type: 'delete',
                                                        entry,
                                                    })
                                                }
                                            >
                                                <Trash2 className="size-4" />
                                                {t('Delete')}
                                            </Button>
                                        </div>
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}

            <ConfirmDialog action={action} onClose={() => setAction(null)} />
        </Panel>
    );
}

function ConfirmDialog({
    action,
    onClose,
}: {
    action: { type: 'restore' | 'delete'; entry: QuarantineEntry } | null;
    onClose: () => void;
}) {
    const isRestore = action?.type === 'restore';
    const form = isRestore ? restoreQuarantine : deleteQuarantine;

    return (
        <Dialog
            open={action !== null}
            onOpenChange={(open) => !open && onClose()}
        >
            <DialogContent className="rounded-2xl">
                {action && (
                    <Form
                        {...form.form()}
                        options={{ preserveScroll: true }}
                        transform={() => ({ id: action.entry.id })}
                        onSuccess={onClose}
                    >
                        {({ processing }) => (
                            <>
                                <DialogHeader>
                                    <DialogTitle>
                                        {isRestore
                                            ? t('Restore this file?')
                                            : t('Delete permanently?')}
                                    </DialogTitle>
                                    <DialogDescription>
                                        {isRestore
                                            ? t(
                                                  'This file was detected as infected (:virus). Restoring moves it back to :path. Do this only if you are sure it is a false positive.',
                                                  {
                                                      virus: (
                                                          <span className="font-mono">
                                                              {
                                                                  action.entry
                                                                      .virus
                                                              }
                                                          </span>
                                                      ),
                                                      path: (
                                                          <span className="font-mono break-all">
                                                              {
                                                                  action.entry
                                                                      .original_path
                                                              }
                                                          </span>
                                                      ),
                                                  },
                                              )
                                            : t(
                                                  'The file :path will be deleted permanently from quarantine. This cannot be undone.',
                                                  {
                                                      path: (
                                                          <span className="font-mono break-all">
                                                              {action.entry
                                                                  .original_path ||
                                                                  action.entry
                                                                      .id}
                                                          </span>
                                                      ),
                                                  },
                                              )}
                                    </DialogDescription>
                                </DialogHeader>
                                <DialogFooter>
                                    <DialogClose asChild>
                                        <Button type="button" variant="outline">
                                            {t('Cancel')}
                                        </Button>
                                    </DialogClose>
                                    <Button
                                        type="submit"
                                        variant={
                                            isRestore
                                                ? 'default'
                                                : 'destructive'
                                        }
                                        disabled={processing}
                                    >
                                        {processing && <Spinner />}
                                        {isRestore ? t('Restore') : t('Delete')}
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                )}
            </DialogContent>
        </Dialog>
    );
}
