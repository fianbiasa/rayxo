import { Form, Head, Link, router, usePoll } from '@inertiajs/react';
import { KeyRound, Plus, Power, Terminal, Trash2 } from 'lucide-react';
import { useEffect } from 'react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { index as ftpIndex } from '@/routes/ftp';
import { update as updateAccess } from '@/routes/ssh/access';
import { destroy as destroyKey, store as storeKey } from '@/routes/ssh/keys';
import { index as terminalIndex } from '@/routes/terminal';

type Access = {
    allowed: boolean;
    enabled: boolean;
    active: boolean;
    pending: boolean;
    error: string | null;
};

type Connection = {
    host: string;
    port: number;
    username: string;
    home: string;
    password_set: boolean;
};

type SshKeyRow = {
    id: number;
    name: string;
    type: string;
    fingerprint: string;
    created_at: string | null;
};

type Props = {
    access: Access;
    connection: Connection;
    keys: SshKeyRow[];
    max_keys: number;
};

const textareaClass =
    'min-h-28 w-full rounded-xl border border-input bg-card px-3.5 py-2.5 font-mono text-xs shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-invalid:border-destructive aria-invalid:ring-destructive/20';

/** What a public key looks like, the placeholder of its field. */
const publicKeyExample = 'ssh-ed25519 AAAA… you@laptop';

/** The command that makes a new key. */
const keygenCommand = 'ssh-keygen -t ed25519';

