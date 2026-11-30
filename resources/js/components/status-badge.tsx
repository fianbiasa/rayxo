import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import type { TranslationKey } from '@/lib/i18n';
import { t, tk } from '@/lib/i18n';
import { cn } from '@/lib/utils';

type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';

/**
 * Every status the panel shows (accounts, domains, certificates, tasks),
 * with its label and color. Busy statuses pulse, so a page that refreshes
 * itself shows it is still working.
 */
const statuses: Record<
    string,
    { label: TranslationKey; tone: Tone; busy?: boolean }
> = {
    active: { label: tk('Active'), tone: 'success' },
    success: { label: tk('Succeeded'), tone: 'success' },
    pending: { label: tk('Setting up'), tone: 'info', busy: true },
    queued: { label: tk('Queued'), tone: 'info', busy: true },
    running: { label: tk('Running'), tone: 'info', busy: true },
    deleting: { label: tk('Deleting'), tone: 'warning', busy: true },
    removing: { label: tk('Removing'), tone: 'warning', busy: true },
    replacing: { label: tk('Replacing'), tone: 'info', busy: true },
    suspended: { label: tk('Suspended'), tone: 'warning' },
    failed: { label: tk('Failed'), tone: 'danger' },
    cancelled: { label: tk('Cancelled'), tone: 'neutral' },
    completed: { label: tk('Completed'), tone: 'success' },
    skipped: { label: tk('Skipped'), tone: 'warning' },
    backing_up: { label: tk('Backing up'), tone: 'info', busy: true },
    downloading: { label: tk('Downloading'), tone: 'info', busy: true },
    restoring: { label: tk('Restoring'), tone: 'info', busy: true },
    reading: { label: tk('Reading'), tone: 'info', busy: true },
    converting: { label: tk('Converting'), tone: 'info', busy: true },
};

const tones: Record<Tone, string> = {
    success: 'bg-success/10 text-success-foreground ring-success/20',
    warning: 'bg-warning/12 text-warning-foreground ring-warning/25',
    danger: 'bg-destructive/10 text-destructive-foreground ring-destructive/20',
    info: 'bg-primary/10 text-primary ring-primary/20',
    neutral: 'bg-muted text-muted-foreground ring-border',
};

const dots: Record<Tone, string> = {
    success: 'bg-success',
    warning: 'bg-warning',
    danger: 'bg-destructive',
    info: 'bg-primary',
    neutral: 'bg-muted-foreground',
};

/**
 * A colored pill for a status. `label` replaces the status's usual label
 * and `icon` its dot, e.g. "Diproses" for a certificate being issued or a
 * lock for an active one.
 */
export function StatusBadge({
    status,
    label,
    icon: Icon,
    className,
}: {
    status: string;
    label?: ReactNode;
    icon?: LucideIcon;
    className?: string;
}) {
    const known = statuses[status] ?? {
        label: undefined,
        tone: 'neutral' as Tone,
    };

    return (
        <span
            className={cn(
                'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-semibold whitespace-nowrap ring-1 ring-inset',
                tones[known.tone],
                className,
            )}
        >
            {Icon ? (
                <Icon className="size-3.5" strokeWidth={2.2} />
            ) : (
                <span
                    className={cn(
                        'size-1.5 rounded-full',
                        dots[known.tone],
                        known.busy && 'animate-pulse',
                    )}
                />
            )}
            {label ?? (known.label === undefined ? status : t(known.label))}
        </span>
    );
}
