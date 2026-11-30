import { Form, Head, useHttp, usePoll } from '@inertiajs/react';
import {
    Database,
    Download,
    ExternalLink,
    FileUp,
    KeyRound,
    Pencil,
    Plus,
    Trash2,
    UserRound,
    Wrench,
} from 'lucide-react';
import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import { AffixInput } from '@/components/affix-input';
import type { RemoteAccess } from '@/components/database-tools';
import {
    DatabaseImportForm,
    DatabaseMaintenanceForm,
    RemoteAccessPanel,
} from '@/components/database-tools';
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
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatBytes, formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { openSignOnTab, postSignOnTicket } from '@/lib/sign-on';
import {
    destroy as destroyUser,
    store as storeUser,
    update as updateUser,
} from '@/routes/database-users';
import {
    destroy,
    exportMethod as exportDatabase,
    phpmyadmin,
    store,
} from '@/routes/databases';
import type { AccountLimits } from '@/types';

type Status = 'pending' | 'active' | 'failed' | 'deleting';

type DatabaseRow = {
    id: number;
    name: string;
    status: Status;
    size_bytes: number | null;
    measured_at: string | null;
    users: string[];
    import_status: 'running' | 'done' | 'failed' | null;
    import_error: string | null;
    imported_at: string | null;
    created_at: string | null;
};

type DatabaseUserRow = {
    id: number;
    name: string;
    status: Status;
    database_ids: number[];
    created_at: string | null;
};

type Props = {
    databases: DatabaseRow[];
    database_users: DatabaseUserRow[];
    prefix: string;
    max_lengths: { database: number; user: number };
    limits: AccountLimits;
    connection: { host: string; port: number };
    phpmyadmin: { available: boolean; session_minutes: number };
    remote: RemoteAccess;
    upload_chunk_bytes: number;
};

type Action =
    | { type: 'delete-database'; database: DatabaseRow }
    | { type: 'import'; database: DatabaseRow }
    | { type: 'maintenance'; database: DatabaseRow }
    | { type: 'add-user' }
    | { type: 'edit-user'; user: DatabaseUserRow }
    | { type: 'delete-user'; user: DatabaseUserRow };

const busyStatuses: Status[] = ['pending', 'deleting'];

