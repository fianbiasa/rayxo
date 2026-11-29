import { usePasskeyRegister } from '@laravel/passkeys/react';
import { Plus } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { passkeyErrorMessage } from '@/components/passkey-verify';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';

type Props = {
    onSuccess: () => void;
};

export default function PasskeyRegistration({ onSuccess }: Props) {
    const [name, setName] = useState(() => {
        const ua = navigator.userAgent;

        const browser = [
            { pattern: /Edg|Edge/, name: 'Edge' },
            { pattern: /OPR|Opera|OPiOS/, name: 'Opera' },
            { pattern: /Firefox|FxiOS/, name: 'Firefox' },
            { pattern: /Chrome|CriOS/, name: 'Chrome' },
            { pattern: /Safari/, name: 'Safari' },
        ].find(({ pattern }) => pattern.test(ua))?.name;

        const os = [
            { pattern: /iPhone/, name: 'iPhone' },
            { pattern: /iPad|Macintosh(?=.*Mobile)/, name: 'iPad' },
            { pattern: /Android/, name: 'Android' },
            { pattern: /Mac/, name: 'Mac' },
            { pattern: /Windows/, name: 'Windows' },
        ].find(({ pattern }) => pattern.test(ua))?.name;

        return browser !== undefined && os !== undefined
            ? t(':browser on :os', { browser, os })
            : (browser ?? os ?? '');
    });

    const [showForm, setShowForm] = useState(false);
    const { register, isLoading, error, errorInstance, isSupported } =
        usePasskeyRegister({
            onSuccess: () => {
                setName('');
                setShowForm(false);
                onSuccess();
            },
        });

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();

        if (!name.trim()) {
            return;
        }

        await register(name);
    };

    const handleCancel = () => {
        setShowForm(false);
        setName('');
    };

    if (!isSupported) {
        return (
            <div className="rounded-xl bg-muted/60 p-4 text-sm text-muted-foreground">
                {t("This browser doesn't support passkeys yet.")}
            </div>
        );
    }

    if (!showForm) {
        return (
            <Button
                variant="outline"
                className="w-fit"
                onClick={() => setShowForm(true)}
            >
                <Plus />
                {t('Add passkey')}
            </Button>
        );
    }

    return (
        <form
            onSubmit={handleSubmit}
            className="space-y-4 rounded-xl bg-muted/60 p-5"
        >
            <div className="grid gap-2">
                <Label htmlFor="passkey-name">{t('Passkey name')}</Label>
                <Input
                    id="passkey-name"
                    type="text"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder={t('e.g. MacBook Pro, iPhone')}
                    autoFocus
                />
                <p className="text-xs text-muted-foreground">
                    {t('This name helps you recognize the passkey later.')}
                </p>
            </div>

            {error && (
                <InputError
                    message={passkeyErrorMessage(errorInstance, error)}
                />
            )}

            <div className="flex gap-2">
                <Button type="submit" disabled={isLoading || !name.trim()}>
                    {isLoading && <Spinner />}
                    {isLoading ? t('Registering...') : t('Register passkey')}
                </Button>
                <Button type="button" variant="ghost" onClick={handleCancel}>
                    {t('Cancel')}
                </Button>
            </div>
        </form>
    );
}
