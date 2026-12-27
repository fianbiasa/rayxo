import { Form, Link } from '@inertiajs/react';
import { Check } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { formatMegabytes, quotaKeys } from '@/lib/format';
import type { TranslationKey } from '@/lib/i18n';
import { intlLocale, t, tk } from '@/lib/i18n';
import type {
    QuotaKey,
    ResellerPackageLimits,
    ResellerQuotaKey,
    ResourceKey,
} from '@/types';
import type { RouteDefinition, RouteFormDefinition } from '@/wayfinder';

/**
 * How each limit is asked for in the form. Disk space and inodes start at 1:
 * the server reads a disk quota of 0 as unlimited; a reseller gets at
 * least one account.
 */
const quotaFields: Record<
    ResellerQuotaKey,
    {
        label: TranslationKey;
        unit?: string;
        min?: number;
        hint?: TranslationKey;
    }
> = {
    accounts: {
        label: tk('Number of accounts'),
        min: 1,
        hint: tk('How many hosting accounts the reseller may create.'),
    },
    disk_mb: { label: tk('Disk'), unit: 'MB', min: 1 },
    inodes: {
        label: tk('Inodes (number of files)'),
        min: 1,
        hint: tk('The number of files and folders the account may have.'),
    },
    bandwidth_mb: { label: tk('Bandwidth per month'), unit: 'MB' },
    domains: { label: tk('Domains') },
    subdomains: { label: tk('Subdomains') },
    pointers: {
        label: tk('Domain pointers'),
        hint: tk(
            "Other domains that show or redirect to the account's domain.",
        ),
    },
    email_accounts: { label: tk('Email accounts') },
    email_forwarders: { label: tk('Email forwarders') },
    databases: {
        label: tk('Databases'),
        hint: tk('MariaDB and PostgreSQL databases count together.'),
    },
    ftp_accounts: { label: tk('FTP accounts') },
    cron_jobs: { label: tk('Cron jobs') },
    workers: {
        label: tk('Background processes'),
        hint: tk(
            'Commands that keep running, such as Laravel queue workers and Reverb. 0 = not included.',
        ),
    },
};

/** How each resource limit of a hosting package is asked for in the form. */
const resourceFields: Record<
    ResourceKey,
    {
        label: TranslationKey;
        unit?: string;
        min: number;
        hint: TranslationKey;
        unlimitedLabel?: TranslationKey;
    }
> = {
    cpu_percent: {
        label: tk('CPU'),
        unit: '%',
        min: 10,
        hint: tk('100% = 1 full CPU core, 200% = 2 cores.'),
    },
    memory_mb: {
        label: tk('Memory (RAM)'),
        unit: 'MB',
        min: 64,
        hint: tk(
            "The RAM of all the account's processes combined. Processes that go over it are stopped; PHP-FPM starts again on its own.",
        ),
    },
    max_processes: {
        label: tk('Number of processes'),
        min: 20,
        hint: tk('Processes and threads running at the same time.'),
    },
    io_weight: {
        label: tk('Disk priority (IO)'),
        min: 1,
        hint: tk(
            "1 to 10,000; the server's default is 100. When the disk is busy, accounts with a higher number go first.",
        ),
        unlimitedLabel: tk('Default'),
    },
};

const resourceKeys = Object.keys(resourceFields) as ResourceKey[];

/** What the form starts from when it changes a package. */
export type PackageFormValues = {
    name: string;
    description: string | null;
    limits: Partial<Record<ResellerQuotaKey, number | null>>;
    resources?: Partial<Record<ResourceKey, number | null>>;
    ssl: boolean;
    cgi?: boolean;
    proc_open?: boolean;
    ssh?: boolean;
    oversell?: boolean;
};

/**
 * The form for creating or changing (`pkg`) a hosting package, or with
 * `kind` "reseller" a reseller package, which also limits the number of
 * accounts and may oversell. Every limit is always sent; an empty limit
 * means unlimited. A reseller's own packages may not go over its reseller
 * package (`resellerLimits`): those limits cannot be left unlimited. A
 * hosting package also limits what each account may use of the server at
 * once (CPU, memory, processes, disk IO).
 */