export default function DatabasesIndex({
    databases,
    database_users,
    prefix,
    max_lengths,
    limits,
    connection,
    phpmyadmin: phpMyAdmin,
    remote,
    upload_chunk_bytes,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    // Refresh the lists while the agent is still creating, changing or
    // dropping databases or users.
    const hasBusyRecords =
        [...databases, ...database_users].some((row) =>
            busyStatuses.includes(row.status),
        ) || databases.some((row) => row.import_status === 'running');
    const { start, stop } = usePoll(
        3000,
        { only: ['databases', 'database_users', 'limits'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (hasBusyRecords) {
            start();
        } else {
            stop();
        }
    }, [hasBusyRecords, start, stop]);

    const limit = limits.quotas.databases.limit;
    const used = limits.quotas.databases.used ?? databases.length;
    const isAtLimit = limit !== null && used >= limit;
    const usableDatabases = databases.filter(
        (database) => database.status !== 'deleting',
    );
    const databaseNames = new Map(
        databases.map((database) => [database.id, database.name]),
    );

    return (
        <>
            <Head title={t('MariaDB databases')} />

            <PageHeader
                title={t('MariaDB databases')}
                description={t(
                    'MariaDB databases for your websites. Database and user names always start with :prefix.',
                    { prefix },
                )}
                actions={
                    phpMyAdmin.available && (
                        <PhpMyAdminButton
                            hasDatabases={databases.some(
                                (database) => database.status === 'active',
                            )}
                            sessionMinutes={phpMyAdmin.session_minutes}
                        />
                    )
                }
            />

            <Panel
                title={t('Create a database')}
                description={t(
                    'For WordPress and other apps: create a database together with its user.',
                )}
                action={
                    limit !== null && (
                        <span className="shrink-0 rounded-full bg-muted px-3 py-1 text-xs font-semibold whitespace-nowrap text-muted-foreground">
                            {tc(
                                ':used of :count database|:used of :count databases',
                                limit,
                                { used },
                            )}
                        </span>
                    )
                }
            >
                <CreateDatabaseForm
                    prefix={prefix}
                    maxLengths={max_lengths}
                    disabled={isAtLimit}
                />
                {isAtLimit && (
                    <p className="mt-4 text-sm text-muted-foreground">
                        {limit === 0
                            ? t('Your package does not include databases.')
                            : tc(
                                  'Your package has reached its limit of :count database.|Your package has reached its limit of :count databases.',
                                  limit,
                              )}{' '}
                        {t(
                            "Delete databases you don't use, or ask your hosting provider for a bigger package.",
                        )}
                    </p>
                )}
            </Panel>

            <Panel
                title={t('Database list')}
                description={tc(
                    ':count database · host :host, port :port|:count databases · host :host, port :port',
                    databases.length,
                    { host: connection.host, port: connection.port },
                )}
                flush
            >
                {databases.length === 0 ? (
                    <EmptyState icon={<Database className="size-6" />}>
                        {t('No databases yet.')}
                    </EmptyState>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Databases')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Size')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Users')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {databases.map((database) => (
                                    <tr
                                        key={database.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <span className="font-mono font-semibold break-all">
                                                {database.name}
                                            </span>
                                            <ImportStatus database={database} />
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={database.status}
                                            />
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                                            title={
                                                database.measured_at
                                                    ? t('Measured :date', {
                                                          date: formatDateTime(
                                                              database.measured_at,
                                                          ),
                                                      })
                                                    : undefined
                                            }
                                        >
                                            {database.size_bytes === null
                                                ? '—'
                                                : formatBytes(
                                                      database.size_bytes,
                                                  )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {database.users.length === 0 ? (
                                                <span className="text-muted-foreground">
                                                    {t('None yet')}
                                                </span>
                                            ) : (
                                                <div className="flex flex-wrap gap-1">
                                                    {database.users.map(
                                                        (user) => (
                                                            <span
                                                                key={user}
                                                                className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-xs"
                                                            >
                                                                {user}
                                                            </span>
                                                        ),
                                                    )}
                                                </div>
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex justify-end">
                                                {database.status ===
                                                    'active' && (
                                                    <>
                                                        <Button
                                                            variant="ghost"
                                                            size="icon"
                                                            asChild
                                                        >
                                                            <a
                                                                href={exportDatabase.url(
                                                                    database.id,
                                                                )}
                                                                aria-label={t(
                                                                    'Export :name',
                                                                    {
                                                                        name: database.name,
                                                                    },
                                                                )}
                                                                title={t(
                                                                    'Export (.sql.gz)',
                                                                )}
                                                            >
                                                                <Download />
                                                            </a>
                                                        </Button>
                                                        <Button
                                                            variant="ghost"
                                                            size="icon"
                                                            aria-label={t(
                                                                'Import into :name',
                                                                {
                                                                    name: database.name,
                                                                },
                                                            )}
                                                            title={t('Import')}
                                                            disabled={
                                                                database.import_status ===
                                                                'running'
                                                            }
                                                            onClick={() =>
                                                                openDialog({
                                                                    type: 'import',
                                                                    database,
                                                                })
                                                            }
                                                        >
                                                            <FileUp />
                                                        </Button>
                                                        <Button
                                                            variant="ghost"
                                                            size="icon"
                                                            aria-label={t(
                                                                'Check the tables of :name',
                                                                {
                                                                    name: database.name,
                                                                },
                                                            )}
                                                            title={t(
                                                                'Check, repair, optimize',
                                                            )}
                                                            onClick={() =>
                                                                openDialog({
                                                                    type: 'maintenance',
                                                                    database,
                                                                })
                                                            }
                                                        >
                                                            <Wrench />
                                                        </Button>
                                                    </>
                                                )}
                                                {!busyStatuses.includes(
                                                    database.status,
                                                ) && (
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Delete database :name',
                                                            {
                                                                name: database.name,
                                                            },
                                                        )}
                                                        onClick={() =>
                                                            openDialog({
                                                                type: 'delete-database',
                                                                database,
                                                            })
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
            </Panel>

            <Panel
                title={t('Database users')}
                description={t(
                    'Accounts that apps use to sign in to a database. They can only connect from this server.',
                )}
                action={
                    <Button
                        variant="outline"
                        size="sm"
                        onClick={() => openDialog({ type: 'add-user' })}
                    >
                        <Plus /> {t('Add user')}
                    </Button>
                }
                flush
            >
                {database_users.length === 0 ? (
                    <EmptyState icon={<UserRound className="size-6" />}>
                        {t('No database users yet.')}
                    </EmptyState>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Database user')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Access to')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {database_users.map((user) => (
                                    <tr
                                        key={user.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <span className="font-mono font-semibold break-all">
                                                {user.name}
                                            </span>
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge status={user.status} />
                                        </td>
                                        <td
                                            className={`${tableStyles.td} font-mono text-xs text-muted-foreground`}
                                        >
                                            {user.database_ids.length === 0
                                                ? t('None yet')
                                                : user.database_ids
                                                      .map((id) =>
                                                          databaseNames.get(id),
                                                      )
                                                      .filter(Boolean)
                                                      .join(', ')}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {!busyStatuses.includes(
                                                user.status,
                                            ) && (
                                                <div className="flex justify-end gap-1">
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Edit user :name',
                                                            { name: user.name },
                                                        )}
                                                        onClick={() =>
                                                            openDialog({
                                                                type: 'edit-user',
                                                                user,
                                                            })
                                                        }
                                                    >
                                                        <Pencil />
                                                    </Button>
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Delete user :name',
                                                            { name: user.name },
                                                        )}
                                                        onClick={() =>
                                                            openDialog({
                                                                type: 'delete-user',
                                                                user,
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

            <RemoteAccessPanel remote={remote} />

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {action?.type === 'import' && (
                        <DatabaseImportForm
                            key={`import-${action.database.id}`}
                            database={action.database}
                            chunkBytes={upload_chunk_bytes}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'maintenance' && (
                        <DatabaseMaintenanceForm
                            key={`maintenance-${action.database.id}`}
                            database={action.database}
                        />
                    )}
                    {action?.type === 'delete-database' && (
                        <ConfirmForm
                            key={`database-${action.database.id}`}
                            form={destroy.form(action.database.id)}
                            title={t('Delete database :name?', {
                                name: action.database.name,
                            })}
                            description={t(
                                'All its tables and their contents are deleted with it and cannot be restored. Its database users are kept.',
                            )}
                            confirmLabel={t('Delete database')}
                            errorKey="database"
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete-user' && (
                        <ConfirmForm
                            key={`user-${action.user.id}`}
                            form={destroyUser.form(action.user.id)}
                            title={t('Delete user :name?', {
                                name: action.user.name,
                            })}
                            description={t(
                                'Apps that use this user can no longer sign in to the database. Its databases are kept.',
                            )}
                            confirmLabel={t('Delete user')}
                            errorKey="user"
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'add-user' && (
                        <UserForm
                            key="add-user"
                            prefix={prefix}
                            maxLength={max_lengths.user}
                            databases={usableDatabases}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'edit-user' && (
                        <UserForm
                            key={`edit-user-${action.user.id}`}
                            prefix={prefix}
                            maxLength={max_lengths.user}
                            databases={usableDatabases}
                            user={action.user}
                            onSuccess={closeDialog}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

/** How the last import into the database went, under its name. */
function ImportStatus({ database }: { database: DatabaseRow }) {
    if (database.import_status === 'running') {
        return (
            <div className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                <Spinner className="size-3" /> {t('Import running…')}
            </div>
        );
    }

    if (database.import_status === 'failed') {
        return (
            <div className="mt-1 max-w-md text-xs break-words text-destructive">
                {t('Import failed: :error', { error: database.import_error })}
            </div>
        );
    }

    if (database.import_status === 'done' && database.imported_at) {
        return (
            <div className="mt-1 text-xs text-muted-foreground">
                {t('Imported :date', {
                    date: formatDateTime(database.imported_at),
                })}
            </div>
        );
    }

    return null;
}

type PhpMyAdminTicket = { url: string; ticket: string };

/**
 * Opens phpMyAdmin in a new tab, signed in to all of the account's
 * databases (see lib/sign-on).
 */
function PhpMyAdminButton({
    hasDatabases,
    sessionMinutes,
}: {
    hasDatabases: boolean;
    sessionMinutes: number;
}) {
    const http = useHttp<Record<string, never>, PhpMyAdminTicket>({});

    const open = async () => {
        const tab = openSignOnTab('phpMyAdmin', t('Opening phpMyAdmin…'));

        let response: PhpMyAdminTicket | undefined;

        try {
            response = await http.post(phpmyadmin.url(), {
                onError: (errors) => {
                    const message = Object.values(errors)[0];

                    if (message) {
                        toast.error(message);
                    }
                },
            });
        } catch {
            toast.error(
                t('phpMyAdmin could not be opened. Try again in a moment.'),
            );
        }

        if (!response) {
            tab?.close();

            return;
        }

        postSignOnTicket(tab, response.url, 'ticket', response.ticket);
    };

    return (
        <Button
            variant="outline"
            size="lg"
            disabled={!hasDatabases || http.processing}
            onClick={open}
            title={
                hasDatabases
                    ? tc(
                          'Signs you in to all your databases automatically; valid for :count minute|Signs you in to all your databases automatically; valid for :count minutes',
                          sessionMinutes,
                      )
                    : t('Create a database first')
            }
        >
            {http.processing ? <Spinner /> : <ExternalLink />}
            {t('Open phpMyAdmin')}
        </Button>
    );
}

function EmptyState({
    icon,
    children,
}: {
    icon: ReactNode;
    children: ReactNode;
}) {
    return (
        <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
            <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                {icon}
            </span>
            <p className="max-w-sm text-sm text-muted-foreground">{children}</p>
        </div>
    );
}

/** A name input with the account's "<username>_" prefix in front of it. */
function PrefixedNameInput({
    id,
    name,
    prefix,
    maxLength,
    value,
    onChange,
    placeholder,
    disabled = false,
    invalid,
}: {
    id: string;
    name: string;
    prefix: string;
    maxLength: number;
    value: string;
    onChange: (value: string) => void;
    placeholder: string;
    disabled?: boolean;
    invalid: boolean;
}) {
    return (
        <AffixInput
            id={id}
            name={name}
            prefix={prefix}
            value={value}
            onChange={(event) => onChange(event.target.value.toLowerCase())}
            required
            disabled={disabled}
            maxLength={maxLength}
            placeholder={placeholder}
            invalid={invalid}
        />
    );
}

function CreateDatabaseForm({
    prefix,
    maxLengths,
    disabled,
}: {
    prefix: string;
    maxLengths: { database: number; user: number };
    disabled: boolean;
}) {
    const [name, setName] = useState('');
    const [withUser, setWithUser] = useState(true);
    const [userName, setUserName] = useState('');
    const [isUserNameEdited, setIsUserNameEdited] = useState(false);
    const [password, setPassword] = useState('');

    const reset = () => {
        setName('');
        setUserName('');
        setIsUserNameEdited(false);
        setPassword('');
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
                        <Label htmlFor="database-name">
                            {t('Database name')}
                        </Label>
                        <PrefixedNameInput
                            id="database-name"
                            name="name"
                            prefix={prefix}
                            maxLength={maxLengths.database}
                            value={name}
                            onChange={(value) => {
                                setName(value);

                                // Suggest the same name for the new user
                                // until it is typed in by hand.
                                if (!isUserNameEdited) {
                                    setUserName(
                                        value.slice(0, maxLengths.user),
                                    );
                                }
                            }}
                            placeholder={t('wordpress')}
                            disabled={disabled}
                            invalid={Boolean(errors.name)}
                        />
                        <InputError message={errors.name} />
                    </div>

                    <input
                        type="hidden"
                        name="create_user"
                        value={withUser ? '1' : '0'}
                    />
                    <div className="flex items-center gap-3">
                        <Checkbox
                            id="create-user"
                            checked={withUser}
                            disabled={disabled}
                            onCheckedChange={(checked) =>
                                setWithUser(checked === true)
                            }
                        />
                        <Label htmlFor="create-user">
                            {t(
                                'Also create a new user with access to this database',
                            )}
                        </Label>
                    </div>

                    {withUser && (
                        <div className="grid gap-5 sm:grid-cols-2">
                            <div className="grid content-start gap-2">
                                <Label htmlFor="database-user-name">
                                    {t('Database username')}
                                </Label>
                                <PrefixedNameInput
                                    id="database-user-name"
                                    name="user_name"
                                    prefix={prefix}
                                    maxLength={maxLengths.user}
                                    value={userName}
                                    onChange={(value) => {
                                        setUserName(value);
                                        setIsUserNameEdited(true);
                                    }}
                                    placeholder={t('wordpress')}
                                    disabled={disabled}
                                    invalid={Boolean(errors.user_name)}
                                />
                                <InputError message={errors.user_name} />
                            </div>
                            <div className="grid content-start gap-2">
                                <Label htmlFor="database-user-password">
                                    {t('Database password')}
                                </Label>
                                <GeneratedPasswordInput
                                    id="database-user-password"
                                    value={password}
                                    onChange={setPassword}
                                    required
                                    placeholder={t('At least 12 characters')}
                                    disabled={disabled}
                                    invalid={Boolean(errors.password)}
                                />
                                <InputError message={errors.password} />
                            </div>
                            <p className="text-xs text-muted-foreground sm:col-span-2">
                                {t(
                                    "Save this password for your app's settings (such as wp-config.php). The panel cannot show it again, but you can change it at any time.",
                                )}
                            </p>
                        </div>
                    )}

                    <div>
                        <Button
                            type="submit"
                            size="lg"
                            disabled={processing || disabled}
                        >
                            {processing ? <Spinner /> : <Database />}
                            {t('Create a database')}
                        </Button>
                    </div>
                </>
            )}
        </Form>
    );
}

function UserForm({
    prefix,
    maxLength,
    databases,
    user,
    onSuccess,
}: {
    prefix: string;
    maxLength: number;
    databases: DatabaseRow[];
    user?: DatabaseUserRow;
    onSuccess: () => void;
}) {
    const [name, setName] = useState('');
    const [password, setPassword] = useState('');
    const [selectedIds, setSelectedIds] = useState<number[]>(
        user?.database_ids ?? [],
    );

    const toggleDatabase = (id: number, isChecked: boolean) =>
        setSelectedIds((current) =>
            isChecked
                ? [...current, id]
                : current.filter((selectedId) => selectedId !== id),
        );

    const form = user ? updateUser.form(user.id) : storeUser.form();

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
                            {user
                                ? t('Edit user :name', { name: user.name })
                                : t('Add a database user')}
                        </DialogTitle>
                        <DialogDescription>
                            {user
                                ? t(
                                      'Leave the password empty to keep the current one.',
                                  )
                                : t(
                                      'The user can only connect from this server (localhost).',
                                  )}
                        </DialogDescription>
                    </DialogHeader>

                    {!user && (
                        <div className="grid gap-2">
                            <Label htmlFor="new-user-name">
                                {t('Database username')}
                            </Label>
                            <PrefixedNameInput
                                id="new-user-name"
                                name="name"
                                prefix={prefix}
                                maxLength={maxLength}
                                value={name}
                                onChange={setName}
                                placeholder={t('app')}
                                invalid={Boolean(errors.name)}
                            />
                            <InputError message={errors.name} />
                        </div>
                    )}

                    <div className="grid gap-2">
                        <Label htmlFor="user-password">
                            {user
                                ? t('New database password')
                                : t('Database password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="user-password"
                            value={password}
                            onChange={setPassword}
                            required={!user}
                            placeholder={
                                user
                                    ? t('Keep the current password')
                                    : t('At least 12 characters')
                            }
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password} />
                    </div>

                    <fieldset className="grid gap-3">
                        <legend className="mb-2 text-sm font-medium">
                            {t('Access to databases')}
                        </legend>
                        {databases.length === 0 ? (
                            <p className="text-sm text-muted-foreground">
                                {t('No databases yet.')}
                            </p>
                        ) : (
                            databases.map((database) => (
                                <div
                                    key={database.id}
                                    className="flex items-center gap-3"
                                >
                                    <Checkbox
                                        id={`access-${database.id}`}
                                        checked={selectedIds.includes(
                                            database.id,
                                        )}
                                        onCheckedChange={(checked) =>
                                            toggleDatabase(
                                                database.id,
                                                checked === true,
                                            )
                                        }
                                    />
                                    <Label
                                        htmlFor={`access-${database.id}`}
                                        className="font-mono font-normal break-all"
                                    >
                                        {database.name}
                                    </Label>
                                </div>
                            ))
                        )}
                        {selectedIds.map((id) => (
                            <input
                                key={id}
                                type="hidden"
                                name="databases[]"
                                value={id}
                            />
                        ))}
                        <InputError message={errors.databases} />
                    </fieldset>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing ? <Spinner /> : <KeyRound />}
                            {user ? t('Save') : t('Add user')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function ConfirmForm({
    form,
    title,
    description,
    confirmLabel,
    errorKey,
    onSuccess,
}: {
    form: ReturnType<typeof destroy.form>;
    title: string;
    description: string;
    confirmLabel: string;
    errorKey: string;
    onSuccess: () => void;
}) {
    return (
        <Form
            {...form}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{title}</DialogTitle>
                        <DialogDescription>{description}</DialogDescription>
                    </DialogHeader>
                    <InputError message={errors[errorKey]} />
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant="destructive"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {confirmLabel}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}
