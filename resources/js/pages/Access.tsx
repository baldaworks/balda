import { Form, Link } from '@inertiajs/react';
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
        <Layout title="Access" action={<Link href="/v2/access/new" className="btn btn-primary">Add user</Link>}>
            <section className="card">
                <Form action="/v2/access" method="get" className="card-body action-row align-items-end border-bottom"
                    key={[filters.q, filters.role, filters.status, filters.sort].join(':')}>
                    <div>
                        <label className="form-label" htmlFor="user-search">Search users</label>
                        <input className="form-control" id="user-search" name="q" maxLength={100} defaultValue={filters.q} />
                    </div>
                    <div>
                        <label className="form-label" htmlFor="role-filter">Role</label>
                        <select className="form-select" id="role-filter" name="role" defaultValue={filters.role}>
                            <option value="">All roles</option>
                            <option value="administrator">Administrator</option>
                            <option value="operator">Operator</option>
                        </select>
                    </div>
                    <div>
                        <label className="form-label" htmlFor="status-filter">Status</label>
                        <select className="form-select" id="status-filter" name="status" defaultValue={filters.status}>
                            <option value="">All statuses</option>
                            <option value="active">Active</option>
                            <option value="disabled">Disabled</option>
                        </select>
                    </div>
                    <div>
                        <label className="form-label" htmlFor="access-sort">Sort by username</label>
                        <select className="form-select" id="access-sort" name="sort" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option>
                            <option value="desc">Descending</option>
                        </select>
                    </div>
                    <button type="submit" className="btn btn-outline-primary">Apply</button>
                </Form>
                <header className="card-header">
                    <h2 className="card-title" id="access-users">Users</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <div className="table-responsive" role="region" aria-labelledby="access-users" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr>
                            <th scope="col">User</th><th scope="col">Role</th><th scope="col">Status</th>
                            <th scope="col">Credential</th><th scope="col">Bindings</th>
                        </tr></thead>
                        <tbody>
                            {users.map(user => (
                                <tr key={user.id}>
                                    <td><Link href={'/v2/access/users/' + encodeURIComponent(user.id)}>{user.display_name || user.username}</Link>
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
                                No users match these filters. <Link href="/v2/access">Clear filters</Link>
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
        </Layout>
    );
}
