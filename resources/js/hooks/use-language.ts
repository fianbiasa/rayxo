import { router, usePage } from '@inertiajs/react';
import { update } from '@/routes/locale';

export type Language = { value: string; label: string };

/**
 * The language the panel is shown in, the languages it can be shown in,
 * and how to switch. The choice is saved (on the account when signed in,
 * and in a cookie for the sign-in pages), then the page loads again so all
 * of it, and the text of the new language, comes from the server anew.
 * null follows the server's default language.
 */
export function useLanguage(): {
    locale: string;
    locales: Language[];
    switchLanguage: (locale: string | null) => void;
} {
    const { locale, locales } = usePage().props;

    const switchLanguage = (next: string | null): void => {
        router.put(
            update.url(),
            { locale: next },
            {
                preserveScroll: true,
                onSuccess: () => window.location.reload(),
            },
        );
    };

    return { locale, locales, switchLanguage };
}
