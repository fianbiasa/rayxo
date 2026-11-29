import { Head, usePage } from '@inertiajs/react';
import { Languages, Palette } from 'lucide-react';
import AppearanceTabs from '@/components/appearance-tabs';
import { LanguageOptions } from '@/components/language-switcher';
import SettingsCard from '@/components/settings-card';
import { t, tk } from '@/lib/i18n';
import { edit as editAppearance } from '@/routes/appearance';

export default function Appearance() {
    const { auth } = usePage().props;

    return (
        <>
            <Head title={t('Appearance settings')} />

            <SettingsCard
                icon={Palette}
                title={t('Appearance')}
                description={t(
                    "Choose a light or dark theme, or follow your device's setting.",
                )}
            >
                <AppearanceTabs />
            </SettingsCard>

            <SettingsCard
                icon={Languages}
                title={t('Language')}
                description={t(
                    'The language of the panel, and of the email and alerts it sends you.',
                )}
            >
                <LanguageOptions picked={auth.user.locale} />
            </SettingsCard>
        </>
    );
}

Appearance.layout = {
    breadcrumbs: [
        {
            title: tk('Appearance settings'),
            href: editAppearance(),
        },
    ],
};
