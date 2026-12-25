import { Form } from '@inertiajs/react';
import { Ban, ShieldAlert } from 'lucide-react';
import { useState } from 'react';
import { updateCrowdSec } from '@/actions/App/Http/Controllers/Admin/BruteForceController';
import InputError from '@/components/input-error';
import type { AgentJob } from '@/components/job-panel';
import { jobError } from '@/components/job-panel';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { t, tc, tk } from '@/lib/i18n';

export type CrowdSec = {
    enabled: boolean;
    /** Whether both of its services run. */
    running: boolean;
    /** Blocked addresses of the shared blocklist; -1 when not known. */
    shared: number;
    /** Addresses blocked for what they did on this server. */
    blocked: { address: string; scenario: string; until: string }[];
};

/** What CrowdSec's rules look for, by their name without the author. */
const reasons: Record<string, TranslationKey> = {
    'ssh-bf': tk('Guessing SSH passwords'),
    'ssh-bf_user-enum': tk('Guessing SSH user names'),
    'ssh-slow-bf': tk('Guessing SSH passwords slowly'),
    'ssh-slow-bf_user-enum': tk('Guessing SSH user names'),
    'http-backdoors-attempts': tk('Looking for backdoors in a website'),
    'http-open-proxy': tk('Looking for an open proxy'),
    'http-path-traversal-probing': tk('Looking for files outside the website'),
    'http-sensitive-files': tk('Looking for files with secrets'),
    'http-sqli-probing': tk('Trying SQL injection'),
    'http-xss-probing': tk('Trying cross-site scripting (XSS)'),
};

function reason(scenario: string): string {
    const name = scenario.split('/').at(-1) ?? scenario;
    const label: TranslationKey | undefined = reasons[name];

    if (label !== undefined) {
        return t(label);
    }

    const vulnerability = /cve[-_](\d{4}-\d+)/i.exec(name);

    return vulnerability
        ? t('Trying a known vulnerability (:name)', {
              name: `CVE-${vulnerability[1]}`,
          })
        : scenario;
}

/** What turning CrowdSec on is doing, did, or failed to do. */
export function crowdSecJobText(job: AgentJob): string {
    if (job.running) {
        return t('Installing CrowdSec and fetching the shared blocklist…');
    }

    return job.exit_code === 0
        ? t('CrowdSec was installed and turned on.')
        : t('CrowdSec could not be turned on: :error', {
              error: jobError(job),
          });
}

export function CrowdSecPanel({
    crowdsec,
    installing,
    onUnblock,
}: {
    crowdsec: CrowdSec | null;
    installing: boolean;
    onUnblock: (address: string) => void;
}) {
    return (
        <Panel
            title="CrowdSec"
            description={t(
                'Blocks addresses that attacked other servers before they try anything here, and those that attack SSH or a website on this server. It works next to fail2ban.',
            )}
        >
            {crowdsec === null ? (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>
                        {t(
                            'CrowdSec did not say what it blocks. Reload the page in a moment.',
                        )}
                    </AlertDescription>
                </Alert>
            ) : (
                <>
                    <div className="flex flex-wrap items-center gap-2">
                        <StatusBadge
                            status={crowdsec.enabled ? 'active' : 'neutral'}
                            label={crowdsec.enabled ? t('Active') : t('Off')}
                        />
                        {crowdsec.enabled && !crowdsec.running && (
                            <StatusBadge
                                status="failed"
                                label={t('CrowdSec is not running')}
                            />
                        )}
                        {crowdsec.running && crowdsec.shared > 0 && (
                            <span className="text-sm text-muted-foreground">
                                {tc(
                                    ':count address of the shared blocklist is blocked.|:count addresses of the shared blocklist are blocked.',
                                    crowdsec.shared,
                                )}
                            </span>
                        )}
                        {crowdsec.running && crowdsec.shared === 0 && (
                            <span className="text-sm text-muted-foreground">
                                {t(
                                    'The shared blocklist has not arrived yet; CrowdSec asks for it every two hours.',
                                )}
                            </span>
                        )}
                    </div>

                    {crowdsec.running && (
                        <>
                            <OwnBlocks
                                blocked={crowdsec.blocked}
                                onUnblock={onUnblock}
                            />
                            <UnblockForm onUnblock={onUnblock} />
                        </>
                    )}

                    <Switch
                        enabled={crowdsec.enabled}
                        installing={installing}
                    />
                </>
            )}
        </Panel>
    );
}

