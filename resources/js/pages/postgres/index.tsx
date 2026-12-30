import { Form, Head, useForm } from '@inertiajs/react';
import {
    Copy,
    Database as DatabaseIcon,
    Download,
    KeyRound,
} from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import { ConfirmButton } from '@/components/confirm-button';
import {
    DatabaseCount,
    databaseLimitReached,
    DatabaseLimitNote,
} from '@/components/database-limit';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { AffixInput } from '@/components/affix-input';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatBytes } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import type { AccountLimits } from '@/types';
import { destroy, exportMethod, importMethod, store } from '@/routes/postgres';
import {
    destroy as destroyRole,
    rotate,
    store as storeRole,
} from '@/routes/postgres-users';

interface PgDatabase {
    id: number;
    name: string;
    status: string;
    size_bytes: number | null;
    users: string[];
    import_status: string | null;
    import_error: string | null;
}

interface PgRole {
    id: number;
    name: string;
    status: string;
    password: string;
    database_ids: number[];
}

interface Props {
    databases: PgDatabase[];
    postgres_users: PgRole[];
    prefix: string;
    max_lengths: { database: number; user: number };
    limits: AccountLimits;
    connection: { host: string; port: number };
}

const STATUS: Record<
    string,
    {
        status: 'active' | 'pending' | 'neutral' | 'error';
        label: TranslationKey;
    }
> = {
    active: { status: 'active', label: tk('Active') },
    pending: { status: 'pending', label: tk('Setting up…') },
    deleting: { status: 'neutral', label: tk('Deleting…') },
    failed: { status: 'error', label: tk('Failed') },
};

function statusOf(value: string) {
    const known = STATUS[value];

    return known === undefined
        ? { status: 'neutral' as const, label: value }
        : { status: known.status, label: t(known.label) };
}

export default function PostgresIndex({
    databases,
    postgres_users,
    prefix,
    max_lengths,
    limits,
    connection,
}: Props) {
    return (
        <>
            <Head title="PostgreSQL" />
            <div className="space-y-6">
                <PageHeader
                    title="PostgreSQL"
                    description={t(
                        "PostgreSQL databases for your account's apps. Each database has its own owner role; apps connect over 127.0.0.1 with the password below.",
                    )}
                />

                <DatabasesPanel
                    databases={databases}
                    prefix={prefix}
                    maxLength={max_lengths.database}
                    limits={limits}
                />
                <RolesPanel
                    roles={postgres_users}
                    databases={databases}
                    prefix={prefix}
                    maxLength={max_lengths.user}
                    connection={connection}
                />
            </div>
        </>
    );
}

function DatabasesPanel({
    databases,
    prefix,
    maxLength,
    limits,
}: {
    databases: PgDatabase[];
    prefix: string;
    maxLength: number;
    limits: AccountLimits;
}) {
    return (
        <Panel
            title={t('Databases')}
            description={t(
                'Create a PostgreSQL database, download its dump, or run an SQL file in it.',
            )}
            action={<DatabaseCount limits={limits} />}
        >
            <CreateDatabaseForm
                prefix={prefix}
                maxLength={maxLength}
                disabled={databaseLimitReached(limits)}
            />
            <DatabaseLimitNote limits={limits} />

            {databases.length === 0 ? (
                <p className="mt-6 text-sm text-muted-foreground">
                    {t('No databases yet.')}
                </p>
            ) : (
                <ul className="mt-6 divide-y rounded-xl border">
                    {databases.map((database) => (
                        <DatabaseRow key={database.id} database={database} />
                    ))}
                </ul>
            )}
        </Panel>
    );
}

