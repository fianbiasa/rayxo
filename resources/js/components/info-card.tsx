import type { ReactNode } from 'react';
import { intlLocale, t } from '@/lib/i18n';
import { cn } from '@/lib/utils';

/** A narrow card of facts beside the dashboard's features. */
export function InfoCard({
    title,
    header,
    children,
    footer,
}: {
    title: ReactNode;
    /** What the facts are about, shown above them. */
    header?: ReactNode;
    children: ReactNode;
    footer?: ReactNode;
}) {
    return (
        <section className="rounded-2xl border bg-card px-5 py-4 shadow-card">
            <h2 className="pb-1 font-bold tracking-tight">{title}</h2>
            {header && (
                <div className="flex items-center gap-3 border-b py-3">
                    {header}
                </div>
            )}
            <dl className="divide-y">{children}</dl>
            {footer && (
                <div className="pt-2 text-xs text-muted-foreground">
                    {footer}
                </div>
            )}
        </section>
    );
}

/** One fact: its name on the left, its value on the right. */
export function InfoRow({
    label,
    children,
    title,
}: {
    label: ReactNode;
    children: ReactNode;
    title?: string;
}) {
    return (
        <div className="flex items-baseline justify-between gap-4 py-2 text-[13px]">
            <dt className="shrink-0 text-muted-foreground">{label}</dt>
            <dd
                className="min-w-0 text-right font-semibold wrap-anywhere"
                title={title}
            >
                {children}
            </dd>
        </div>
    );
}

export type BarTone = 'normal' | 'warning' | 'danger';

const barToneStyles: Record<BarTone, string> = {
    normal: 'bg-chart-1',
    warning: 'bg-warning',
    danger: 'bg-destructive',
};

/** Disk space and inodes: warn from 80%; at 100% the server refuses writes. */
export function quotaTone(share: number): BarTone {
    if (share >= 100) {
        return 'danger';
    }

    return share >= 80 ? 'warning' : 'normal';
}

/** The thin bar that shows how much of a quantity is used. */
export function MeterBar({
    label,
    share,
    tone,
}: {
    label: string;
    share: number;
    tone: BarTone;
}) {
    const percent = Math.min(100, Math.max(0, share));

    return (
        <div
            className="h-1.5 overflow-hidden rounded-full bg-muted"
            role="meter"
            aria-label={label}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(percent)}
        >
            <div
                className={cn('h-full rounded-full', barToneStyles[tone])}
                style={{ width: `${percent}%` }}
            />
        </div>
    );
}

/** A fact that is a share of something, with a bar below it. */
export function MeterRow({
    label,
    share,
    tone = quotaTone,
    children,
}: {
    label: string;
    /** In percent; undefined shows no bar. */
    share?: number;
    tone?: (share: number) => BarTone;
    children: ReactNode;
}) {
    return (
        <div className="py-2 text-[13px]">
            <div className="flex items-baseline justify-between gap-4">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="text-right font-semibold">{children}</dd>
            </div>
            {share !== undefined && (
                <dd className="pt-1.5">
                    <MeterBar label={label} share={share} tone={tone(share)} />
                </dd>
            )}
        </div>
    );
}

/** The part of the limit in use, in percent; undefined without a limit or a measurement. */
export function quotaShare(
    used: number | null,
    limit: number | null,
): number | undefined {
    if (used === null || limit === null) {
        return undefined;
    }

    return limit === 0 ? 100 : (used / limit) * 100;
}

/** "120 MB / 1 GB"; `used` is null while it has not been measured. */
export function UsedOfLimit({
    used,
    limit,
    format = (value) => value.toLocaleString(intlLocale()),
}: {
    used: number | null;
    limit: number | null;
    format?: (value: number) => string;
}) {
    return (
        <>
            {used === null ? '—' : format(used)}
            <span className="font-normal text-muted-foreground">
                {' / '}
                {limit === null ? t('Unlimited') : format(limit)}
            </span>
        </>
    );
}
