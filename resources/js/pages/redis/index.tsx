import { Form, Head } from '@inertiajs/react';
import { Copy } from 'lucide-react';
import { toast } from 'sonner';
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

                <div className="mt-6 space-y-2">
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
                    <p className="text-xs text-muted-foreground">
                        {t(
                            'For WordPress (the Redis Object Cache plugin): use the same host and password, then set the prefix to :prefix.',
                            { prefix: <code>{connection.prefix}</code> },
                        )}
                    </p>
                </div>
            </Panel>

            <Panel
                title={t('Manage')}
                description={t(
                    "Change the password or turn off this account's cache.",
                )}
            >
                <div className="flex flex-wrap items-center gap-3">
                    <Form {...rotate.form()} options={{ preserveScroll: true }}>
                        {({ processing }) => (
                            <Button
                                type="submit"
                                variant="outline"
                                disabled={processing}
                            >
                                {processing && <Spinner />}
                                {t('Change the Redis password')}
                            </Button>
                        )}
                    </Form>
                    <Form
                        {...destroy.form()}
                        options={{ preserveScroll: true }}
                    >
                        {({ processing }) => (
                            <Button
                                type="submit"
                                variant="destructive"
                                disabled={processing}
                            >
                                {processing && <Spinner />}
                                {t('Turn off Redis')}
                            </Button>
                        )}
                    </Form>
                </div>
            </Panel>
        </>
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
