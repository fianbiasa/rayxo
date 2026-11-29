import { Form, Head, Link } from '@inertiajs/react';
import { Check, FileCog, History } from 'lucide-react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { cn } from '@/lib/utils';
import { index, restore, update } from '@/routes/admin/system-files';

type EditableFile = { id: string; path: string };

type OpenFile = EditableFile & {
    content: string;
    /** What the file was when it was read; a save names it. */
    hash: string;
    backups: { id: string; size: number; created_at: string }[];
};

/** What each file is for, in the order the agent lists them. */
function describe(id: string): { title: string; description: string } {
    const php = /^php-(\d\.\d)$/.exec(id);

    if (php) {
        return {
            title: t('PHP :version: all websites', { version: php[1] }),
            description: t(
                'Extra php.ini for the PHP :version pools of every account (not for the panel), read after the system settings. The PHP :version pools restart when it is saved.',
                { version: php[1] },
            ),
        };
    }

    return (
        {
            'nginx-http': {
                title: t('Nginx: http block'),
                description: t(
                    'Additions to the main Nginx configuration, such as gzip or connection limits. Tested with nginx -t before it is used.',
                ),
            },
            'nginx-website': {
                title: t('Nginx: all websites'),
                description: t(
                    "Inserted into every website's server block, such as extra headers or locations. Tested with nginx -t.",
                ),
            },
            'apache-website': {
                title: t('Apache: all websites'),
                description: t(
                    "Inserted into every website's Apache VirtualHost. Tested with apache2ctl configtest.",
                ),
            },
            mariadb: {
                title: 'MariaDB',
                description: t(
                    'MariaDB options in sections such as [mariadbd], for example max_connections. MariaDB restarts; if it fails to start, the old file is put back.',
                ),
            },
            'php-fpm-pool': {
                title: t('PHP-FPM pool template'),
                description: t(
                    "pm, pm.max_children, pm.max_requests and other process settings for every website's pool. Every website is set up again after it is saved.",
                ),
            },
        }[id] ?? { title: id, description: '' }
    );
}

/**
 * The server's configuration files administrators edit: RAYXO's own
 * additions, tested before they are used and backed up.
 */
export default function SystemFilesIndex({
    files,
    file,
}: {
    files: EditableFile[] | null;
    file: OpenFile | null;
}) {
    return (
        <>
            <Head title={t('Config Files')} />

            <PageHeader
                title={t('Config Files')}
                description={t(
                    "RAYXO's own additions to the Nginx, Apache, PHP and MariaDB configuration; setup.sh never overwrites them. Every change is tested first, undone automatically if it is rejected, and the previous version is kept.",
                )}
            />

            {files === null ? (
                <Panel>
                    <p className="text-sm text-muted-foreground">
                        {t(
                            "The agent can't be reached, so the files can't be shown.",
                        )}
                    </p>
                </Panel>
            ) : (
                <div className="grid gap-6 lg:grid-cols-[18rem_1fr]">
                    <Panel flush title={t('Files')}>
                        <nav className="grid gap-1 px-3 pb-3">
                            {files.map((item) => (
                                <Link
                                    key={item.id}
                                    href={index({ query: { file: item.id } })}
                                    preserveScroll
                                    className={cn(
                                        'rounded-xl px-3 py-2 text-sm hover:bg-accent',
                                        file?.id === item.id &&
                                            'bg-accent font-semibold text-accent-foreground',
                                    )}
                                >
                                    {describe(item.id).title}
                                </Link>
                            ))}
                        </nav>
                    </Panel>

                    {file && <Editor key={file.hash} file={file} />}
                </div>
            )}
        </>
    );
}

function Editor({ file }: { file: OpenFile }) {
    const { title, description } = describe(file.id);

    return (
        <div className="grid min-w-0 content-start gap-6">
            <Panel title={title} description={description}>
                <Form
                    {...update.form()}
                    options={{ preserveScroll: true }}
                    className="grid gap-4"
                >
                    {({ processing, errors }) => (
                        <>
                            <input type="hidden" name="file" value={file.id} />
                            <input
                                type="hidden"
                                name="hash"
                                value={file.hash}
                            />
                            <p className="flex items-center gap-2 font-mono text-xs text-muted-foreground">
                                <FileCog className="size-4" />
                                {file.path}
                            </p>
                            <textarea
                                name="content"
                                aria-label={title}
                                defaultValue={file.content}
                                spellCheck={false}
                                rows={20}
                                className="w-full rounded-xl border bg-card p-3 font-mono text-sm leading-relaxed outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                placeholder={t('Empty: no additions.')}
                            />
                            <InputError
                                message={errors.content}
                                className="font-mono text-xs whitespace-pre-wrap"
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
                    'The last ten versions, each saved before a change.',
                )}
            >
                {file.backups.length === 0 ? (
                    <p className="px-6 pb-6 text-sm text-muted-foreground">
                        {t('No previous versions yet.')}
                    </p>
                ) : (
                    <ul className="divide-y">
                        {file.backups.map((backup) => (
                            <li
                                key={backup.id}
                                className="flex flex-wrap items-center gap-3 px-6 py-3 text-sm"
                            >
                                <History className="size-4 text-muted-foreground" />
                                <span>{formatDateTime(backup.created_at)}</span>
                                <span className="text-muted-foreground">
                                    {tc(
                                        ':count byte|:count bytes',
                                        backup.size,
                                    )}
                                </span>
                                <Form
                                    {...restore.form()}
                                    options={{ preserveScroll: true }}
                                    className="ml-auto"
                                >
                                    {({ processing }) => (
                                        <>
                                            <input
                                                type="hidden"
                                                name="file"
                                                value={file.id}
                                            />
                                            <input
                                                type="hidden"
                                                name="backup"
                                                value={backup.id}
                                            />
                                            <input
                                                type="hidden"
                                                name="hash"
                                                value={file.hash}
                                            />
                                            <Button
                                                type="submit"
                                                variant="outline"
                                                size="sm"
                                                disabled={processing}
                                            >
                                                {t('Restore')}
                                            </Button>
                                        </>
                                    )}
                                </Form>
                            </li>
                        ))}
                    </ul>
                )}
            </Panel>
        </div>
    );
}
