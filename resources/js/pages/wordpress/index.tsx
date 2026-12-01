import { Form, Head, usePage, usePoll } from '@inertiajs/react';
import {
    ArrowUpCircle,
    CalendarClock,
    Construction,
    CopyPlus,
    ExternalLink,
    KeyRound,
    Plus,
    RefreshCw,
    Rocket,
    ScanSearch,
    Trash2,
} from 'lucide-react';
import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { AffixInput } from '@/components/affix-input';
import { GeneratedPasswordInput } from '@/components/generated-password-input';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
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
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import { t, tc, tk } from '@/lib/i18n';
import type { TranslationKey } from '@/lib/i18n';
import {
    autoUpdate,
    destroy,
    maintenance,
    password,
    push,
    refresh,
    scan,
    staging,
    store,
    update,
} from '@/routes/wordpress';

type Status = 'installing' | 'active' | 'failed' | 'deleting';

type AutoUpdate = 'off' | 'minor' | 'all';

type Extension = {
    name: string;
    title: string;
    status: string;
    version: string;
    update: string;
};

type Site = {
    id: number;
    domain: string;
    path: string;
    url: string;
    admin_url: string;
    status: Status;
    busy: boolean;
    version: string | null;
    core_update: string | null;
    plugins: Extension[];
    themes: Extension[];
    admins: string[];
    maintenance: boolean;
    database: string | null;
    error: string | null;
    checked_at: string | null;
    auto_update: AutoUpdate;
    is_staging: boolean;
    staging_id: number | null;
    live_url: string | null;
};

type Website = {
    id: number;
    name: string;
    url: string;
    php_enabled: boolean;
};

type Props = {
    sites: Site[];
    domains: Website[];
    scanning: boolean;
    database_limit_reached: boolean;
    language: string;
};

type Action =
    | { type: 'install' }
    | { type: 'update'; site: Site }
    | { type: 'password'; site: Site }
    | { type: 'maintenance'; site: Site }
    | { type: 'staging'; site: Site }
    | { type: 'push'; site: Site }
    | { type: 'autoUpdate'; site: Site }
    | { type: 'delete'; site: Site };

const autoUpdateLabels: Record<AutoUpdate, TranslationKey> = {
    off: tk('Off'),
    minor: tk('Minor WordPress releases'),
    all: tk('WordPress, plugins and themes'),
};

const withUpdate = (items: Extension[]) =>
    items.filter((item) => item.update !== '');