export default function SshIndex({
    access,
    connection,
    keys,
    max_keys,
}: Props) {
    // Refresh while the agent is still applying a change.
    const { start, stop } = usePoll(
        3000,
        { only: ['access'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (access.pending) {
            start();
        } else {
            stop();
        }
    }, [access.pending, start, stop]);

    return (
        <>
            <Head title="SSH" />

            <PageHeader
                title="SSH"
                description={t(
                    'Shell access to your account, in a separate environment that sees only the server programs and your home folder, and SSH keys to sign in without a password.',
                )}
            />

            <AccessPanel access={access} connection={connection} />

            <KeysPanel keys={keys} maxKeys={max_keys} />
        </>
    );
}

/** Whether the account has a shell, how to connect, and the switch. */
function AccessPanel({
    access,
    connection,
}: {
    access: Access;
    connection: Connection;
}) {
    const status = access.pending
        ? 'pending'
        : access.error !== null
          ? 'failed'
          : access.active
            ? 'active'
            : 'cancelled';
    const sshCommand = `ssh ${connection.username}@${connection.host}`;

    return (
        <Panel
            title={t('SSH access')}
            description={t(
                'Sign in with the account username and the SFTP password, or with one of the SSH keys below.',
            )}
            action={
                <StatusBadge
                    status={status}
                    label={
                        access.pending
                            ? t('Applying')
                            : access.error !== null
                              ? t('Failed')
                              : access.active
                                ? t('Active')
                                : t('Off')
                    }
                />
            }
        >
            <div className="grid gap-6 lg:grid-cols-2">
                <dl className="grid content-start gap-x-8 gap-y-3 text-sm sm:grid-cols-[auto_1fr]">
                    <dt className="text-muted-foreground">{t('Command')}</dt>
                    <dd className="font-mono font-semibold break-all">
                        {sshCommand}
                    </dd>
                    <dt className="text-muted-foreground">{t('Port')}</dt>
                    <dd className="font-mono font-semibold">
                        {connection.port}
                    </dd>
                    <dt className="text-muted-foreground">
                        {t('Home folder')}
                    </dt>
                    <dd className="font-mono font-semibold">
                        {connection.home}
                    </dd>
                    <dt className="text-muted-foreground">
                        {t('SSH password')}
                    </dt>
                    <dd>
                        {connection.password_set
                            ? t('Your SFTP password.')
                            : t(
                                  'Not set yet; set the SFTP password on the :page, or add an SSH key.',
                                  {
                                      page: (
                                          <Link
                                              href={ftpIndex()}
                                              className="font-semibold text-primary hover:underline"
                                          >
                                              {t('FTP page')}
                                          </Link>
                                      ),
                                  },
                              )}
                    </dd>
                </dl>

                <div className="grid content-start gap-4">
                    {!access.allowed && (
                        <p className="rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-100">
                            {access.enabled
                                ? t(
                                      'Your package no longer includes SSH, so your shell has been turned off. SSH keys still work for SFTP.',
                                  )
                                : t(
                                      'Your package does not include SSH. SSH keys still work for signing in over SFTP.',
                                  )}
                        </p>
                    )}
                    {access.pending && (
                        <p className="flex items-center gap-2 text-sm text-muted-foreground">
                            <Spinner />{' '}
                            {t('Changes are being applied to the server…')}
                        </p>
                    )}
                    {!access.pending && access.error !== null && (
                        <p className="text-sm text-destructive-foreground">
                            {access.error !== ''
                                ? t(
                                      'The last change could not be applied: :error',
                                      { error: access.error },
                                  )
                                : t('The last change could not be applied.')}
                        </p>
                    )}

                    {(access.allowed || access.enabled) && (
                        <Form
                            {...updateAccess.form()}
                            options={{ preserveScroll: true }}
                        >
                            {({ processing, errors }) => (
                                <div className="grid gap-2">
                                    <input
                                        type="hidden"
                                        name="enabled"
                                        value={access.enabled ? 0 : 1}
                                    />
                                    <div>
                                        <Button
                                            type="submit"
                                            variant={
                                                access.enabled
                                                    ? 'outline'
                                                    : 'default'
                                            }
                                            disabled={processing}
                                        >
                                            {processing ? (
                                                <Spinner />
                                            ) : (
                                                <Power />
                                            )}
                                            {access.enabled
                                                ? t('Turn off SSH')
                                                : t('Turn on SSH')}
                                        </Button>
                                    </div>
                                    <InputError message={errors.enabled} />
                                </div>
                            )}
                        </Form>
                    )}

                    {access.active && !access.pending && (
                        <div>
                            <Button variant="outline" asChild>
                                <Link href={terminalIndex()}>
                                    <Terminal />
                                    {t('Open the terminal')}
                                </Link>
                            </Button>
                        </div>
                    )}

                    <p className="text-xs text-muted-foreground">
                        {t(
                            'Inside SSH you see only your own home folder; other accounts and most server files are hidden. Available tools include PHP, Composer, WP-CLI, Node.js, Python, Git and the MySQL and PostgreSQL clients. Turning off SSH closes any running sessions.',
                        )}
                    </p>
                </div>
            </div>
        </Panel>
    );
}

/** The public keys that log in to the account, for SSH and SFTP. */
function KeysPanel({ keys, maxKeys }: { keys: SshKeyRow[]; maxKeys: number }) {
    const isFull = keys.length >= maxKeys;

    return (
        <Panel
            title={t('SSH keys')}
            description={`${t('Public keys that may sign in to your account over SSH and SFTP, without a password.')} ${tc('At most :count key.|At most :count keys.', maxKeys)}`}
        >
            <div className="grid gap-5">
                {keys.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                        {t('No keys yet.')}
                    </p>
                ) : (
                    <ul className="divide-y rounded-xl border">
                        {keys.map((key) => (
                            <li
                                key={key.id}
                                className="flex items-center justify-between gap-3 px-4 py-3"
                            >
                                <div className="flex min-w-0 items-start gap-3">
                                    <KeyRound className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                                    <div className="min-w-0">
                                        <p className="truncate font-semibold">
                                            {key.name}
                                        </p>
                                        <p className="truncate font-mono text-xs text-muted-foreground">
                                            {key.type} · {key.fingerprint}
                                        </p>
                                        {key.created_at && (
                                            <p className="text-xs text-muted-foreground">
                                                {t('Added :time', {
                                                    time: formatDateTime(
                                                        key.created_at,
                                                    ),
                                                })}
                                            </p>
                                        )}
                                    </div>
                                </div>
                                <Button
                                    variant="ghost"
                                    size="icon"
                                    aria-label={t('Delete key :name', {
                                        name: key.name,
                                    })}
                                    onClick={() =>
                                        router.delete(destroyKey.url(key.id), {
                                            preserveScroll: true,
                                        })
                                    }
                                >
                                    <Trash2 />
                                </Button>
                            </li>
                        ))}
                    </ul>
                )}

                {!isFull && (
                    <Form
                        {...storeKey.form()}
                        options={{ preserveScroll: true }}
                        resetOnSuccess
                        className="grid gap-3"
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="grid gap-1.5 sm:max-w-sm">
                                    <Label htmlFor="ssh-key-name">
                                        {t('Name')}
                                    </Label>
                                    <Input
                                        id="ssh-key-name"
                                        name="name"
                                        required
                                        maxLength={100}
                                        placeholder={t('Work laptop')}
                                        aria-invalid={
                                            errors.name ? true : undefined
                                        }
                                    />
                                    <InputError message={errors.name} />
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="ssh-public-key">
                                        {t('Public key')}
                                    </Label>
                                    <textarea
                                        id="ssh-public-key"
                                        name="public_key"
                                        required
                                        spellCheck={false}
                                        placeholder={publicKeyExample}
                                        className={textareaClass}
                                        aria-invalid={
                                            errors.public_key ? true : undefined
                                        }
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            'The contents of a .pub file, such as ~/.ssh/id_ed25519.pub. No key yet? Create one with :command. Never paste the private key.',
                                            {
                                                command: (
                                                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono">
                                                        {keygenCommand}
                                                    </code>
                                                ),
                                            },
                                        )}
                                    </p>
                                    <InputError message={errors.public_key} />
                                </div>
                                <div>
                                    <Button type="submit" disabled={processing}>
                                        {processing ? <Spinner /> : <Plus />}
                                        {t('Add key')}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                )}
            </div>
        </Panel>
    );
}