function CreateDatabaseForm({
    prefix,
    maxLength,
    disabled,
}: {
    prefix: string;
    maxLength: number;
    disabled: boolean;
}) {
    const form = useForm<{
        name: string;
        create_user: boolean;
        user_name: string;
    }>({
        name: '',
        create_user: true,
        user_name: '',
    });

    const submit = (event: React.FormEvent) => {
        event.preventDefault();
        form.post(store.url(), {
            preserveScroll: true,
            onSuccess: () => form.reset(),
        });
    };

    return (
        <form onSubmit={submit} className="space-y-4">
            <div className="flex flex-wrap items-end gap-4">
                <div className="space-y-1.5">
                    <Label htmlFor="name">{t('Database name')}</Label>
                    <AffixInput
                        id="name"
                        prefix={prefix}
                        maxLength={maxLength}
                        value={form.data.name}
                        onChange={(event) =>
                            form.setData('name', event.target.value)
                        }
                        className="w-56"
                    />
                    <InputError message={form.errors.name} />
                </div>
                <Button type="submit" disabled={form.processing || disabled}>
                    {form.processing && <Spinner />}
                    {t('Create a database')}
                </Button>
            </div>
            <label className="flex items-center gap-2 text-sm">
                <Checkbox
                    checked={form.data.create_user}
                    onCheckedChange={(checked) =>
                        form.setData('create_user', checked === true)
                    }
                />
                {t('Also create an owner role')}
            </label>
            {form.data.create_user && (
                <div className="space-y-1.5">
                    <Label htmlFor="user_name">{t('Role name')}</Label>
                    <AffixInput
                        id="user_name"
                        prefix={prefix}
                        maxLength={maxLength}
                        value={form.data.user_name}
                        onChange={(event) =>
                            form.setData('user_name', event.target.value)
                        }
                        className="w-56"
                    />
                    <InputError message={form.errors.user_name} />
                    <p className="text-xs text-muted-foreground">
                        {t(
                            "The role's password is generated automatically and appears in the role list.",
                        )}
                    </p>
                </div>
            )}
        </form>
    );
}

function DatabaseRow({ database }: { database: PgDatabase }) {
    const [importing, setImporting] = useState(false);
    const badge = statusOf(database.status);

    return (
        <li className="flex flex-wrap items-center justify-between gap-3 p-4">
            <div className="min-w-0">
                <div className="flex items-center gap-2">
                    <DatabaseIcon className="size-4 text-muted-foreground" />
                    <span className="font-medium">{database.name}</span>
                    <StatusBadge status={badge.status} label={badge.label} />
                </div>
                <p className="mt-1 text-xs text-muted-foreground">
                    {formatBytes(database.size_bytes ?? 0)}
                    {database.users.length > 0 && (
                        <>
                            {' · '}
                            {tc(
                                'owner: :names|owners: :names',
                                database.users.length,
                                { names: database.users.join(', ') },
                            )}
                        </>
                    )}
                    {database.import_status === 'running' && (
                        <> · {t('import running…')}</>
                    )}
                    {database.import_status === 'failed' && (
                        <>
                            {' · '}
                            {t('import failed: :error', {
                                error: database.import_error,
                            })}
                        </>
                    )}
                </p>
            </div>
            <div className="flex items-center gap-2">
                <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => setImporting((value) => !value)}
                >
                    {t('Import')}
                </Button>
                <Button asChild variant="outline" size="sm">
                    <a href={exportMethod.url(database.id)}>
                        <Download className="size-4" /> {t('Export')}
                    </a>
                </Button>
                <ConfirmButton
                    form={destroy.form(database.id)}
                    title={t('Delete database :name?', { name: database.name })}
                    description={t(
                        'Every table and all data in it are gone. Only a backup or an export brings them back.',
                    )}
                    confirm={t('Delete database')}
                    variant="destructive"
                    size="sm"
                >
                    {t('Delete')}
                </ConfirmButton>
            </div>
            {importing && (
                <Form
                    {...importMethod.form(database.id)}
                    options={{ preserveScroll: true }}
                    className="flex w-full flex-wrap items-end gap-3 border-t pt-3"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="space-y-1.5">
                                <Label htmlFor={`path-${database.id}`}>
                                    {t(
                                        'Path to the SQL file in your home folder (e.g. backup.sql or backup.sql.gz)',
                                    )}
                                </Label>
                                <Input
                                    id={`path-${database.id}`}
                                    name="path"
                                    placeholder="backup.sql"
                                    className="w-80"
                                />
                                <InputError message={errors.path} />
                            </div>
                            <Button
                                type="submit"
                                variant="outline"
                                disabled={processing}
                            >
                                {processing && <Spinner />}
                                {t('Run import')}
                            </Button>
                        </>
                    )}
                </Form>
            )}
        </li>
    );
}