export default function WordpressIndex({
    sites,
    domains,
    scanning,
    database_limit_reached: databaseLimitReached,
    language,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    // Refresh the list while the agent is installing, reading, updating or
    // removing a site, or looking for sites.
    const working =
        scanning ||
        sites.some(
            (site) =>
                site.busy ||
                site.status === 'installing' ||
                site.status === 'deleting',
        );
    const { start, stop } = usePoll(
        3000,
        { only: ['sites', 'scanning', 'database_limit_reached'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (working) {
            start();
        } else {
            stop();
        }
    }, [working, start, stop]);

    return (
        <>
            <Head title="WordPress" />

            <PageHeader
                title="WordPress"
                description={t(
                    'Install WordPress in one click and keep your sites up to date: the core, plugins and themes, admin passwords and maintenance mode.',
                )}
                actions={
                    <div className="flex flex-wrap gap-2">
                        <ScanButton scanning={scanning} />
                        <Button onClick={() => openDialog({ type: 'install' })}>
                            <Plus /> {t('Install WordPress')}
                        </Button>
                    </div>
                }
            />

            <Panel
                title={t('WordPress sites')}
                description={tc(
                    ':count site in your websites|:count sites in your websites',
                    sites.length,
                )}
                flush
            >
                {sites.length === 0 ? (
                    <EmptyState>
                        {t(
                            'No WordPress sites yet. Install a new one, or find the sites already in your websites (moved from another panel, say).',
                        )}
                    </EmptyState>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Site')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Version')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Plugins & themes')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Status')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {sites.map((site) => (
                                    <SiteRow
                                        key={site.id}
                                        site={site}
                                        onAction={openDialog}
                                    />
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="max-h-[90vh] overflow-y-auto rounded-2xl sm:max-w-xl">
                    {action?.type === 'install' && (
                        <InstallForm
                            key="install"
                            domains={domains}
                            language={language}
                            databaseLimitReached={databaseLimitReached}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'update' && (
                        <UpdateForm
                            key={`update-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'password' && (
                        <PasswordForm
                            key={`password-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'maintenance' && (
                        <MaintenanceForm
                            key={`maintenance-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'staging' && (
                        <StagingForm
                            key={`staging-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'push' && (
                        <PushForm
                            key={`push-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'autoUpdate' && (
                        <AutoUpdateForm
                            key={`auto-update-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <DeleteForm
                            key={`delete-${action.site.id}`}
                            site={action.site}
                            onSuccess={closeDialog}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function SiteRow({
    site,
    onAction,
}: {
    site: Site;
    onAction: (action: Action) => void;
}) {
    const ready = site.status === 'active' && !site.busy;
    const updates =
        withUpdate(site.plugins).length + withUpdate(site.themes).length;
    const folder =
        site.path === '' ? site.domain : `${site.domain}/${site.path}`;

    return (
        <tr className={tableStyles.row}>
            <td className={tableStyles.td}>
                <a
                    href={site.url}
                    target="_blank"
                    rel="noreferrer noopener"
                    className="font-semibold break-all hover:underline"
                >
                    {site.url.replace(/^https?:\/\//, '')}
                </a>
                <div className="mt-0.5 text-xs text-muted-foreground">
                    {site.database
                        ? t(':folder · database :database', {
                              folder,
                              database: site.database,
                          })
                        : folder}
                </div>
                {site.is_staging && site.live_url && (
                    <div className="mt-1 text-xs font-medium text-primary">
                        {t('Staging copy of :site', {
                            site: site.live_url.replace(/^https?:\/\//, ''),
                        })}
                    </div>
                )}
                {site.auto_update !== 'off' && (
                    <div className="mt-1 text-xs text-muted-foreground">
                        {t('Updates itself at night: :what', {
                            what: t(autoUpdateLabels[site.auto_update]),
                        })}
                    </div>
                )}
                {site.error && (
                    <p className="mt-1 max-w-md text-xs text-destructive">
                        {site.error}
                    </p>
                )}
            </td>
            <td className={`${tableStyles.td} whitespace-nowrap`}>
                <span className="font-mono">{site.version ?? '—'}</span>
                {site.core_update && (
                    <div className="mt-1 text-xs font-medium text-warning-foreground">
                        {t(':version available', {
                            version: site.core_update,
                        })}
                    </div>
                )}
            </td>
            <td
                className={`${tableStyles.td} text-muted-foreground`}
                title={
                    site.checked_at
                        ? t('Checked :date', {
                              date: formatDateTime(site.checked_at),
                          })
                        : undefined
                }
            >
                {site.checked_at === null
                    ? '—'
                    : updates === 0
                      ? t('Up to date')
                      : tc(':count update|:count updates', updates)}
                <div className="text-xs">
                    {tc(':count plugin|:count plugins', site.plugins.length)}
                    {' · '}
                    {tc(':count theme|:count themes', site.themes.length)}
                </div>
            </td>
            <td className={tableStyles.td}>
                <SiteStatus site={site} />
            </td>
            <td className={tableStyles.td}>
                <div className="flex justify-end">
                    {ready && (
                        <>
                            <Button variant="ghost" size="icon" asChild>
                                <a
                                    href={site.admin_url}
                                    target="_blank"
                                    rel="noreferrer noopener"
                                    aria-label={t(
                                        'Open the WordPress dashboard of :site',
                                        { site: site.url },
                                    )}
                                    title={t('WordPress dashboard')}
                                >
                                    <ExternalLink />
                                </a>
                            </Button>
                            <RefreshButton site={site} />
                            <IconButton
                                label={t('Update :site', { site: site.url })}
                                title={t('Update')}
                                onClick={() =>
                                    onAction({ type: 'update', site })
                                }
                            >
                                <ArrowUpCircle />
                            </IconButton>
                            <IconButton
                                label={t('Change an admin password of :site', {
                                    site: site.url,
                                })}
                                title={t('Change admin password')}
                                onClick={() =>
                                    onAction({ type: 'password', site })
                                }
                            >
                                <KeyRound />
                            </IconButton>
                            <IconButton
                                label={t('Maintenance mode of :site', {
                                    site: site.url,
                                })}
                                title={t('Maintenance mode')}
                                onClick={() =>
                                    onAction({ type: 'maintenance', site })
                                }
                            >
                                <Construction />
                            </IconButton>
                            <IconButton
                                label={t('Automatic updates of :site', {
                                    site: site.url,
                                })}
                                title={t('Automatic updates')}
                                onClick={() =>
                                    onAction({ type: 'autoUpdate', site })
                                }
                            >
                                <CalendarClock />
                            </IconButton>
                            {site.is_staging ? (
                                <IconButton
                                    label={t('Push :site to the live site', {
                                        site: site.url,
                                    })}
                                    title={t('Push to live')}
                                    onClick={() =>
                                        onAction({ type: 'push', site })
                                    }
                                >
                                    <Rocket />
                                </IconButton>
                            ) : (
                                site.staging_id === null &&
                                site.database !== null && (
                                    <IconButton
                                        label={t(
                                            'Make a staging copy of :site',
                                            { site: site.url },
                                        )}
                                        title={t('Make a staging copy')}
                                        onClick={() =>
                                            onAction({ type: 'staging', site })
                                        }
                                    >
                                        <CopyPlus />
                                    </IconButton>
                                )
                            )}
                        </>
                    )}
                    {!site.busy &&
                        (site.status === 'active' ||
                            site.status === 'failed') && (
                            <IconButton
                                label={t('Delete :site', { site: site.url })}
                                title={t('Delete')}
                                onClick={() =>
                                    onAction({ type: 'delete', site })
                                }
                            >
                                <Trash2 />
                            </IconButton>
                        )}
                </div>
            </td>
        </tr>
    );
}

function SiteStatus({ site }: { site: Site }) {
    if (site.status === 'installing') {
        return <StatusBadge status="pending" label={t('Installing')} />;
    }

    if (site.status !== 'active') {
        return <StatusBadge status={site.status} />;
    }

    if (site.busy) {
        return <StatusBadge status="running" label={t('Working')} />;
    }

    if (site.maintenance) {
        return <StatusBadge status="suspended" label={t('Maintenance')} />;
    }

    return <StatusBadge status="active" />;
}

function IconButton({
    label,
    title,
    onClick,
    children,
}: {
    label: string;
    title: string;
    onClick: () => void;
    children: ReactNode;
}) {
    return (
        <Button
            variant="ghost"
            size="icon"
            aria-label={label}
            title={title}
            onClick={onClick}
        >
            {children}
        </Button>
    );
}

function RefreshButton({ site }: { site: Site }) {
    return (
        <Form {...refresh.form(site.id)} options={{ preserveScroll: true }}>
            {({ processing }) => (
                <Button
                    type="submit"
                    variant="ghost"
                    size="icon"
                    disabled={processing}
                    aria-label={t('Check :site again', { site: site.url })}
                    title={t('Check again')}
                >
                    {processing ? <Spinner /> : <RefreshCw />}
                </Button>
            )}
        </Form>
    );
}

function ScanButton({ scanning }: { scanning: boolean }) {
    return (
        <Form {...scan.form()} options={{ preserveScroll: true }}>
            {({ processing, errors }) => (
                <>
                    <Button
                        type="submit"
                        variant="outline"
                        disabled={processing || scanning}
                    >
                        {processing || scanning ? <Spinner /> : <ScanSearch />}
                        {scanning ? t('Looking…') : t('Find existing sites')}
                    </Button>
                    <InputError message={errors.scan} />
                </>
            )}
        </Form>
    );
}

function EmptyState({ children }: { children: ReactNode }) {
    return (
        <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
            <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                <ScanSearch className="size-6" />
            </span>
            <p className="max-w-md text-sm text-muted-foreground">{children}</p>
        </div>
    );
}

function InstallForm({
    domains,
    language,
    databaseLimitReached,
    onSuccess,
}: {
    domains: Website[];
    language: string;
    databaseLimitReached: boolean;
    onSuccess: () => void;
}) {
    const { auth } = usePage().props;
    const usable = domains.filter((domain) => domain.php_enabled);
    const [domainId, setDomainId] = useState(
        usable.length > 0 ? String(usable[0].id) : '',
    );
    const [siteLanguage, setSiteLanguage] = useState(
        language === 'id' ? 'id' : 'en',
    );
    const [adminPassword, setAdminPassword] = useState('');
    const domain = domains.find((item) => String(item.id) === domainId);
    const blocked = usable.length === 0 || databaseLimitReached;

    return (
        <Form
            {...store.form()}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{t('Install WordPress')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                'A new database and user are made for the site. WordPress is downloaded from wordpress.org and set up with the admin below.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    {usable.length === 0 && (
                        <p className="text-sm text-muted-foreground">
                            {t(
                                'None of your websites can take WordPress: add a domain first, and make sure PHP is on for it.',
                            )}
                        </p>
                    )}
                    {databaseLimitReached && (
                        <p className="text-sm text-destructive">
                            {t(
                                'Your package has no room for another database, which WordPress needs. Delete a database you do not use, or ask your hosting provider for a bigger package.',
                            )}
                        </p>
                    )}

                    <input type="hidden" name="domain_id" value={domainId} />
                    <input type="hidden" name="language" value={siteLanguage} />

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-domain">{t('Website')}</Label>
                        <Select
                            value={domainId}
                            onValueChange={setDomainId}
                            disabled={usable.length === 0}
                        >
                            <SelectTrigger
                                id="wordpress-domain"
                                aria-invalid={
                                    errors.domain_id ? true : undefined
                                }
                                className="w-full rounded-xl bg-card px-3.5 font-mono data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {domains.map((item) => (
                                    <SelectItem
                                        key={item.id}
                                        value={String(item.id)}
                                        disabled={!item.php_enabled}
                                    >
                                        {item.php_enabled
                                            ? item.name
                                            : t(':domain (PHP is off)', {
                                                  domain: item.name,
                                              })}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <InputError message={errors.domain_id} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-path">
                            {t('Folder (optional)')}
                        </Label>
                        <AffixInput
                            id="wordpress-path"
                            name="path"
                            prefix={`${domain?.url.replace(/^https?:\/\//, '') ?? ''}/`}
                            maxLength={201}
                            placeholder={t('blog')}
                            invalid={Boolean(errors.path)}
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'Leave it empty to put WordPress at the address of the website itself. The folder must be empty.',
                            )}
                        </p>
                        <InputError message={errors.path} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-title">
                            {t('Site title')}
                        </Label>
                        <Input
                            id="wordpress-title"
                            name="title"
                            required
                            maxLength={100}
                            placeholder={t('My website')}
                            aria-invalid={errors.title ? true : undefined}
                        />
                        <InputError message={errors.title} />
                    </div>

                    <div className="grid gap-5 sm:grid-cols-2">
                        <div className="grid content-start gap-2">
                            <Label htmlFor="wordpress-admin-user">
                                {t('Admin username')}
                            </Label>
                            <Input
                                id="wordpress-admin-user"
                                name="admin_user"
                                required
                                minLength={3}
                                maxLength={60}
                                autoComplete="off"
                                aria-invalid={
                                    errors.admin_user ? true : undefined
                                }
                            />
                            <InputError message={errors.admin_user} />
                        </div>
                        <div className="grid content-start gap-2">
                            <Label htmlFor="wordpress-admin-email">
                                {t('Admin email')}
                            </Label>
                            <Input
                                id="wordpress-admin-email"
                                name="admin_email"
                                type="email"
                                required
                                maxLength={100}
                                defaultValue={auth.user.email}
                                aria-invalid={
                                    errors.admin_email ? true : undefined
                                }
                            />
                            <InputError message={errors.admin_email} />
                        </div>
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-admin-password">
                            {t('Admin password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="wordpress-admin-password"
                            value={adminPassword}
                            onChange={setAdminPassword}
                            required
                            placeholder={t('At least 12 characters')}
                            invalid={Boolean(errors.password)}
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'Keep it somewhere safe: it is not shown again. You can set a new one here later.',
                            )}
                        </p>
                        <InputError message={errors.password} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-language">
                            {t('Language of the site')}
                        </Label>
                        <Select
                            value={siteLanguage}
                            onValueChange={setSiteLanguage}
                        >
                            <SelectTrigger
                                id="wordpress-language"
                                className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11 sm:w-60"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                <SelectItem value="id">
                                    {t('Indonesian')}
                                </SelectItem>
                                <SelectItem value="en">
                                    {t('English')}
                                </SelectItem>
                            </SelectContent>
                        </Select>
                        <InputError message={errors.language} />
                    </div>

                    <InputError message={errors.database} />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing || blocked}>
                            {processing && <Spinner />}
                            {t('Install WordPress')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function UpdateForm({
    site,
    onSuccess,
}: {
    site: Site;
    onSuccess: () => void;
}) {
    const plugins = withUpdate(site.plugins);
    const themes = withUpdate(site.themes);
    const [core, setCore] = useState(site.core_update !== null);
    const [allPlugins, setAllPlugins] = useState(plugins.length > 0);
    const [allThemes, setAllThemes] = useState(themes.length > 0);

    return (
        <Form
            {...update.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Update :site', { site: site.url })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Take a backup first if the site matters: an update of a plugin or theme can break a site, and is not undone by itself.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <input type="hidden" name="core" value={core ? '1' : '0'} />
                    <input
                        type="hidden"
                        name="all_plugins"
                        value={allPlugins ? '1' : '0'}
                    />
                    <input
                        type="hidden"
                        name="all_themes"
                        value={allThemes ? '1' : '0'}
                    />

                    <div className="grid gap-3">
                        <CheckRow
                            id="update-core"
                            checked={core}
                            onChange={setCore}
                            label={
                                site.core_update
                                    ? t('WordPress :from → :to', {
                                          from: site.version ?? '?',
                                          to: site.core_update,
                                      })
                                    : t(
                                          'WordPress (already the newest version)',
                                      )
                            }
                        />
                        <CheckRow
                            id="update-plugins"
                            checked={allPlugins}
                            onChange={setAllPlugins}
                            label={t('Every plugin with an update (:count)', {
                                count: plugins.length,
                            })}
                        />
                        <CheckRow
                            id="update-themes"
                            checked={allThemes}
                            onChange={setAllThemes}
                            label={t('Every theme with an update (:count)', {
                                count: themes.length,
                            })}
                        />
                    </div>

                    {plugins.length + themes.length > 0 && (
                        <ul className="grid gap-1 rounded-xl bg-muted/50 p-3 text-xs text-muted-foreground">
                            {[...plugins, ...themes].map((item) => (
                                <li key={item.name}>
                                    <span className="font-medium text-foreground">
                                        {item.title || item.name}
                                    </span>{' '}
                                    {item.version} → {item.update}
                                </li>
                            ))}
                        </ul>
                    )}

                    <InputError message={errors.core ?? errors.site} />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            disabled={
                                processing || !(core || allPlugins || allThemes)
                            }
                        >
                            {processing && <Spinner />}
                            {t('Update')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function CheckRow({
    id,
    checked,
    onChange,
    label,
}: {
    id: string;
    checked: boolean;
    onChange: (checked: boolean) => void;
    label: string;
}) {
    return (
        <div className="flex items-center gap-3">
            <Checkbox
                id={id}
                checked={checked}
                onCheckedChange={(value) => onChange(value === true)}
            />
            <Label htmlFor={id}>{label}</Label>
        </div>
    );
}

function PasswordForm({
    site,
    onSuccess,
}: {
    site: Site;
    onSuccess: () => void;
}) {
    const [login, setLogin] = useState(site.admins[0] ?? '');
    const [newPassword, setNewPassword] = useState('');

    return (
        <Form
            {...password.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{t('Change admin password')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                'The new password works at once for :site/wp-admin. The administrator gets no email about it.',
                                { site: site.url },
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-login">
                            {t('Administrator')}
                        </Label>
                        {site.admins.length > 0 ? (
                            <>
                                <input
                                    type="hidden"
                                    name="login"
                                    value={login}
                                />
                                <Select value={login} onValueChange={setLogin}>
                                    <SelectTrigger
                                        id="wordpress-login"
                                        className="w-full rounded-xl bg-card px-3.5 font-mono data-[size=default]:h-11"
                                    >
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className="rounded-xl">
                                        {site.admins.map((admin) => (
                                            <SelectItem
                                                key={admin}
                                                value={admin}
                                            >
                                                {admin}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </>
                        ) : (
                            <Input
                                id="wordpress-login"
                                name="login"
                                required
                                maxLength={60}
                                autoComplete="off"
                            />
                        )}
                        <InputError message={errors.login} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-new-password">
                            {t('New password')}
                        </Label>
                        <GeneratedPasswordInput
                            id="wordpress-new-password"
                            value={newPassword}
                            onChange={setNewPassword}
                            required
                            placeholder={t('At least 12 characters')}
                            invalid={Boolean(errors.password)}
                        />
                        <InputError message={errors.password ?? errors.site} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {t('Change password')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function MaintenanceForm({
    site,
    onSuccess,
}: {
    site: Site;
    onSuccess: () => void;
}) {
    const turnOn = !site.maintenance;

    return (
        <Form
            {...maintenance.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {turnOn
                                ? t('Turn maintenance mode on?')
                                : t('Turn maintenance mode off?')}
                        </DialogTitle>
                        <DialogDescription>
                            {turnOn
                                ? t(
                                      'Visitors of :site see a short notice that the site is briefly unavailable, until you turn maintenance mode off.',
                                      { site: site.url },
                                  )
                                : t(':site opens for its visitors again.', {
                                      site: site.url,
                                  })}
                        </DialogDescription>
                    </DialogHeader>
                    <input
                        type="hidden"
                        name="enabled"
                        value={turnOn ? '1' : '0'}
                    />
                    <InputError message={errors.site ?? errors.enabled} />
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {turnOn
                                ? t('Turn maintenance mode on')
                                : t('Turn maintenance mode off')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function StagingForm({
    site,
    onSuccess,
}: {
    site: Site;
    onSuccess: () => void;
}) {
    const [protect, setProtect] = useState(true);
    const [loginPassword, setLoginPassword] = useState('');

    return (
        <Form
            {...staging.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Make a staging copy of :site?', {
                                site: site.url,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'Its files and database are copied to a subdomain of their own, staging.<domain>, to try changes on before they go live. The copy takes a subdomain and a database of your package, and as much disk space as the site; search engines are asked to stay away from it.',
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <input
                        type="hidden"
                        name="protect"
                        value={protect ? '1' : '0'}
                    />
                    <CheckRow
                        id="staging-protect"
                        checked={protect}
                        onChange={setProtect}
                        label={t('Ask for a username and password to open it')}
                    />
                    {protect && (
                        <>
                            <div className="grid gap-2">
                                <Label htmlFor="staging-username">
                                    {t('Username')}
                                </Label>
                                <Input
                                    id="staging-username"
                                    name="username"
                                    required
                                    autoComplete="off"
                                    className="h-11 rounded-xl"
                                    aria-invalid={
                                        errors.username ? true : undefined
                                    }
                                />
                                <InputError message={errors.username} />
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="staging-password">
                                    {t('Password')}
                                </Label>
                                <GeneratedPasswordInput
                                    id="staging-password"
                                    value={loginPassword}
                                    onChange={setLoginPassword}
                                    required
                                    placeholder={t('At least 12 characters')}
                                    invalid={Boolean(errors.password)}
                                />
                                <InputError message={errors.password} />
                            </div>
                        </>
                    )}
                    <InputError message={errors.site} />
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {t('Make the staging copy')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function PushForm({ site, onSuccess }: { site: Site; onSuccess: () => void }) {
    const live = site.live_url ?? '';

    return (
        <Form
            {...push.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Push the staging copy to :site?', {
                                site: live,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                "The live site's files and database are replaced with the copy's; its own wp-config.php stays. Whatever changed on the live site since the copy was made (orders, comments, new users) is lost.",
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <p className="rounded-xl bg-muted px-4 py-3 text-sm text-muted-foreground">
                        {t(
                            'First the live site as it is now is saved in backups/, with its database; the Backups page restores it should something go wrong.',
                        )}
                    </p>
                    <InputError message={errors.site} />
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant="destructive"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {t('Push to live')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function AutoUpdateForm({
    site,
    onSuccess,
}: {
    site: Site;
    onSuccess: () => void;
}) {
    const [mode, setMode] = useState<AutoUpdate>(site.auto_update);

    return (
        <Form
            {...autoUpdate.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{t('Automatic updates')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                'What :site updates by itself every night. Should an update fail, your notification channels hear about it.',
                                { site: site.url },
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-2">
                        <Label htmlFor="wordpress-auto-update">
                            {t('Update by itself')}
                        </Label>
                        <Select
                            value={mode}
                            onValueChange={(value) =>
                                setMode(value as AutoUpdate)
                            }
                        >
                            <SelectTrigger
                                id="wordpress-auto-update"
                                className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {(['off', 'minor', 'all'] as const).map(
                                    (value) => (
                                        <SelectItem key={value} value={value}>
                                            {t(autoUpdateLabels[value])}
                                        </SelectItem>
                                    ),
                                )}
                            </SelectContent>
                        </Select>
                        <input type="hidden" name="auto_update" value={mode} />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'Minor releases fix security and bugs; a new major release, plugins and themes can change how the site works.',
                            )}
                        </p>
                        <InputError message={errors.auto_update} />
                    </div>
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {t('Save')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function DeleteForm({
    site,
    onSuccess,
}: {
    site: Site;
    onSuccess: () => void;
}) {
    const [withDatabase, setWithDatabase] = useState(false);

    return (
        <Form
            {...destroy.form(site.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Delete :site?', { site: site.url })}
                        </DialogTitle>
                        <DialogDescription>
                            {site.is_staging
                                ? t(
                                      'The staging copy goes with its files, its database and its subdomain; the live site stays as it is.',
                                  )
                                : t(
                                      "WordPress's files are deleted, with the uploads and plugins in wp-content; they cannot be restored. Other files in the folder stay.",
                                  )}
                        </DialogDescription>
                    </DialogHeader>
                    <input
                        type="hidden"
                        name="delete_database"
                        value={withDatabase ? '1' : '0'}
                    />
                    {site.database && !site.is_staging && (
                        <CheckRow
                            id="delete-database"
                            checked={withDatabase}
                            onChange={setWithDatabase}
                            label={t('Also delete its database :database', {
                                database: site.database,
                            })}
                        />
                    )}
                    <InputError message={errors.site} />
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant="destructive"
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {t('Delete site')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}
