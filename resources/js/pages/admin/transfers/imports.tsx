import { Head, Link, router, usePoll } from '@inertiajs/react';
import { ArrowLeftRight, FileArchive, RefreshCw, Upload } from 'lucide-react';
import { useState } from 'react';
import { GeneratedPasswordInput } from '@/components/generated-password-input';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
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
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import { index as transfersIndex } from '@/routes/admin/transfers';
import { store } from '@/routes/admin/transfers/imports';

type AccountImport = {
    id: number;
    file: string;
    source: string | null;
    username: string | null;
    status: string;
    error: string | null;
    notes: string[];
    created_at: string | null;
};

type BackupFile = {
    name: string;
    size: number;
    modified: number;
};

type Props = {
    imports: AccountImport[];
    going: boolean;
    files: { items: BackupFile[]; error: string | null };
    packages: { id: number; name: string }[];
    /** The PHP versions this server has. */
    php_versions: string[];
    folder: string;
};

/** The PHP options of a DirectAdmin server (php1_release to php4_release). */
const phpOptions = ['1', '2', '3', '4'] as const;

const statusLabels: Record<string, TranslationKey> = {
    queued: tk('Queued'),
    reading: tk('Reading the backup'),
    converting: tk('Converting to the RAYXO format'),
    restoring: tk('Restoring the contents'),
    completed: tk('Completed'),
    failed: tk('Failed'),
};

/** The command that makes a full backup of a cPanel account, run as root. */
const cpanelBackupCommand = '/scripts/pkgacct username';

