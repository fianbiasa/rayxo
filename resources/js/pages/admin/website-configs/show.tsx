import { Deferred, Form, Head, Link } from '@inertiajs/react';
import { ArrowLeft, Check, History } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import { t } from '@/lib/i18n';
import { index, update } from '@/routes/admin/website-configs';

type Config = { nginx: string; apache: string };

type Version = Config & {
    id: number;
    created_at: string | null;
    author: string | null;
};

type Props = {
    website: {
        id: number;
        name: string;
        account: string;
        status: string;
        app: 'node' | 'python' | null;
        has_rules: boolean;
    };
    /** The hash is what it was when the page was opened; a save names it. */
    config: Config & { hash: string };
    versions: Version[];
    /** Null when the agent cannot be reached. */
    generated?: Config | null;
};

const editorClass =
    'w-full rounded-xl border bg-card p-3 font-mono text-sm leading-relaxed outline-none focus-visible:ring-2 focus-visible:ring-ring aria-invalid:border-destructive';

const nginxExample = `location /socket {
    proxy_pass http://127.0.0.1:6001;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;
}`;

/** What administrators add to the configuration of one website. */
export default function WebsiteConfigShow({
    website,
    config,
    versions,
    generated,
}: Props) {
    return (
        <>
            <Head
                title={t('Website Config: :website', {
                    website: website.name,
                })}
            />

            <div>
                <Button variant="ghost" size="sm" asChild className="-ml-2">
                    <Link href={index()}>
                        <ArrowLeft /> {t('Website Config')}
                    </Link>
                </Button>
            </div>

            <PageHeader
                title={website.name}
                description={t(
                    'Configuration of your own for this website of account :account. Its owner sees that there is some, but not what it says.',
                    {
                        account: (
                            <code className="font-mono text-foreground">
                                {website.account}
                            </code>
                        ),
                    },
                )}
                actions={
                    <StatusBadge
                        status={website.status}
                        label={
                            website.status === 'pending'
                                ? t('Being applied')
                                : website.status === 'failed'
                                  ? t('Failed to apply')
                                  : undefined
                        }
                    />
                }
            />

            <div className="rounded-2xl border border-amber-300 bg-amber-50 px-5 py-4 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-100">
                <p className="font-semibold">
                    {t('Only add lines you understand.')}
                </p>
                <p className="mt-1">
                    {t(
                        'Nginx and Apache read them as root. The test finds typing errors, not lines that open the server or another account, so do not paste what a customer sends without reading it.',
                    )}
                </p>
                <p className="mt-1">
                    {t(
                        'Backups of the account leave them out: keep a copy if you move the website to another server.',
                    )}
                </p>
            </div>

            <Editor
                key={config.hash}
                website={website}
                config={config}
                versions={versions}
            />

            <Panel
                title={t('The configuration now')}
                description={
                    website.has_rules
                        ? t(
                              'What RAYXO makes for this website, with the Nginx rules of its owner. Your lines are included where it names a custom.* file.',
                          )
                        : t(
                              'What RAYXO makes for this website. Your lines are included where it names a custom.* file.',
                          )
                }
            >
                <Deferred
                    data="generated"
                    fallback={<Skeleton className="h-40 w-full rounded-xl" />}
                >
                    <Generated generated={generated} app={website.app} />
                </Deferred>
            </Panel>
        </>
    );
}

