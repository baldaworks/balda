import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { Row } from './Schedules';

export type ScheduleDetail = Row & {
    definition?: {
        source: string;
        version: string;
        report_to: string;
        content: string;
        keep_session: boolean;
    };
};

export default function Schedule({ schedule, list, edit, remove }: {
    schedule: ScheduleDetail;
    list: string;
    edit?: string;
    remove?: string;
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
                        <dd>{schedule.state}</dd>
                        {definition && <>
                            <dt>Source</dt>
                            <dd>{definition.source}{definition.source !== 'managed' && ' · Read-only'}</dd>
                            <dt>Report to</dt>
                            <dd>{definition.report_to || 'None'}</dd>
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
            {remove && <section className="card mt-4" aria-labelledby="delete-title">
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
