import { Form, Head, router } from '@inertiajs/react';
import { Check, Copy, KeyRound, Plus, Terminal, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import InputError from '@/components/input-error';
import SettingsCard from '@/components/settings-card';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { useClipboard } from '@/hooks/use-clipboard';
import { formatDate, formatRelative } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { destroy, store } from '@/routes/login-keys';

type LoginKey = {
    id: number;
    name: string;
    prefix: string;
    permissions: string[];
    allowed_ips: string[];
    expires_at: string | null;
    expired: boolean;
    last_used_at: string | null;
    last_used_ip: string | null;
    created_at: string | null;
};

type Props = {
    keys: LoginKey[];
    permissions: string[];
    max_keys: number;
    api_url: string;
};

const permissionLabels: Record<string, TranslationKey> = {
    'accounts:read': tk('View hosting accounts'),
    'accounts:write': tk(
        'Create, suspend and delete hosting accounts, and change their packages and passwords',
    ),
    'accounts:login': tk(
        'Sign in to the panel as a hosting account (SSO, for example from WHMCS)',
    ),
    'packages:read': tk('View packages'),
    'backups:read': tk(
        'View and download hosting account backups (they contain account data and password hashes)',
    ),
    'backups:write': tk('Create hosting account backups'),
    'domains:read': tk('View domains'),
    'domains:write': tk('Add and delete domains'),
    'databases:read': tk('View databases and database users'),
    'databases:write': tk('Create and delete databases and database users'),
    'email:read': tk('View email accounts'),
    'email:write': tk('Create and delete email accounts'),
    'dns:read': tk('View DNS zones and records'),
    'dns:write': tk('Add and delete DNS records'),
};

/** The API's endpoints, with the permission each needs. */
const endpoints: {
    method: string;
    path: string;
    body?: string;
    permission: string | null;
}[] = [
    { method: 'GET', path: '/me', permission: null },
    { method: 'GET', path: '/packages', permission: 'packages:read' },
    {
        method: 'GET',
        path: '/accounts?status=&search=&page=',
        permission: 'accounts:read',
    },
    {
        method: 'GET',
        path: '/accounts/{username}',
        permission: 'accounts:read',
    },
    {
        method: 'POST',
        path: '/accounts',
        body: 'username, name, email, password, domain, package_id',
        permission: 'accounts:write',
    },
    {
        method: 'POST',
        path: '/accounts/{username}/suspend',
        body: 'reason',
        permission: 'accounts:write',
    },
    {
        method: 'POST',
        path: '/accounts/{username}/unsuspend',
        permission: 'accounts:write',
    },
    {
        method: 'PUT',
        path: '/accounts/{username}/package',
        body: 'package_id',
        permission: 'accounts:write',
    },
    {
        method: 'DELETE',
        path: '/accounts/{username}',
        permission: 'accounts:write',
    },
    {
        method: 'PUT',
        path: '/accounts/{username}/password',
        body: 'password',
        permission: 'accounts:write',
    },
    {
        method: 'POST',
        path: '/accounts/{username}/login-link',
        permission: 'accounts:login',
    },
    { method: 'GET', path: '/usage', permission: 'accounts:read' },
    {
        method: 'GET',
        path: '/accounts/{username}/backups',
        permission: 'backups:read',
    },
    {
        method: 'POST',
        path: '/accounts/{username}/backups',
        permission: 'backups:write',
    },
    { method: 'GET', path: '/backups/{id}', permission: 'backups:read' },
    {
        method: 'GET',
        path: '/backups/{id}/download',
        permission: 'backups:read',
    },
    { method: 'GET', path: '/domains', permission: 'domains:read' },
    {
        method: 'POST',
        path: '/domains',
        body: 'domain',
        permission: 'domains:write',
    },
    { method: 'DELETE', path: '/domains/{id}', permission: 'domains:write' },
    { method: 'GET', path: '/databases', permission: 'databases:read' },
    {
        method: 'POST',
        path: '/databases',
        body: 'name, create_user, user_name, password',
        permission: 'databases:write',
    },
    {
        method: 'DELETE',
        path: '/databases/{id}',
        permission: 'databases:write',
    },
    { method: 'GET', path: '/database-users', permission: 'databases:read' },
    {
        method: 'POST',
        path: '/database-users',
        body: 'name, password, databases (id)',
        permission: 'databases:write',
    },
    {
        method: 'DELETE',
        path: '/database-users/{id}',
        permission: 'databases:write',
    },
    { method: 'GET', path: '/mailboxes', permission: 'email:read' },
    {
        method: 'POST',
        path: '/mailboxes',
        body: 'domain_id, local_part, password, quota_mb',
        permission: 'email:write',
    },
    { method: 'DELETE', path: '/mailboxes/{id}', permission: 'email:write' },
    { method: 'GET', path: '/dns/zones', permission: 'dns:read' },
    {
        method: 'POST',
        path: '/dns/zones/{id}/records',
        body: 'type, name, content, ttl, priority',
        permission: 'dns:write',
    },
    { method: 'DELETE', path: '/dns/records/{id}', permission: 'dns:write' },
];

const textareaClass =
    'min-h-20 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 font-mono text-xs shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

export default function LoginKeys({
    keys,
    permissions,
    max_keys,
    api_url,
}: Props) {
    const [created, setCreated] = useState<{
        name: string;
        secret: string;
    } | null>(null);
    const [deleting, setDeleting] = useState<number | null>(null);

    // The new key comes once, as flash data, and is never sent again.
    useEffect(() => {
        return router.on('flash', (event) => {
            const flash = (event as CustomEvent).detail?.flash;

            if (flash?.login_key) {
                setCreated(flash.login_key as { name: string; secret: string });
            }
        });
    }, []);

    const isFull = keys.length >= max_keys;
    const curlExample = `curl -H "Authorization: Bearer rxk_..." \\\n     -H "Accept: application/json" \\\n     ${api_url}/me`;

    return (
        <>
            <Head title={t('Login keys')} />

            {created && (
                <CreatedKey
                    created={created}
                    apiUrl={api_url}
                    onDone={() => setCreated(null)}
                />
            )}

            <SettingsCard
                icon={KeyRound}
                title={t('Login keys')}
                description={`${t('Keys for using the RAYXO API from other apps, such as a billing system. A key works without a password or 2FA, so give it only the permissions it needs, limit its IP addresses, and keep it as safe as a password.')} ${tc('At most :count key.|At most :count keys.', max_keys)}`}
            >
                {keys.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                        {t('No login keys yet.')}
                    </p>
                ) : (
                    <ul className="divide-y rounded-xl border">
                        {keys.map((key) => (
                            <li key={key.id} className="grid gap-2 px-4 py-3">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                    <div className="flex min-w-0 items-center gap-2">
                                        <span className="truncate font-semibold">
                                            {key.name}
                                        </span>
                                        <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                                            {key.prefix}…
                                        </code>
                                        {key.expired && (
                                            <StatusBadge
                                                status="cancelled"
                                                label={t('Expired')}
                                            />
                                        )}
                                    </div>
                                    {deleting === key.id ? (
                                        <div className="flex items-center gap-2">
                                            <span className="text-sm text-muted-foreground">
                                                {t('Delete this key?')}
                                            </span>
                                            <Button
                                                size="sm"
                                                variant="destructive"
                                                onClick={() =>
                                                    router.delete(
                                                        destroy.url(key.id),
                                                        {
                                                            preserveScroll: true,
                                                            onFinish: () =>
                                                                setDeleting(
                                                                    null,
                                                                ),
                                                        },
                                                    )
                                                }
                                            >
                                                {t('Delete')}
                                            </Button>
                                            <Button
                                                size="sm"
                                                variant="ghost"
                                                onClick={() =>
                                                    setDeleting(null)
                                                }
                                            >
                                                {t('Cancel')}
                                            </Button>
                                        </div>
                                    ) : (
                                        <Button
                                            variant="ghost"
                                            size="icon"
                                            aria-label={t(
                                                'Delete login key :name',
                                                { name: key.name },
                                            )}
                                            onClick={() => setDeleting(key.id)}
                                        >
                                            <Trash2 />
                                        </Button>
                                    )}
                                </div>
                                <div className="flex flex-wrap gap-1.5">
                                    {key.permissions.map((permission) => (
                                        <span
                                            key={permission}
                                            className="rounded-full bg-accent px-2 py-0.5 font-mono text-[11px] text-accent-foreground"
                                        >
                                            {permission}
                                        </span>
                                    ))}
                                </div>
                                <p className="text-xs text-muted-foreground">
                                    {key.allowed_ips.length > 0
                                        ? t('Only from :addresses', {
                                              addresses:
                                                  key.allowed_ips.join(', '),
                                          })
                                        : t('From any address')}
                                    {' · '}
                                    {key.expires_at
                                        ? t('valid until :date', {
                                              date: formatDate(key.expires_at),
                                          })
                                        : t('never expires')}
                                    {' · '}
                                    {key.last_used_at
                                        ? t('last used :time from :ip', {
                                              time: formatRelative(
                                                  key.last_used_at,
                                              ),
                                              ip: key.last_used_ip ?? '?',
                                          })
                                        : t('never used')}
                                </p>
                            </li>
                        ))}
                    </ul>
                )}
            </SettingsCard>

            {!isFull && (
                <SettingsCard
                    icon={Plus}
                    title={t('Create login key')}
                    description={t(
                        'The key is shown once, right after it is created; the panel keeps only its fingerprint.',
                    )}
                >
                    <Form
                        {...store.form()}
                        options={{ preserveScroll: true }}
                        resetOnSuccess
                        className="grid gap-5"
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="grid gap-1.5 sm:max-w-sm">
                                    <Label htmlFor="login-key-name">
                                        {t('Name')}
                                    </Label>
                                    <Input
                                        id="login-key-name"
                                        name="name"
                                        required
                                        maxLength={100}
                                        placeholder="WHMCS"
                                    />
                                    <InputError message={errors.name} />
                                </div>

                                <fieldset className="grid gap-2">
                                    <legend className="mb-1 text-sm font-medium">
                                        {t('Permissions')}
                                    </legend>
                                    {permissions.map((permission) => (
                                        <div
                                            key={permission}
                                            className="flex items-start gap-3"
                                        >
                                            <Checkbox
                                                id={`permission-${permission}`}
                                                name="permissions[]"
                                                value={permission}
                                                className="mt-0.5"
                                            />
                                            <Label
                                                htmlFor={`permission-${permission}`}
                                                className="grid gap-0.5 font-normal"
                                            >
                                                <span>
                                                    {permissionLabels[
                                                        permission
                                                    ] === undefined
                                                        ? permission
                                                        : t(
                                                              permissionLabels[
                                                                  permission
                                                              ],
                                                          )}
                                                </span>
                                                <span className="font-mono text-xs text-muted-foreground">
                                                    {permission}
                                                </span>
                                            </Label>
                                        </div>
                                    ))}
                                    <InputError
                                        message={
                                            errors.permissions ??
                                            errors['permissions.0']
                                        }
                                    />
                                </fieldset>

                                <div className="grid gap-1.5">
                                    <Label htmlFor="login-key-ips">
                                        {t('Allowed IP addresses')}
                                    </Label>
                                    <textarea
                                        id="login-key-ips"
                                        name="allowed_ips"
                                        spellCheck={false}
                                        placeholder={
                                            '203.0.113.10\n2001:db8::/48'
                                        }
                                        className={textareaClass}
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            'One address or network per line. Leave it empty to allow any address.',
                                        )}
                                    </p>
                                    <InputError
                                        message={
                                            errors.allowed_ips ??
                                            Object.entries(errors).find(
                                                ([field]) =>
                                                    field.startsWith(
                                                        'allowed_ips.',
                                                    ),
                                            )?.[1]
                                        }
                                    />
                                </div>

                                <div className="grid gap-1.5 sm:max-w-xs">
                                    <Label htmlFor="login-key-expires">
                                        {t('Valid until (optional)')}
                                    </Label>
                                    <Input
                                        id="login-key-expires"
                                        name="expires_at"
                                        type="date"
                                    />
                                    <InputError message={errors.expires_at} />
                                </div>

                                <div>
                                    <Button type="submit" disabled={processing}>
                                        {processing ? (
                                            <Spinner />
                                        ) : (
                                            <KeyRound />
                                        )}
                                        {t('Create login key')}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                </SettingsCard>
            )}

            <SettingsCard
                icon={Terminal}
                title={t('Using the API')}
                description={t(
                    'Send the key as a bearer token. Responses are JSON; invalid input gets a 422 with a message per field, and work on the server (creating accounts, domains, databases) runs in the background: its status shows when it is done.',
                )}
            >
                <pre className="overflow-x-auto rounded-xl border bg-muted/40 p-4 font-mono text-xs">
                    {curlExample}
                </pre>
                <div className="overflow-x-auto rounded-xl border">
                    <table className="w-full text-sm">
                        <tbody className="divide-y">
                            {endpoints
                                .filter(
                                    (endpoint) =>
                                        endpoint.permission === null ||
                                        permissions.includes(
                                            endpoint.permission,
                                        ),
                                )
                                .map((endpoint) => (
                                    <tr
                                        key={`${endpoint.method} ${endpoint.path}`}
                                    >
                                        <td className="px-3 py-2 font-mono text-xs font-semibold whitespace-nowrap">
                                            {endpoint.method}
                                        </td>
                                        <td className="px-3 py-2 font-mono text-xs whitespace-nowrap">
                                            {endpoint.path}
                                        </td>
                                        <td className="px-3 py-2 text-xs text-muted-foreground">
                                            {endpoint.body}
                                        </td>
                                        <td className="px-3 py-2 font-mono text-[11px] whitespace-nowrap text-muted-foreground">
                                            {endpoint.permission}
                                        </td>
                                    </tr>
                                ))}
                        </tbody>
                    </table>
                </div>
            </SettingsCard>
        </>
    );
}

/** The key just made, shown this once. */
function CreatedKey({
    created,
    apiUrl,
    onDone,
}: {
    created: { name: string; secret: string };
    apiUrl: string;
    onDone: () => void;
}) {
    const [copied, copy] = useClipboard();

    return (
        <SettingsCard
            icon={Check}
            title={t('Login key :name created', { name: created.name })}
            description={t(
                'Copy this key now and store it somewhere safe. The panel does not keep it, so it cannot be shown again.',
            )}
            className="border-primary"
        >
            <div className="flex flex-wrap items-center gap-2">
                <code className="min-w-0 flex-1 rounded-lg border bg-muted/40 px-3 py-2 font-mono text-sm break-all">
                    {created.secret}
                </code>
                <Button
                    type="button"
                    variant="outline"
                    onClick={() => copy(created.secret)}
                >
                    {copied ? <Check /> : <Copy />}
                    {copied ? t('Copied') : t('Copy')}
                </Button>
            </div>
            <p className="text-xs text-muted-foreground">
                API: <code className="font-mono">{apiUrl}</code>
            </p>
            <div>
                <Button type="button" variant="secondary" onClick={onDone}>
                    {t("I've saved it")}
                </Button>
            </div>
        </SettingsCard>
    );
}
