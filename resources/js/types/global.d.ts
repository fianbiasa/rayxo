import type { Branding } from '@/lib/branding';
import type { Auth } from '@/types/auth';

declare module 'react' {
    interface InputHTMLAttributes<T> {
        passwordrules?: string;
    }
}

declare module '@inertiajs/core' {
    export interface InertiaConfig {
        sharedPageProps: {
            name: string;
            /** What the server was installed as. */
            server_mode: 'hosting' | 'dns-server';
            auth: Auth;
            /** The language the panel is shown in, such as "id". */
            locale: string;
            /** The languages the panel can be shown in, each named in itself. */
            locales: { value: string; label: string }[];
            sidebarOpen: boolean;
            /** A reseller's look of the panel, or null for RAYXO's. */
            branding: Branding | null;
            [key: string]: unknown;
        };
    }
}
