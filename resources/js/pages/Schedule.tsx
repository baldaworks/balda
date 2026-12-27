import { IntegrationID } from '../Destination';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import ScheduleHistory, { type HistoryProps } from '../ScheduleHistory';
import type { Row } from './Schedules';

export type ScheduleDetail = Row & {
    definition?: {
        source: string;
        version: string;
        report_to: string; integration_id?: string;
        provider_id?: string;
        content: string;
        keep_session: boolean;
    };
};

export default function Schedule({ schedule, list, edit, remove, selection, runNow, ...history }: HistoryProps & {
    schedule: ScheduleDetail;
    list: string;
    edit?: string;
    remove?: string;
    selection?: string;
    runNow?: string;
}) {
    const definition = schedule.definition;

    return (
        <Layout title={schedule.id}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title">Current state</h2>
                    {edit && <Link className="btn btn-primary" href={edit}>Edit schedule</Link>}
                </header>
                <div className="card-body">
                    <dl className="fact-list mb-3">
                        <dt>Cron (UTC)</dt>
                        <dd>{schedule.cron}</dd>
                        <dt>State</dt>
                        <dd>{schedule.archived ? 'Deleted' : schedule.state}</dd>
                        <dt>Next run</dt>
                        <dd>{schedule.archived ? '—' : schedule.next_run_at || '—'}</dd>
                        <dt>Last run</dt>
                        <dd>{schedule.last_run_at || '—'}</dd>
                        {definition && <>
                            <dt>Source</dt>
                            <dd>{definition.source}{definition.source !== 'managed' && ' · Read-only'}</dd>
                            <dt>Provider</dt>
                            <dd className="text-break">{definition.provider_id || 'Automatic'}</dd>
                            <dt>Report to</dt>
                            <dd>{definition.report_to || 'None'}<IntegrationID id={definition.integration_id} /></dd>
                            <dt>Keep session</dt>
                            <dd>{definition.keep_session ? 'Yes' : 'No'}</dd>
                        </>}
                    </dl>
                    {definition && <>
                        <h3 className="h6">Content</h3>
                        <p className="text-break archive-text">{definition.content}</p>
                    </>}
                    <Link className="btn btn-outline-primary" href={list}>All schedules</Link>
                </div>
            </section>
            {selection && <section className="card mt-4">
                <header className="card-header"><h2 className="card-title">Availability</h2></header>
                <div className="card-body">
                    <Link href={selection} className="btn btn-outline-primary">
                        {schedule.state === 'disabled' ? 'Enable schedule' : 'Disable schedule'}
                    </Link>
                </div>
            </section>}
            {runNow && <section className="card mt-4">
                <header className="card-header"><h2 className="card-title">Run now</h2></header>
                <div className="card-body">
                    <Link href={runNow} className="btn btn-outline-primary">Run now</Link>
                </div>
            </section>}
            <ScheduleHistory {...history} />
            {remove && <section className="card danger-zone mt-4" aria-labelledby="delete-title">
                <header className="card-header">
                    <h2 className="card-title" id="delete-title">Delete schedule</h2>
                </header>
                <div className="card-body">
                    <Link className="btn btn-outline-danger" href={remove}>Delete schedule</Link>
                </div>
            </section>}
        </Layout>
    );
}
