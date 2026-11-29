import type { UrlMethodPair } from '@inertiajs/core';
import { router } from '@inertiajs/react';
import type { PasskeyError } from '@laravel/passkeys';
import { usePasskeyVerify } from '@laravel/passkeys/react';
import { KeyRound } from 'lucide-react';
import InputError from '@/components/input-error';
import { Button } from '@/components/ui/button';
import { Separator } from '@/components/ui/separator';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';

type Props = {
    routes?: {
        options: UrlMethodPair;
        submit: UrlMethodPair;
    };
    label?: string;
    loadingLabel?: string;
    separator?: string;
};

/**
 * A passkey error in the panel's language. The passkey library writes its
 * own errors in English in the browser; the server's arrive translated.
 */
export function passkeyErrorMessage(
    error: PasskeyError | null,
    message: string,
): string {
    switch (error?.name) {
        case 'NotSupportedError':
            return t('Passkeys are not supported in this browser.');
        case 'UserCancelledError':
            return t('The passkey operation was cancelled.');
        case 'PasskeyExistsError':
            return t('This device is already registered as a passkey.');
        case 'InvalidDomainError':
            return t(
                "Passkeys can't be used on :domain. For local development, use localhost.",
                { domain: window.location.hostname },
            );
        default:
            return message;
    }
}

export default function PasskeyVerify({
    routes,
    label,
    loadingLabel,
    separator,
}: Props = {}) {
    const { verify, isLoading, error, errorInstance, isSupported } =
        usePasskeyVerify({
            ...(routes && {
                routes: {
                    options: routes.options.url,
                    submit: routes.submit.url,
                },
            }),
            onSuccess: (response) => {
                router.visit(response.redirect ?? '/dashboard');
            },
        });

    if (!isSupported) {
        return null;
    }

    return (
        <>
            <div className="grid gap-2">
                <Button
                    type="button"
                    variant="outline"
                    className="h-11 w-full rounded-xl text-[15px]"
                    onClick={verify}
                    disabled={isLoading}
                >
                    {isLoading ? <Spinner /> : <KeyRound className="size-4" />}
                    {isLoading
                        ? (loadingLabel ?? t('Verifying...'))
                        : (label ?? t('Sign in with a passkey'))}
                </Button>
                {error && (
                    <InputError
                        message={passkeyErrorMessage(errorInstance, error)}
                        className="text-center"
                    />
                )}
            </div>

            <div className="relative my-6">
                <div className="absolute inset-0 flex items-center">
                    <Separator className="w-full" />
                </div>
                <div className="relative flex justify-center text-xs">
                    <span className="bg-card px-3 font-medium text-muted-foreground">
                        {separator ?? t('Or sign in with your password')}
                    </span>
                </div>
            </div>
        </>
    );
}
