import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';

type HookRow = { name: string; event: string; provider: string; enabled: boolean };
export type HookMetadata = { version: string; events: string[]; capabilities: string };

type Props = {
    rows: HookRow[];
    metadata: HookMetadata;
    filters: { state: string; q: string; sort: string; page: number };
    total: number;
    query: string;
    previous: string;
    next: string;
};

export default function Hooks({ rows, metadata, filters, total, query, previous, next }: Props) {
    return (
        <Layout title="Agent hooks" action={<Link href="/v2/hooks?new=1" className="btn btn-primary">Add hook</Link>}>
            {metadata.capabilities && <p className="alert alert-info">{metadata.capabilities}</p>}
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="hook-inventory">Hook inventory</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <Form action="/v2/hooks" method="get" className="card-body action-row align-items-end border-bottom"
                    key={JSON.stringify([filters.state, filters.q, filters.sort])}>
                    <div>
                        <label className="form-label" htmlFor="hook-search">Search hooks</label>
                        <input id="hook-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                    </div>
                    <div>
                        <label className="form-label" htmlFor="hook-state">State</label>
                        <select id="hook-state" name="state" className="form-select" defaultValue={filters.state}>
                            <option value="all">All hooks</option><option value="enabled">Enabled</option><option value="disabled">Disabled</option>
                        </select>
                    </div>
                    <div>
                        <label className="form-label" htmlFor="hook-sort">Sort by name</label>
                        <select id="hook-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option><option value="desc">Descending</option>
                        </select>
                    </div>
                    <button className="btn btn-outline-primary" type="submit">Apply</button>
                </Form>
                <div className="table-responsive" role="region" aria-labelledby="hook-inventory" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr><th scope="col">Name</th><th scope="col">Event</th><th scope="col">Provider</th><th scope="col">State</th></tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.name}>
                                <td><Link href={'/v2/hooks/' + encodeURIComponent(row.name) + (query ? '?' + query : '')}>{row.name}</Link></td>
                                <td>{row.event}</td><td>{row.provider || 'All providers'}</td><td>{row.enabled ? 'Enabled' : 'Disabled'}</td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={4} className="empty-table-message">No agent hooks match these filters.</td></tr>}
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
