import { Head, router, usePoll } from '@inertiajs/react';
import { Ban, Plus, ShieldAlert, ShieldCheck, X } from 'lucide-react';
import { useEffect, useState } from 'react';
import type { CrowdSec } from '@/components/crowdsec';
import { crowdSecJobText, CrowdSecPanel } from '@/components/crowdsec';
import type { AgentJob } from '@/components/job-panel';
import { JobPanel, useFollowJob } from '@/components/job-panel';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import {
    unban as unbanRoute,
    whitelist as whitelistRoute,
} from '@/routes/admin/brute-force';

type Jail = {
    name: string;
    currently_failed: number;
    total_failed: number;
    currently_banned: number;
    total_banned: number;
    banned_ips: string[];
};

type Report = {
    jails: Jail[];
    whitelist: string[];
};

type Props = {
    report: Report | null;
    error: string | null;
    /** Null when it cannot be read. */
    crowdsec: CrowdSec | null;
    job: AgentJob | null;
};

const jailLabels: Record<string, TranslationKey> = {
    sshd: tk('SSH'),
    dovecot: tk('Email (IMAP/POP)'),
    'postfix-sasl': tk('Email (SMTP)'),
    'pure-ftpd': tk('FTP'),
    'rayxo-panel': tk('Panel login'),
    'wordpress-hard': tk('WordPress'),
};

function jailLabel(name: string): string {
    const label: TranslationKey | undefined = jailLabels[name];

    return label === undefined ? name : t(label);
}

/** Whether value looks like a plain IP address or a CIDR range. */
function isIpOrCidr(value: string): boolean {
    const [address, bits, ...rest] = value.split('/');
    if (rest.length > 0) {
        return false;
    }

    const isV6 = address.includes(':');
    const looksLikeV4 = /^(\d{1,3}\.){3}\d{1,3}$/.test(address);
    if (!isV6 && !looksLikeV4) {
        return false;
    }

    if (bits === undefined) {
        return true;
    }

    if (!/^\d+$/.test(bits)) {
        return false;
    }

    return Number(bits) <= (isV6 ? 128 : 32);
}

