import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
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
            <GridFilters action="/settings/webhooks" key={JSON.stringify(filters)} sort={filters.sort}>
                <GridSearch label="Search routes" value={filters.q} />
                <GridSelect name="lifecycle" label="Lifecycle" value={filters.lifecycle}>
                    <option value="active">Active inventory</option><option value="deleted">Archived</option><option value="all">All webhooks</option>
                </GridSelect>
            </GridFilters>
            <div className="table-responsive" tabIndex={0} role="region" aria-labelledby="webhook-inventory">
                <table className="table table-hover access-table mb-0"><thead><tr>
                    <SortHeading filters={filters} label="Sort by name">Route</SortHeading><th scope="col">Source</th><th scope="col">Report to</th><th scope="col">State</th>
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
            <GridPagination previous={previous} page={filters.page} next={next} />
        </section>
    </Layout>;
}
