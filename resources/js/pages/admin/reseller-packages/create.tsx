import { Head } from '@inertiajs/react';
import { PackageForm } from '@/components/package-form';
import { PageHeader } from '@/components/page-header';
import { t } from '@/lib/i18n';
import { index, store } from '@/routes/admin/reseller-packages';

export default function ResellerPackagesCreate() {
    return (
        <>
            <Head title={t('Create a reseller package')} />

            <PageHeader
                title={t('Create a reseller package')}
                description={t(
                    'A reseller package sets how many accounts a reseller may create and how much quota it may give out to all its accounts.',
                )}
            />

            <PackageForm
                kind="reseller"
                form={store.form()}
                cancelHref={index()}
            />
        </>
    );
}
