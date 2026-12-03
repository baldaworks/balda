import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';
export type Row = { id: string; cron: string; state: string };
type Props = {
    rows: Row[];
    filters: { state: string; sort: string; page: number };
    total: number;
    previous: string;
    next: string;
};
export default function Schedules({ rows, filters, total, previous, next }: Props) {
    return (
        <Layout title="Schedules">
            <section>
                <Form action="/schedules" method="get" key={filters.state + filters.sort}>
                    <div>
                        <label htmlFor="state">State</label>
                        <select id="state" name="state" defaultValue={filters.state}>
                            <option value="all">All</option>
                            <option value="active">Active</option>
                            <option value="disabled">Disabled</option>
                        </select>
                    </div>
                    <div>
                        <label htmlFor="sort">Sort by ID</label>
                        <select id="sort" name="sort" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option>
                            <option value="desc">Descending</option>
                        </select>
                    </div>
                    <button>Apply</button>
                </Form>
                <h2>
                    Recurring schedules <small>({total})</small>
                </h2>
                <div className="table-scroll">
                    <table>
                        <thead>
                            <tr>
                                <th>Schedule</th>
                                <th>Cron (UTC)</th>
                                <th>State</th>
                            </tr>
                        </thead>
                        <tbody>
                            {rows.map((row) => (
                                <tr key={row.id}>
                                    <td>
                                        <Link href={'/schedules/' + encodeURIComponent(row.id)}>{row.id}</Link>
                                    </td>
                                    <td>{row.cron}</td>
                                    <td>{row.state}</td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
                <nav aria-label="Pagination">
                    {previous && <Link href={previous}>Previous page</Link>}
                    <span>Page {filters.page}</span>
                    {next && <Link href={next}>Next page</Link>}
                </nav>
            </section>
        </Layout>
    );
}
