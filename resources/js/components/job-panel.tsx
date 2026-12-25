import { router, usePoll } from '@inertiajs/react';
import { CheckCircle2, ShieldAlert } from 'lucide-react';
import { useEffect, useRef } from 'react';
import { Panel } from '@/components/panel';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Spinner } from '@/components/ui/spinner';
import { formatRelative } from '@/lib/format';
import { t } from '@/lib/i18n';

/** A change of the server the agent makes in the background. */
export type AgentJob = {
    started_at: string;
    running: boolean;
    exit_code: number | null;
    error: string;
    log: string[];
};

/**
 * Follow the page's `job` prop until the change is done, then load the props
 * that show what the server has now.
 */
export function useFollowJob(job: AgentJob | null, after: string[]): boolean {
    const running = job?.running === true;
    const wasRunning = useRef(running);
    const only = useRef(after);
    const { start, stop } = usePoll(
        3_000,
        { only: ['job'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (running) {
            start();
        } else {
            stop();

            if (wasRunning.current) {
                router.reload({ only: only.current });
            }
        }

        wasRunning.current = running;
    }, [running, start, stop]);

    return running;
}

/** Why a change failed, for the text that says so. */
export function jobError(job: AgentJob): string {
    return (
        job.error ||
        t('the process stopped before it finished; see the log below.')
    );
}

/** The change under way, or how the last one went. */
export function JobPanel({ job, text }: { job: AgentJob; text: string }) {
    const failed = !job.running && job.exit_code !== 0;
    let icon = <CheckCircle2 />;

    if (job.running) {
        icon = <Spinner />;
    } else if (failed) {
        icon = <ShieldAlert />;
    }

    return (
        <Panel
            title={job.running ? t('Change in progress') : t('Last change')}
            description={formatRelative(job.started_at)}
        >
            <Alert variant={failed ? 'destructive' : 'default'}>
                {icon}
                <AlertDescription className="break-words">
                    {text}
                </AlertDescription>
            </Alert>

            {job.log.length > 0 && (
                <details className="mt-4 text-sm" open={job.running || failed}>
                    <summary className="cursor-pointer text-muted-foreground">
                        {t('Process log')}
                    </summary>
                    <pre className="mt-2 max-h-72 overflow-auto rounded-xl bg-muted p-3 text-xs leading-relaxed whitespace-pre-wrap">
                        {job.log.join('\n')}
                    </pre>
                </details>
            )}
        </Panel>
    );
}
