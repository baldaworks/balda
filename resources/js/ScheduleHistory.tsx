import { Link } from '@inertiajs/react';

type Run = {
    id: string;
    requested_at: string;
    due_at: string;
    completed_at: string;
    trigger: string;
    state: string;
    failure: string;
};

export type HistoryProps = {
    runs?: (Run & { href: string })[];
    nextHistory?: string;
    historyError?: string;
    runError?: string;
    runDetail?: { run: Run; input: string; output: string; report_to: string };
};

const statuses: Record<string, string> = {
    queued: 'Queued', pending: 'Queued', retrying: 'Retrying', publishing: 'Starting',
    dispatched: 'Waiting for execution', running: 'Running', report_pending: 'Delivering report',
    succeeded: 'Succeeded', failed: 'Failed', canceled: 'Canceled',
};
const failures: Record<string, string> = {
    selection_changed: 'Schedule selection changed before execution.',
    execution_failed: 'Execution failed.',
    delivery_failed: 'Report delivery failed.',
    report_alias_unavailable: 'Report destination unavailable for this run.',
};

function status(run: Run) {
    return statuses[run.state] ?? 'Status unavailable';
}

function failure(run: Run) {
    return run.failure ? failures[run.failure] ?? 'Execution could not complete.' : '';
}

export default function ScheduleHistory({ runs, nextHistory, historyError, runError, runDetail }: HistoryProps) {
    return (
        <>
            {runError && <p role="alert" className="alert alert-warning mt-4">{runError}</p>}
            {runDetail && <section className="card mt-4" aria-label="Run input and output">
                <header className="card-header">
                    <h2 className="card-title">Run detail · {status(runDetail.run)}</h2>
                </header>
                <div className="card-body">
                    {runDetail.run.failure && <p className="text-body-secondary">{failure(runDetail.run)}</p>}
                    <dl className="fact-list">
                        <dt>Selected report locator</dt>
                        <dd>{runDetail.report_to || 'None selected'}</dd>
                    </dl>
                    <h3 className="h6">Input</h3>
                    <pre className="archive-text">{runDetail.input}</pre>
                    <h3 className="h6">Output</h3>
                    {runDetail.output
                        ? <pre className="archive-text">{runDetail.output}</pre>
                        : <p className="text-body-secondary">No output recorded yet.</p>}
                </div>
            </section>}
            <section className="card mt-4">
                <header className="card-header"><h2 className="card-title" id="run-history">Run history</h2></header>
                {historyError
                    ? <div className="card-body"><p className="alert alert-warning mb-0" role="alert">{historyError}</p></div>
                    : <div className="table-responsive" role="region" aria-labelledby="run-history" tabIndex={0}>
                        <table className="table table-hover record-table mb-0">
                            <thead>
                                <tr>
                                    <th scope="col">Requested (UTC)</th>
                                    <th scope="col">Trigger</th>
                                    <th scope="col">Due (UTC)</th>
                                    <th scope="col">State</th>
                                    <th scope="col">Completed (UTC)</th>
                                </tr>
                            </thead>
                            <tbody>
                                {runs?.map(run => <tr key={run.id}>
                                    <td><span className="d-md-none record-label">Requested (UTC)</span><Link href={run.href}>{run.requested_at}</Link></td>
                                    <td><span className="d-md-none record-label">Trigger</span>{run.trigger === 'manual' ? 'Manual' : run.trigger === 'cron' ? 'Scheduled' : 'Unknown'}</td>
                                    <td><span className="d-md-none record-label">Due (UTC)</span>{run.due_at || '—'}</td>
                                    <td><span className="d-md-none record-label">State</span>{status(run)}{run.failure && <div className="text-body-secondary small">{failure(run)}</div>}</td>
                                    <td><span className="d-md-none record-label">Completed (UTC)</span>{run.completed_at || '—'}</td>
                                </tr>)}
                                {!runs?.length && <tr><td colSpan={5} className="empty-table-message">No runs yet.</td></tr>}
                            </tbody>
                        </table>
                    </div>}
                {nextHistory && <div className="card-body">
                    <Link className="btn btn-outline-secondary" href={nextHistory}>Older runs</Link>
                </div>}
            </section>
        </>
    );
}
