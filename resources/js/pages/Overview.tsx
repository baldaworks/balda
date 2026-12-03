import { Link } from '@inertiajs/react';
import Layout from '../Layout';
export default function Overview({ total }: { total: number }) {
    return (
        <Layout title="Overview">
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title">Recurring schedules</h2>
                </header>
                <div className="card-body">
                    <p>{total} schedules</p>
                    <Link className="btn btn-outline-primary" href="/v2/schedules">
                        View schedules
                    </Link>
                </div>
            </section>
        </Layout>
    );
}