export default function BruteForceIndex({
    report,
    error,
    crowdsec,
    job,
}: Props) {
    const [pendingUnban, setPendingUnban] = useState<string | null>(null);
    const [unbanning, setUnbanning] = useState(false);
    const [unbanError, setUnbanError] = useState<string | null>(null);

    const installing = useFollowJob(job, ['crowdsec']);

    usePoll(10_000, { only: ['report', 'error', 'crowdsec'] });

    const blocked = (report?.jails ?? []).flatMap((jail) =>
        jail.banned_ips.map((ip) => ({ ip, jail: jail.name })),
    );

    const runUnban = () => {
        if (!pendingUnban) {
            return;
        }

        setUnbanning(true);
        setUnbanError(null);
        router.post(
            unbanRoute().url,
            { ip: pendingUnban },
            {
                preserveScroll: true,
                onSuccess: () => setPendingUnban(null),
                onError: (errors) =>
                    setUnbanError(Object.values(errors)[0] ?? null),
                onFinish: () => setUnbanning(false),
            },
        );
    };

    return (
        <>
            <Head title={t('Brute-force')} />

            <PageHeader
                title={t('Brute-force monitor')}
                description={t(
                    'fail2ban blocks IP addresses after repeated failed sign-ins to SSH, email, FTP, WordPress and the panel; CrowdSec blocks known attackers beforehand. Here you see which ones are blocked, unblock them, and set the addresses that must never be blocked.',
                )}
            />

            {error !== null && (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>{error}</AlertDescription>
                </Alert>
            )}

            {report !== null && (
                <>
                    <Panel
                        title={t('Currently blocked IPs')}
                        description={t(
                            'Addresses fail2ban is blocking right now. Unblock one if it is you or a legitimate user.',
                        )}
                        flush
                    >
                        {blocked.length === 0 ? (
                            <p className="px-4 py-6 text-sm text-muted-foreground">
                                {t('No IPs are blocked right now.')}
                            </p>
                        ) : (
                            <div className="overflow-x-auto">
                                <table className={tableStyles.table}>
                                    <thead className={tableStyles.head}>
                                        <tr>
                                            <th className={tableStyles.th}>
                                                {t('IP address')}
                                            </th>
                                            <th className={tableStyles.th}>
                                                {t('Blocked from')}
                                            </th>
                                            <th className={tableStyles.th}>
                                                <span className="sr-only">
                                                    {t('Actions')}
                                                </span>
                                            </th>
                                        </tr>
                                    </thead>
                                    <tbody className="divide-y">
                                        {blocked.map(({ ip, jail }) => (
                                            <tr
                                                key={`${jail}-${ip}`}
                                                className={tableStyles.row}
                                            >
                                                <td
                                                    className={`${tableStyles.td} font-mono`}
                                                >
                                                    {ip}
                                                </td>
                                                <td className={tableStyles.td}>
                                                    {jailLabel(jail)}
                                                </td>
                                                <td className="px-4 py-2 text-right">
                                                    <Button
                                                        size="sm"
                                                        variant="ghost"
                                                        onClick={() =>
                                                            setPendingUnban(ip)
                                                        }
                                                    >
                                                        <Ban />
                                                        <span className="hidden sm:inline">
                                                            {t('Unblock')}
                                                        </span>
                                                    </Button>
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        )}
                    </Panel>

                    <Panel
                        title={t('Jails')}
                        description={t(
                            "Each jail watches one service. Failures are counted within fail2ban's time window; past the limit, the address is blocked.",
                        )}
                        flush
                    >
                        <div className="overflow-x-auto">
                            <table className={tableStyles.table}>
                                <thead className={tableStyles.head}>
                                    <tr>
                                        <th className={tableStyles.th}>
                                            {t('Jail')}
                                        </th>
                                        <th
                                            className={`${tableStyles.th} text-right`}
                                        >
                                            {t('Failed (now / total)')}
                                        </th>
                                        <th
                                            className={`${tableStyles.th} text-right`}
                                        >
                                            {t('Blocked (now / total)')}
                                        </th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {report.jails.map((jail) => (
                                        <tr
                                            key={jail.name}
                                            className={tableStyles.row}
                                        >
                                            <td className={tableStyles.td}>
                                                <div className="font-semibold">
                                                    {jailLabel(jail.name)}
                                                </div>
                                                <div className="font-mono text-xs text-muted-foreground">
                                                    {jail.name}
                                                </div>
                                            </td>
                                            <td
                                                className={`${tableStyles.td} text-right tabular-nums`}
                                            >
                                                {jail.currently_failed} /{' '}
                                                {jail.total_failed}
                                            </td>
                                            <td
                                                className={`${tableStyles.td} text-right tabular-nums`}
                                            >
                                                {jail.currently_banned > 0 ? (
                                                    <span className="font-semibold text-destructive-foreground">
                                                        {jail.currently_banned}
                                                    </span>
                                                ) : (
                                                    jail.currently_banned
                                                )}{' '}
                                                / {jail.total_banned}
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    </Panel>

                    {job !== null && (job.running || job.exit_code !== 0) && (
                        <JobPanel job={job} text={crowdSecJobText(job)} />
                    )}

                    <CrowdSecPanel
                        crowdsec={crowdsec}
                        installing={installing}
                        onUnblock={setPendingUnban}
                    />

                    <WhitelistEditor current={report.whitelist} />
                </>
            )}

            <Dialog
                open={pendingUnban !== null}
                onOpenChange={(open) => {
                    if (!open) {
                        setPendingUnban(null);
                        setUnbanError(null);
                    }
                }}
            >
                <DialogContent className="rounded-2xl">
                    <DialogHeader>
                        <DialogTitle>
                            {t('Unblock :ip?', { ip: pendingUnban })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'This address can reach every service again. If it goes on attacking, it is blocked again.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    {unbanError && (
                        <Alert variant="destructive">
                            <AlertDescription className="break-all">
                                {unbanError}
                            </AlertDescription>
                        </Alert>
                    )}
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button disabled={unbanning} onClick={runUnban}>
                            {unbanning && <Spinner />}
                            {t('Unblock')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}

function WhitelistEditor({ current }: { current: string[] }) {
    const [entries, setEntries] = useState<string[]>(current);
    const [draft, setDraft] = useState('');
    const [addError, setAddError] = useState<string | null>(null);
    const [saving, setSaving] = useState(false);
    const [saveError, setSaveError] = useState<string | null>(null);

    // Re-sync from the server only when it actually changes (e.g. after a
    // save, or another admin's edit), not on every poll, so edits in progress
    // are kept.
    const serverKey = current.join(' ');
    useEffect(() => {
        setEntries(current);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [serverKey]);

    const dirty = entries.join(' ') !== current.join(' ');

    const add = () => {
        const value = draft.trim();
        if (value === '') {
            return;
        }

        if (!isIpOrCidr(value)) {
            setAddError(t('Enter a valid IP address or CIDR range.'));
            return;
        }

        if (entries.includes(value)) {
            setAddError(t('That address is already on the whitelist.'));
            return;
        }

        setEntries([...entries, value]);
        setDraft('');
        setAddError(null);
    };

    const remove = (value: string) => {
        setEntries(entries.filter((entry) => entry !== value));
    };

    const save = () => {
        setSaving(true);
        setSaveError(null);
        router.put(
            whitelistRoute().url,
            { ips: entries },
            {
                preserveScroll: true,
                onError: (errors) =>
                    setSaveError(Object.values(errors)[0] ?? null),
                onFinish: () => setSaving(false),
            },
        );
    };

    return (
        <Panel
            title={t('Whitelist')}
            description={t(
                "Addresses fail2ban and CrowdSec must never block — add your office or home IP so you don't lock yourself out. The server's own addresses are always safe without being listed.",
            )}
        >
            <div className="flex flex-col gap-2 sm:flex-row">
                <Input
                    value={draft}
                    placeholder={t('203.0.113.7 or 203.0.113.0/24')}
                    inputMode="text"
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono"
                    onChange={(event) => {
                        setDraft(event.target.value);
                        setAddError(null);
                    }}
                    onKeyDown={(event) => {
                        if (event.key === 'Enter') {
                            event.preventDefault();
                            add();
                        }
                    }}
                />
                <Button type="button" variant="secondary" onClick={add}>
                    <Plus />
                    {t('Add')}
                </Button>
            </div>

            {addError && (
                <p className="mt-2 text-sm text-destructive-foreground">
                    {addError}
                </p>
            )}

            {entries.length === 0 ? (
                <p className="mt-4 text-sm text-muted-foreground">
                    {t('No addresses on the whitelist yet.')}
                </p>
            ) : (
                <ul className="mt-4 divide-y rounded-lg border">
                    {entries.map((entry) => (
                        <li
                            key={entry}
                            className="flex items-center justify-between gap-3 px-3 py-2"
                        >
                            <span className="font-mono text-sm">{entry}</span>
                            <Button
                                size="sm"
                                variant="ghost"
                                aria-label={t('Delete :name', { name: entry })}
                                onClick={() => remove(entry)}
                            >
                                <X />
                            </Button>
                        </li>
                    ))}
                </ul>
            )}

            {saveError && (
                <Alert variant="destructive" className="mt-4">
                    <AlertDescription className="break-all">
                        {saveError}
                    </AlertDescription>
                </Alert>
            )}

            <div className="mt-4 flex items-center gap-3">
                <Button disabled={!dirty || saving} onClick={save}>
                    {saving ? <Spinner /> : <ShieldCheck />}
                    {t('Save whitelist')}
                </Button>
                {dirty && (
                    <span className="text-sm text-muted-foreground">
                        {t('You have unsaved changes.')}
                    </span>
                )}
            </div>
        </Panel>
    );
}
