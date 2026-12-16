import { IntegrationID } from '../Destination';
import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';

export type Alias = { name: string; locator_ref: string; integration_id?: string; version: string };

type Props = {
    rows: Alias[];
    filters: { q: string; sort: string; page: number };
    total: number;
    query: string;
    previous: string;
    next: string;
};

export default function Aliases({ rows, filters, total, query, previous, next }: Props) {
    return (
        <Layout title="Aliases" action={<Link href="/v2/aliases?new=1" className="btn btn-primary">Add alias</Link>}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="alias-inventory">Managed destinations</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <Form action="/v2/aliases" method="get" className="card-body action-row align-items-end border-bottom"
                    key={JSON.stringify([filters.q, filters.sort])}>
                    <div>
                        <label className="form-label" htmlFor="alias-search">Search aliases</label>
                        <input id="alias-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                    </div>
                    <div>
                        <label className="form-label" htmlFor="alias-sort">Sort by alias</label>
                        <select id="alias-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                            <option value="asc">Ascending</option><option value="desc">Descending</option>
                        </select>
                    </div>
                    <button className="btn btn-outline-primary" type="submit">Apply</button>
                </Form>
                <div className="table-responsive" role="region" aria-labelledby="alias-inventory" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr><th scope="col">Alias</th><th scope="col">Current locator</th></tr></thead>
                        <tbody>
                            {rows.map(alias => <tr key={alias.name}>
                                <td><Link href={'/v2/aliases/' + encodeURIComponent(alias.name) + (query ? '?' + query : '')}>{alias.name}</Link></td>
                                <td className="text-break">{alias.locator_ref}<IntegrationID id={alias.integration_id} /></td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={2} className="empty-table-message">{filters.q ? 'No aliases match the search.' : 'No aliases yet.'}</td></tr>}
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
