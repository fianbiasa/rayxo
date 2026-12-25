import { Form, Head, usePoll } from '@inertiajs/react';
import { ShieldAlert } from 'lucide-react';
import { useEffect } from 'react';
import type { ReactNode } from 'react';
import {
    run as runAudit,
    update as updateAudit,
} from '@/actions/App/Http/Controllers/Admin/SecurityAuditController';
import InputError from '@/components/input-error';
import type { AgentJob } from '@/components/job-panel';
import { jobError, JobPanel, useFollowJob } from '@/components/job-panel';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { StatusBadge } from '@/components/status-badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { auditNotes } from '@/lib/audit-notes';
import { formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';

type Finding = {
    /** Lynis's name for the check, such as SSH-7408. */
    test: string;
    text: string;
    /** The settings it is about, if it names any. */
    details: string[];
};

type Report = {
    /** 0 to 100. */
    score: number;
    tests: number;
    /** Unix seconds. */
    finished_at: number;
    warnings: Finding[];
    suggestions: Finding[];
};

type Props = {
    /** Null when the agent does not answer. */
    audit: { enabled: boolean; running: boolean; report: Report | null } | null;
    job: AgentJob | null;
};

export default function SecurityAudit({ audit, job }: Props) {
    const installing = useFollowJob(job, ['audit']);
    const running = audit?.running === true;
    const { start, stop } = usePoll(
        5_000,
        { only: ['audit'] },
        { autoStart: false },
    );

    useEffect(() => {
        if (running) {
            start();
        } else {
            stop();
        }
    }, [running, start, stop]);

    const report = audit?.report ?? null;

    return (
        <>
            <Head title={t('Security audit')} />

            <PageHeader
                title={t('Security audit')}
                description={t(
                    'Lynis looks at the settings of the server itself once a week and says what could be safer. It only reports: it changes and blocks nothing.',
                )}
            />

            {job !== null && (job.running || job.exit_code !== 0) && (
                <JobPanel
                    job={job}
                    text={
                        job.running
                            ? t('Installing Lynis…')
                            : t('Lynis could not be installed: :error', {
                                  error: jobError(job),
                              })
                    }
                />
            )}

            {audit === null ? (
                <Alert variant="destructive">
                    <ShieldAlert />
                    <AlertDescription>
                        {t(
                            'The agent did not answer. Check that rayxod is running: systemctl status rayxod',
                        )}
                    </AlertDescription>
                </Alert>
            ) : (
                <StatusPanel
                    enabled={audit.enabled}
                    running={running}
                    installing={installing}
                    report={report}
                />
            )}

            {report !== null && <Findings report={report} />}
        </>
    );
}

function StatusPanel({
    enabled,
    running,
    installing,
    report,
}: {
    enabled: boolean;
    running: boolean;
    installing: boolean;
    report: Report | null;
}) {
    return (
        <Panel title="Lynis">
            <div className="flex flex-wrap items-center gap-2">
                <StatusBadge
                    status={enabled ? 'active' : 'neutral'}
                    label={enabled ? t('Every week') : t('Off')}
                />
                {running && (
                    <StatusBadge
                        status="running"
                        label={t('Looking at the server')}
                    />
                )}
            </div>

            {report === null ? (
                <p className="mt-4 text-sm text-muted-foreground">
                    {enabled || running || installing
                        ? t(
                              'The first report is on its way; an audit takes a minute or two.',
                          )
                        : t(
                              'Turning it on installs Lynis from the packages of the distribution and runs the first audit. After that it runs every Sunday morning.',
                          )}
                </p>
            ) : (
                <div className="mt-4">
                    <p>
                        <span className="text-4xl font-bold tracking-tight tabular-nums">
                            {report.score}
                        </span>
                        <span className="text-muted-foreground"> / 100</span>
                    </p>
                    <p className="mt-1 text-sm text-muted-foreground">
                        {tc(
                            ':count test on :time.|:count tests on :time.',
                            report.tests,
                            {
                                time: formatDateTime(
                                    new Date(
                                        report.finished_at * 1000,
                                    ).toISOString(),
                                ),
                            },
                        )}{' '}
                        {t(
                            'The score is Lynis’s own. Some of its advice does not fit a hosting server, so 100 is not the goal; see whether it goes up or down.',
                        )}
                    </p>
                </div>
            )}

            <div className="mt-5 flex flex-wrap items-start gap-2">
                {enabled && (
                    <Form
                        {...runAudit.form()}
                        options={{ preserveScroll: true }}
                    >
                        {({ processing, errors }) => (
                            <>
                                <Button
                                    type="submit"
                                    disabled={processing || running}
                                >
                                    {(processing || running) && <Spinner />}
                                    {t('Run an audit now')}
                                </Button>
                                <InputError
                                    message={errors.security}
                                    className="mt-2"
                                />
                            </>
                        )}
                    </Form>
                )}
                <Form
                    {...updateAudit.form()}
                    options={{ preserveScroll: true }}
                    transform={() => ({ enabled: !enabled })}
                >
                    {({ processing, errors }) => (
                        <>
                            <Button
                                type="submit"
                                variant={enabled ? 'outline' : 'default'}
                                disabled={processing || installing}
                            >
                                {(processing || installing) && <Spinner />}
                                {enabled
                                    ? t('Turn off the weekly audit')
                                    : t('Turn on the weekly audit')}
                            </Button>
                            <InputError
                                message={errors.security}
                                className="mt-2"
                            />
                        </>
                    )}
                </Form>
            </div>
        </Panel>
    );
}

/** What needs a look, what could be better, and what RAYXO has covered. */
function Findings({ report }: { report: Report }) {
    const open = (finding: Finding) => auditNotes[finding.test] === undefined;
    const warnings = report.warnings.filter(open);
    const suggestions = report.suggestions.filter(open);
    const covered = [...report.warnings, ...report.suggestions].filter(
        (finding) => !open(finding),
    );

    return (
        <>
            <Panel
                title={t('Warnings')}
                description={t('Lynis writes its findings in English.')}
            >
                {warnings.length === 0 ? (
                    <Empty>{t('No warnings.')}</Empty>
                ) : (
                    <FindingList findings={warnings} />
                )}
            </Panel>

            <Panel
                title={t('Suggestions')}
                description={t(
                    'These would make the server a little harder to attack. None of them is urgent, and each can get in the way of something: look up what a change does before you make it.',
                )}
            >
                {suggestions.length === 0 ? (
                    <Empty>{t('No suggestions.')}</Empty>
                ) : (
                    <FindingList findings={suggestions} />
                )}
            </Panel>

            {covered.length > 0 && (
                <Panel
                    title={t('Not needed on this server')}
                    description={t(
                        'Advice of Lynis that does not fit a server with RAYXO, and why.',
                    )}
                >
                    <FindingList findings={covered} />
                </Panel>
            )}
        </>
    );
}

function Empty({ children }: { children: ReactNode }) {
    return <p className="text-sm text-muted-foreground">{children}</p>;
}

function FindingList({ findings }: { findings: Finding[] }) {
    return (
        <ul className="divide-y">
            {findings.map((finding, index) => {
                const note = auditNotes[finding.test];

                return (
                    <li
                        key={`${finding.test}-${index}`}
                        className="flex flex-col gap-1 py-3 first:pt-0 last:pb-0 sm:flex-row sm:gap-4"
                    >
                        <span className="w-28 shrink-0 font-mono text-xs leading-5 text-muted-foreground">
                            {finding.test}
                        </span>
                        <div className="min-w-0 text-sm">
                            <p className="break-words" lang="en">
                                {finding.text}
                            </p>
                            {finding.details.length > 0 && (
                                <ul
                                    className="mt-1 space-y-0.5 font-mono text-xs break-all text-muted-foreground"
                                    lang="en"
                                >
                                    {finding.details.map((detail) => (
                                        <li key={detail}>{detail}</li>
                                    ))}
                                </ul>
                            )}
                            {note !== undefined && (
                                <p className="mt-1 text-muted-foreground">
                                    {t(note)}
                                </p>
                            )}
                        </div>
                    </li>
                );
            })}
        </ul>
    );
}
