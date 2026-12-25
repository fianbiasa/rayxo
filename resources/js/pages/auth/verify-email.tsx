// Components
import { Form, Head } from '@inertiajs/react';
import { CircleCheck } from 'lucide-react';
import TextLink from '@/components/text-link';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { t, tk } from '@/lib/i18n';
import { logout } from '@/routes';
import { send } from '@/routes/verification';

export default function VerifyEmail({ status }: { status?: string }) {
    return (
        <>
            <Head title={t('Verify email')} />

            {status === 'verification-link-sent' && (
                <div className="flex items-start gap-2.5 rounded-xl bg-success/10 px-4 py-3 text-sm font-medium text-success-foreground">
                    <CircleCheck className="mt-0.5 size-4 shrink-0" />
                    {t(
                        'A new verification link has been sent to the email address you registered.',
                    )}
                </div>
            )}

            <Form {...send.form()} className="flex flex-col gap-5 text-center">
                {({ processing }) => (
                    <>
                        <Button
                            disabled={processing}
                            className="h-11 w-full rounded-xl rayxo-brand-gradient text-[15px] font-semibold shadow-brand"
                        >
                            {processing && <Spinner />}
                            {t('Send verification email')}
                        </Button>

                        <TextLink
                            href={logout()}
                            className="mx-auto block text-sm"
                        >
                            {t('Sign out')}
                        </TextLink>
                    </>
                )}
            </Form>
        </>
    );
}

VerifyEmail.layout = {
    title: tk('Verify email'),
    description: tk(
        'Open the link in our email to verify your address. No email yet? Have one sent with the button below.',
    ),
};
