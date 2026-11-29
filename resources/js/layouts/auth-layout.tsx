import { BrandingStyle } from '@/components/branding-style';
import AuthLayoutTemplate from '@/layouts/auth/auth-simple-layout';
import type { TranslationKey } from '@/lib/i18n';
import { t } from '@/lib/i18n';

/**
 * The sign-in pages' layout. Each page sets its title and description as
 * static layout props, marked with tk(), and they are translated here.
 */
export default function AuthLayout({
    title,
    description,
    children,
}: {
    title?: TranslationKey;
    description?: TranslationKey;
    children: React.ReactNode;
}) {
    return (
        <AuthLayoutTemplate
            title={title === undefined ? '' : t(title)}
            description={description === undefined ? '' : t(description)}
        >
            <BrandingStyle />
            {children}
        </AuthLayoutTemplate>
    );
}
