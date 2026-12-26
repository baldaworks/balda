import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import { transportLabels, type MCPRow } from '../MCPForm';

type Props = {
    rows: MCPRow[]; total: number; filters: { lifecycle: string; q: string; sort: string; page: number };
    query: string; newPath: string; previous: string; next: string;
};

export default function MCP({ rows, total, filters, query, newPath, previous, next }: Props) {
    const error = usePage().props.errors.mcp;
    return (
        <Layout title="MCP servers" action={<Link href={newPath} className="btn btn-primary">Add MCP server</Link>}>
            {error && <p role="alert" className="alert alert-danger">{error}</p>}
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="mcp-inventory">Connection inventory</h2><span className="count-badge">{total}</span>
                </header>
                <GridFilters action="/mcp" key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search servers" value={filters.q} />
                    <GridSelect name="lifecycle" label="Lifecycle" value={filters.lifecycle}>
                        <option value="active">Active inventory</option><option value="deleted">Deleted</option><option value="all">All connections</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="mcp-inventory" tabIndex={0}>
                    <table className="table table-hover access-table mb-0"><thead><tr>
                        <SortHeading filters={filters} label="Sort by server ID">Server</SortHeading><th scope="col">Source and transport</th>
                        <th scope="col">Providers</th><th scope="col">Tools</th><th scope="col">Authorization</th>
                    </tr></thead><tbody>
                        {rows.map(row => <tr key={row.id}>
                            <td>
                                <Link href={'/mcp/connections/' + encodeURIComponent(row.id) + (query ? '?' + query : '')}>{row.public_id}</Link>
                                <div className="small text-body-secondary text-break">{row.endpoint}</div>
                            </td>
                            <td>{row.source}<div className="small text-body-secondary">
                                {transportLabels[row.transport] ?? row.transport}{row.read_only && ' · Read-only'}
                            </div></td>
                            <td>{row.targets}</td>
                            <td><span className={'status-chip status-chip--' + (row.ready ? 'success' : 'warning')}>{row.state}</span>
                                {row.ready && <div className="small text-body-secondary">{row.tool_count} tools</div>}
                            </td>
                            <td>{row.authorization || '—'}{row.recovery && <p className="small mt-1 mb-0">{row.recovery}</p>}</td>
                        </tr>)}
                        {!rows.length && <tr><td colSpan={5} className="empty-table-message">No MCP servers match these filters.</td></tr>}
                    </tbody></table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
