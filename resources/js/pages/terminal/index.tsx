import { Head, Link, usePoll } from '@inertiajs/react';
import { SquareTerminal } from 'lucide-react';
import { useEffect } from 'react';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { WebTerminal } from '@/components/web-terminal';
import { t } from '@/lib/i18n';
import { index as sshIndex } from '@/routes/ssh';

type Props = {
    access: {
        /** The package includes SSH. */
        allowed: boolean;
        /** The account has a shell. */
        active: boolean;
        /** The agent is still applying the last change of it. */
        pending: boolean;
    };
};

export default function TerminalIndex({ access }: Props) {
    // The shell can only start once the agent has set SSH up.
    const { start, stop } = usePoll(
        2000,
        { only: ['access'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (access.pending) {
            start();
        } else {
            stop();
        }
    }, [access.pending, start, stop]);

    return (
        <>
            <Head title={t('Terminal')} />

            <PageHeader
                title={t('Terminal')}
                description={t(
                    'Your SSH shell, in the browser. It closes when you leave this page.',
                )}
            />

            <Panel>
                {access.active && !access.pending ? (
                    <WebTerminal />
                ) : (
                    <NoTerminal access={access} />
                )}
            </Panel>
        </>
    );
}

/** Why there is no terminal, and what to do about it. */
function NoTerminal({ access }: Props) {
    if (access.active) {
        return (
            <p
                role="status"
                className="flex items-center gap-2 text-sm text-muted-foreground"
            >
                <Spinner />{' '}
                {t('SSH is being set up. The terminal opens by itself.')}
            </p>
        );
    }

    return (
        <div className="grid justify-items-start gap-4 text-sm">
            <p>
                {access.allowed
                    ? t(
                          'The terminal is your SSH shell, and SSH is off. Turn it on to use the terminal.',
                      )
                    : t(
                          'The terminal is your SSH shell, and your package does not include SSH.',
                      )}
            </p>
            {access.allowed && (
                <Button asChild>
                    <Link href={sshIndex()}>
                        <SquareTerminal />
                        {t('Open the SSH page')}
                    </Link>
                </Button>
            )}
        </div>
    );
}
