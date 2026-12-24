import { formatRelative } from '@/lib/format';
import { t } from '@/lib/i18n';

/** A domain a DNS server answers for, copied from a hosting server. */
export type CopiedDomain = {
    name: string;
    source: string;
    /** Its version; 0 while it was never copied. */
    serial: number;
    /** When its server was last asked for a newer version, in seconds. */
    checked_at: number;
};

/** When the server of a domain was last asked for a newer version. */
export function checkedAt(domain: CopiedDomain): string {
    return domain.checked_at > 0
        ? formatRelative(new Date(domain.checked_at * 1000).toISOString())
        : t('Not yet');
}
