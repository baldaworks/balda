import { Link } from '@inertiajs/react';
import Layout from '../Layout';
export default function Overview({ total }: { total: number }) {
    return (
        <Layout title="Overview">
            <section>
                <h2>Recurring schedules</h2>
                <p>{total} schedules</p>
                <Link href="/schedules">View schedules</Link>
            </section>
        </Layout>
    );
}
