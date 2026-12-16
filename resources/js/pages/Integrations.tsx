import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';
import { Actions, type Connection, IntegrationError, root, Status, transports, useConnectionStatus } from '../IntegrationControls';

type Props = {
    rows: Connection[]; query: string; previous: string; next: string; total: number;
    filters: { q: string; channel_type: string; status: string; sort: string; direction: string; page: number; per_page: number };
};

export default function Integrations({ rows, filters, query, previous, next, total }: Props) {
    useConnectionStatus(rows.some(row => row.status === 'Connecting'));
    const suffix = query ? '?' + query : '';
    const filtered = filters.q || filters.channel_type || filters.status;
    const columns = [['display_name', 'Name'], ['channel_type', 'Transport'], ['status', 'Status']];
    function sortLink(field: string, title: string) {
        const active = field === filters.sort;
        const next = new URLSearchParams(query);
        next.delete('page');
        next.set('sort', field);
        next.set('direction', active && filters.direction === 'asc' ? 'desc' : 'asc');
        const icon = !active ? 'arrow-down-up' : filters.direction === 'asc' ? 'arrow-up' : 'arrow-down';
        return <Link href={root + '?' + next} className="text-decoration-none">{title} <i className={'bi bi-' + icon} aria-hidden="true" /></Link>;
    }
    return <Layout title="Integrations" description="Connect messaging services and manage how they receive messages."
        action={<Link href={root + '/new' + suffix} className="btn btn-primary">Add integration</Link>}>
        <IntegrationError />
        <section className="card mb-4">
            <Form method="get" action={root} className="card-body integration-filters" key={query}>
                <label>Search by name<input className="form-control" type="search" name="q" defaultValue={filters.q} maxLength={120} /></label>
                <label>Transport<select name="channel_type" className="form-select" defaultValue={filters.channel_type}>
                    <option value="">All</option>{Object.entries(transports).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                </select></label>
                <label>Status<select name="status" className="form-select" defaultValue={filters.status}>
                    <option value="">All</option>{['Connected', 'Connecting', 'Disabled', 'Error'].map(label => <option key={label}>{label}</option>)}
                </select></label>
                <input type="hidden" name="sort" value={filters.sort} /><input type="hidden" name="direction" value={filters.direction} />
                <label>Rows per page<select className="form-select" name="per_page" defaultValue={filters.per_page}>
                    {[10, 25, 50, 100].map(n => <option key={n}>{n}</option>)}
                </select></label>
                <div className="action-row"><button className="btn btn-outline-secondary">Apply</button><Link href={root}>Reset</Link></div>
            </Form>
        </section>
        <section className="card">
            {!rows.length ? <div className="card-body text-center py-5">
                <i className="bi bi-plug fs-2" aria-hidden="true" />
                <h2 className="h5">{filtered ? 'No matching integrations' : 'No integrations yet'}</h2>
                {filtered ? <Link href={root}>Clear filters</Link> : <p className="mb-0">Choose Add integration to connect your first bot.</p>}
            </div> : <>
                <div className="integration-sort card-body">Sort by {columns.map(([field, title]) => <span key={field}>{sortLink(field, title)}</span>)}</div>
                <table aria-label="Integrations" className="table integrations-table">
                    <thead><tr>{columns.map(([field, title]) => <th key={field} scope="col"
                        aria-sort={field !== filters.sort ? 'none' : filters.direction === 'asc' ? 'ascending' : 'descending'}>
                        {sortLink(field, title)}</th>)}<th className="text-end">Actions</th></tr></thead>
                    <tbody>{rows.map(row => <tr key={row.id}>
                        <td><Link href={root + '/' + row.id + suffix}>{row.display_name}</Link></td>
                        <td>{transports[row.channel_type]}{row.settings.mode && <span className="text-body-secondary"> · {row.settings.mode}</span>}</td>
                        <td><Status status={row.status} /></td>
                        <td><Actions item={row} query={query} /></td>
                    </tr>)}</tbody>
                </table>
                <nav aria-label="Pagination" className="card-body action-row">
                    <span className="me-auto">{total} {total === 1 ? 'integration' : 'integrations'} · Page {filters.page}</span>
                    {previous && <Link className="btn btn-outline-secondary" href={previous}>Previous page</Link>}
                    {next && <Link className="btn btn-outline-secondary" href={next}>Next page</Link>}
                </nav>
            </>}
        </section>
    </Layout>;
}
