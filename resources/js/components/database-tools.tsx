import { Form, router, useHttp } from '@inertiajs/react';
import { FileUp, Globe, Plus, Trash2, Wrench } from 'lucide-react';
import type { FormEvent } from 'react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import {
    DialogClose,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { uploadFile } from '@/lib/file-manager';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import {
    destroy as destroyRemoteHost,
    store as storeRemoteHost,
} from '@/routes/database-remote-hosts';
import { importMethod as importRoute, maintenance } from '@/routes/databases';
import { upload } from '@/routes/files';

export type RemoteAccess = {
    enabled: boolean;
    host: string | null;
    hosts: { id: number; host: string }[];
    max: number;
};

/**
 * The hosts besides the server the account's database users may connect
 * from, with how to connect from them.
 */
export function RemoteAccessPanel({ remote }: { remote: RemoteAccess }) {
    return (
        <Panel
            title={t('Remote access')}
            description={`${t('Allow apps on other computers or servers to connect to your databases, using the same database users.')} ${tc('At most :count host.|At most :count hosts.', remote.max)}`}
        >
            <div className="grid gap-5">
                {!remote.enabled && (
                    <p className="rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-100">
                        {t(
                            'The administrator has not opened remote database access yet. Hosts added here can only connect once it is open.',
                        )}
                    </p>
                )}

                <Form
                    {...storeRemoteHost.form()}
                    options={{ preserveScroll: true }}
                    resetOnSuccess
                    className="flex flex-wrap items-start gap-3"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid min-w-64 flex-1 gap-1.5">
                                <Input
                                    name="host"
                                    required
                                    maxLength={64}
                                    placeholder={t(
                                        '203.0.113.7, 192.168.1.0/24 or %',
                                    )}
                                    aria-label={t('Host')}
                                    className="font-mono"
                                    aria-invalid={
                                        errors.host ? true : undefined
                                    }
                                />
                                <InputError message={errors.host} />
                            </div>
                            <Button disabled={processing}>
                                {processing ? <Spinner /> : <Plus />}
                                {t('Allow')}
                            </Button>
                        </>
                    )}
                </Form>

                {remote.hosts.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                        {t(
                            'None yet; databases can only be used from this server.',
                        )}
                    </p>
                ) : (
                    <ul className="divide-y rounded-xl border">
                        {remote.hosts.map((host) => (
                            <li
                                key={host.id}
                                className="flex items-center justify-between gap-3 px-4 py-2"
                            >
                                <span className="flex items-center gap-2 font-mono text-sm">
                                    <Globe className="size-4 text-muted-foreground" />
                                    {host.host === '%'
                                        ? t('% (any host)')
                                        : host.host}
                                </span>
                                <Button
                                    variant="ghost"
                                    size="icon"
                                    aria-label={t('Remove :host', {
                                        host: host.host,
                                    })}
                                    onClick={() =>
                                        router.delete(
                                            destroyRemoteHost.url(host.id),
                                            { preserveScroll: true },
                                        )
                                    }
                                >
                                    <Trash2 />
                                </Button>
                            </li>
                        ))}
                    </ul>
                )}

                {remote.host && (
                    <p className="text-sm text-muted-foreground">
                        {t(
                            "From outside, connect to :host on port 3306. That port may also need to be opened in the VPS provider's firewall.",
                            {
                                host: (
                                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-foreground">
                                        {remote.host}
                                    </code>
                                ),
                            },
                        )}
                    </p>
                )}
            </div>
        </Panel>
    );
}

/**
 * Upload a .sql or .sql.gz file and run it in the database, as the
 * account. The file goes to ~/tmp first and is removed after the import.
 */