export function PackageForm({
    pkg = null,
    form,
    cancelHref,
    kind = 'hosting',
    resellerLimits = null,
}: {
    pkg?: PackageFormValues | null;
    form: RouteFormDefinition<'post'> | RouteFormDefinition<'put'>;
    cancelHref: RouteDefinition<'get'>;
    kind?: 'hosting' | 'reseller';
    resellerLimits?: ResellerPackageLimits | null;
}) {
    const [ssl, setSsl] = useState(
        pkg?.ssl ?? (resellerLimits === null || resellerLimits.ssl === 1),
    );
    const [cgi, setCgi] = useState(pkg?.cgi ?? false);
    const [procOpen, setProcOpen] = useState(pkg?.proc_open ?? false);
    const [ssh, setSsh] = useState(pkg?.ssh ?? false);
    const [oversell, setOversell] = useState(pkg?.oversell ?? false);
    const keys: ResellerQuotaKey[] =
        kind === 'reseller' ? ['accounts', ...quotaKeys] : quotaKeys;
    const sslAllowed = resellerLimits === null || resellerLimits.ssl === 1;
    const cgiAllowed = resellerLimits === null || resellerLimits.cgi === 1;
    const procOpenAllowed =
        resellerLimits === null || resellerLimits.proc_open === 1;
    const sshAllowed = resellerLimits === null || resellerLimits.ssh === 1;

    return (
        <Form
            {...form}
            options={{ preserveScroll: true }}
            className="grid max-w-4xl gap-6"
        >
            {({ processing, errors }) => (
                <>
                    <Panel
                        title={t('Package name')}
                        description={
                            kind === 'reseller'
                                ? t(
                                      'The name you pick when creating a reseller or changing its package.',
                                  )
                                : t(
                                      'The name you pick when creating or moving an account.',
                                  )
                        }
                    >
                        <div className="grid gap-5 md:grid-cols-2">
                            <div className="grid gap-2">
                                <Label htmlFor="name">{t('Name')}</Label>
                                <Input
                                    id="name"
                                    name="name"
                                    required
                                    autoFocus={pkg === null}
                                    autoComplete="off"
                                    maxLength={64}
                                    defaultValue={pkg?.name}
                                    placeholder={
                                        kind === 'reseller'
                                            ? t('e.g. Reseller 10 accounts')
                                            : t('e.g. Basic')
                                    }
                                />
                                <InputError message={errors.name} />
                            </div>

                            <div className="grid gap-2">
                                <Label htmlFor="description">
                                    {t('Package description (optional)')}
                                </Label>
                                <Input
                                    id="description"
                                    name="description"
                                    autoComplete="off"
                                    maxLength={255}
                                    defaultValue={pkg?.description ?? ''}
                                    placeholder={t(
                                        'e.g. For personal websites',
                                    )}
                                />
                                <InputError message={errors.description} />
                            </div>
                        </div>
                    </Panel>

                    <Panel
                        title={t('Quota')}
                        description={
                            kind === 'reseller'
                                ? t(
                                      'The allowance the reseller may give out to all its accounts combined. Check “Unlimited” for a quota with no limit.',
                                  )
                                : resellerLimits !== null
                                  ? t(
                                        "Each quota is at most your reseller package's allowance. A quota your allowance limits can't be made unlimited.",
                                    )
                                  : t(
                                        "Check “Unlimited” for a quota with no limit. Limits apply right away. The disk and inode limits need the server's disk quota to be on, and an account over its bandwidth is only suspended when that is turned on in Server Settings.",
                                    )
                        }
                    >
                        <div className="grid gap-5 md:grid-cols-2">
                            {keys.map((key) => {
                                const cap =
                                    key !== 'accounts' && resellerLimits
                                        ? resellerLimits[key as QuotaKey]
                                        : null;

                                return (
                                    <QuotaField
                                        key={key}
                                        name={key}
                                        label={t(quotaFields[key].label)}
                                        unit={quotaFields[key].unit}
                                        min={quotaFields[key].min}
                                        max={cap}
                                        hint={
                                            cap !== null
                                                ? t(
                                                      "At most :limit, your reseller package's allowance.",
                                                      {
                                                          limit:
                                                              quotaFields[key]
                                                                  .unit === 'MB'
                                                                  ? formatMegabytes(
                                                                        cap,
                                                                    )
                                                                  : cap.toLocaleString(
                                                                        intlLocale(),
                                                                    ),
                                                      },
                                                  )
                                                : quotaFields[key].hint &&
                                                  t(quotaFields[key].hint)
                                        }
                                        defaultValue={
                                            pkg
                                                ? (pkg.limits[key] ?? null)
                                                : key === 'workers'
                                                  ? 0
                                                  : cap
                                        }
                                        error={errors[key]}
                                    />
                                );
                            })}
                        </div>
                    </Panel>

                    <Panel
                        title={
                            kind === 'reseller'
                                ? t('Resource limits per account')
                                : t('Resource limits')
                        }
                        description={
                            kind === 'reseller'
                                ? t(
                                      "The most the reseller may give each of its accounts, not combined. The reseller's hosting packages can't go over it, and the server always applies the smaller one.",
                                  )
                                : t(
                                      "What each account may use at once. The server applies it to the account's PHP, Node.js and Python apps, background processes, Redis, cron jobs and SSH sessions. A change restarts the PHP of accounts that aren't limited yet.",
                                  )
                        }
                    >
                        <div className="grid gap-5 md:grid-cols-2">
                            {resourceKeys.map((key) => {
                                const cap = resellerLimits
                                    ? resellerLimits[key]
                                    : null;

                                return (
                                    <QuotaField
                                        key={key}
                                        name={key}
                                        label={t(resourceFields[key].label)}
                                        unit={resourceFields[key].unit}
                                        min={resourceFields[key].min}
                                        max={cap}
                                        hint={
                                            cap !== null
                                                ? t(
                                                      "Up to :limit, your reseller package's limit.",
                                                      {
                                                          limit:
                                                              resourceFields[
                                                                  key
                                                              ].unit === 'MB'
                                                                  ? formatMegabytes(
                                                                        cap,
                                                                    )
                                                                  : `${cap.toLocaleString(intlLocale())}${resourceFields[key].unit ?? ''}`,
                                                      },
                                                  )
                                                : t(resourceFields[key].hint)
                                        }
                                        unlimitedLabel={
                                            kind === 'reseller'
                                                ? t('Unlimited')
                                                : resourceFields[key]
                                                      .unlimitedLabel &&
                                                  t(
                                                      resourceFields[key]
                                                          .unlimitedLabel,
                                                  )
                                        }
                                        defaultValue={
                                            pkg
                                                ? (pkg.resources?.[key] ?? null)
                                                : cap
                                        }
                                        error={errors[key]}
                                    />
                                );
                            })}
                        </div>
                    </Panel>

                    <Panel title={t('Features')}>
                        <div className="grid gap-5">
                            <div>
                                <input
                                    type="hidden"
                                    name="ssl"
                                    value={ssl ? 1 : 0}
                                />
                                <div className="flex items-start gap-3">
                                    <Checkbox
                                        id="ssl"
                                        checked={ssl}
                                        disabled={!sslAllowed}
                                        onCheckedChange={(checked) =>
                                            setSsl(checked === true)
                                        }
                                        className="mt-0.5"
                                    />
                                    <div className="grid gap-1">
                                        <Label htmlFor="ssl">
                                            {t("Free SSL (Let's Encrypt)")}
                                        </Label>
                                        <p className="text-xs text-muted-foreground">
                                            {!sslAllowed
                                                ? t(
                                                      'Your reseller package does not include SSL.',
                                                  )
                                                : kind === 'reseller'
                                                  ? t(
                                                        "This reseller's accounts can install SSL certificates for their domains.",
                                                    )
                                                  : t(
                                                        'The account can install SSL certificates for its domains. Certificates already installed are not removed if this feature is turned off.',
                                                    )}
                                        </p>
                                    </div>
                                </div>
                                <InputError
                                    message={errors.ssl}
                                    className="mt-2"
                                />
                            </div>

                            <div>
                                <input
                                    type="hidden"
                                    name="cgi"
                                    value={cgi ? 1 : 0}
                                />
                                <div className="flex items-start gap-3">
                                    <Checkbox
                                        id="cgi"
                                        checked={cgi}
                                        disabled={!cgiAllowed && !cgi}
                                        onCheckedChange={(checked) =>
                                            setCgi(checked === true)
                                        }
                                        className="mt-0.5"
                                    />
                                    <div className="grid gap-1">
                                        <Label htmlFor="cgi">
                                            {t('CGI scripts')}
                                        </Label>
                                        <p className="text-xs text-muted-foreground">
                                            {!cgiAllowed
                                                ? t(
                                                      'Your reseller package does not include CGI.',
                                                  )
                                                : t(
                                                      "Scripts in a website's cgi-bin folder can run. A CGI script can run any program as that account, the same as shell access. Turning it off stops CGI on all of this account's websites.",
                                                  )}
                                        </p>
                                    </div>
                                </div>
                                <InputError
                                    message={errors.cgi}
                                    className="mt-2"
                                />
                            </div>

                            <div>
                                <input
                                    type="hidden"
                                    name="proc_open"
                                    value={procOpen ? 1 : 0}
                                />
                                <div className="flex items-start gap-3">
                                    <Checkbox
                                        id="proc_open"
                                        checked={procOpen}
                                        disabled={!procOpenAllowed && !procOpen}
                                        onCheckedChange={(checked) =>
                                            setProcOpen(checked === true)
                                        }
                                        className="mt-0.5"
                                    />
                                    <div className="grid gap-1">
                                        <Label htmlFor="proc_open">
                                            {t('proc_open in PHP')}
                                        </Label>
                                        <p className="text-xs text-muted-foreground">
                                            {!procOpenAllowed
                                                ? t(
                                                      'Your reseller package does not include proc_open.',
                                                  )
                                                : t(
                                                      "A website's PHP can start programs with proc_open once the website turns it on, as Laravel, Symfony and Composer need. Such a program runs as that account, the same as shell access. Turning it off stops proc_open on all of this account's websites.",
                                                  )}
                                        </p>
                                    </div>
                                </div>
                                <InputError
                                    message={errors.proc_open}
                                    className="mt-2"
                                />
                            </div>

                            <div>
                                <input
                                    type="hidden"
                                    name="ssh"
                                    value={ssh ? 1 : 0}
                                />
                                <div className="flex items-start gap-3">
                                    <Checkbox
                                        id="ssh"
                                        checked={ssh}
                                        disabled={!sshAllowed && !ssh}
                                        onCheckedChange={(checked) =>
                                            setSsh(checked === true)
                                        }
                                        className="mt-0.5"
                                    />
                                    <div className="grid gap-1">
                                        <Label htmlFor="ssh">
                                            {t('SSH access')}
                                        </Label>
                                        <p className="text-xs text-muted-foreground">
                                            {!sshAllowed
                                                ? t(
                                                      'Your reseller package does not include SSH.',
                                                  )
                                                : t(
                                                      "The account can turn on SSH: a shell in its own jail, which sees only the server's programs and that account's home. Turning it off closes the SSH sessions that are running.",
                                                  )}
                                        </p>
                                    </div>
                                </div>
                                <InputError
                                    message={errors.ssh}
                                    className="mt-2"
                                />
                            </div>

                            {kind === 'reseller' && (
                                <div>
                                    <input
                                        type="hidden"
                                        name="oversell"
                                        value={oversell ? 1 : 0}
                                    />
                                    <div className="flex items-start gap-3">
                                        <Checkbox
                                            id="oversell"
                                            checked={oversell}
                                            onCheckedChange={(checked) =>
                                                setOversell(checked === true)
                                            }
                                            className="mt-0.5"
                                        />
                                        <div className="grid gap-1">
                                            <Label htmlFor="oversell">
                                                {t('Overselling')}
                                            </Label>
                                            <p className="text-xs text-muted-foreground">
                                                {t(
                                                    "The packages of the reseller's accounts may add up to more than the allowance above. The number of accounts stays limited. Without overselling, every account of the reseller must have a package that limits the quotas limited here.",
                                                )}
                                            </p>
                                        </div>
                                    </div>
                                    <InputError
                                        message={errors.oversell}
                                        className="mt-2"
                                    />
                                </div>
                            )}
                        </div>
                    </Panel>

                    <div className="flex items-center gap-2">
                        <Button type="submit" size="lg" disabled={processing}>
                            {processing ? <Spinner /> : <Check />}
                            {pkg ? t('Save package') : t('Create a package')}
                        </Button>
                        <Button variant="ghost" size="lg" asChild>
                            <Link href={cancelHref}>{t('Cancel')}</Link>
                        </Button>
                    </div>
                </>
            )}
        </Form>
    );
}