function Editor({
    website,
    config,
    versions,
}: Pick<Props, 'website' | 'config' | 'versions'>) {
    const [nginx, setNginx] = useState(config.nginx);
    const [apache, setApache] = useState(config.apache);

    return (
        <>
            <Panel
                title={t('Your configuration')}
                description={t(
                    'RAYXO tests it with both servers and undoes it when one of them refuses it, so the website keeps working. Empty fields add nothing.',
                )}
            >
                <Form
                    {...update.form(website.id)}
                    options={{ preserveScroll: true }}
                    transform={() => ({ nginx, apache, hash: config.hash })}
                    className="grid gap-5"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-2">
                                <Label htmlFor="nginx">Nginx</Label>
                                <p className="text-sm text-muted-foreground">
                                    {t(
                                        "Inside the website's server block, before its other locations.",
                                    )}
                                </p>
                                <textarea
                                    id="nginx"
                                    value={nginx}
                                    onChange={(event) =>
                                        setNginx(event.target.value)
                                    }
                                    spellCheck={false}
                                    rows={14}
                                    className={editorClass}
                                    aria-invalid={
                                        errors.nginx ? true : undefined
                                    }
                                    placeholder={nginxExample}
                                />
                                <InputError message={errors.nginx} />
                            </div>

                            <div className="grid gap-2">
                                <Label htmlFor="apache">Apache</Label>
                                <p className="text-sm text-muted-foreground">
                                    {website.app === null
                                        ? t(
                                              "At the end of the website's VirtualHost, which runs its PHP.",
                                          )
                                        : t(
                                              'This website runs an app, which Nginx reaches without Apache. These lines only count once it runs PHP again.',
                                          )}
                                </p>
                                <textarea
                                    id="apache"
                                    value={apache}
                                    onChange={(event) =>
                                        setApache(event.target.value)
                                    }
                                    spellCheck={false}
                                    rows={8}
                                    className={editorClass}
                                    aria-invalid={
                                        errors.apache ? true : undefined
                                    }
                                />
                                <InputError message={errors.apache} />
                            </div>

                            <InputError
                                message={errors.config ?? errors.hash}
                                className="font-mono text-xs break-words whitespace-pre-wrap"
                            />
                            <div>
                                <Button type="submit" disabled={processing}>
                                    {processing ? <Spinner /> : <Check />}
                                    {t('Test and save')}
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            </Panel>

            <Panel
                flush
                title={t('Previous versions')}
                description={t(
                    'The last ten. Opening one puts it in the fields above; it is used once you save it.',
                )}
            >
                {versions.length === 0 ? (
                    <p className="px-6 pb-6 text-sm text-muted-foreground">
                        {t('No previous versions yet.')}
                    </p>
                ) : (
                    <ul className="divide-y">
                        {versions.map((version) => (
                            <li
                                key={version.id}
                                className="flex flex-wrap items-center gap-3 px-6 py-3 text-sm"
                            >
                                <History className="size-4 text-muted-foreground" />
                                {version.created_at !== null && (
                                    <span>
                                        {formatDateTime(version.created_at)}
                                    </span>
                                )}
                                <span className="text-muted-foreground">
                                    {[version.author, summary(version)]
                                        .filter(Boolean)
                                        .join(' · ')}
                                </span>
                                <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    className="ml-auto"
                                    onClick={() => {
                                        setNginx(version.nginx);
                                        setApache(version.apache);
                                        document
                                            .getElementById('nginx')
                                            ?.focus();
                                    }}
                                >
                                    {t('Open')}
                                </Button>
                            </li>
                        ))}
                    </ul>
                )}
            </Panel>
        </>
    );
}

/** Which servers a version adds to. */
function summary(version: Config): string {
    const servers = [
        version.nginx !== '' && 'Nginx',
        version.apache !== '' && 'Apache',
    ].filter(Boolean);

    return servers.length === 0 ? t('Empty') : servers.join(', ');
}

function Generated({
    generated,
    app,
}: {
    generated: Config | null | undefined;
    app: Props['website']['app'];
}) {
    if (!generated) {
        return (
            <p className="text-sm text-muted-foreground">
                {t(
                    "The agent can't be reached, so the configuration can't be shown.",
                )}
            </p>
        );
    }

    return (
        <div className="grid gap-4">
            {(
                [
                    ['Nginx', generated.nginx],
                    ['Apache', generated.apache],
                ] as const
            ).map(([server, content]) =>
                content === '' ? (
                    <p key={server} className="text-sm text-muted-foreground">
                        {server === 'Apache' && app !== null
                            ? t(
                                  'Apache has no part in this website while it runs an app.',
                              )
                            : t(
                                  ':server has no configuration for this website yet.',
                                  { server },
                              )}
                    </p>
                ) : (
                    <details key={server} className="group">
                        <summary className="cursor-pointer text-sm font-semibold">
                            {server}
                        </summary>
                        <pre className="mt-2 max-h-[32rem] overflow-auto rounded-xl border bg-muted/40 p-3 font-mono text-xs leading-relaxed">
                            {content}
                        </pre>
                    </details>
                ),
            )}
        </div>
    );
}
