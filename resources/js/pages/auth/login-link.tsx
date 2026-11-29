import { Form, Head, Link } from '@inertiajs/react';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { t, tk } from '@/lib/i18n';
import { dashboard } from '@/routes';

export default function LoginLink({ token }: { token: string }) {
    return (
        <>
            <Head title={t('Open hosting account')} />

            <Form action={`/login-link/${token}`} method="post">
                {({ processing }) => (
                    <div className="flex flex-col gap-6">
                        <p className="text-sm text-muted-foreground">
                            {t(
                                'You are currently signed in. Continuing with this link will sign you out of this session and open the hosting account the link leads to.',
                            )}
                        </p>

                        <Button
                            className="h-11 w-full rounded-xl rayxo-brand-gradient text-[15px] font-semibold shadow-brand"
                            disabled={processing}
                            data-test="login-link-confirm-button"
                        >
                            {processing && <Spinner />}
                            {t('Continue and open the account')}
                        </Button>

                        <Link
                            href={dashboard()}
                            className="text-center text-sm text-muted-foreground hover:underline"
                        >
                            {t('Cancel, stay in this session')}
                        </Link>
                    </div>
                )}
            </Form>
        </>
    );
}

LoginLink.layout = {
    title: tk('Open hosting account'),
    description: tk(
        'Confirm before switching to the hosting account from this login link.',
    ),
};
