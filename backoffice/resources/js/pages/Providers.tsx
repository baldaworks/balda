import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { ProviderRow } from '../ProviderEditor';

type Props = {
    defaultID: string;
    defaultUnavailable: boolean;
    rows: ProviderRow[];
    filters: { tab?: string; lifecycle: string; q: string; sort: string; page: number };
    total: number;
    previous: string;
    next: string;
};

export default function Providers({ defaultID, defaultUnavailable, rows, filters, total, previous, next }: Props) {
    const current = new URLSearchParams();
    const pools = filters.tab === 'pools';
    const poolsPath = '/providers?tab=pools';
    if (pools) current.set('tab', 'pools');
    if (filters.lifecycle !== 'active') current.set('lifecycle', filters.lifecycle);
    if (filters.q) current.set('q', filters.q);
    if (filters.sort === 'desc') current.set('sort', filters.sort);
    if (filters.page > 1) current.set('page', String(filters.page));
    const query = current.size ? '?' + current.toString() : '';
    return (
        <Layout title="Providers" action={<Link href={'/providers' + (query ? query + '&' : '?') + 'new=1'} className="btn btn-primary">{pools ? "Add pool" : "Add provider"}</Link>}>
            {defaultID ? <p className={'text-break ' + (defaultUnavailable ? 'alert alert-warning' : '')}>
                Default provider: <strong>{defaultID}</strong>
                {!defaultUnavailable && <Link className="ms-2" href="/integrations/new">Add integration</Link>}
                {defaultUnavailable && ' is unavailable. Restore it or choose another default.'}
            </p> : <p className="alert alert-info">
                Choose a default provider for new conversations. The first enabled provider becomes the default automatically.
            </p>}
            <nav className="nav nav-tabs mb-4" aria-label="Provider views">
                <Link href="/providers" className={'nav-link' + (pools ? '' : ' active')} aria-current={pools ? undefined : 'page'}>Providers</Link>
                <Link href={poolsPath} className={'nav-link' + (pools ? ' active' : '')} aria-current={pools ? 'page' : undefined}>Pools</Link>
            </nav>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="provider-inventory">{pools ? 'Pool' : 'Provider'} inventory</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <GridFilters action={pools ? poolsPath : '/providers'} key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label={pools ? 'Search pools' : 'Search providers'} value={filters.q} />
                    <GridSelect name="lifecycle" label="Lifecycle" value={filters.lifecycle}>
                        <option value="active">Active inventory</option><option value="deleted">Deleted</option><option value="all">All {pools ? 'pools' : 'providers'}</option>
                    </GridSelect>
                </GridFilters>
                <div className="table-responsive" tabIndex={0} role="region" aria-labelledby="provider-inventory">
                    <table className="table table-hover providers-table mb-0">
                        <thead><tr>
                            <SortHeading filters={filters} label="Sort by ID">{pools ? 'Pool' : 'Provider'}</SortHeading><th scope="col">Source</th>{!pools && <th scope="col">Type</th>}
                            <th scope="col">{pools ? 'Members' : 'Model or mode'}</th><th scope="col">State</th><th scope="col">Revision</th>
                        </tr></thead>
                        <tbody>
                            {rows.map(row => <tr key={row.id}>
                                <td><Link href={'/providers/' + encodeURIComponent(row.id) + query}>{row.id}</Link>{row.id === defaultID && <span className="badge text-bg-primary ms-2">Default</span>}</td>
                                <td>{row.source}</td>
                                {!pools && <td>{row.type}{row.ssh_connection_id && <span className="badge text-bg-secondary ms-2">SSH</span>}</td>}
                                <td>{(pools ? row.members : row.model_or_mode) || '—'}</td>
                                <td>{row.state}</td>
                                <td><code>{row.revision || '—'}</code></td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={pools ? 5 : 6} className="empty-table-message">No {pools ? 'pools' : 'providers'} match these filters.</td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
