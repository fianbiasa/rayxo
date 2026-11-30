import { createInertiaApp } from '@inertiajs/react';
import { Toaster } from '@/components/ui/sonner';
import { TooltipProvider } from '@/components/ui/tooltip';
import { initializeTheme } from '@/hooks/use-appearance';
import AppLayout from '@/layouts/app-layout';
import AuthLayout from '@/layouts/auth-layout';
import SettingsLayout from '@/layouts/settings/layout';
import { titleName } from '@/lib/branding';
import { loadTranslations, reloadWhenTheLanguageChanges } from '@/lib/i18n';
import { keepNumberFieldsFromTheWheel } from '@/lib/number-fields';

const appName = import.meta.env.VITE_APP_NAME || 'Laravel';

// The server sets the page's language; its translations load before the
// first render, so no text ever shows in the wrong language.
await loadTranslations(document.documentElement.lang);
reloadWhenTheLanguageChanges();

void createInertiaApp({
    title: (title) =>
        title ? `${title} - ${titleName(appName)}` : titleName(appName),
    layout: (name) => {
        switch (true) {
            case name === 'welcome':
                return null;
            case name.startsWith('auth/'):
                return AuthLayout;
            case name.startsWith('settings/'):
                return [AppLayout, SettingsLayout];
            default:
                return AppLayout;
        }
    },
    strictMode: true,
    withApp(app) {
        return (
            <TooltipProvider delayDuration={0}>
                {app}
                <Toaster />
            </TooltipProvider>
        );
    },
    progress: {
        color: '#4B5563',
    },
});

// This will set light / dark mode on load...
initializeTheme();

keepNumberFieldsFromTheWheel();