/** The addresses blocked for what they did here. */
function OwnBlocks({
    blocked,
    onUnblock,
}: {
    blocked: CrowdSec['blocked'];
    onUnblock: (address: string) => void;
}) {
    if (blocked.length === 0) {
        return (
            <p className="mt-4 text-sm text-muted-foreground">
                {t('Nobody is blocked for an attack on this server right now.')}
            </p>
        );
    }

    return (
        <div className="mt-4 overflow-x-auto">
            <table className="w-full text-sm">
                <thead>
                    <tr className="border-b text-left text-xs text-muted-foreground">
                        <th className="py-2 pr-4 font-medium">
                            {t('IP address')}
                        </th>
                        <th className="py-2 pr-4 font-medium">{t('Reason')}</th>
                        <th className="py-2 pr-4 font-medium">
                            {t('Blocked until')}
                        </th>
                        <th className="py-2">
                            <span className="sr-only">{t('Actions')}</span>
                        </th>
                    </tr>
                </thead>
                <tbody>
                    {blocked.map((block) => (
                        <tr
                            key={block.address}
                            className="border-b last:border-0"
                        >
                            <td className="py-2 pr-4 font-mono whitespace-nowrap">
                                {block.address}
                            </td>
                            <td className="py-2 pr-4">
                                {reason(block.scenario)}
                            </td>
                            <td className="py-2 pr-4 whitespace-nowrap text-muted-foreground">
                                {formatDateTime(block.until)}
                            </td>
                            <td className="py-2 text-right">
                                <Button
                                    size="sm"
                                    variant="ghost"
                                    onClick={() => onUnblock(block.address)}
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
    );
}

/** For someone on the shared blocklist, whose addresses are not shown. */
function UnblockForm({ onUnblock }: { onUnblock: (address: string) => void }) {
    const [address, setAddress] = useState('');

    return (
        <form
            className="mt-5 border-t pt-5"
            onSubmit={(event) => {
                event.preventDefault();

                if (address.trim() !== '') {
                    onUnblock(address.trim());
                }
            }}
        >
            <Label htmlFor="crowdsec_address">
                {t('A visitor cannot reach the server?')}
            </Label>
            <p className="mt-1 text-xs text-muted-foreground">
                {t(
                    'Enter their address to unblock it, also when it is on the shared blocklist. Add it to the whitelist below too, or the next update of that list can block it again.',
                )}
            </p>
            <div className="mt-2 flex flex-wrap gap-2">
                <Input
                    id="crowdsec_address"
                    value={address}
                    placeholder="203.0.113.7"
                    autoComplete="off"
                    spellCheck={false}
                    className="w-64 font-mono"
                    onChange={(event) => setAddress(event.target.value)}
                />
                <Button type="submit" variant="outline">
                    {t('Unblock')}
                </Button>
            </div>
        </form>
    );
}

function Switch({
    enabled,
    installing,
}: {
    enabled: boolean;
    installing: boolean;
}) {
    return (
        <Form
            {...updateCrowdSec.form()}
            options={{ preserveScroll: true }}
            transform={() => ({ enabled: !enabled })}
            className="mt-5 border-t pt-5"
        >
            {({ processing, errors }) => (
                <>
                    {!enabled && (
                        <div className="mb-4 space-y-2 text-sm text-muted-foreground">
                            <p>
                                {t(
                                    'Turning it on installs CrowdSec and registers this server with the company behind it. From then on CrowdSec receives the address of every attacker, what they tried and when, and the version it runs here; in return the server gets the addresses other servers reported. Nothing about your accounts, their websites or normal visitors is sent.',
                                )}
                            </p>
                            <p>
                                {t(
                                    'The whitelist below, the server itself and Cloudflare are never blocked. It uses about 120 MB of memory.',
                                )}
                            </p>
                        </div>
                    )}
                    <Button
                        type="submit"
                        variant={enabled ? 'outline' : 'default'}
                        disabled={processing || installing}
                    >
                        {(processing || installing) && <Spinner />}
                        {enabled
                            ? t('Turn off CrowdSec')
                            : t('Turn on CrowdSec')}
                    </Button>
                    <InputError message={errors.security} className="mt-2" />
                </>
            )}
        </Form>
    );
}
