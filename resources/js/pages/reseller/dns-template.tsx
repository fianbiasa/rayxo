import { Form, Head } from '@inertiajs/react';
import { Copy } from 'lucide-react';
import type { DnsRecordRow } from '@/components/dns-records';
import { DnsTemplatePanel } from '@/components/dns-template-panel';
import { PageHeader } from '@/components/page-header';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';
import {
    copy,
    destroy,
    reset,
    store,
    update,
} from '@/routes/reseller/dns-template';

/**
 * The records the DNS zones of a reseller's accounts start with: its own
 * template, or the administrators' while it has none.
 */
export default function ResellerDnsTemplate({
    own,
    template,
    nameservers,
    types,
}: {
    own: boolean;
    template: DnsRecordRow[];
    nameservers: string[];
    types: string[];
}) {
    return (
        <>
            <Head title={t('DNS template')} />

            <PageHeader
                title={t('DNS template')}
                description={t(
                    'The records every new or reset zone of your accounts starts with. Zone nameservers: :nameservers.',
                    { nameservers: nameservers.join(', ') },
                )}
            />

            <DnsTemplatePanel
                title={own ? t('Your template') : t("Administrators' template")}
                description={
                    own
                        ? t(
                              "{domain} is replaced by the domain name and {ip} by the server's IP address. Existing zones do not change.",
                          )
                        : t(
                              "Your accounts use the administrators' template. Create your own template to change it; it starts as a copy of the administrators' template.",
                          )
                }
                template={template}
                types={types}
                routes={own ? { store, update, destroy, reset } : null}
                reset={{
                    label: t("Use the administrators' template"),
                    title: t("Go back to the administrators' template?"),
                    description: t(
                        "Your template will be deleted, and new zones of your accounts will use the administrators' template again. Existing zones will not change.",
                    ),
                }}
                actions={
                    !own && (
                        <Form
                            {...copy.form()}
                            options={{ preserveScroll: true }}
                        >
                            {({ processing }) => (
                                <Button type="submit" disabled={processing}>
                                    {processing ? <Spinner /> : <Copy />}
                                    {t('Create your own template')}
                                </Button>
                            )}
                        </Form>
                    )
                }
            />
        </>
    );
}
