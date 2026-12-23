import '@xterm/xterm/css/xterm.css';
import { RotateCw } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';
import { connectTerminal } from '@/lib/web-terminal';

type State =
    | { name: 'connecting' }
    | { name: 'open' }
    | { name: 'ended'; why: string };

/** Dark in both of the panel's looks, like the terminals people know. */
const theme = {
    background: '#0f172a',
    foreground: '#e2e8f0',
    cursor: '#e2e8f0',
    cursorAccent: '#0f172a',
    selectionBackground: '#475569',
};

/**
 * A shell of the signed-in account. It closes when this leaves the page;
 * what it showed stays until a new one is opened.
 */
export function WebTerminal() {
    const container = useRef<HTMLDivElement>(null);
    const [attempt, setAttempt] = useState(0);
    const [state, setState] = useState<State>({ name: 'connecting' });

    useEffect(() => {
        const element = container.current;

        if (!element) {
            return;
        }

        let cleanUp: (() => void) | null = null;
        let gone = false;

        // Loaded only here: no other page needs a terminal emulator.
        Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit')])
            .then(([{ Terminal }, { FitAddon }]) => {
                if (gone) {
                    return;
                }

                const term = new Terminal({
                    cursorBlink: true,
                    fontFamily: getComputedStyle(element).fontFamily,
                    fontSize: 13,
                    scrollback: 5000,
                    theme,
                });
                const fit = new FitAddon();

                term.loadAddon(fit);
                term.attachCustomKeyEventHandler(
                    (event) => !isCopyOrPaste(event, term.hasSelection()),
                );
                term.open(element);
                fit.fit();
                term.focus();

                const resized = new ResizeObserver(() => fit.fit());

                resized.observe(element);

                const close = connectTerminal(term, {
                    onOpen: () => setState({ name: 'open' }),
                    onEnd: (why) => {
                        // Typing goes nowhere any more.
                        term.options.disableStdin = true;
                        term.options.cursorBlink = false;
                        setState({ name: 'ended', why });
                    },
                });

                cleanUp = () => {
                    resized.disconnect();
                    close();
                    term.dispose();
                };
            })
            .catch(() => {
                if (!gone) {
                    setState({
                        name: 'ended',
                        why: t(
                            'The terminal could not be loaded. Reload the page, then try again.',
                        ),
                    });
                }
            });

        return () => {
            gone = true;
            cleanUp?.();
        };
    }, [attempt]);

    const reconnect = () => {
        setState({ name: 'connecting' });
        setAttempt((last) => last + 1);
    };

    return (
        <div className="grid gap-3">
            <div
                role="status"
                className="flex min-h-9 flex-wrap items-center gap-x-3 gap-y-2 text-sm text-muted-foreground"
            >
                {state.name === 'connecting' && (
                    <>
                        <Spinner /> {t('Opening the terminal…')}
                    </>
                )}
                {state.name === 'open' && (
                    <>
                        <span
                            aria-hidden="true"
                            className="size-2 rounded-full bg-emerald-500"
                        />
                        {t('Connected')}
                    </>
                )}
                {state.name === 'ended' && (
                    <>
                        <span>{state.why}</span>
                        <Button variant="outline" size="sm" onClick={reconnect}>
                            <RotateCw />
                            {t('Open a new terminal')}
                        </Button>
                    </>
                )}
            </div>
            <div className="overflow-hidden rounded-xl bg-[#0f172a] p-3">
                <div
                    ref={container}
                    className="h-[calc(100dvh-24rem)] min-h-80 font-mono"
                />
            </div>
        </div>
    );
}

/**
 * Whether the browser should handle a key itself: Ctrl+C while something is
 * selected copies it instead of stopping the program, and Ctrl+V pastes. On
 * a Mac both use Command, which the terminal leaves alone anyway.
 */
function isCopyOrPaste(event: KeyboardEvent, hasSelection: boolean): boolean {
    if (
        !event.ctrlKey ||
        event.altKey ||
        event.metaKey ||
        event.shiftKey ||
        /Mac|iPhone|iPad/.test(navigator.userAgent)
    ) {
        return false;
    }

    const key = event.key.toLowerCase();

    return key === 'v' || (key === 'c' && hasSelection);
}