function RolesPanel({
    roles,
    databases,
    prefix,
    maxLength,
    connection,
}: {
    roles: PgRole[];
    databases: PgDatabase[];
    prefix: string;
    maxLength: number;
    connection: { host: string; port: number };
}) {
    return (
        <Panel
            title={t('Roles')}
            description={t(
                'PostgreSQL roles that own databases. Their passwords are shown here for your apps to use.',
            )}
        >
            <CreateRoleForm
                databases={databases}
                prefix={prefix}
                maxLength={maxLength}
            />

            {roles.length === 0 ? (
                <p className="mt-6 text-sm text-muted-foreground">
                    {t('No roles yet.')}
                </p>
            ) : (
                <ul className="mt-6 divide-y rounded-xl border">
                    {roles.map((role) => (
                        <RoleRow
                            key={role.id}
                            role={role}
                            databases={databases}
                            connection={connection}
                        />
                    ))}
                </ul>
            )}
        </Panel>
    );
}

function CreateRoleForm({
    databases,
    prefix,
    maxLength,
}: {
    databases: PgDatabase[];
    prefix: string;
    maxLength: number;
}) {
    const form = useForm<{ name: string; databases: number[] }>({
        name: '',
        databases: [],
    });

    const toggle = (id: number, checked: boolean) => {
        form.setData(
            'databases',
            checked
                ? [...form.data.databases, id]
                : form.data.databases.filter((value) => value !== id),
        );
    };

    const submit = (event: React.FormEvent) => {
        event.preventDefault();
        form.post(storeRole.url(), {
            preserveScroll: true,
            onSuccess: () => form.reset(),
        });
    };

    return (
        <form onSubmit={submit} className="space-y-4">
            <div className="flex flex-wrap items-end gap-4">
                <div className="space-y-1.5">
                    <Label htmlFor="role_name">{t('Role name')}</Label>
                    <AffixInput
                        id="role_name"
                        prefix={prefix}
                        maxLength={maxLength}
                        value={form.data.name}
                        onChange={(event) =>
                            form.setData('name', event.target.value)
                        }
                        className="w-56"
                    />
                    <InputError message={form.errors.name} />
                </div>
                <Button type="submit" disabled={form.processing}>
                    {form.processing && <Spinner />}
                    {t('Create a role')}
                </Button>
            </div>
            {databases.length > 0 && (
                <div className="space-y-1.5">
                    <Label>{t('Owned databases')}</Label>
                    <div className="flex flex-wrap gap-3">
                        {databases.map((database) => (
                            <label
                                key={database.id}
                                className="flex items-center gap-2 text-sm"
                            >
                                <Checkbox
                                    checked={form.data.databases.includes(
                                        database.id,
                                    )}
                                    onCheckedChange={(checked) =>
                                        toggle(database.id, checked === true)
                                    }
                                />
                                {database.name}
                            </label>
                        ))}
                    </div>
                    <InputError message={form.errors.databases} />
                </div>
            )}
        </form>
    );
}

