import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';
import { PluginTabs } from './Marketplaces';

const path = '/v2/plugins';

export type InstalledPlugin = {
    name: string; version: string; marketplace: string; detail_path: string; description: string; revision: string;
    enabled: boolean; recovery_pending: boolean; declares_balda_extension: boolean;
};

export default function Plugins({ rows, total, filters, query, previous, next }: {
    rows: InstalledPlugin[]; total: number; filters: { selection: string; q: string; sort: string; page: number };
    query: string; previous: string; next: string;
}) {
    return <Layout title="Plugins" action={<Link href={path + '/install'} className="btn btn-primary">Install plugin</Link>}>
        <div data-plugins>
            <PluginTabs marketplaces={false} />
            <section className="card">
                <header className="card-header"><h2 className="card-title" id="installed-plugins">Installed plugins</h2><span className="count-badge">{total}</span></header>
                <Form method="get" action={path} className="card-body action-row align-items-end border-bottom"
                    key={JSON.stringify([filters.q, filters.selection, filters.sort])}>
                    <div><label htmlFor="plugin-search" className="form-label">Search plugins</label>
                        <input id="plugin-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                    </div>
                    <div><label htmlFor="plugin-selection" className="form-label">Selection</label>
                        <select id="plugin-selection" name="selection" className="form-select" defaultValue={filters.selection}>
                            <option value="all">All states</option><option value="enabled">Enabled</option>
                            <option value="disabled">Disabled</option><option value="pending">Recovery pending</option>
                        </select>
                    </div>
                    <div><label htmlFor="plugin-sort" className="form-label">Sort by name</label>
                        <select id="plugin-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option><option value="desc">Descending</option>
                        </select>
                    </div>
                    <button type="submit" className="btn btn-outline-primary">Apply</button>
                </Form>
                <div className="table-responsive" role="region" aria-labelledby="installed-plugins" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr><th scope="col">Name</th><th scope="col">Version</th><th scope="col">Marketplace</th><th scope="col">State</th><th scope="col">Actions</th></tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.name}>
                                <td className="text-break">{row.name}{row.declares_balda_extension && <span className="badge text-bg-secondary ms-2">Balda extension</span>}</td>
                                <td>{row.version}</td><td className="text-break">{row.marketplace}</td>
                                <td>{row.enabled ? 'Enabled' : 'Disabled'}{row.recovery_pending && ' · Recovery pending'}</td>
                                <td><Link href={'/v2' + row.detail_path + (query ? '?' + query : '')}>Open<span className="visually-hidden"> {row.name}</span></Link></td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={5} className="empty-table-message">
                                {filters.q || filters.selection !== 'all' ? 'No plugins match these filters.' : 'No installed plugins.'}
                            </td></tr>}
                        </tbody>
                    </table>
                </div>
                <nav className="card-body action-row" aria-label="Pagination">
                    {previous && <Link href={previous} className="btn btn-outline-secondary">Previous page</Link>}
                    <span>Page {filters.page}</span>
                    {next && <Link href={next} className="btn btn-outline-secondary">Next page</Link>}
                </nav>
            </section>
        </div>
    </Layout>;
}
