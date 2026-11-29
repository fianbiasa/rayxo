import { Head } from '@inertiajs/react';
import { PackageForm } from '@/components/package-form';
import { PageHeader } from '@/components/page-header';
import { t, tc } from '@/lib/i18n';
import { index, update } from '@/routes/admin/reseller-packages';
import type { ResellerPackage } from '@/types';

export default function ResellerPackagesEdit({
    package: pkg,
}: {
    package: ResellerPackage;
}) {
    return (
        <>
            <Head
                title={t('Edit reseller package :name', { name: pkg.name })}
            />

            <PageHeader
                title={t('Edit reseller package :name', { name: pkg.name })}
                description={
                    pkg.resellers_count > 0
                        ? tc(
                              "Used by :count reseller. Changes apply right away; a reseller that has already given out more than its new limits can't give out more.|Used by :count resellers. Changes apply right away; a reseller that has already given out more than its new limits can't give out more.",
                              pkg.resellers_count,
                          )
                        : t('No reseller uses this package yet.')
                }
            />

            <PackageForm
                kind="reseller"
                pkg={pkg}
                form={update.form(pkg.id)}
                cancelHref={index()}
            />
        </>
    );
}
