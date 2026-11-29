import { Form, Head, usePoll } from '@inertiajs/react';
import { FolderUp, KeyRound, Pencil, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { AffixInput } from '@/components/affix-input';
import { GeneratedPasswordInput } from '@/components/generated-password-input';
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
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime, formatMegabytes } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { destroy, store, update } from '@/routes/ftp';
import {
    destroy as removeSftpPassword,
    update as setSftpPassword,
} from '@/routes/sftp-password';
import type { AccountLimits } from '@/types';

type Status = 'pending' | 'active' | 'failed';

type FtpAccountRow = {
    id: number;
    login: string;
    directory: string;
    quota_mb: number | null;
    status: Status;
    created_at: string | null;
};

type Domain = { id: number; name: string };

type Props = {
    ftp_accounts: FtpAccountRow[];
    domains: Domain[];
    home: string;
    max_directory: number;
    max_quota_mb: number;
    limits: AccountLimits;
    connection: { host: string; port: number };
    sftp: SftpState;
};

type SftpState = {
    username: string;
    port: number;
    password_set_at: string | null;
    pending: boolean;
    error: string | null;
};

type Action =
    | { type: 'edit'; account: FtpAccountRow }
    | { type: 'delete'; account: FtpAccountRow };

/** The folder of a website, which most FTP logins are for. */
function websiteFolder(domain: string): string {
    return `domains/${domain}/public_html`;
}

/** The example login name in the form, the same in every language. */
const exampleLoginName = 'developer';

