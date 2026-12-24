import { usePage } from '@inertiajs/react';

/** Whether this server was installed to only answer DNS. */
export function useIsDnsServer(): boolean {
    return usePage().props.server_mode === 'dns-server';
}
