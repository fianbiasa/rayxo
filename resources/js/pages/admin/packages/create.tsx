import { Head } from '@inertiajs/react';
import { PackageForm } from '@/components/package-form';
import { PageHeader } from '@/components/page-header';
import { t } from '@/lib/i18n';
import { packageRoutes } from '@/lib/scoped-routes';
import type { AccountScope } from '@/lib/scoped-routes';
import type { ResellerPackageLimits } from '@/types';

export default function PackagesCreate({
    scope,
    resellerLimits,
}: {
    scope: AccountScope;
    resellerLimits: ResellerPackageLimits | null;
}) {
    const routes = packageRoutes(scope);

    return (
        <>
            <Head title={t('Create a package')} />

            <PageHeader
                title={t('Create a package')}
                description={t(
                    'A package sets the limits of a hosting account: quotas, the number of domains and the features it may use.',
                )}
            />

            <PackageForm
                form={routes.store.form()}
                cancelHref={routes.index()}
                resellerLimits={resellerLimits}
            />
        </>
    );
}
