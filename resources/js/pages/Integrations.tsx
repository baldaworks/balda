import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';
import { Actions, type Connection, IntegrationError, root, Status, transportIcons, transports, useConnectionStatus } from '../IntegrationControls';

type Props = {
    rows: Connection[]; query: string; previous: string; next: string; total: number;
    filters: { q: string; channel_type: string; status: string; sort: string; direction: string; page: number; per_page: number };
};

function pageButton(href: string, label: string, direction: string) {
    const content = <>
        <i className={'bi bi-chevron-' + direction} aria-hidden="true" />
        <span>{direction === 'left' ? 'Previous' : 'Next'}</span>
    </>;
    const props = { className: 'btn btn-outline-secondary', 'aria-label': label, title: label };
    return href ? <Link {...props} href={href}>{content}</Link> : <button {...props} disabled>{content}</button>;
}

export default function Integrations({ rows, filters, query, previous, next, total }: Props) {
    useConnectionStatus(rows.some(row => row.status === 'Connecting'));
    const suffix = query ? '?' + query : '';
    const filtered = filters.q || filters.channel_type || filters.status;
    const first = (filters.page - 1) * filters.per_page + 1;
    const columns = [['display_name', 'Name'], ['channel_type', 'Transport'], ['status', 'Status']];
    function sortLink(field: string, title: string) {
        const active = field === filters.sort;
        const next = new URLSearchParams(query);
        next.delete('page');
        next.set('sort', field);
        next.set('direction', active && filters.direction === 'asc' ? 'desc' : 'asc');
        const icon = !active ? 'arrow-down-up' : filters.direction === 'asc' ? 'arrow-up' : 'arrow-down';
        return <Link href={root + '?' + next} className="text-decoration-none" aria-label={title}>{title} <i className={'bi bi-' + icon} aria-hidden="true" /></Link>;
    }
    return <Layout title="Integrations" description="Configure messaging transports and monitor connection status."
        action={<Link href={root + '/new' + suffix} className="btn btn-primary integration-add"><i className="bi bi-plus-lg" aria-hidden="true" /> Add integration</Link>}>
        <IntegrationError />
        <section className="card integration-inventory" aria-label="Integrations list">
            <Form id="integration-filters" method="get" action={root} className="card-body integration-filters" key={query}>
                <label>Search by name
                    <span className="integration-search">
                        <i className="bi bi-search" aria-hidden="true" />
                        <input className="form-control" type="search" name="q" defaultValue={filters.q} maxLength={120} placeholder="Search integrations" />
                    </span>
                </label>
                <label>Transport<select name="channel_type" className="form-select" defaultValue={filters.channel_type}>
                    <option value="">All transports</option>{Object.entries(transports).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                </select></label>
                <label>Status<select name="status" className="form-select" defaultValue={filters.status}>
                    <option value="">All statuses</option>{['Connected', 'Connecting', 'Disabled', 'Error'].map(label => <option key={label}>{label}</option>)}
                </select></label>
                <input type="hidden" name="sort" value={filters.sort} /><input type="hidden" name="direction" value={filters.direction} />
                {!rows.length && <input type="hidden" name="per_page" value={filters.per_page} />}
                <div className="action-row">
                    <button className="btn btn-outline-primary"><i className="bi bi-funnel" aria-hidden="true" /> Apply</button>
                    <Link href={root} className="btn btn-outline-secondary" aria-label="Reset" title="Reset filters">
                        <i className="bi bi-arrow-counterclockwise" aria-hidden="true" />
                    </Link>
                </div>
            </Form>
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
                        <td>
                            <Link href={root + '/' + row.id + suffix} className="integration-name">
                                <i className={'transport-icon ' + row.channel_type + ' bi bi-' + transportIcons[row.channel_type]} aria-hidden="true" />
                                <span>{row.display_name}</span>
                            </Link>
                        </td>
                        <td>{transports[row.channel_type]}{row.settings.mode && <span className="text-body-secondary"> · {row.settings.mode}</span>}</td>
                        <td><Status status={row.status} /></td>
                        <td><Actions item={row} query={query} /></td>
                    </tr>)}</tbody>
                </table>
                <nav aria-label="Pagination" className="card-body integration-pagination">
                    <span>Showing {first}–{first + rows.length - 1} of {total} · Page {filters.page} of {Math.ceil(total / filters.per_page)}</span>
                    <label>Rows per page
                        <select className="form-select" name="per_page" form="integration-filters" value={filters.per_page}
                            onChange={event => event.currentTarget.form?.requestSubmit()}>
                            {[10, 25, 50, 100].map(n => <option key={n}>{n}</option>)}
                        </select>
                    </label>
                    <div className="action-row">
                        {pageButton(previous, 'Previous page', 'left')}
                        {pageButton(next, 'Next page', 'right')}
                    </div>
                </nav>
            </>}
        </section>
    </Layout>;
}
