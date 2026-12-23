import type { Terminal } from '@xterm/xterm';
import { sendJson } from '@/lib/file-manager';
import { t } from '@/lib/i18n';
import { ticket as requestTicket } from '@/routes/terminal';

type Ticket = { ticket: string; path: string };

/** What the browser sends at once; the agent refuses messages over 64 KB. */
const CHUNK = 32 * 1024;

/**
 * How much output may wait to be drawn before the agent is asked to hold the
 * rest back, and when it may go on: a command that prints without end would
 * otherwise fill the browser's memory.
 */
const HIGH_WATER = 512 * 1024;
const LOW_WATER = 128 * 1024;

/** The exit code of a shell that was killed: 128 and SIGKILL's number. */
const KILLED = 128 + 9;

/** Why a terminal closed, in words; the codes are the agent's (internal/terminal). */
function closeReason(code: number, exitCode: number | null): string {
    if (exitCode === KILLED) {
        return t(
            'The server ended the shell. That happens when SSH is turned off, the account is suspended, or the shell used too much memory.',
        );
    }

    if (exitCode !== null) {
        return exitCode === 0
            ? t('The shell has ended.')
            : t('The shell has ended (exit code :code).', { code: exitCode });
    }

    switch (code) {
        case 1001:
            return t(
                'The server closed the terminal because its agent restarts. Try again in a moment.',
            );
        case 4401:
            return t('The terminal took too long to open. Try again.');
        case 4403:
            return t('SSH is off for this account, so it has no terminal.');
        case 4408:
            return t(
                'The terminal was closed because nothing happened in it for a while.',
            );
        case 4410:
            return t(
                'The terminal was closed because it was open for too long.',
            );
        case 4429:
            return t('Too many terminals are open. Close one, then try again.');
        default:
            return t('The connection to the terminal was lost.');
    }
}

/**
 * Connect term to a new shell of the signed-in account: ask the panel for a
 * ticket, then show it to the agent over a WebSocket. onOpen is called once
 * the shell prints something, onEnd once when it is over, unless the returned
 * function, which closes the terminal, was called before.
 */
export function connectTerminal(
    term: Terminal,
    { onOpen, onEnd }: { onOpen: () => void; onEnd: (why: string) => void },
): () => void {
    let socket: WebSocket | null = null;
    let over = false;

    const finish = (why: string) => {
        if (!over) {
            over = true;
            onEnd(why);
        }
    };

    sendJson<Ticket>(requestTicket.url(), 'POST', {})
        .then(({ ticket, path }) => {
            if (!over) {
                socket = openSocket(term, ticket, path, onOpen, finish);
            }
        })
        .catch((error: unknown) => {
            // A SyntaxError: the answer was a page, such as the sign-in page.
            finish(
                error instanceof Error && !(error instanceof SyntaxError)
                    ? error.message
                    : t('The connection to the terminal was lost.'),
            );
        });

    return () => {
        over = true;
        socket?.close();
    };
}

function openSocket(
    term: Terminal,
    ticket: string,
    path: string,
    onOpen: () => void,
    finish: (why: string) => void,
): WebSocket {
    const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws';
    const socket = new WebSocket(`${scheme}://${window.location.host}${path}`);
    const encoder = new TextEncoder();

    let exitCode: number | null = null;
    let started = false;
    let waiting = 0;
    let paused = false;

    socket.binaryType = 'arraybuffer';

    const send = (message: object) => {
        if (socket.readyState === WebSocket.OPEN) {
            socket.send(JSON.stringify(message));
        }
    };

    const type = (bytes: Uint8Array<ArrayBuffer>) => {
        for (let start = 0; start < bytes.length; start += CHUNK) {
            if (socket.readyState === WebSocket.OPEN) {
                socket.send(bytes.subarray(start, start + CHUNK));
            }
        }
    };

    const draw = (output: Uint8Array) => {
        waiting += output.length;

        if (!paused && waiting > HIGH_WATER) {
            paused = true;
            send({ type: 'pause' });
        }

        term.write(output, () => {
            waiting -= output.length;

            if (paused && waiting < LOW_WATER) {
                paused = false;
                send({ type: 'resume' });
            }
        });
    };

    const listeners = [
        term.onData((text) => type(encoder.encode(text))),
        // Mouse reports of programs such as mc: bytes, not text.
        term.onBinary((text) =>
            type(Uint8Array.from(text, (char) => char.charCodeAt(0))),
        ),
        term.onResize(({ cols, rows }) => send({ type: 'resize', cols, rows })),
    ];

    socket.addEventListener('open', () => {
        send({ ticket, cols: term.cols, rows: term.rows });
    });

    socket.addEventListener('message', ({ data }: MessageEvent<unknown>) => {
        if (data instanceof ArrayBuffer) {
            if (!started) {
                started = true;
                onOpen();
            }

            draw(new Uint8Array(data));
        } else if (typeof data === 'string') {
            const message = JSON.parse(data) as { type: string; code: number };

            if (message.type === 'exit') {
                exitCode = message.code;
            }
        }
    });

    socket.addEventListener('close', ({ code }) => {
        listeners.forEach((listener) => listener.dispose());
        finish(closeReason(code, exitCode));
    });

    return socket;
}
