import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { Row } from './Schedules';
export default function Schedule({ schedule }: { schedule: Row }) {
    return (
        <Layout title={schedule.id}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title">Schedule details</h2>
                </header>
                <div className="card-body">
                    <dl className="fact-list mb-3">
                        <dt>Cron (UTC)</dt>
                        <dd>{schedule.cron}</dd>
                        <dt>State</dt>
                        <dd>{schedule.state}</dd>
                    </dl>
                    <Link className="btn btn-outline-primary" href="/v2/schedules">
                        All schedules
                    </Link>
                </div>
            </section>
        </Layout>
    );
}
