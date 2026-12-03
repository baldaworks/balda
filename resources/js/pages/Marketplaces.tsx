import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';

export const marketplacesPath = '/v2/plugins/marketplaces';

export type MarketplaceRow = {
    name: string; source: string; ref: string; sparse: string; detail_path: string; expected_state: string;
    last_attempt: string; last_successful: string; resolved_revision: string; failed: boolean; available_plugins: number;
};

export function PluginTabs({ marketplaces }: { marketplaces: boolean }) {
    return <nav className="nav nav-tabs mb-4" aria-label="Plugins views">
        <Link href="/v2/plugins" className={'nav-link' + (marketplaces ? '' : ' active')} aria-current={marketplaces ? undefined : 'page'}>Installed</Link>
        <Link href={marketplacesPath} className={'nav-link' + (marketplaces ? ' active' : '')} aria-current={marketplaces ? 'page' : undefined}>Marketplaces</Link>
    </nav>;
}

export default function Marketplaces({ rows, total, filters, previous, next, addPath, query }: {
    rows: MarketplaceRow[]; total: number; filters: { q: string; discovery: string; sort: string; page: number };
    previous: string; next: string; addPath: string; query: string;
}) {
    return <Layout title="Marketplaces" action={<Link href={addPath} className="btn btn-primary">Add marketplace</Link>}>
        <div data-plugins>
            <PluginTabs marketplaces />
            <section className="card">
                <header className="card-header"><h2 className="card-title" id="marketplace-list">Marketplace definitions</h2><span className="count-badge">{total}</span></header>
                <Form action={marketplacesPath} method="get" className="card-body action-row align-items-end border-bottom"
                    key={JSON.stringify([filters.q, filters.discovery, filters.sort])}>
                    <div><label className="form-label" htmlFor="market-search">Search marketplaces</label>
                        <input id="market-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                    </div>
                    <div><label className="form-label" htmlFor="market-discovery">Discovery</label>
                        <select id="market-discovery" name="discovery" className="form-select" defaultValue={filters.discovery}>
                            <option value="all">All states</option><option value="pending">Not refreshed</option>
                            <option value="ready">Ready</option><option value="failed">Failed</option>
                        </select>
                    </div>
                    <div><label className="form-label" htmlFor="market-sort">Sort by name</label>
                        <select id="market-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option><option value="desc">Descending</option>
                        </select>
                    </div>
                    <button className="btn btn-outline-primary" type="submit">Apply</button>
                </Form>
                <div className="table-responsive" role="region" aria-labelledby="marketplace-list" tabIndex={0}>
                    <table className="table table-hover plugins-marketplaces-table mb-0">
                        <thead><tr>
                            <th scope="col">Name</th><th scope="col">Source</th><th scope="col">Ref</th><th scope="col">Sparse</th>
                            <th scope="col">Discovery</th><th scope="col">Available plugins</th><th scope="col">Last successful refresh</th><th scope="col">Actions</th>
                        </tr></thead>
                        <tbody>
                            {rows.map(row => {
                                const path = '/v2' + row.detail_path + (query ? '?' + query : '');
                                return <tr key={row.name}>
                                    <td className="text-break"><Link href={path}>{row.name}</Link></td><td className="text-break">{row.source}</td>
                                    <td className="text-break">{row.ref || '—'}</td><td className="text-break preserve-lines">{row.sparse || '—'}</td>
                                    <td className="text-break">{row.last_attempt || 'Not refreshed'}</td><td>{row.available_plugins}</td>
                                    <td>{row.last_successful || 'No successful refresh'}</td><td><Link href={path}>Open</Link></td>
                                </tr>;
                            })}
                            {!rows.length && <tr><td colSpan={8} className="empty-table-message">
                                {filters.q || filters.discovery !== 'all' ? 'No marketplaces match these filters.' : 'No marketplaces yet. Add a local directory or Git repository.'}
                            </td></tr>}
                        </tbody>
                    </table>
                </div>
                <nav className="card-body action-row" aria-label="Pagination">
                    {previous && <Link className="btn btn-outline-secondary" href={previous}>Previous page</Link>}
                    <span>Page {filters.page}</span>
                    {next && <Link className="btn btn-outline-secondary" href={next}>Next page</Link>}
                </nav>
            </section>
        </div>
    </Layout>;
}
