import { Check, Languages } from 'lucide-react';
import { Fragment } from 'react';
import { useLanguage } from '@/hooks/use-language';
import { t } from '@/lib/i18n';
import { cn } from '@/lib/utils';

/**
 * The account's language, in its settings: the server's default or one
 * of the panel's languages, as cards like the theme picker's.
 */
export function LanguageOptions({ picked }: { picked: string | null }) {
    const { locales, switchLanguage } = useLanguage();

    const options: {
        value: string | null;
        label: string;
        description: string | null;
    }[] = [
        {
            value: null,
            label: t('Server default'),
            description: t(
                'Follows the language the administrator picked for this server.',
            ),
        },
        ...locales.map(({ value, label }) => ({
            value,
            label,
            description: null,
        })),
    ];

    return (
        <div className="@container">
            <div className="grid gap-3 @lg:grid-cols-3 @lg:gap-4">
                {options.map(({ value, label, description }) => {
                    const isSelected = picked === value;

                    return (
                        <button
                            key={value ?? 'default'}
                            type="button"
                            onClick={() => {
                                if (!isSelected) {
                                    switchLanguage(value);
                                }
                            }}
                            aria-pressed={isSelected}
                            lang={value ?? undefined}
                            className={cn(
                                'flex items-start gap-3 rounded-2xl border bg-card p-4 text-left transition-[border-color,box-shadow] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50',
                                isSelected
                                    ? 'border-primary ring-[3px] ring-primary/15'
                                    : 'hover:border-primary/40 hover:shadow-card',
                            )}
                        >
                            <Languages
                                className={cn(
                                    'mt-0.5 size-4 shrink-0 transition-colors',
                                    isSelected
                                        ? 'text-primary'
                                        : 'text-muted-foreground',
                                )}
                            />
                            <span className="min-w-0 flex-1">
                                <span className="block text-sm font-semibold">
                                    {label}
                                </span>
                                {description !== null && (
                                    <span className="block text-xs text-muted-foreground">
                                        {description}
                                    </span>
                                )}
                            </span>
                            <span
                                className={cn(
                                    'flex size-5 shrink-0 items-center justify-center rounded-full border transition-colors',
                                    isSelected
                                        ? 'border-primary bg-primary text-primary-foreground'
                                        : 'border-input',
                                )}
                            >
                                {isSelected && (
                                    <Check className="size-3" strokeWidth={3} />
                                )}
                            </span>
                        </button>
                    );
                })}
            </div>
        </div>
    );
}

/**
 * The languages as a row of links under the sign-in form, each named in
 * itself, for someone who cannot read the server's default language.
 */
export function LanguageLinks({ className }: { className?: string }) {
    const { locale, locales, switchLanguage } = useLanguage();

    return (
        <nav
            aria-label={t('Language')}
            className={cn(
                'flex flex-wrap items-center justify-center gap-2 text-xs text-muted-foreground',
                className,
            )}
        >
            {locales.map(({ value, label }, index) => (
                <Fragment key={value}>
                    {index > 0 && <span aria-hidden="true">·</span>}
                    {value === locale ? (
                        <span
                            lang={value}
                            aria-current="true"
                            className="font-semibold text-foreground"
                        >
                            {label}
                        </span>
                    ) : (
                        <button
                            type="button"
                            lang={value}
                            onClick={() => switchLanguage(value)}
                            className="rounded underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring"
                        >
                            {label}
                        </button>
                    )}
                </Fragment>
            ))}
        </nav>
    );
}
