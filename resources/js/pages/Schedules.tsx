import { GridFilters, GridPagination, GridSelect, SortHeading } from '../GridFilters';
import { IntegrationID } from '../Destination';
import { Link } from '@inertiajs/react';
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
            <Link className="btn btn-primary" href={'/schedules?' + query.toString()}>
                Add schedule
            </Link>
        }>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="schedule-inventory-title">Recurring schedules</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <GridFilters action="/schedules" key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSelect name="lifecycle" label="Lifecycle" value={filters.lifecycle}>
                        <option value="active">Active inventory</option>
                        <option value="deleted">Deleted</option>
                        <option value="all">All schedules</option>
                    </GridSelect>
                    <GridSelect name="state" label="State" value={filters.state}>
                        <option value="all">All</option>
                        <option value="active">Active</option>
                        <option value="disabled">Disabled</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="schedule-inventory-title" tabIndex={0}>
                    <table className="table table-hover schedule-inventory-table">
                        <thead>
                            <tr>
                                <SortHeading filters={filters} label="Sort by ID">Schedule</SortHeading>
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
                                        <Link href={'/schedules/' + encodeURIComponent(row.id) + detailsQuery}>{row.id}</Link>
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
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
