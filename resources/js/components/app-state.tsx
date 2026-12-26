import { t } from '@/lib/i18n';

/**
 * How an app that is on is doing right now, as the server says it:
 * `restarting` stops with an error again and again, `unknown` could not be
 * asked. Undefined while the page still asks.
 */
export type AppState = {
    state: 'running' | 'starting' | 'restarting' | 'stopped' | 'unknown';
    message: string;
};

/** Whether the app may be doing differently in a moment. */
export function appStateChanges(state: AppState | null | undefined): boolean {
    return state?.state === 'starting' || state?.state === 'restarting';
}

/**
 * The label and color of an app whose last start the panel knows went well:
 * what the server says of it now.
 */
export function appStateBadge(state: AppState | null | undefined): {
    label: string;
    status: string;
} {
    switch (state?.state) {
        case 'running':
            return { label: t('On'), status: 'active' };
        case 'starting':
            return { label: t('Starting'), status: 'pending' };
        case 'restarting':
            return { label: t('Keeps stopping'), status: 'failed' };
        case 'stopped':
            return { label: t('Not running'), status: 'failed' };
        case 'unknown':
            return { label: t('Unknown'), status: 'neutral' };
        default:
            return { label: t('Checking…'), status: 'pending' };
    }
}

/** What is wrong with an app that does not run, and what it printed. */
export function AppStateNote({
    state,
}: {
    state: AppState | null | undefined;
}) {
    if (
        state?.state !== 'restarting' &&
        state?.state !== 'stopped' &&
        state?.state !== 'unknown'
    ) {
        return null;
    }

    return (
        <div
            role="status"
            className="grid gap-2 rounded-xl border border-warning/30 bg-warning/8 px-4 py-3 text-sm"
        >
            <p>
                {state.state === 'restarting'
                    ? t(
                          'The app stops with an error soon after it starts. RAYXO keeps starting it again, so it comes back by itself once its files are right.',
                      )
                    : state.state === 'stopped'
                      ? t(
                            'The app ended and does not start again by itself. Restart it once its files are right.',
                        )
                      : t(
                            'The server did not say how the app is doing. Reload this page to ask again.',
                        )}
            </p>
            {state.message !== '' && (
                <div className="grid gap-1">
                    <p className="text-xs text-muted-foreground">
                        {t('What the app printed last')}
                    </p>
                    <code className="rounded-lg bg-muted px-3 py-2 font-mono text-xs break-all whitespace-pre-wrap">
                        {state.message}
                    </code>
                </div>
            )}
        </div>
    );
}
