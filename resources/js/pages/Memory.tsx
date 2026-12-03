import { Form, Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';

const path = '/v2/memory';

export type MemoryRow = { id: string; fact: string; created_at: string };

export default function Memory({ state, page, filters, add, query, previous, next }: {
    state?: number; page?: { items: MemoryRow[]; total: number; total_facts: number; enabled: boolean };
    filters?: { q: string; sort: string; page: number }; add?: string; query?: string; previous?: string; next?: string;
}) {
    const { memory } = usePage().props.errors;
    return <Layout title="Fact memory" description="Shared facts used by Balda across all sessions. Changes apply on the next turn."
        action={page?.enabled && <Link href={add!} className="btn btn-primary">Add fact</Link>}>
        {memory && <p className="alert alert-danger" role="alert">{memory}</p>}
        {state === 503 && <div className="alert alert-secondary" role="status">
            Fact memory is unavailable. <a href={path}>Reopen Fact memory</a>.
        </div>}
        {(state === 422 || (page && !page.enabled)) && <section className="card"><div className="card-body">
            <p className="mb-0">Fact memory is disabled in configuration. Enable <code>balda.memory.enabled</code> to manage facts.</p>
        </div></section>}
        {page?.enabled && filters && <>
            <section className="card mb-4"><div className="card-body">
                <Form action={path} method="get" className="action-row align-items-end" key={JSON.stringify([filters.q, filters.sort])}>
                    <div className="flex-grow-1">
                        <label className="form-label" htmlFor="fact-query">Search facts</label>
                        <input id="fact-query" name="q" type="search" className="form-control" defaultValue={filters.q} placeholder="Find a fact" maxLength={100} />
                    </div>
                    <div><label className="form-label" htmlFor="fact-sort">Sort by creation</label>
                        <select id="fact-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                            <option value="asc">Oldest first</option><option value="desc">Newest first</option>
                        </select>
                    </div>
                    <button type="submit" className="btn btn-outline-primary">Search</button>
                    <Link href={path} className="btn btn-outline-secondary">Clear</Link>
                </Form>
            </div></section>
            <section className="card">
                <header className="card-header"><h2 className="card-title" id="memory-facts">Facts</h2><span className="count-badge">{page.total}</span></header>
                <div className="table-responsive" role="region" aria-labelledby="memory-facts" tabIndex={0}>
                    <table className="table table-hover fact-memory-table mb-0">
                        <thead><tr><th scope="col">Fact</th><th scope="col">Actions</th></tr></thead>
                        <tbody>
                            {page.items.map(fact => <tr key={fact.id}><td className="fact-text-value">{fact.fact}</td><td>
                                <Link href={path + '/' + fact.id + (query ? '?' + query : '')}>Edit<span className="visually-hidden"> fact {fact.id}</span></Link>
                            </td></tr>)}
                            {!page.items.length && <tr><td colSpan={2} className="empty-table-message">{page.total_facts
                                ? 'No facts match your search.' : 'No facts yet.'}</td></tr>}
                        </tbody>
                    </table>
                </div>
                <nav className="card-body action-row" aria-label="Pagination">
                    {previous && <Link className="btn btn-outline-secondary" href={previous}>Previous page</Link>}
                    <span>Page {filters.page}</span>
                    {next && <Link className="btn btn-outline-secondary" href={next}>Next page</Link>}
                </nav>
            </section>
        </>}
    </Layout>;
}
