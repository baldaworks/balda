import { IntegrationID } from '../Destination';
import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';
export type Row = {
    id: string;
    cron: string;
    state: string;
    archived: boolean;
    source: string;
    report_to: string; integration_id?: string;
    next_run_at: string;
    last_run_at: string;
};
type Props = {
    rows: Row[];
    filters: { lifecycle: string; state: string; sort: string; page: number };
    total: number;
    previous: string;
    next: string;
};
export default function Schedules({ rows, filters, total, previous, next }: Props) {
    const query = new URLSearchParams();
    if (filters.lifecycle !== 'active') query.set('lifecycle', filters.lifecycle);
    if (filters.state !== 'all') query.set('state', filters.state);
    if (filters.sort !== 'asc') query.set('sort', filters.sort);
    if (filters.page > 1) query.set('page', String(filters.page));
    const detailsQuery = query.size ? '?' + query.toString() : '';
    query.set('new', '1');

    return (
        <Layout title="Schedules" action={
            <Link className="btn btn-primary" href={'/v2/schedules?' + query.toString()}>
                Add schedule
            </Link>
        }>
            <section className="card">
                <Form
                    className="card-body action-row align-items-end border-bottom"
                    action="/v2/schedules"
                    method="get"
                    key={filters.lifecycle + filters.state + filters.sort}
                >
                    <div>
                        <label className="form-label" htmlFor="lifecycle">Lifecycle</label>
                        <select className="form-select" id="lifecycle" name="lifecycle" defaultValue={filters.lifecycle}>
                            <option value="active">Active inventory</option>
                            <option value="deleted">Deleted</option>
                            <option value="all">All schedules</option>
                        </select>
                    </div>
                    <div>
                        <label className="form-label" htmlFor="state">
                            State
                        </label>
                        <select className="form-select" id="state" name="state" defaultValue={filters.state}>
                            <option value="all">All</option>
                            <option value="active">Active</option>
                            <option value="disabled">Disabled</option>
                        </select>
                    </div>
                    <div>
                        <label className="form-label" htmlFor="sort">
                            Sort by ID
                        </label>
                        <select className="form-select" id="sort" name="sort" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option>
                            <option value="desc">Descending</option>
                        </select>
                    </div>
                    <button className="btn btn-outline-primary" type="submit">
                        Apply
                    </button>
                </Form>
                <header className="card-header">
                    <h2 className="card-title" id="schedule-inventory-title">Recurring schedules</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <div className="table-responsive" role="region" aria-labelledby="schedule-inventory-title" tabIndex={0}>
                    <table className="table table-hover access-table">
                        <thead>
                            <tr>
                                <th scope="col">Schedule</th>
                                <th scope="col">Source</th>
                                <th scope="col">Report to</th>
                                <th scope="col">State</th>
                                <th scope="col">Next run (UTC)</th>
                                <th scope="col">Last run (UTC)</th>
                            </tr>
                        </thead>
                        <tbody>
                            {rows.map((row) => (
                                <tr key={row.id}>
                                    <th scope="row" className="fw-normal">
                                        <Link href={'/v2/schedules/' + encodeURIComponent(row.id) + detailsQuery}>{row.id}</Link>
                                        <div className="small text-body-secondary text-break">
                                            <span className="visually-hidden">Cron (UTC): </span>
                                            {row.cron}
                                        </div>
                                    </th>
                                    <td>{row.source === 'config' ? 'Configuration' : 'Backoffice'}</td>
                                    <td className="text-break">{row.report_to || 'None'}<IntegrationID id={row.integration_id} /></td>
                                    <td>
                                        <span
                                            className={
                                                'status-chip ' +
                                                (!row.archived && row.state === 'active'
                                                    ? 'status-chip--success'
                                                    : 'status-chip--warning')
                                            }
                                        >
                                            {row.archived ? 'Deleted' : row.state === 'active' ? 'Scheduled' : 'Disabled'}
                                        </span>
                                    </td>
                                    <td className="text-nowrap">{row.archived ? '—' : row.next_run_at || '—'}</td>
                                    <td className="text-nowrap">{row.last_run_at || '—'}</td>
                                </tr>
                            ))}
                            {!rows.length && <tr><td colSpan={6} className="empty-table-message">No schedules match these filters.</td></tr>}
                        </tbody>
                    </table>
                </div>
                <nav className="card-body action-row" aria-label="Pagination">
                    {previous && (
                        <Link className="btn btn-outline-secondary" href={previous}>
                            Previous page
                        </Link>
                    )}
                    <span>Page {filters.page}</span>
                    {next && (
                        <Link className="btn btn-outline-secondary" href={next}>
                            Next page
                        </Link>
                    )}
                </nav>
            </section>
        </Layout>
    );
}
