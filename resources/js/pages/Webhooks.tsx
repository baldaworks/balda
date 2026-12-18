import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { WebhookRow } from '../WebhookForms';

type Props = {
    rows: WebhookRow[]; total: number; query: string; newPath: string; previous: string; next: string;
    filters: { lifecycle: string; q: string; sort: string; page: number }; missingPublicOrigin: boolean;
};

export default function Webhooks({ rows, total, filters, query, newPath, previous, next, missingPublicOrigin }: Props) {
    return <Layout title="Webhooks" action={<Link href={newPath} className="btn btn-primary">Add webhook</Link>}>
        {missingPublicOrigin && <p className="alert alert-info">Webhook addresses are relative to the instance because no public origin is configured.</p>}
        <section className="card">
            <header className="card-header"><h2 className="card-title" id="webhook-inventory">Webhook routes</h2><span className="count-badge">{total}</span></header>
            <Form action="/settings/webhooks" method="get" className="card-body action-row align-items-end border-bottom"
                key={JSON.stringify([filters.lifecycle, filters.q, filters.sort])}>
                <div><label className="form-label" htmlFor="webhook-lifecycle">Lifecycle</label>
                    <select id="webhook-lifecycle" name="lifecycle" className="form-select" defaultValue={filters.lifecycle}>
                        <option value="active">Active inventory</option><option value="deleted">Archived</option><option value="all">All webhooks</option>
                    </select>
                </div>
                <div><label className="form-label" htmlFor="webhook-search">Search routes</label>
                    <input id="webhook-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                </div>
                <div><label className="form-label" htmlFor="webhook-sort">Sort by name</label>
                    <select id="webhook-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                        <option value="asc">Ascending</option><option value="desc">Descending</option>
                    </select>
                </div>
                <button type="submit" className="btn btn-outline-primary">Apply</button>
            </Form>
            <div className="table-responsive" tabIndex={0} role="region" aria-labelledby="webhook-inventory">
                <table className="table table-hover access-table mb-0"><thead><tr>
                    <th scope="col">Route</th><th scope="col">Source</th><th scope="col">Report to</th><th scope="col">State</th>
                </tr></thead><tbody>
                    {rows.map(row => <tr key={row.name}>
                        <td><Link href={'/settings/webhooks/' + encodeURIComponent(row.name) + (query ? '?' + query : '')}>{row.name}</Link>
                            <div className="small text-body-secondary text-break"><code>{row.url}</code></div>
                        </td>
                        <td>{row.source}</td><td>{row.report_to}</td><td>{row.state}</td>
                    </tr>)}
                    {!rows.length && <tr><td colSpan={4} className="empty-table-message">No webhooks match these filters.</td></tr>}
                </tbody></table>
            </div>
            <nav className="card-body action-row" aria-label="Pagination">
                {previous && <Link href={previous} className="btn btn-outline-secondary">Previous page</Link>}
                <span>Page {filters.page}</span>
                {next && <Link href={next} className="btn btn-outline-secondary">Next page</Link>}
            </nav>
        </section>
    </Layout>;
}
