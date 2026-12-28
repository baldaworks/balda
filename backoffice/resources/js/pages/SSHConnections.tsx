import { Link } from '@inertiajs/react';
import { attachTooltip } from '../IntegrationControls';
import Layout from '../Layout';
import { GridFilters, GridSearch, GridPagination, SortHeading } from '../GridFilters';

export type Connection = {
    id: string; version: string; name: string; host: string; port: number; user: string;
    fingerprint: string; has_private_key: boolean; in_use: boolean; provider_ids: string[];
};

type Props = {
    filters: { q: string; sort: string; page: number };
    rows: Connection[]; total: number; list: string; previous?: string; next?: string;
};

export default function SSHConnections({ filters, rows, total, list, previous, next }: Props) {
    const path = '/ssh-connections';
    const query = list.slice(path.length);
    return <Layout title="SSH connections" action={<Link className="btn btn-primary"
        href={list + (query ? '&' : '?') + 'new=1'}>Add connection</Link>}>
        <section className="card">
            <header className="card-header"><h2 className="card-title">Remote hosts ({total})</h2></header>
            <GridFilters action={path} sort={filters.sort} key={list}>
                <GridSearch label="Search connections" value={filters.q} placeholder="Name, host or user" />
            </GridFilters>
            {rows.length ? <div className="table-responsive">
                <table className="table align-middle mb-0">
                    <thead><tr>
                        <SortHeading filters={filters} label="Sort by name">Name</SortHeading>
                        <th className="d-none d-md-table-cell" scope="col">Endpoint</th>
                        <th className="d-none d-md-table-cell" scope="col">Providers</th><th scope="col">Actions</th>
                    </tr></thead>
                    <tbody>{rows.map(row => {
                        const href = path + '/' + encodeURIComponent(row.id) + query;
                        const endpoint = row.user + '@' + row.host + ' · ' + row.port;
                        const providers = row.provider_ids.join(', ') || (row.in_use ? 'In use' : 'None');
                        return <tr key={row.id}>
                            <td className="text-break">
                                <Link href={href}>{row.name}</Link>
                                <div className="d-md-none">{endpoint}</div>
                                <small className="d-md-none text-body-secondary">Providers: {providers}</small>
                            </td>
                            <td className="d-none d-md-table-cell text-break">{endpoint}</td>
                            <td className="d-none d-md-table-cell text-break">{providers}</td>
                            <td><div className="action-row connection-actions">
                                <Link ref={attachTooltip} className="btn connection-button" href={href}>
                                    <i className="bi bi-pencil" aria-hidden="true" /><span className="visually-hidden">Edit {row.name}</span>
                                </Link>
                            </div></td>
                        </tr>;
                    })}</tbody>
                </table>
            </div> : <p className="card-body mb-0">{filters.q ? 'No connections match your search.' : 'Add a host to run Codex or OpenCode over SSH.'}</p>}
            <GridPagination previous={previous} next={next} page={filters.page} />
        </section>
    </Layout>;
}
