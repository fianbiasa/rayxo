import { Form, Head, usePoll } from '@inertiajs/react';
import { Blocks, ExternalLink, Plus, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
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
import { t, tc } from '@/lib/i18n';
import { destroy, store } from '@/routes/apps';

type Status = 'installing' | 'active' | 'failed' | 'deleting';

type App = {
    id: number;
    recipe: string;
    name: string;
    domain: string;
    url: string;
    folder: string;
    php_version: string;
    database: string | null;
    status: Status;
    busy: boolean;
    version: string | null;
    error: string | null;
};

type Recipe = {
    value: string;
    name: string;
    minimum_php: string;
    php_versions: string[];
};

type Website = {
    id: number;
    name: string;
    php_version: string;
};

type Props = {
    apps: App[];
    recipes: Recipe[];
    domains: Website[];
    database_limit_reached: boolean;
};

type Action = { type: 'install' } | { type: 'delete'; app: App };

export default function AppsIndex({
    apps,
    recipes,
    domains,
    database_limit_reached: databaseLimitReached,
}: Props) {
    const [action, setAction] = useState<Action | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    const openDialog = (next: Action) => {
        setAction(next);
        setDialogOpen(true);
    };

    const closeDialog = () => setDialogOpen(false);

    // Refresh the list while the agent is making or removing an app.
    const working = apps.some(
        (app) =>
            app.busy ||
            app.status === 'installing' ||
            app.status === 'deleting',
    );
    const { start, stop } = usePoll(
        3000,
        { only: ['apps', 'domains', 'database_limit_reached'] },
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
            <Head title={t('Apps')} />

            <PageHeader
                title={t('Apps')}
                description={t(
                    'Install Laravel on one of your domains. RAYXO makes the app with Composer, as your account, and serves the domain from its public folder.',
                )}
                actions={
                    <Button onClick={() => openDialog({ type: 'install' })}>
                        <Plus /> {t('Install an app')}
                    </Button>
                }
            />

            <Panel
                title={t('Your apps')}
                description={tc(':count app|:count apps', apps.length)}
                flush
            >
                {apps.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Blocks className="size-6" />
                        </span>
                        <p className="max-w-md text-sm text-muted-foreground">
                            {t(
                                'No apps yet. An app gets a folder of its own beside the website folder of its domain, which then shows the app.',
                            )}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('App')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Version')}
                                    </th>
                                    <th className={tableStyles.th}>PHP</th>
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
                                {apps.map((app) => (
                                    <AppRow
                                        key={app.id}
                                        app={app}
                                        onDelete={() =>
                                            openDialog({ type: 'delete', app })
                                        }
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
                            recipes={recipes}
                            domains={domains}
                            databaseLimitReached={databaseLimitReached}
                            onSuccess={closeDialog}
                        />
                    )}
                    {action?.type === 'delete' && (
                        <DeleteForm
                            key={`delete-${action.app.id}`}
                            app={action.app}
                            onSuccess={closeDialog}
                        />
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

function AppRow({ app, onDelete }: { app: App; onDelete: () => void }) {
    return (
        <tr className={tableStyles.row}>
            <td className={tableStyles.td}>
                <a
                    href={app.url}
                    target="_blank"
                    rel="noreferrer noopener"
                    className="font-semibold break-all hover:underline"
                >
                    {app.name} · {app.domain}
                </a>
                <div className="mt-0.5 font-mono text-xs text-muted-foreground">
                    {app.database
                        ? t(':folder · database :database', {
                              folder: app.folder,
                              database: app.database,
                          })
                        : app.folder}
                </div>
                {app.error && (
                    <p className="mt-1 max-w-md text-xs text-destructive">
                        {app.error}
                    </p>
                )}
            </td>
            <td className={`${tableStyles.td} font-mono`}>
                {app.version ?? '—'}
            </td>
            <td className={`${tableStyles.td} font-mono`}>{app.php_version}</td>
            <td className={tableStyles.td}>
                {app.status === 'installing' ? (
                    <StatusBadge status="pending" label={t('Installing')} />
                ) : app.busy ? (
                    <StatusBadge status="running" label={t('Working')} />
                ) : (
                    <StatusBadge status={app.status} />
                )}
            </td>
            <td className={tableStyles.td}>
                <div className="flex justify-end">
                    {app.status === 'active' && !app.busy && (
                        <Button variant="ghost" size="icon" asChild>
                            <a
                                href={app.url}
                                target="_blank"
                                rel="noreferrer noopener"
                                aria-label={t('Open :site', {
                                    site: app.url,
                                })}
                                title={t('Open')}
                            >
                                <ExternalLink />
                            </a>
                        </Button>
                    )}
                    {!app.busy &&
                        (app.status === 'active' ||
                            app.status === 'failed') && (
                            <Button
                                variant="ghost"
                                size="icon"
                                aria-label={t('Delete :app on :domain', {
                                    app: app.name,
                                    domain: app.domain,
                                })}
                                title={t('Delete')}
                                onClick={onDelete}
                            >
                                <Trash2 />
                            </Button>
                        )}
                </div>
            </td>
        </tr>
    );
}

function InstallForm({
    recipes,
    domains,
    databaseLimitReached,
    onSuccess,
}: {
    recipes: Recipe[];
    domains: Website[];
    databaseLimitReached: boolean;
    onSuccess: () => void;
}) {
    const [recipeValue, setRecipeValue] = useState(recipes[0]?.value ?? '');
    const recipe = recipes.find((item) => item.value === recipeValue);
    const versions = recipe?.php_versions ?? [];
    const [domainId, setDomainId] = useState(
        domains[0] ? String(domains[0].id) : '',
    );
    const [phpVersion, setPhpVersion] = useState(versions.at(-1) ?? '');
    const [folder, setFolder] = useState(recipes[0]?.value ?? 'app');
    const [withDatabase, setWithDatabase] = useState(!databaseLimitReached);
    const domain = domains.find((item) => String(item.id) === domainId);

    return (
        <Form
            {...store.form()}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{t('Install an app')}</DialogTitle>
                        <DialogDescription>
                            {t(
                                'The app gets a folder of its own in the folder of its domain. Once it is made, the domain shows the app; its current website folder stays as it is.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-2">
                        <Label htmlFor="app-recipe">{t('App')}</Label>
                        <Select
                            value={recipeValue}
                            onValueChange={(value) => {
                                setRecipeValue(value);
                                setFolder(value);
                                setPhpVersion(
                                    recipes
                                        .find((item) => item.value === value)
                                        ?.php_versions.at(-1) ?? '',
                                );
                            }}
                        >
                            <SelectTrigger
                                id="app-recipe"
                                className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {recipes.map((item) => (
                                    <SelectItem
                                        key={item.value}
                                        value={item.value}
                                    >
                                        {item.name}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <input
                            type="hidden"
                            name="recipe"
                            value={recipeValue}
                        />
                        <InputError message={errors.recipe} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="app-domain">{t('Domain')}</Label>
                        <Select
                            value={domainId}
                            onValueChange={setDomainId}
                            disabled={domains.length === 0}
                        >
                            <SelectTrigger
                                id="app-domain"
                                aria-invalid={
                                    errors.domain_id ? true : undefined
                                }
                                className="w-full rounded-xl bg-card px-3.5 font-mono data-[size=default]:h-11"
                            >
                                <SelectValue
                                    placeholder={t(
                                        'No domain is free for an app',
                                    )}
                                />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {domains.map((item) => (
                                    <SelectItem
                                        key={item.id}
                                        value={String(item.id)}
                                    >
                                        {item.name}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <input
                            type="hidden"
                            name="domain_id"
                            value={domainId}
                        />
                        <p className="text-xs text-muted-foreground">
                            {t(
                                'Only domains that run PHP and show nothing else yet (no WordPress site, Node.js or Python app, or other app).',
                            )}
                        </p>
                        <InputError message={errors.domain_id} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="app-folder">{t('Folder')}</Label>
                        <Input
                            id="app-folder"
                            name="folder"
                            value={folder}
                            onChange={(event) => setFolder(event.target.value)}
                            required
                            autoComplete="off"
                            className="h-11 rounded-xl font-mono"
                            aria-invalid={errors.folder ? true : undefined}
                        />
                        <p className="text-xs break-all text-muted-foreground">
                            {t('The domain shows :path.', {
                                path: `domains/${domain?.name ?? '<domain>'}/${folder || '…'}/public`,
                            })}
                        </p>
                        <InputError message={errors.folder} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="app-php">{t('PHP version')}</Label>
                        <Select
                            value={phpVersion}
                            onValueChange={setPhpVersion}
                            disabled={versions.length === 0}
                        >
                            <SelectTrigger
                                id="app-php"
                                aria-invalid={
                                    errors.php_version ? true : undefined
                                }
                                className="w-full rounded-xl bg-card px-3.5 font-mono data-[size=default]:h-11"
                            >
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent className="rounded-xl">
                                {versions.map((version) => (
                                    <SelectItem key={version} value={version}>
                                        PHP {version}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <input
                            type="hidden"
                            name="php_version"
                            value={phpVersion}
                        />
                        <p className="text-xs text-muted-foreground">
                            {recipe &&
                                t(
                                    ':app needs PHP :version or newer; the domain runs on the version chosen here.',
                                    {
                                        app: recipe.name,
                                        version: recipe.minimum_php,
                                    },
                                )}
                        </p>
                        <InputError message={errors.php_version} />
                    </div>

                    <input
                        type="hidden"
                        name="database"
                        value={withDatabase ? '1' : '0'}
                    />
                    <div className="grid gap-1">
                        <div className="flex items-center gap-3">
                            <Checkbox
                                id="app-database"
                                checked={withDatabase}
                                disabled={databaseLimitReached}
                                onCheckedChange={(value) =>
                                    setWithDatabase(value === true)
                                }
                            />
                            <Label htmlFor="app-database">
                                {t('Give it a MySQL database of its own')}
                            </Label>
                        </div>
                        <p className="pl-7 text-xs text-muted-foreground">
                            {databaseLimitReached
                                ? t(
                                      'Your package has no room for another database; the app keeps its SQLite database.',
                                  )
                                : t(
                                      'Without one, the app keeps the SQLite database it comes with.',
                                  )}
                        </p>
                        <InputError message={errors.database} />
                    </div>

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            disabled={
                                processing ||
                                domains.length === 0 ||
                                versions.length === 0
                            }
                        >
                            {processing && <Spinner />}
                            {t('Install')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

function DeleteForm({ app, onSuccess }: { app: App; onSuccess: () => void }) {
    const [withDatabase, setWithDatabase] = useState(false);

    return (
        <Form
            {...destroy.form(app.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Delete :app on :domain?', {
                                app: app.name,
                                domain: app.domain,
                            })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'The folder :folder is deleted with all it holds; it cannot be restored. :domain shows its former website folder again.',
                                { folder: app.folder, domain: app.domain },
                            )}
                        </DialogDescription>
                    </DialogHeader>
                    <input
                        type="hidden"
                        name="delete_database"
                        value={withDatabase ? '1' : '0'}
                    />
                    {app.database && (
                        <div className="flex items-center gap-3">
                            <Checkbox
                                id="delete-app-database"
                                checked={withDatabase}
                                onCheckedChange={(value) =>
                                    setWithDatabase(value === true)
                                }
                            />
                            <Label htmlFor="delete-app-database">
                                {t('Also delete its database :database', {
                                    database: app.database,
                                })}
                            </Label>
                        </div>
                    )}
                    <InputError message={errors.app} />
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
                            {t('Delete app')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}