/**
 * A number input for one limit with a "Tanpa batas" checkbox (or
 * `unlimitedLabel`). While unlimited, an empty value is sent in its place.
 * A limit with a `max` cannot be unlimited.
 */
function QuotaField({
    name,
    label,
    unit,
    min = 0,
    max = null,
    hint,
    unlimitedLabel = t('Unlimited'),
    defaultValue,
    error,
}: {
    name: ResellerQuotaKey | ResourceKey;
    label: string;
    unit?: string;
    min?: number;
    max?: number | null;
    hint?: string;
    unlimitedLabel?: string;
    defaultValue: number | null;
    error?: string;
}) {
    const [unlimited, setUnlimited] = useState(
        defaultValue === null && max === null,
    );
    const [value, setValue] = useState(
        defaultValue === null ? '' : String(defaultValue),
    );
    const amount = Number(value);
    const showsSize =
        unit === 'MB' && !unlimited && value !== '' && amount >= 1024;

    return (
        <div className="grid content-start gap-2">
            <Label htmlFor={name}>{label}</Label>
            <div className="flex items-center gap-4">
                <div className="relative flex-1">
                    <Input
                        id={name}
                        name={unlimited ? undefined : name}
                        type="number"
                        inputMode="numeric"
                        min={min}
                        max={max ?? undefined}
                        step={1}
                        required={!unlimited}
                        disabled={unlimited}
                        value={unlimited ? '' : value}
                        onChange={(event) => setValue(event.target.value)}
                        placeholder={unlimited ? unlimitedLabel : String(min)}
                        aria-invalid={error ? true : undefined}
                        className={unit ? 'pr-12' : undefined}
                    />
                    {unit && (
                        <span className="pointer-events-none absolute top-1/2 right-3.5 -translate-y-1/2 text-sm text-muted-foreground">
                            {unit}
                        </span>
                    )}
                </div>
                {unlimited && <input type="hidden" name={name} value="" />}
                <div className="flex shrink-0 items-center gap-2">
                    <Checkbox
                        id={`${name}_unlimited`}
                        checked={unlimited}
                        disabled={max !== null}
                        onCheckedChange={(checked) =>
                            setUnlimited(checked === true)
                        }
                    />
                    <Label
                        htmlFor={`${name}_unlimited`}
                        className="font-normal"
                    >
                        {unlimitedLabel}
                    </Label>
                </div>
            </div>
            {unit === 'MB' && !unlimited && (
                <p className="text-xs text-muted-foreground">
                    {showsSize
                        ? t('Equal to :size.', {
                              size: formatMegabytes(amount),
                          })
                        : t('1 GB = 1,024 MB.')}
                </p>
            )}
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
            <InputError message={error} />
        </div>
    );
}
