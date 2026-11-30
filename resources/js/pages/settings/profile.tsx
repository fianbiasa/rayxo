import { Form, Head, usePage } from '@inertiajs/react';
import { Link } from '@inertiajs/react';
import { CircleCheck, MailWarning, UserRound } from 'lucide-react';
import ProfileController from '@/actions/App/Http/Controllers/Settings/ProfileController';
import InputError from '@/components/input-error';
import SettingsCard from '@/components/settings-card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { t, tk } from '@/lib/i18n';
import { edit } from '@/routes/profile';
import type { Auth } from '@/types';
import { send } from '@/routes/verification';

type PageProps = {
    auth: Auth;
};

export default function Profile({
    mustVerifyEmail,
    status,
}: {
    mustVerifyEmail: boolean;
    status?: string;
}) {
    const { auth } = usePage<PageProps>().props;

    return (
        <>
            <Head title={t('Profile settings')} />

            <SettingsCard
                icon={UserRound}
                title={t('Profile')}
                description={t('Update your name and email address.')}
            >
                <Form
                    {...ProfileController.update.form()}
                    options={{
                        preserveScroll: true,
                    }}
                    className="flex flex-col gap-6"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-5 sm:grid-cols-2">
                                <div className="grid content-start gap-2">
                                    <Label htmlFor="name">{t('Name')}</Label>

                                    <Input
                                        id="name"
                                        defaultValue={auth.user.name}
                                        name="name"
                                        required
                                        autoComplete="name"
                                        placeholder={t('Full name')}
                                    />

                                    <InputError message={errors.name} />
                                </div>

                                <div className="grid content-start gap-2">
                                    <Label htmlFor="email">{t('Email')}</Label>

                                    <Input
                                        id="email"
                                        type="email"
                                        defaultValue={auth.user.email}
                                        name="email"
                                        required
                                        autoComplete="username"
                                        placeholder="name@email.com"
                                    />

                                    <InputError message={errors.email} />
                                </div>
                            </div>

                            {mustVerifyEmail &&
                                auth.user.email_verified_at === null && (
                                    <div className="flex items-start gap-3 rounded-xl bg-warning/10 p-4 text-sm">
                                        <MailWarning className="mt-0.5 size-5 shrink-0 text-warning-foreground" />
                                        <div className="space-y-1.5">
                                            <p className="text-foreground">
                                                {t(
                                                    'Your email address is not verified yet.',
                                                )}{' '}
                                                <Link
                                                    href={send()}
                                                    as="button"
                                                    className="font-semibold text-primary underline-offset-4 hover:underline"
                                                >
                                                    {t(
                                                        'Resend the verification email.',
                                                    )}
                                                </Link>
                                            </p>

                                            {status ===
                                                'verification-link-sent' && (
                                                <p className="flex items-center gap-1.5 font-medium text-success-foreground">
                                                    <CircleCheck className="size-4" />
                                                    {t(
                                                        'A new verification link has been sent to your email.',
                                                    )}
                                                </p>
                                            )}
                                        </div>
                                    </div>
                                )}

                            <div className="flex items-center justify-end border-t pt-5">
                                <Button
                                    disabled={processing}
                                    data-test="update-profile-button"
                                >
                                    {processing && <Spinner />}
                                    {t('Save')}
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            </SettingsCard>
        </>
    );
}

Profile.layout = {
    breadcrumbs: [
        {
            title: tk('Profile settings'),
            href: edit(),
        },
    ],
};
