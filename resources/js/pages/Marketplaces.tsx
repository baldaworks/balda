import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';

export const marketplacesPath = '/plugins/marketplaces';

export type MarketplaceRow = {
    name: string; source: string; ref: string; sparse: string; detail_path: string; expected_state: string;
    last_attempt: string; last_successful: string; resolved_revision: string; failed: boolean; available_plugins: number;
};

export function PluginTabs({ marketplaces }: { marketplaces: boolean }) {
    return <nav className="nav nav-tabs mb-4" aria-label="Plugins views">
        <Link href="/plugins" className={'nav-link' + (marketplaces ? '' : ' active')} aria-current={marketplaces ? undefined : 'page'}>Installed</Link>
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
                <GridFilters action={marketplacesPath} key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search marketplaces" value={filters.q} />
                    <GridSelect name="discovery" label="Discovery" value={filters.discovery}>
                        <option value="all">All states</option><option value="pending">Not refreshed</option>
                        <option value="ready">Ready</option><option value="failed">Failed</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="marketplace-list" tabIndex={0}>
                    <table className="table table-hover plugins-marketplaces-table mb-0">
                        <thead><tr>
                            <SortHeading filters={filters} label="Sort by name">Name</SortHeading><th scope="col">Source</th><th scope="col">Ref</th><th scope="col">Sparse</th>
                            <th scope="col">Discovery</th><th scope="col">Available plugins</th><th scope="col">Last successful refresh</th>
                        </tr></thead>
                        <tbody>
                            {rows.map(row => {
                                const path = row.detail_path + (query ? '?' + query : '');
                                return <tr key={row.name}>
                                    <td className="text-break"><Link href={path}>{row.name}</Link></td><td className="text-break">{row.source}</td>
                                    <td className="text-break">{row.ref || '—'}</td><td className="text-break preserve-lines">{row.sparse || '—'}</td>
                                    <td className="text-break">{row.last_attempt || 'Not refreshed'}</td><td>{row.available_plugins}</td>
                                    <td>{row.last_successful || 'No successful refresh'}</td>
                                </tr>;
                            })}
                            {!rows.length && <tr><td colSpan={7} className="empty-table-message">
                                {filters.q || filters.discovery !== 'all' ? 'No marketplaces match these filters.' : 'No marketplaces yet. Add a local directory or Git repository.'}
                            </td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </div>
    </Layout>;
}
