import { Form, Link } from '@inertiajs/react';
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
        <Layout title="Providers" action={<Link href="/v2/providers?new=1" className="btn btn-primary">Add provider</Link>}>
            <section className="card">
                <Form action="/v2/providers" method="get" className="card-body action-row align-items-end border-bottom"
                    key={[filters.lifecycle, filters.q, filters.sort].join(':')}>
                    <div>
                        <label className="form-label" htmlFor="provider-lifecycle">Lifecycle</label>
                        <select id="provider-lifecycle" name="lifecycle" className="form-select" defaultValue={filters.lifecycle}>
                            <option value="active">Active inventory</option><option value="deleted">Deleted</option><option value="all">All providers</option>
                        </select>
                    </div>
                    <div>
                        <label className="form-label" htmlFor="provider-search">Search providers</label>
                        <input id="provider-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                    </div>
                    <div>
                        <label className="form-label" htmlFor="provider-sort">Sort by ID</label>
                        <select id="provider-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option><option value="desc">Descending</option>
                        </select>
                    </div>
                    <button className="btn btn-outline-primary" type="submit">Apply</button>
                </Form>
                <header className="card-header">
                    <h2 className="card-title" id="provider-inventory">Provider inventory</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <div className="table-responsive" tabIndex={0} role="region" aria-labelledby="provider-inventory">
                    <table className="table table-hover access-table mb-0">
                        <thead><tr>
                            <th scope="col">Provider</th><th scope="col">Source</th><th scope="col">Type</th>
                            <th scope="col">Model or mode</th><th scope="col">State</th><th scope="col">Revision</th>
                        </tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.id}>
                                <td><Link href={'/v2/providers/' + encodeURIComponent(row.id) + query}>{row.id}</Link></td>
                                <td>{row.source}</td>
                                <td>{row.type}</td>
                                <td>{row.model_or_mode || row.members || '—'}</td>
                                <td>{row.state}</td>
                                <td><code>{row.revision || '—'}</code></td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={6} className="empty-table-message">No providers match these filters.</td></tr>}
                        </tbody>
                    </table>
                </div>
                <nav className="card-body action-row" aria-label="Pagination">
                    {previous && <Link className="btn btn-outline-secondary" href={previous}>Previous page</Link>}
                    <span>Page {filters.page}</span>
                    {next && <Link className="btn btn-outline-secondary" href={next}>Next page</Link>}
                </nav>
            </section>
        </Layout>
    );
}
