import { Link } from '@inertiajs/react';
import type { FeatureGroup, FeatureTone } from '@/hooks/use-navigation';
import { t } from '@/lib/i18n';
import { cn } from '@/lib/utils';

const toneStyles: Record<FeatureTone, string> = {
    blue: 'bg-chart-1/12 text-chart-1',
    purple: 'bg-chart-2/12 text-chart-2',
    teal: 'bg-chart-3/12 text-chart-3',
    orange: 'bg-chart-4/12 text-chart-4',
    pink: 'bg-pink-500/12 text-pink-500 dark:text-pink-400',
    neutral: 'bg-muted-foreground/12 text-muted-foreground',
};

/** How wide a group is in a grid of 6 columns, usually one per icon. */
const cardStyles: Record<FeatureGroup['columns'], string> = {
    2: '@xl:col-span-2',
    3: '@xl:col-span-3',
    4: '@xl:col-span-4',
    6: '@xl:col-span-6',
};

const listStyles: Record<
    FeatureGroup['columns'] | NonNullable<FeatureGroup['iconsPerRow']>,
    string
> = {
    2: '@xl:grid-cols-2',
    3: '@xl:grid-cols-3',
    4: '@xl:grid-cols-4',
    5: '@xl:grid-cols-5',
    6: '@xl:grid-cols-6',
};

/**
 * Every page of the menu as an icon with its name, in cards of pages that
 * belong together. It follows the width it gets rather than the screen's:
 * where that is small, each card takes a row and its icons wrap.
 */
export function FeatureGrid({ groups }: { groups: FeatureGroup[] }) {
    return (
        <nav aria-label={t('Features')} className="@container">
            <div className="grid grid-cols-6 gap-4">
                {groups.map((group) => (
                    <section
                        key={group.label}
                        className={cn(
                            'col-span-6 rounded-2xl border bg-card px-3 pt-4 pb-3 shadow-card',
                            cardStyles[group.columns],
                        )}
                    >
                        <h2 className="px-2 pb-2 font-bold tracking-tight">
                            {group.label}
                        </h2>
                        <ul
                            className={cn(
                                'grid grid-cols-3 gap-1 @xs:grid-cols-4',
                                listStyles[group.iconsPerRow ?? group.columns],
                            )}
                        >
                            {group.items.map((item) => (
                                <li key={item.title}>
                                    <Link
                                        href={item.href}
                                        prefetch
                                        className="group flex h-full flex-col items-center gap-2 rounded-xl px-0.5 py-2.5 text-center text-xs leading-tight font-medium transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring @xl:text-[13px]"
                                    >
                                        <span
                                            className={cn(
                                                'flex size-12 shrink-0 items-center justify-center rounded-2xl transition-transform group-hover:scale-105 motion-reduce:transform-none',
                                                toneStyles[group.tone],
                                            )}
                                        >
                                            {item.icon && (
                                                <item.icon
                                                    className="size-6"
                                                    strokeWidth={1.8}
                                                />
                                            )}
                                        </span>
                                        <span className="max-w-full break-words">
                                            {item.title}
                                        </span>
                                    </Link>
                                </li>
                            ))}
                        </ul>
                    </section>
                ))}
            </div>
        </nav>
    );
}
