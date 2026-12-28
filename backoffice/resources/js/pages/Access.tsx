import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
import type { AccessUser } from '../AccessEditor';
import Layout from '../Layout';

type Props = {
    users: AccessUser[];
    filters: { q: string; role: string; status: string; sort: string; page: number };
    total: number;
    previous: string;
    next: string;
};

export default function Access({ users, filters, total, previous, next }: Props) {
    return (
        <Layout title="Access" action={<Link href="/access/new" className="btn btn-primary">Add user</Link>}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="access-users">Users</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <GridFilters action="/access" key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search users" value={filters.q} />
                    <GridSelect name="role" label="Role" value={filters.role}>
                        <option value="">All roles</option>
                        <option value="administrator">Administrator</option>
                        <option value="operator">Operator</option>
                    </GridSelect>
                    <GridSelect name="status" label="Status" value={filters.status}>
                        <option value="">All statuses</option>
                        <option value="active">Active</option>
                        <option value="disabled">Disabled</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="access-users" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr>
                            <SortHeading filters={filters} label="Sort by username">User</SortHeading><th scope="col">Role</th><th scope="col">Status</th>
                            <th scope="col">Credential</th><th scope="col">Bindings</th>
                        </tr></thead>
                        <tbody>
                            {users.map(user => (
                                <tr key={user.id}>
                                    <td><Link href={'/access/users/' + encodeURIComponent(user.id)}>{user.display_name || user.username}</Link>
                                        {user.display_name && <div className="small text-body-secondary">{user.username}</div>}
                                    </td>
                                    <td>{user.role}{user.primary && ' · Primary'}</td>
                                    <td><span className={'status-chip ' + (user.status === 'active' ? 'status-chip--success' : 'status-chip--warning')}>
                                        {user.status === 'active' ? 'Active' : 'Disabled'}
                                    </span></td>
                                    <td>{user.credential_state}</td>
                                    <td>{user.bindings.length || 'Unbound'}</td>
                                </tr>
                            ))}
                            {!users.length && <tr><td colSpan={5} className="empty-table-message">
                                No users match these filters. <Link href="/access">Clear filters</Link>
                            </td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
