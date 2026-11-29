import { Head, Link, router, usePoll } from '@inertiajs/react';
import { ArrowLeftRight, FileArchive, PlugZap, Send } from 'lucide-react';
import { useEffect, useState } from 'react';
import { BackupChoice } from '@/components/backup-restore-dialog';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';
import { connect, store } from '@/routes/admin/transfers';
import { index as importsIndex } from '@/routes/admin/transfers/imports';

type Transfer = {
    id: number;
    username: string;
    source: string;
    status: string;
    error: string | null;
    skipped: string[];
    created_at: string | null;
};

type SourceAccount = {
    username: string;
    domain: string | null;
    package: string | null;
    status: string;
    taken: boolean;
};

type Source = {
    source: { username: string; role: string };
    accounts: SourceAccount[];
};

type Props = {
    transfers: Transfer[];
    going: boolean;
    permissions: string[];
};

const statusLabels: Record<string, TranslationKey> = {
    queued: tk('Queued'),
    backing_up: tk('Backing up on the source server'),
    downloading: tk('Downloading'),
    restoring: tk('Restoring the contents'),
    completed: tk('Completed'),
    failed: tk('Failed'),
};

export default function Transfers({ transfers, going }: Props) {
    const [form, setForm] = useState({
        source_url: '',
        api_key: '',
        verify_tls: true,
    });
    const [source, setSource] = useState<Source | null>(null);
    const [chosen, setChosen] = useState<string[]>([]);
    const [processing, setProcessing] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});

    usePoll(5000, { only: ['transfers', 'going'] }, { autoStart: going });

    // The other panel's accounts come once, as flash data.
    useEffect(() => {
        return router.on('flash', (event) => {
            const flash = (event as CustomEvent).detail?.flash;

            if (flash?.transfer_source) {
                const found = flash.transfer_source as Source;
                setSource(found);
                setChosen(
                    found.accounts
                        .filter((account) => !account.taken)
                        .map((account) => account.username),
                );
            }
        });
    }, []);

    const submit = (url: string, data: Record<string, unknown>) => {
        setProcessing(true);
        setErrors({});
        router.post(
            url,
            { ...form, ...data },
            {
                preserveScroll: true,
                onSuccess: () => {
                    if (url === store.url()) {
                        setSource(null);
                        setChosen([]);
                    }
                },
                onError: (failed) => setErrors(failed),
                onFinish: () => setProcessing(false),
            },
        );
    };

    const free = source?.accounts.filter((account) => !account.taken) ?? [];

    return (
        <>
            <Head title={t('Transfers')} />

            <PageHeader
                title={t('Transfers')}
                description={t(
                    'Move hosting accounts from another RAYXO server to this server.',
                )}
                actions={
                    <Button variant="outline" asChild>
                        <Link href={importsIndex()}>
                            <FileArchive />
                            {t('From cPanel or DirectAdmin')}
                        </Link>
                    </Button>
                }
            />

            <Panel
                title={t('Connect to the source server')}
                description={t(
                    "On the source server's panel, create a login key (Account settings > Login keys) for an admin or reseller, with these permissions: View hosting accounts, Create hosting account backups, and View and download hosting account backups. The source server backs up each chosen account, and this server downloads the backups and creates the accounts again here. The accounts on the source server are not changed; once it is done, point the DNS of their domains to this server.",
                )}
            >
                <div className="grid gap-4 sm:max-w-xl">
                    <div className="grid gap-2">
                        <Label htmlFor="transfer-url">
                            {t('Source panel address')}
                        </Label>
                        <Input
                            id="transfer-url"
                            value={form.source_url}
                            onChange={(event) =>
                                setForm({
                                    ...form,
                                    source_url: event.target.value,
                                })
                            }
                            placeholder="https://old-server.domain.com:2222"
                            autoComplete="off"
                        />
                        <InputError message={errors.source_url} />
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="transfer-key">{t('Login key')}</Label>
                        <Input
                            id="transfer-key"
                            type="password"
                            value={form.api_key}
                            onChange={(event) =>
                                setForm({
                                    ...form,
                                    api_key: event.target.value,
                                })
                            }
                            placeholder="rxk_..."
                            autoComplete="off"
                            className="font-mono"
                        />
                        <InputError message={errors.api_key} />
                    </div>
                    <BackupChoice
                        id="transfer-verify"
                        checked={form.verify_tls}
                        onChange={(verify_tls) =>
                            setForm({ ...form, verify_tls })
                        }
                        label={t("Verify the source panel's HTTPS certificate")}
                        hint={t(
                            'Turn this off only if the source panel uses a self-signed certificate.',
                        )}
                    />
                    <div>
                        <Button
                            onClick={() => submit(connect.url(), {})}
                            disabled={
                                processing ||
                                form.source_url === '' ||
                                form.api_key === ''
                            }
                        >
                            {processing && !source ? <Spinner /> : <PlugZap />}
                            {t('Connect')}
                        </Button>
                    </div>
                </div>
            </Panel>

            {source && (
                <Panel
                    flush
                    title={t('Accounts on the source server (:count)', {
                        count: source.accounts.length,
                    })}
                    description={`${
                        source.source.role === 'admin'
                            ? t('Signed in as :username (admin).', {
                                  username: source.source.username,
                              })
                            : t('Signed in as :username (reseller).', {
                                  username: source.source.username,
                              })
                    } ${t('Accounts whose username is already taken on this server cannot be moved. A package with the same name is chosen when there is one here.')}`}
                    action={
                        <Button
                            onClick={() =>
                                submit(store.url(), { usernames: chosen })
                            }
                            disabled={processing || chosen.length === 0}
                        >
                            {processing ? <Spinner /> : <Send />}
                            {tc(
                                'Move :count account|Move :count accounts',
                                chosen.length,
                            )}
                        </Button>
                    }
                >
                    <InputError
                        className="px-6 pb-3"
                        message={errors.usernames}
                    />
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        <Checkbox
                                            aria-label={t('Select all')}
                                            checked={
                                                free.length > 0 &&
                                                chosen.length === free.length
                                            }
                                            onCheckedChange={(checked) =>
                                                setChosen(
                                                    checked === true
                                                        ? free.map(
                                                              (account) =>
                                                                  account.username,
                                                          )
                                                        : [],
                                                )
                                            }
                                        />
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Account')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Domain')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Package')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {source.accounts.map((account) => (
                                    <tr
                                        key={account.username}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <Checkbox
                                                aria-label={t('Select :name', {
                                                    name: account.username,
                                                })}
                                                disabled={account.taken}
                                                checked={chosen.includes(
                                                    account.username,
                                                )}
                                                onCheckedChange={(checked) =>
                                                    setChosen(
                                                        checked === true
                                                            ? [
                                                                  ...chosen,
                                                                  account.username,
                                                              ]
                                                            : chosen.filter(
                                                                  (name) =>
                                                                      name !==
                                                                      account.username,
                                                              ),
                                                    )
                                                }
                                            />
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="font-medium">
                                                {account.username}
                                            </div>
                                            {account.taken && (
                                                <div className="text-xs text-destructive">
                                                    {t(
                                                        'Username already taken here',
                                                    )}
                                                </div>
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {account.domain ?? '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {account.package ?? t('No package')}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={account.status}
                                            />
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                </Panel>
            )}

            <Panel
                flush
                title={t('Transfer history')}
                description={t(
                    'Once the account is created here, its domains, databases, email and files are restored in the background; follow the progress in the Backups menu, under Accounts recreated from backups.',
                )}
            >
                {transfers.length === 0 ? (
                    <div className="flex flex-col items-center gap-2 px-6 pt-4 pb-10 text-center text-sm text-muted-foreground">
                        <ArrowLeftRight className="size-8" />
                        {t('No accounts moved yet.')}
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Account')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('From')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Started')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {transfers.map((transfer) => (
                                    <tr
                                        key={transfer.id}
                                        className={tableStyles.row}
                                    >
                                        <td
                                            className={`${tableStyles.td} font-medium`}
                                        >
                                            {transfer.username}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {transfer.source}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {transfer.created_at
                                                ? formatDateTime(
                                                      transfer.created_at,
                                                  )
                                                : '–'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <StatusBadge
                                                status={transfer.status}
                                                label={
                                                    statusLabels[
                                                        transfer.status
                                                    ] === undefined
                                                        ? undefined
                                                        : t(
                                                              statusLabels[
                                                                  transfer
                                                                      .status
                                                              ],
                                                          )
                                                }
                                            />
                                            {transfer.error && (
                                                <p className="mt-1 max-w-md text-xs text-destructive">
                                                    {transfer.error}
                                                </p>
                                            )}
                                            {transfer.skipped.length > 0 && (
                                                <details className="mt-1 max-w-md text-xs text-muted-foreground">
                                                    <summary className="cursor-pointer">
                                                        {t(
                                                            'Not included (:count)',
                                                            {
                                                                count: transfer
                                                                    .skipped
                                                                    .length,
                                                            },
                                                        )}
                                                    </summary>
                                                    <ul className="mt-1 grid list-disc gap-1 pl-4">
                                                        {transfer.skipped.map(
                                                            (item) => (
                                                                <li key={item}>
                                                                    {item}
                                                                </li>
                                                            ),
                                                        )}
                                                    </ul>
                                                </details>
                                            )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>
        </>
    );
}
