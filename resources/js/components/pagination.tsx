import { Link } from '@inertiajs/react';
import { Button } from '@/components/ui/button';
import { t } from '@/lib/i18n';
import type { Paginated } from '@/types';

export function Pagination<T>({ page }: { page: Paginated<T> }) {
    if (page.last_page <= 1) {
        return null;
    }

    return (
        <nav
            aria-label={t('Pagination')}
            className="flex items-center justify-between gap-4 text-sm text-muted-foreground"
        >
            <span>
                {t(':from–:to of :total', {
                    from: page.from,
                    to: page.to,
                    total: page.total,
                })}
            </span>
            <div className="flex gap-2">
                {page.prev_page_url ? (
                    <Button variant="outline" size="sm" asChild>
                        <Link href={page.prev_page_url} preserveScroll>
                            {t('Previous')}
                        </Link>
                    </Button>
                ) : (
                    <Button variant="outline" size="sm" disabled>
                        {t('Previous')}
                    </Button>
                )}
                {page.next_page_url ? (
                    <Button variant="outline" size="sm" asChild>
                        <Link href={page.next_page_url} preserveScroll>
                            {t('Next')}
                        </Link>
                    </Button>
                ) : (
                    <Button variant="outline" size="sm" disabled>
                        {t('Next')}
                    </Button>
                )}
            </div>
        </nav>
    );
}