export default function AccountImports({
    imports,
    going,
    files,
    packages,
    php_versions,
    folder,
}: Props) {
    const [form, setForm] = useState({
        file: '',
        username: '',
        email: '',
        password: '',
        package: 'none',
        php: {} as Record<string, string>,
    });
    const [processing, setProcessing] = useState(false);
    const [refreshing, setRefreshing] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});

    usePoll(5000, { only: ['imports', 'going'] }, { autoStart: going });

    const refresh = () =>
        router.reload({
            only: ['files'],
            onStart: () => setRefreshing(true),
            onFinish: () => setRefreshing(false),
        });

    const submit = () => {
        setProcessing(true);
        setErrors({});
        router.post(
            store.url(),
            {
                file: form.file,
                username: form.username || null,
                email: form.email || null,
                password: form.password,
                package_id:
                    form.package === 'none' ? null : Number(form.package),
                php_versions: Object.fromEntries(
                    Object.entries(form.php).filter(
                        ([, version]) => version !== 'none',
                    ),
                ),
            },
            {
                preserveScroll: true,
                onSuccess: () =>
                    setForm({ ...form, file: '', username: '', password: '' }),
                onError: (failed) => setErrors(failed),
                onFinish: () => setProcessing(false),
            },
        );
    };

    const copyCommand = `scp backup-file root@this-server:${folder}/`;

    return (
        <>
            <Head title={t('Import accounts')} />

            <PageHeader
                title={t('Import accounts')}
                description={t(
                    'Create hosting accounts on this server from cPanel or DirectAdmin account backups.',
                )}
                actions={
                    <Button variant="outline" asChild>
                        <Link href={transfersIndex()}>
                            <ArrowLeftRight />
                            {t('From a RAYXO server')}
                        </Link>
                    </Button>
                }
            />

            <Panel
                title={t('1. Prepare the backup')}
                description={t(
                    'A full account backup holds its website files, databases, email and settings. The source server is not changed.',
                )}
            >
                <ol className="grid list-decimal gap-3 pl-5 text-sm">
                    <li>
                        <strong>cPanel:</strong>{' '}
                        {t(
                            'as root (WHM), :command creates :file. Without root access, the account owner can create it in cPanel: Backup, then Download a Full Account Backup.',
                            {
                                command: (
                                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                                        {cpanelBackupCommand}
                                    </code>
                                ),
                                file: (
                                    <code className="font-mono text-xs">
                                        /home/cpmove-username.tar.gz
                                    </code>
                                ),
                            },
                        )}
                        <br />
                        <strong>DirectAdmin:</strong>{' '}
                        {t(
                            'in Admin Backup/Transfer, back up the chosen accounts to a local folder; the result is :file. The account owner can also create it themselves in DirectAdmin: Create/Restore Backups.',
                            {
                                file: (
                                    <code className="font-mono text-xs">
                                        /home/admin/admin_backups/user.admin.username.tar.zst
                                    </code>
                                ),
                            },
                        )}
                    </li>
                    <li>
                        {t(
                            "Copy the file to this server, into the :folder folder, for example with :command. During the import, this server's disk needs free space of about three times the file's size.",
                            {
                                folder: (
                                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                                        {folder}
                                    </code>
                                ),
                                command: (
                                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs break-all">
                                        {copyCommand}
                                    </code>
                                ),
                            },
                        )}
                    </li>
                    <li>
                        {t('Choose the file below, then start the import.')}
                    </li>
                </ol>
            </Panel>

            <Panel
                title={t('2. Import the account')}
                description={t(
                    'Included: the domain and addon domains, subdomains, parked domains or pointers, website files, databases with their users and passwords, email accounts with their passwords and contents, forwarders and cron jobs. Not included: the login password of the source panel (replaced by the password below), SSL (issued again), custom DNS records, FTP accounts and SSH keys.',
                )}
            >
                <div className="grid gap-4 sm:max-w-xl">
                    <div className="grid gap-2">
                        <div className="flex items-center justify-between gap-2">
                            <Label htmlFor="import-file">
                                {t('Backup file')}
                            </Label>
                            <Button
                                variant="ghost"
                                size="sm"
                                onClick={refresh}
                                disabled={refreshing}
                            >
                                {refreshing ? <Spinner /> : <RefreshCw />}
                                {t('Reload')}
                            </Button>
                        </div>
                        {files.items.length === 0 ? (
                            <p className="rounded-xl border border-dashed px-4 py-3 text-sm text-muted-foreground">
                                {files.error ??
                                    t('No new files in :folder yet.', {
                                        folder,
                                    })}
                            </p>
                        ) : (
                            <Select
                                value={form.file}
                                onValueChange={(file) =>
                                    setForm({ ...form, file })
                                }
                            >
                                <SelectTrigger id="import-file">
                                    <SelectValue
                                        placeholder={t('Choose a file')}
                                    />
                                </SelectTrigger>
                                <SelectContent className="rounded-xl">
                                    {files.items.map((file) => (
                                        <SelectItem
                                            key={file.name}
                                            value={file.name}
                                        >
                                            {file.name} (
                                            {formatBytes(file.size)})
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        )}
                        <InputError message={errors.file} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="import-username">{t('Username')}</Label>
                        <Input
                            id="import-username"
                            value={form.username}
                            onChange={(event) =>
                                setForm({
                                    ...form,
                                    username: event.target.value,
                                })
                            }
                            placeholder={t(
                                'Leave it empty to use the username from the source panel',
                            )}
                            autoComplete="off"
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'The names of the databases and their users follow this username. If it differs from the source panel, website settings that mention the old database names need updating.',
                            )}
                        </p>
                        <InputError message={errors.username} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="import-email">{t('Email')}</Label>
                        <Input
                            id="import-email"
                            type="email"
                            value={form.email}
                            onChange={(event) =>
                                setForm({ ...form, email: event.target.value })
                            }
                            placeholder={t(
                                'Leave it empty to use the contact email from the source panel',
                            )}
                        />
                        <InputError message={errors.email} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="import-password">
                            {t('Panel password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="import-password"
                            value={form.password}
                            onChange={(password) =>
                                setForm({ ...form, password })
                            }
                            required
                            placeholder={t(
                                'A new password to sign in to the panel',
                            )}
                            invalid={!!errors.password}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="import-package">{t('Package')}</Label>
                        <Select
                            value={form.package}
                            onValueChange={(value) =>
                                setForm({ ...form, package: value })
                            }
                        >
                            <SelectTrigger id="import-package">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                <SelectItem value="none">
                                    {t('No package')}
                                </SelectItem>
                                {packages.map((item) => (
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
                            {t(
                                'Make sure the package covers the number of domains, databases and email accounts on the source panel, and its disk space and files: the import stops before restoring an account that does not fit.',
                            )}
                        </p>
                        <InputError message={errors.package_id} />
                    </div>

                    <div className="grid gap-2">
                        <Label>
                            {t('PHP versions of the DirectAdmin server')}
                        </Label>
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'A DirectAdmin backup names the PHP option each website ran, not its version. Choose the version of each option as in :file of the DirectAdmin server (php1_release to php4_release); websites on an option left on Default get the default version. Not needed for cPanel.',
                                {
                                    file: (
                                        <code className="font-mono text-xs">
                                            /usr/local/directadmin/custombuild/options.conf
                                        </code>
                                    ),
                                },
                            )}
                        </p>
                        <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                            {phpOptions.map((option) => (
                                <div key={option} className="grid gap-1">
                                    <Label
                                        htmlFor={`import-php-${option}`}
                                        className="text-xs text-muted-foreground"
                                    >
                                        {t('Option :option', { option })}
                                    </Label>
                                    <Select
                                        value={form.php[option] ?? 'none'}
                                        onValueChange={(version) =>
                                            setForm({
                                                ...form,
                                                php: {
                                                    ...form.php,
                                                    [option]: version,
                                                },
                                            })
                                        }
                                    >
                                        <SelectTrigger
                                            id={`import-php-${option}`}
                                        >
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            <SelectItem value="none">
                                                {t('Default')}
                                            </SelectItem>
                                            {php_versions.map((version) => (
                                                <SelectItem
                                                    key={version}
                                                    value={version}
                                                >
                                                    PHP {version}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                            ))}
                        </div>
                        <InputError
                            message={
                                errors.php_versions ??
                                phpOptions
                                    .map(
                                        (option) =>
                                            errors[`php_versions.${option}`],
                                    )
                                    .find(Boolean)
                            }
                        />
                    </div>

                    <div>
                        <Button
                            onClick={submit}
                            disabled={
                                processing ||
                                form.file === '' ||
                                form.password === ''
                            }
                        >
                            {processing ? <Spinner /> : <Upload />}
                            {t('Start import')}
                        </Button>
                    </div>
                </div>
            </Panel>

            <Panel
                flush
                title={t('Import history')}
                description={`${t(
                    'Once the account is created here, its domains, databases, email and files are restored in the background; follow the progress in the Backups menu, under Accounts recreated from backups.',
                )} ${t('Once it is done, point the DNS of its domains to this server.')}`}
            >
                {imports.length === 0 ? (
                    <div className="flex flex-col items-center gap-2 px-6 pt-4 pb-10 text-center text-sm text-muted-foreground">
                        <FileArchive className="size-8" />
                        {t('No accounts imported yet.')}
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
                                        {t('File')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Started')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {imports.map((item) => (
                                    <tr
                                        key={item.id}
                                        className={tableStyles.row}
                                    >
                                        <td
                                            className={`${tableStyles.td} font-medium`}
                                        >
                                            {item.username ?? '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="font-mono text-xs">
                                                {item.file}
                                            </div>
                                            {item.source && (
                                                <div className="text-xs text-muted-foreground">
                                                    {item.source}
                                                </div>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {item.created_at
                                                ? formatDateTime(
                                                      item.created_at,
                                                  )
                                                : '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={item.status}
                                                label={
                                                    statusLabels[
                                                        item.status
                                                    ] === undefined
                                                        ? undefined
                                                        : t(
                                                              statusLabels[
                                                                  item.status
                                                              ],
                                                          )
                                                }
                                            />
                                            {item.error && (
                                                <p className="mt-1 max-w-md text-xs text-destructive">
                                                    {item.error}
                                                </p>
                                            )}
                                            {item.notes.length > 0 && (
                                                <details className="mt-1 max-w-md text-xs text-muted-foreground">
                                                    <summary className="cursor-pointer">
                                                        {t('Notes (:count)', {
                                                            count: item.notes
                                                                .length,
                                                        })}
                                                    </summary>
                                                    <ul className="mt-1 grid list-disc gap-1 pl-4">
                                                        {item.notes.map(
                                                            (note) => (
                                                                <li key={note}>
                                                                    {note}
                                                                </li>
                                                            ),
                                                        )}
                                                    </ul>
                                                </details>
                                            )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>
        </>
    );
}