function RoleRow({
    role,
    databases,
    connection,
}: {
    role: PgRole;
    databases: PgDatabase[];
    connection: { host: string; port: number };
}) {
    const [open, setOpen] = useState(false);
    const badge = statusOf(role.status);
    const owned = databases.filter((database) =>
        role.database_ids.includes(database.id),
    );
    const firstDb = owned[0]?.name ?? '';

    const copy = (value: string, what: string) => {
        void navigator.clipboard?.writeText(value);
        toast.success(t(':what copied.', { what }));
    };

    const envExample = [
        'DB_CONNECTION=pgsql',
        `DB_HOST=${connection.host}`,
        `DB_PORT=${connection.port}`,
        `DB_DATABASE=${firstDb}`,
        `DB_USERNAME=${role.name}`,
        `DB_PASSWORD=${role.password}`,
    ].join('\n');

    return (
        <li className="p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-2">
                    <KeyRound className="size-4 text-muted-foreground" />
                    <span className="font-medium">{role.name}</span>
                    <StatusBadge status={badge.status} label={badge.label} />
                </div>
                <div className="flex items-center gap-2">
                    <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => setOpen((value) => !value)}
                    >
                        {t('Connection')}
                    </Button>
                    <ConfirmButton
                        form={rotate.form(role.id)}
                        title={t('Change the password of :name?', {
                            name: role.name,
                        })}
                        description={t(
                            'RAYXO makes a new password. Apps that use this role cannot connect until you give them the new one.',
                        )}
                        confirm={t('Change the role password')}
                        destructive={false}
                        variant="outline"
                        size="sm"
                    >
                        {t('Change the role password')}
                    </ConfirmButton>
                    <ConfirmButton
                        form={destroyRole.form(role.id)}
                        title={t('Delete role :name?', { name: role.name })}
                        description={t(
                            'Apps that use this role can no longer connect. Its databases stay, but their tables then belong to the server and a new role cannot use them: export the databases first if you still need them.',
                        )}
                        confirm={t('Delete role')}
                        variant="destructive"
                        size="sm"
                    >
                        {t('Delete')}
                    </ConfirmButton>
                </div>
            </div>
            {owned.length > 0 && (
                <p className="mt-1 text-xs text-muted-foreground">
                    {t('Owns: :databases', {
                        databases: owned
                            .map((database) => database.name)
                            .join(', '),
                    })}
                </p>
            )}
            {open && (
                <div className="mt-3 space-y-2 border-t pt-3">
                    <div className="grid gap-3 sm:grid-cols-2">
                        <ConnRow
                            label={t('Host')}
                            value={connection.host}
                            onCopy={copy}
                        />
                        <ConnRow
                            label={t('Port')}
                            value={String(connection.port)}
                            onCopy={copy}
                        />
                        <ConnRow
                            label={t('Role')}
                            value={role.name}
                            onCopy={copy}
                        />
                        <ConnRow
                            label={t('Role password')}
                            value={role.password}
                            onCopy={copy}
                        />
                    </div>
                    <div className="flex items-center justify-between">
                        <Label>{t('Example .env (Laravel)')}</Label>
                        <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={() => copy(envExample, t('.env block'))}
                        >
                            <Copy className="size-4" /> {t('Copy')}
                        </Button>
                    </div>
                    <pre className="overflow-x-auto rounded-xl bg-muted p-4 text-xs">
                        {envExample}
                    </pre>
                </div>
            )}
        </li>
    );
}

function ConnRow({
    label,
    value,
    onCopy,
}: {
    label: string;
    value: string;
    onCopy: (value: string, what: string) => void;
}) {
    return (
        <div className="space-y-1">
            <dt className="text-xs font-medium text-muted-foreground">
                {label}
            </dt>
            <dd className="flex items-center gap-2">
                <code className="min-w-0 flex-1 truncate rounded-md bg-muted px-2 py-1 text-sm">
                    {value}
                </code>
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => onCopy(value, label)}
                    aria-label={t('Copy :label', { label })}
                >
                    <Copy className="size-4" />
                </Button>
            </dd>
        </div>
    );
}