export default function FtpIndex({
    ftp_accounts,
    domains,
    home,
    max_directory,
    max_quota_mb,
    limits,
    connection,
    sftp,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    // Refresh while the agent is still preparing folders or setting the
    // SFTP password.
    const hasPendingLogins =
        sftp.pending ||
        ftp_accounts.some((account) => account.status === 'pending');
    const { start, stop } = usePoll(
        3000,
        { only: ['ftp_accounts', 'limits', 'sftp'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (hasPendingLogins) {
            start();
        } else {
            stop();
        }
    }, [hasPendingLogins, start, stop]);

    const limit = limits.quotas.ftp_accounts.limit;
    const used = limits.quotas.ftp_accounts.used ?? ftp_accounts.length;
    const isAtLimit = limit !== null && used >= limit;

    return (
        <>
            <Head title="FTP & SFTP" />

            <PageHeader
                title="FTP & SFTP"
                description={t(
                    'FTP accounts for uploading files to websites, each able to open only its own folder, and SFTP for your main account.',
                )}
            />

            <Panel
                title={t('Create FTP account')}
                description={t(
                    'For example, for a developer who looks after just one website.',
                )}
                action={
                    limit !== null && (
                        <span className="shrink-0 rounded-full bg-muted px-3 py-1 text-xs font-semibold whitespace-nowrap text-muted-foreground">
                            {tc(
                                ':used of :count FTP account|:used of :count FTP accounts',
                                limit,
                                { used },
                            )}
                        </span>
                    )
                }
            >
                {domains.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                        {t(
                            'No domains yet. Add a domain on the Domain names page first; FTP account names use your domain.',
                        )}
                    </p>
                ) : (
                    <CreateFtpAccountForm
                        domains={domains}
                        home={home}
                        maxDirectory={max_directory}
                        maxQuotaMb={max_quota_mb}
                        disabled={isAtLimit}
                    />
                )}
                {isAtLimit && (
                    <p className="mt-4 text-sm text-muted-foreground">
                        {limit === 0
                            ? t('Your package does not include FTP accounts.')
                            : tc(
                                  'Your package has reached its limit of :count FTP account.|Your package has reached its limit of :count FTP accounts.',
                                  limit,
                              )}{' '}
                        {t(
                            "Delete the accounts you don't use, or ask your hosting provider for a bigger package.",
                        )}
                    </p>
                )}
            </Panel>

            <Panel
                title={t('FTP account list')}
                description={tc(
                    ':count FTP account|:count FTP accounts',
                    ftp_accounts.length,
                )}
                flush
            >
                {ftp_accounts.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <FolderUp className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {t('No FTP accounts yet.')}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Login')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Folder')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Quota')}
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
                                {ftp_accounts.map((account) => (
                                    <tr
                                        key={account.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <span className="font-mono font-semibold break-all">
                                                {account.login}
                                            </span>
                                        </td>
                                        <td
                                            className={`${tableStyles.td} font-mono text-xs break-all text-muted-foreground`}
                                        >
                                            {account.directory === ''
                                                ? home
                                                : `${home}/${account.directory}`}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                                        >
                                            {account.quota_mb === null
                                                ? t('Unlimited')
                                                : formatMegabytes(
                                                      account.quota_mb,
                                                  )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={account.status}
                                            />
                                        </td>
                                        <td className={tableStyles.td}>
                                            {account.status !== 'pending' && (
                                                <div className="flex justify-end gap-1">
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Edit FTP account :login',
                                                            {
                                                                login: account.login,
                                                            },
                                                        )}
                                                        onClick={() =>
                                                            openDialog({
                                                                type: 'edit',
                                                                account,
                                                            })
                                                        }
                                                    >
                                                        <Pencil />
                                                    </Button>
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Delete FTP account :login',
                                                            {
                                                                login: account.login,
                                                            },
                                                        )}
                                                        onClick={() =>
                                                            openDialog({
                                                                type: 'delete',
                                                                account,
                                                            })
                                                        }
                                                    >
                                                        <Trash2 />
                                                    </Button>
                                                </div>
                                            )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <Panel
                title={t('How to connect')}
                description={t(
                    'Use an FTP program such as FileZilla or WinSCP.',
                )}
            >
                <dl className="grid gap-x-8 gap-y-3 text-sm sm:grid-cols-[auto_1fr]">
                    <dt className="text-muted-foreground">{t('Host')}</dt>
                    <dd className="font-mono font-semibold break-all">
                        {connection.host}
                    </dd>
                    <dt className="text-muted-foreground">{t('Port')}</dt>
                    <dd className="font-mono font-semibold">
                        {connection.port}
                    </dd>
                    <dt className="text-muted-foreground">{t('Encryption')}</dt>
                    <dd>
                        {t(
                            'Required: FTP over explicit TLS (FTPES). In FileZilla, choose “Require explicit FTP over TLS”.',
                        )}
                    </dd>
                    <dt className="text-muted-foreground">{t('Login')}</dt>
                    <dd>
                        {t(
                            'The full FTP account name, for example :example, and its password.',
                            {
                                example: (
                                    <span className="font-mono">
                                        name@
                                        {domains[0]?.name ?? 'yourdomain.com'}
                                    </span>
                                ),
                            },
                        )}
                    </dd>
                </dl>
            </Panel>

            <SftpPanel sftp={sftp} host={connection.host} />

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {action?.type === 'edit' && (
                        <EditFtpAccountForm
                            key={`edit-${action.account.id}`}
                            account={action.account}
                            home={home}
                            maxDirectory={max_directory}
                            maxQuotaMb={max_quota_mb}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <Form
                            key={`delete-${action.account.id}`}
                            {...destroy.form(action.account.id)}
                            options={{ preserveScroll: true }}
                            onSuccess={closeDialog}
                            className="grid gap-4"
                        >
                            {({ processing }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t('Delete FTP account :login?', {
                                                login: action.account.login,
                                            })}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {t(
                                                'This account will no longer be able to sign in. Its folder and files are kept.',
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
                                            {t('Delete FTP account')}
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

function CreateFtpAccountForm({
    domains,
    home,
    maxDirectory,
    maxQuotaMb,
    disabled,
}: {
    domains: Domain[];
    home: string;
    maxDirectory: number;
    maxQuotaMb: number;
    disabled: boolean;
}) {
    const [name, setName] = useState('');
    const [domainId, setDomainId] = useState(String(domains[0].id));
    const [directory, setDirectory] = useState(websiteFolder(domains[0].name));
    const [isDirectoryEdited, setIsDirectoryEdited] = useState(false);
    const [password, setPassword] = useState('');
    const [quota, setQuota] = useState('');

    const chooseDomain = (id: string) => {
        setDomainId(id);

        // The folder follows the domain until it is typed in by hand.
        const domain = domains.find((option) => String(option.id) === id);

        if (domain && !isDirectoryEdited) {
            setDirectory(websiteFolder(domain.name));
        }
    };

    const reset = () => {
        setName('');
        setPassword('');
        setQuota('');
    };

    return (
        <Form
            {...store.form()}
            options={{ preserveScroll: true }}
            onSuccess={reset}
            className="grid max-w-2xl gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <div className="grid gap-2">
                        <Label htmlFor="ftp-name">{t('Account name')}</Label>
                        <input
                            type="hidden"
                            name="domain_id"
                            value={domainId}
                        />
                        <div className="flex flex-col gap-2 sm:flex-row">
                            <div className="min-w-0 flex-1">
                                <AffixInput
                                    id="ftp-name"
                                    name="name"
                                    suffix="@"
                                    value={name}
                                    onChange={(event) =>
                                        setName(
                                            event.target.value.toLowerCase(),
                                        )
                                    }
                                    required
                                    disabled={disabled}
                                    maxLength={32}
                                    placeholder={exampleLoginName}
                                    invalid={Boolean(errors.name)}
                                />
                            </div>
                            <Select
                                value={domainId}
                                onValueChange={chooseDomain}
                                disabled={disabled}
                            >
                                <SelectTrigger
                                    aria-label={t('Domain')}
                                    aria-invalid={
                                        errors.domain_id ? true : undefined
                                    }
                                    className="w-full rounded-xl bg-card px-3.5 font-mono data-[size=default]:h-11 sm:w-auto sm:min-w-56"
                                >
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent className="rounded-xl">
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
                        </div>
                        <InputError message={errors.name ?? errors.domain_id} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="ftp-directory">{t('Folder')}</Label>
                        <AffixInput
                            id="ftp-directory"
                            name="directory"
                            prefix={`${home}/`}
                            value={directory}
                            onChange={(event) => {
                                setDirectory(event.target.value);
                                setIsDirectoryEdited(true);
                            }}
                            disabled={disabled}
                            maxLength={maxDirectory}
                            placeholder={t(
                                'leave empty for the whole home folder',
                            )}
                            invalid={Boolean(errors.directory)}
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'This account can see only this folder and its contents. Leave it empty for the whole home folder.',
                            )}
                        </p>
                        <InputError message={errors.directory} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="ftp-password">
                            {t('FTP password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="ftp-password"
                            value={password}
                            onChange={setPassword}
                            required
                            placeholder={t('At least 12 characters')}
                            disabled={disabled}
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <QuotaField
                        id="ftp-quota"
                        value={quota}
                        onChange={setQuota}
                        maxQuotaMb={maxQuotaMb}
                        disabled={disabled}
                        error={errors.quota_mb}
                    />

                    <div>
                        <Button
                            type="submit"
                            size="lg"
                            disabled={processing || disabled}
                        >
                            {processing ? <Spinner /> : <FolderUp />}
                            {t('Create FTP account')}
                        </Button>
                    </div>
                </>
            )}
        </Form>
    );
}

function EditFtpAccountForm({
    account,
    home,
    maxDirectory,
    maxQuotaMb,
    onSuccess,
}: {
    account: FtpAccountRow;
    home: string;
    maxDirectory: number;
    maxQuotaMb: number;
    onSuccess: () => void;
}) {
    const [directory, setDirectory] = useState(account.directory);
    const [password, setPassword] = useState('');
    const [quota, setQuota] = useState(
        account.quota_mb === null ? '' : String(account.quota_mb),
    );

    return (
        <Form
            {...update.form(account.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Edit FTP account :login', {
                                login: account.login,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Leave the password empty to keep the current one.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Label htmlFor="edit-ftp-directory">
                            {t('Folder')}
                        </Label>
                        <AffixInput
                            id="edit-ftp-directory"
                            name="directory"
                            prefix={`${home}/`}
                            value={directory}
                            onChange={(event) =>
                                setDirectory(event.target.value)
                            }
                            maxLength={maxDirectory}
                            placeholder={t(
                                'leave empty for the whole home folder',
                            )}
                            invalid={Boolean(errors.directory)}
                        />
                        <InputError message={errors.directory} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="edit-ftp-password">
                            {t('New FTP password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="edit-ftp-password"
                            value={password}
                            onChange={setPassword}
                            required={false}
                            placeholder={t('Keep the current password')}
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <QuotaField
                        id="edit-ftp-quota"
                        value={quota}
                        onChange={setQuota}
                        maxQuotaMb={maxQuotaMb}
                        error={errors.quota_mb}
                    />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <KeyRound />}
                            {t('Save')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/**
 * How many megabytes a login may fill its folder with through FTP; empty is
 * no limit.
 */
function QuotaField({
    id,
    value,
    onChange,
    maxQuotaMb,
    disabled = false,
    error,
}: {
    id: string;
    value: string;
    onChange: (value: string) => void;
    maxQuotaMb: number;
    disabled?: boolean;
    error?: string;
}) {
    return (
        <div className="grid gap-2">
            <Label htmlFor={id}>{t('Quota')}</Label>
            <div className="sm:max-w-56">
                <AffixInput
                    id={id}
                    name="quota_mb"
                    type="number"
                    inputMode="numeric"
                    min={1}
                    max={maxQuotaMb}
                    step={1}
                    suffix="MB"
                    value={value}
                    onChange={(event) => onChange(event.target.value)}
                    disabled={disabled}
                    placeholder={t('Unlimited')}
                    invalid={Boolean(error)}
                />
            </div>
            <p className="text-xs text-muted-foreground">
                {t(
                    'How much the folder may hold when uploading through this account. Leave it empty for no limit.',
                )}
            </p>
            <InputError message={error} />
        </div>
    );
}

/**
 * SFTP for the account's own Linux user: where to connect, and its password,
 * which is separate from the panel password.
 */
function SftpPanel({ sftp, host }: { sftp: SftpState; host: string }) {
    const [password, setPassword] = useState('');

    return (
        <Panel
            title={t('SFTP (main account)')}
            description={t(
                'Access all the files in your home folder over SFTP, with a password just for SFTP (separate from your panel password).',
            )}
        >
            <div className="grid gap-6 lg:grid-cols-2">
                <dl className="grid content-start gap-x-8 gap-y-3 text-sm sm:grid-cols-[auto_1fr]">
                    <dt className="text-muted-foreground">{t('Host')}</dt>
                    <dd className="font-mono font-semibold break-all">
                        {host}
                    </dd>
                    <dt className="text-muted-foreground">{t('Port')}</dt>
                    <dd className="font-mono font-semibold">{sftp.port}</dd>
                    <dt className="text-muted-foreground">{t('Username')}</dt>
                    <dd className="font-mono font-semibold">{sftp.username}</dd>
                    <dt className="text-muted-foreground">
                        {t('Login password')}
                    </dt>
                    <dd>
                        {sftp.password_set_at
                            ? t('Set on :date', {
                                  date: formatDateTime(sftp.password_set_at),
                              })
                            : t('Not set yet; set one here first.')}
                    </dd>
                </dl>

                <div className="grid content-start gap-4">
                    {sftp.pending && (
                        <p className="flex items-center gap-2 text-sm text-muted-foreground">
                            <Spinner />{' '}
                            {t('The password is being applied to the server…')}
                        </p>
                    )}
                    {sftp.error !== null && (
                        <p className="text-sm text-destructive-foreground">
                            {sftp.error !== ''
                                ? t(
                                      'The last password you set could not be applied: :error',
                                      { error: sftp.error },
                                  )
                                : t(
                                      'The last password you set could not be applied.',
                                  )}
                        </p>
                    )}

                    <Form
                        {...setSftpPassword.form()}
                        options={{ preserveScroll: true }}
                        onSuccess={() => setPassword('')}
                        className="grid gap-3"
                    >
                        {({ processing, errors }) => (
                            <>
                                <Label htmlFor="sftp-password">
                                    {sftp.password_set_at
                                        ? t('New SFTP password')
                                        : t('SFTP password')}
                                </Label>
                                <GeneratedPasswordInput
                                    id="sftp-password"
                                    value={password}
                                    onChange={setPassword}
                                    required
                                    placeholder={t('At least 12 characters')}
                                    invalid={Boolean(errors.password)}
                                />
                                <InputError message={errors.password} />
                                <div>
                                    <Button type="submit" disabled={processing}>
                                        {processing ? (
                                            <Spinner />
                                        ) : (
                                            <KeyRound />
                                        )}
                                        {t('Save SFTP password')}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>

                    {sftp.password_set_at && (
                        <Form
                            {...removeSftpPassword.form()}
                            options={{ preserveScroll: true }}
                        >
                            {({ processing }) => (
                                <Button
                                    type="submit"
                                    variant="ghost"
                                    size="sm"
                                    disabled={processing}
                                    className="text-muted-foreground"
                                >
                                    {t(
                                        'Remove SFTP password (sign in with SSH keys only)',
                                    )}
                                </Button>
                            )}
                        </Form>
                    )}

                    <p className="text-xs text-muted-foreground">
                        {t(
                            'Uploaded files belong to your account and count toward its disk quota. This password is also used for SSH, if your package includes SSH.',
                        )}
                    </p>
                </div>
            </div>
        </Panel>
    );
}
