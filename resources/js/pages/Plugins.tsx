import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import { PluginTabs } from './Marketplaces';

const path = '/plugins';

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
                <GridFilters action={path} key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search plugins" value={filters.q} />
                    <GridSelect name="selection" label="Selection" value={filters.selection}>
                        <option value="all">All states</option><option value="enabled">Enabled</option>
                        <option value="disabled">Disabled</option><option value="pending">Recovery pending</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="installed-plugins" tabIndex={0}>
                    <table className="table table-hover mb-0">
                        <thead><tr><SortHeading filters={filters} label="Sort by name">Name</SortHeading>
                            <th scope="col" className="d-none d-sm-table-cell">Version</th>
                            <th scope="col" className="d-none d-sm-table-cell">Marketplace</th>
                            <th scope="col">State</th></tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.name}>
                                <td className="text-break">
                                    <Link href={row.detail_path + (query ? '?' + query : '')}>{row.name}</Link>
                                    {row.declares_balda_extension && <span className="badge text-bg-secondary ms-2">Balda extension</span>}
                                    <div className="d-sm-none small text-body-secondary">
                                        <span className="visually-hidden">Version </span>{row.version}
                                        {row.marketplace && <> · <span className="visually-hidden">Marketplace </span>{row.marketplace}</>}
                                    </div>
                                </td>
                                <td className="d-none d-sm-table-cell">{row.version}</td>
                                <td className="d-none d-sm-table-cell text-break">{row.marketplace}</td>
                                <td>{row.enabled ? 'Enabled' : 'Disabled'}{row.recovery_pending && ' · Recovery pending'}</td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={4} className="empty-table-message">
                                {filters.q || filters.selection !== 'all' ? 'No plugins match these filters.' : 'No installed plugins.'}
                            </td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </div>
    </Layout>;
}
