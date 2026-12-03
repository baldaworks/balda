import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { Row } from './Schedules';
export default function Schedule({ schedule }: { schedule: Row }) {
    return (
        <Layout title={schedule.id}>
            <section>
                <h2>Schedule details</h2>
                <dl>
                    <dt>Cron (UTC)</dt>
                    <dd>{schedule.cron}</dd>
                    <dt>State</dt>
                    <dd>{schedule.state}</dd>
                </dl>
                <Link href="/schedules">All schedules</Link>
            </section>
        </Layout>
    );
}
