import { Form, Head } from '@inertiajs/react';
import { Copy } from 'lucide-react';
import type { ReactNode } from 'react';
import { toast } from 'sonner';
import { ConfirmButton } from '@/components/confirm-button';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';
import { destroy, rotate, store } from '@/routes/redis';

// How the line starts that wp-config.php itself says to add settings above.
const WP_CONFIG_END = "/* That's all, stop editing!";

interface Connection {
    host: string;
    port: number;
    password: string;
    prefix: string;
    client: string;
    max_memory_mb: number;
}

export default function RedisIndex({
    enabled,
    connection,
}: {
    enabled: boolean;
    connection: Connection | null;
}) {
    return (
        <>
            <Head title="Redis" />
            <div className="space-y-6">
                <PageHeader
                    title="Redis"
                    description={t(
                        'A Redis cache just for your account, to speed up apps such as Laravel or WordPress. Isolated: only your apps can access it.',
                    )}
                />

                {!enabled || !connection ? (
                    <EnablePanel />
                ) : (
                    <ConnectionPanels connection={connection} />
                )}
            </div>
        </>
    );
}

function EnablePanel() {
    return (
        <Panel
            title={t('Turn on Redis')}
            description={t(
                'Starts one Redis instance for this account, running as your user and reachable only through a private socket. The default memory is 256 MB.',
            )}
        >
            <Form
                {...store.form()}
                options={{ preserveScroll: true }}
                className="flex flex-wrap items-end gap-4"
            >
                {({ processing, errors }) => (
                    <>
                        <div className="space-y-1.5">
                            <Label htmlFor="max_memory_mb">
                                {t('Memory limit (MB)')}
                            </Label>
                            <Input
                                id="max_memory_mb"
                                name="max_memory_mb"
                                type="number"
                                min={16}
                                max={8192}
                                defaultValue={256}
                                className="w-40"
                            />
                        </div>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {t('Turn on Redis')}
                        </Button>
                        <InputError message={errors.max_memory_mb} />
                    </>
                )}
            </Form>
        </Panel>
    );
}

function ConnectionPanels({ connection }: { connection: Connection }) {
    const copy = (value: string, what: string) => {
        void navigator.clipboard?.writeText(value);
        toast.success(t(':what copied.', { what }));
    };

    const envExample = [
        `REDIS_CLIENT=${connection.client}`,
        `REDIS_HOST=${connection.host}`,
        `REDIS_PORT=${connection.port}`,
        `REDIS_PASSWORD=${connection.password}`,
        `REDIS_PREFIX=${connection.prefix}`,
    ].join('\n');

    // What the Redis Object Cache plugin reads. Its keys get the website's own
    // WP_CACHE_KEY_SALT, which wp-config.php of a RAYXO install has.
    const wordpressExample = [
        `define( 'WP_REDIS_SCHEME', 'unix' );`,
        `define( 'WP_REDIS_PATH', '${connection.host}' );`,
        `define( 'WP_REDIS_PASSWORD', '${connection.password}' );`,
    ].join('\n');

    return (
        <>
            <Panel
                title={t('Connection')}
                description={t(
                    'Use these values in your apps. Redis runs without TCP; apps connect through the unix socket below.',
                )}
                action={<StatusBadge status="active" label={t('Active')} />}
            >
                <dl className="grid gap-4 sm:grid-cols-2">
                    <Row
                        label={t('Host (socket)')}
                        value={connection.host}
                        onCopy={copy}
                    />
                    <Row
                        label={t('Port')}
                        value={String(connection.port)}
                        onCopy={copy}
                    />
                    <Row
                        label={t('Redis password')}
                        value={connection.password}
                        onCopy={copy}
                    />
                    <Row
                        label={t('Key prefix')}
                        value={connection.prefix}
                        onCopy={copy}
                    />
                    <Row
                        label={t('Client')}
                        value={connection.client}
                        onCopy={copy}
                    />
                    <Row
                        label={t('Memory limit')}
                        value={`${connection.max_memory_mb} MB`}
                        onCopy={copy}
                    />
                </dl>

                <Example
                    title={t('Example .env (Laravel)')}
                    code={envExample}
                    onCopy={() => copy(envExample, t('.env block'))}
                />
                <Example
                    title={t('Example wp-config.php (WordPress)')}
                    code={wordpressExample}
                    onCopy={() =>
                        copy(wordpressExample, t('wp-config.php block'))
                    }
                >
                    {t(
                        'For the Redis Object Cache plugin. Paste the lines above :line in wp-config.php, then click Enable Object Cache in the plugin. Does wp-config.php have no WP_CACHE_KEY_SALT? Add WP_REDIS_PREFIX too, with a different value for every website.',
                        {
                            line: <code>{WP_CONFIG_END}</code>,
                        },
                    )}
                </Example>
            </Panel>

            <Panel
                title={t('Manage')}
                description={t(
                    "Change the password or turn off this account's cache.",
                )}
            >
                <div className="flex flex-wrap items-center gap-3">
                    <ConfirmButton
                        form={rotate.form()}
                        title={t('Change the Redis password?')}
                        description={t(
                            'RAYXO makes a new password. Apps cannot use Redis until you give them the new one.',
                        )}
                        confirm={t('Change the Redis password')}
                        destructive={false}
                        variant="outline"
                    >
                        {t('Change the Redis password')}
                    </ConfirmButton>
                    <ConfirmButton
                        form={destroy.form()}
                        title={t('Turn off Redis?')}
                        description={t(
                            'Redis stops and everything stored in it is deleted. Apps that still use it may show errors, so turn off their Redis setting first.',
                        )}
                        confirm={t('Turn off Redis')}
                        variant="destructive"
                    >
                        {t('Turn off Redis')}
                    </ConfirmButton>
                </div>
            </Panel>
        </>
    );
}

function Example({
    title,
    code,
    onCopy,
    children,
}: {
    title: string;
    code: string;
    onCopy: () => void;
    children?: ReactNode;
}) {
    return (
        <div className="mt-6 space-y-2">
            <div className="flex items-center justify-between">
                <Label>{title}</Label>
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={onCopy}
                    aria-label={t('Copy :label', { label: title })}
                >
                    <Copy className="size-4" /> {t('Copy')}
                </Button>
            </div>
            <pre className="overflow-x-auto rounded-xl bg-muted p-4 text-xs">
                {code}
            </pre>
            {children && (
                <p className="text-xs text-muted-foreground">{children}</p>
            )}
        </div>
    );
}

function Row({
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
