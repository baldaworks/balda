import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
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
        <Layout title="Agent hooks" action={<Link href="/hooks?new=1" className="btn btn-primary">Add hook</Link>}>
            {metadata.capabilities && <p className="alert alert-info">{metadata.capabilities}</p>}
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="hook-inventory">Hook inventory</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <GridFilters action="/hooks" key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search hooks" value={filters.q} />
                    <GridSelect name="state" label="State" value={filters.state}>
                        <option value="all">All hooks</option><option value="enabled">Enabled</option><option value="disabled">Disabled</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="hook-inventory" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr><SortHeading filters={filters} label="Sort by name">Name</SortHeading><th scope="col">Event</th><th scope="col">Provider</th><th scope="col">State</th></tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.name}>
                                <td><Link href={'/hooks/' + encodeURIComponent(row.name) + (query ? '?' + query : '')}>{row.name}</Link></td>
                                <td>{row.event}</td><td>{row.provider || 'All providers'}</td><td>{row.enabled ? 'Enabled' : 'Disabled'}</td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={4} className="empty-table-message">No agent hooks match these filters.</td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
