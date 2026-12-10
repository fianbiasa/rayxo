import { Form, Head, Link } from '@inertiajs/react';
import { Boxes, MoreHorizontal, Pencil, Plus, Trash2 } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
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
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Spinner } from '@/components/ui/spinner';
import { formatMegabytes } from '@/lib/format';
import { t, tc } from '@/lib/i18n';
import { create, destroy, edit } from '@/routes/admin/reseller-packages';
import type { ResellerPackage } from '@/types';

/** "10 akun · 10 GB disk · 30 domain · RAM maks 1 GB/akun · SSL · overselling" */
function keyLimits(pkg: ResellerPackage): string {
    const { accounts, disk_mb, domains } = pkg.limits;

    return [
        accounts === null
            ? t('Unlimited accounts')
            : tc(':count account|:count accounts', accounts),
        disk_mb === null
            ? t('Unlimited disk')
            : t(':size disk', { size: formatMegabytes(disk_mb) }),
        domains === null
            ? t('Unlimited domains')
            : tc(':count domain|:count domains', domains),
        pkg.resources.cpu_percent !== null &&
            t('Max :percent% CPU/account', {
                percent: pkg.resources.cpu_percent,
            }),
        pkg.resources.memory_mb !== null &&
            t('Max :size RAM/account', {
                size: formatMegabytes(pkg.resources.memory_mb),
            }),
        pkg.ssl ? 'SSL' : t('No SSL'),
        pkg.cgi && 'CGI',
        pkg.proc_open && 'proc_open',
        pkg.ssh && 'SSH',
        pkg.oversell && t('Overselling'),
    ]
        .filter(Boolean)
        .join(' · ');
}

export default function ResellerPackagesIndex({
    packages,
}: {
    packages: ResellerPackage[];
}) {
    const [deleting, setDeleting] = useState<ResellerPackage | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);

    return (
        <>
            <Head title={t('Reseller packages')} />

            <PageHeader
                title={t('Reseller packages')}
                description={t(
                    'Reseller allowances: how many accounts a reseller may create and how much quota it may give out to all its accounts.',
                )}
                actions={
                    <Button asChild size="lg">
                        <Link href={create()}>
                            <Plus />
                            {t('Create a reseller package')}
                        </Link>
                    </Button>
                }
            />

            <Panel
                flush
                title={t('Reseller package list')}
                description={tc(
                    ':count package|:count packages',
                    packages.length,
                )}
            >
                {packages.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Boxes className="size-6" />
                        </span>
                        <p className="max-w-sm text-sm text-muted-foreground">
                            {t(
                                'No reseller packages yet. Without a package, a reseller may create accounts and give out quota without limits.',
                            )}
                        </p>
                        <Button asChild variant="outline">
                            <Link href={create()}>
                                <Plus /> {t('Create a reseller package')}
                            </Link>
                        </Button>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Package')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Allowance')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Reseller')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {packages.map((pkg) => (
                                    <tr
                                        key={pkg.id}
                                        className={tableStyles.row}
                                    >
                                        <td className={tableStyles.td}>
                                            <p className="font-semibold">
                                                {pkg.name}
                                            </p>
                                            {pkg.description && (
                                                <p className="max-w-xs truncate text-xs text-muted-foreground">
                                                    {pkg.description}
                                                </p>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap`}
                                        >
                                            {keyLimits(pkg)}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} whitespace-nowrap text-muted-foreground`}
                                        >
                                            {tc(
                                                ':count reseller|:count resellers',
                                                pkg.resellers_count,
                                            )}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex justify-end">
                                                <DropdownMenu>
                                                    <DropdownMenuTrigger
                                                        asChild
                                                    >
                                                        <Button
                                                            variant="ghost"
                                                            size="icon"
                                                            aria-label={t(
                                                                'Actions for package :name',
                                                                {
                                                                    name: pkg.name,
                                                                },
                                                            )}
                                                        >
                                                            <MoreHorizontal className="size-5" />
                                                        </Button>
                                                    </DropdownMenuTrigger>
                                                    <DropdownMenuContent
                                                        align="end"
                                                        className="max-w-60 min-w-44 rounded-xl"
                                                    >
                                                        <DropdownMenuItem
                                                            asChild
                                                        >
                                                            <Link
                                                                href={edit(
                                                                    pkg.id,
                                                                )}
                                                            >
                                                                <Pencil />{' '}
                                                                {t('Edit')}
                                                            </Link>
                                                        </DropdownMenuItem>
                                                        <DropdownMenuItem
                                                            variant="destructive"
                                                            disabled={
                                                                pkg.resellers_count >
                                                                0
                                                            }
                                                            onSelect={() => {
                                                                setDeleting(
                                                                    pkg,
                                                                );
                                                                setDialogOpen(
                                                                    true,
                                                                );
                                                            }}
                                                        >
                                                            <Trash2 />{' '}
                                                            {t('Delete')}
                                                        </DropdownMenuItem>
                                                        {pkg.resellers_count >
                                                            0 && (
                                                            <p className="px-2 pb-1.5 text-xs text-muted-foreground">
                                                                {tc(
                                                                    'Still used by :count reseller.|Still used by :count resellers.',
                                                                    pkg.resellers_count,
                                                                )}
                                                            </p>
                                                        )}
                                                    </DropdownMenuContent>
                                                </DropdownMenu>
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="rounded-2xl">
                    {deleting && (
                        <Form
                            key={deleting.id}
                            {...destroy.form(deleting.id)}
                            options={{ preserveScroll: true }}
                            onSuccess={() => setDialogOpen(false)}
                            className="grid gap-4"
                        >
                            {({ processing, errors }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t(
                                                'Delete reseller package :name?',
                                                { name: deleting.name },
                                            )}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {t(
                                                'This package can no longer be chosen for resellers. No reseller uses it.',
                                            )}
                                        </DialogDescription>
                                    </DialogHeader>
                                    <InputError message={errors.package} />
                                    <DialogFooter className="gap-2">
                                        <DialogClose asChild>
                                            <Button
                                                type="button"
                                                variant="secondary"
                                            >
                                                {t('Cancel')}
                                            </Button>
                                        </DialogClose>
                                        <Button
                                            type="submit"
                                            variant="destructive"
                                            disabled={processing}
                                        >
                                            {processing && <Spinner />}
                                            {t('Delete package')}
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}
