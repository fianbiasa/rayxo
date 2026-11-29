import type { TranslationKey } from '@/lib/i18n';
import { tk } from '@/lib/i18n';

/** How a ticket's status and priority are shown. */
export const ticketStatus: Record<
    string,
    { badge: string; label: TranslationKey }
> = {
    open: { badge: 'suspended', label: tk('Awaiting reply') },
    answered: { badge: 'active', label: tk('Answered') },
    closed: { badge: 'cancelled', label: tk('Closed') },
};

export const ticketPriority: Record<string, TranslationKey> = {
    low: tk('Low'),
    normal: tk('Normal'),
    high: tk('High'),
};