export function DatabaseImportForm({
    database,
    chunkBytes,
    onSuccess,
}: {
    database: { id: number; name: string };
    chunkBytes: number;
    onSuccess: () => void;
}) {
    const [file, setFile] = useState<File | null>(null);
    const [progress, setProgress] = useState<number | null>(null);
    const [error, setError] = useState<string | null>(null);

    const submit = async (event: FormEvent) => {
        event.preventDefault();

        if (file === null) {
            return;
        }

        const extension = file.name.toLowerCase().endsWith('.gz')
            ? '.sql.gz'
            : '.sql';
        const path = `tmp/rayxo-import-${crypto.randomUUID()}${extension}`;

        setError(null);
        setProgress(0);

        try {
            await uploadFile({
                url: upload.url(),
                file,
                path,
                overwrite: true,
                chunkBytes,
                onProgress: setProgress,
            });
        } catch (exception) {
            setProgress(null);
            setError(
                exception instanceof Error
                    ? exception.message
                    : t('Upload failed.'),
            );

            return;
        }

        router.post(
            importRoute.url(database.id),
            { path },
            {
                preserveScroll: true,
                onSuccess,
                onError: (errors) => {
                    setProgress(null);
                    setError(Object.values(errors)[0] ?? t('Import failed.'));
                },
            },
        );
    };

    return (
        <form onSubmit={submit} className="grid gap-5">
            <DialogHeader>
                <DialogTitle>
                    {t('Import into :name', { name: database.name })}
                </DialogTitle>
                <DialogDescription>
                    {t(
                        'A .sql or .sql.gz file (such as an export from phpMyAdmin or mysqldump). It runs in this database and can overwrite tables with the same names.',
                    )}
                </DialogDescription>
            </DialogHeader>

            <div className="grid gap-2">
                <Label htmlFor="import-file">{t('File')}</Label>
                <Input
                    id="import-file"
                    type="file"
                    accept=".sql,.gz,application/sql,application/gzip"
                    required
                    onChange={(event) =>
                        setFile(event.target.files?.[0] ?? null)
                    }
                />
                {progress !== null && (
                    <div className="h-2 overflow-hidden rounded-full bg-muted">
                        <div
                            className="h-full bg-primary transition-all"
                            style={{ width: `${Math.round(progress * 100)}%` }}
                        />
                    </div>
                )}
                <InputError message={error ?? undefined} />
            </div>

            <DialogFooter className="gap-2">
                <DialogClose asChild>
                    <Button type="button" variant="secondary">
                        {t('Cancel')}
                    </Button>
                </DialogClose>
                <Button
                    type="submit"
                    disabled={file === null || progress !== null}
                >
                    {progress !== null ? <Spinner /> : <FileUp />}
                    {progress !== null && progress < 1
                        ? t('Uploading :percent%', {
                              percent: Math.round(progress * 100),
                          })
                        : t('Import')}
                </Button>
            </DialogFooter>
        </form>
    );
}

const operations: {
    value: string;
    label: TranslationKey;
    description: TranslationKey;
}[] = [
    {
        value: 'check',
        label: tk('Check'),
        description: tk('Check whether any tables are damaged.'),
    },
    {
        value: 'repair',
        label: tk('Repair'),
        description: tk(
            'Repair damaged MyISAM/Aria tables; InnoDB tables repair themselves.',
        ),
    },
    {
        value: 'optimize',
        label: tk('Optimize'),
        description: tk('Tidy up the tables and reclaim unused space.'),
    },
    {
        value: 'analyze',
        label: tk('Analyze'),
        description: tk('Update the index statistics so queries run faster.'),
    },
];

/** Check, repair, optimize or analyze the tables of a database. */
export function DatabaseMaintenanceForm({
    database,
}: {
    database: { id: number; name: string };
}) {
    const http = useHttp<{ operation: string }, { lines: string[] }>({
        operation: 'check',
    });
    const [lines, setLines] = useState<string[] | null>(null);

    const run = async () => {
        setLines(null);

        try {
            const response = await http.post(maintenance.url(database.id));

            setLines(response?.lines ?? []);
        } catch {
            // What went wrong is in http.errors.
        }
    };

    return (
        <div className="grid gap-5">
            <DialogHeader>
                <DialogTitle>
                    {t('Check the tables of :name', { name: database.name })}
                </DialogTitle>
                <DialogDescription>
                    {t(
                        'Runs on every table of this database. On a large database it can take a few minutes.',
                    )}
                </DialogDescription>
            </DialogHeader>

            <div className="grid gap-2 sm:grid-cols-2">
                {operations.map((option) => (
                    <label
                        key={option.value}
                        className="flex cursor-pointer items-start gap-3 rounded-xl border px-3 py-2.5 text-sm has-[:checked]:border-primary has-[:checked]:bg-primary/5"
                    >
                        <input
                            type="radio"
                            name="operation"
                            value={option.value}
                            checked={http.data.operation === option.value}
                            onChange={() =>
                                http.setData('operation', option.value)
                            }
                            className="mt-1 accent-primary"
                        />
                        <span className="grid gap-0.5">
                            <span className="font-medium">
                                {t(option.label)}
                            </span>
                            <span className="text-xs text-muted-foreground">
                                {t(option.description)}
                            </span>
                        </span>
                    </label>
                ))}
            </div>

            <InputError message={http.errors.operation} />

            {lines !== null && (
                <pre className="max-h-64 overflow-auto rounded-xl bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                    {lines.length === 0 ? t('No tables.') : lines.join('\n')}
                </pre>
            )}

            <DialogFooter className="gap-2">
                <DialogClose asChild>
                    <Button type="button" variant="secondary">
                        {t('Close')}
                    </Button>
                </DialogClose>
                <Button onClick={run} disabled={http.processing}>
                    {http.processing ? <Spinner /> : <Wrench />}
                    {t('Run')}
                </Button>
            </DialogFooter>
        </div>
    );
}
