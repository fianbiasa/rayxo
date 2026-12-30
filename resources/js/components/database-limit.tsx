import { t, tc } from '@/lib/i18n';
import type { AccountLimits } from '@/types';

/** Whether the account's package has room for another database. */
export function databaseLimitReached(limits: AccountLimits): boolean {
    const { limit, used } = limits.quotas.databases;

    return limit !== null && (used ?? 0) >= limit;
}

/**
 * How many databases the account has of those its package allows. MariaDB
 * and PostgreSQL databases count together, so both pages show the same.
 */
export function DatabaseCount({ limits }: { limits: AccountLimits }) {
    const { limit, used } = limits.quotas.databases;

    if (limit === null) {
        return null;
    }

    return (
        <span className="shrink-0 rounded-full bg-muted px-3 py-1 text-xs font-semibold whitespace-nowrap text-muted-foreground">
            {tc(':used of :count database|:used of :count databases', limit, {
                used: used ?? 0,
            })}
        </span>
    );
}

/** Why no database can be added, once the package has no room for one. */
export function DatabaseLimitNote({ limits }: { limits: AccountLimits }) {
    const { limit } = limits.quotas.databases;

    if (limit === null || !databaseLimitReached(limits)) {
        return null;
    }

    return (
        <p className="mt-4 text-sm text-muted-foreground">
            {limit === 0
                ? t('Your package does not include databases.')
                : tc(
                      'Your package has reached its limit of :count database, MariaDB and PostgreSQL together.|Your package has reached its limit of :count databases, MariaDB and PostgreSQL together.',
                      limit,
                  )}{' '}
            {t(
                "Delete databases you don't use, or ask your hosting provider for a bigger package.",
            )}
        </p>
    );
}
