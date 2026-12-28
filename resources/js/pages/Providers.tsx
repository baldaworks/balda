import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { ProviderRow } from '../ProviderEditor';

type Props = {
    rows: ProviderRow[];
    filters: { lifecycle: string; q: string; sort: string; page: number };
    total: number;
    previous: string;
    next: string;
};

export default function Providers({ rows, filters, total, previous, next }: Props) {
    const current = new URLSearchParams();
    if (filters.lifecycle !== 'active') current.set('lifecycle', filters.lifecycle);
    if (filters.q) current.set('q', filters.q);
    if (filters.sort === 'desc') current.set('sort', filters.sort);
    if (filters.page > 1) current.set('page', String(filters.page));
    const query = current.size ? '?' + current.toString() : '';
    return (
        <Layout title="Providers" action={<Link href={'/providers' + (query ? query + '&' : '?') + 'new=1'} className="btn btn-primary">Add provider</Link>}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="provider-inventory">Provider inventory</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <GridFilters action="/providers" key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search providers" value={filters.q} />
                    <GridSelect name="lifecycle" label="Lifecycle" value={filters.lifecycle}>
                        <option value="active">Active inventory</option><option value="deleted">Deleted</option><option value="all">All providers</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" tabIndex={0} role="region" aria-labelledby="provider-inventory">
                    <table className="table table-hover providers-table mb-0">
                        <thead><tr>
                            <SortHeading filters={filters} label="Sort by ID">Provider</SortHeading><th scope="col">Source</th><th scope="col">Type</th>
                            <th scope="col">Model or mode</th><th scope="col">State</th><th scope="col">Revision</th>
                        </tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.id}>
                                <td><Link href={'/providers/' + encodeURIComponent(row.id) + query}>{row.id}</Link></td>
                                <td>{row.source}</td>
                                <td>{row.type}{row.ssh_connection_id && <span className="badge text-bg-secondary ms-2">SSH</span>}</td>
                                <td>{row.model_or_mode || row.members || '—'}</td>
                                <td>{row.state}</td>
                                <td><code>{row.revision || '—'}</code></td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={6} className="empty-table-message">No providers match these filters.</td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
