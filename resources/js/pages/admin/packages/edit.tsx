import { Head } from '@inertiajs/react';
import { PackageForm } from '@/components/package-form';
import { PageHeader } from '@/components/page-header';
import { t, tc } from '@/lib/i18n';
import { packageRoutes } from '@/lib/scoped-routes';
import type { AccountScope } from '@/lib/scoped-routes';
import type { HostingPackage, ResellerPackageLimits } from '@/types';

export default function PackagesEdit({
    scope,
    package: pkg,
    resellerLimits,
}: {
    scope: AccountScope;
    package: HostingPackage;
    resellerLimits: ResellerPackageLimits | null;
}) {
    const routes = packageRoutes(scope);

    return (
        <>
            <Head title={t('Edit package :name', { name: pkg.name })} />

            <PageHeader
                title={t('Edit package :name', { name: pkg.name })}
                description={
                    pkg.accounts_count > 0
                        ? tc(
                              'Used by :count account. Changes apply to it right away.|Used by :count accounts. Changes apply to them right away.',
                              pkg.accounts_count,
                          )
                        : t('No account uses this package yet.')
                }
            />

            <PackageForm
                pkg={pkg}
                form={routes.update.form(pkg.id)}
                cancelHref={routes.index()}
                resellerLimits={resellerLimits}
            />
        </>
    );
}
