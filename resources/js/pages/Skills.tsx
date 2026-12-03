import { Form, Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import { SkillCatalogStatus, type SkillMetadata, type SkillRow } from '../SkillReview';

type Props = {
    rows: SkillRow[]; total: number; query: string; metadata: SkillMetadata;
    previous: string; next: string; installPath: string; filters: { q: string; ownership: string; sort: string; page: number };
};

export default function Skills({ rows, total, filters, metadata, installPath, query, previous, next }: Props) {
    const { skill, conflict } = usePage().props.errors;
    return <Layout title="Skills" action={!metadata.pending && !conflict && <Link href={installPath} className="btn btn-primary">Install skill</Link>}>
        {(skill || conflict) && <div className="alert alert-danger" role="alert">
            <p className="mb-0">{conflict || skill}</p>{conflict && <a href="/v2/skills">Reopen Skills</a>}
        </div>}
        <SkillCatalogStatus metadata={metadata} />
        {!metadata.pending && !conflict && <Form action="/v2/skills/refresh" method="post" className="mb-4">
            {({ processing }) => <>
                <input type="hidden" name="expected_state" value={metadata.expected_state} />
                <button type="submit" className="btn btn-outline-secondary" disabled={processing}>Refresh sources</button>
            </>}
        </Form>}
        <section className="card">
            <header className="card-header"><h2 className="card-title" id="skill-inventory">Skill inventory</h2><span className="count-badge">{total}</span></header>
            <Form action="/v2/skills" method="get" className="card-body action-row align-items-end border-bottom"
                key={JSON.stringify([filters.q, filters.ownership, filters.sort])}>
                <div><label className="form-label" htmlFor="skill-search">Search skills</label>
                    <input id="skill-search" name="q" className="form-control" defaultValue={filters.q} maxLength={100} />
                </div>
                <div><label className="form-label" htmlFor="skill-ownership">Ownership</label>
                    <select id="skill-ownership" name="ownership" className="form-select" defaultValue={filters.ownership}>
                        <option value="all">All skills</option><option value="managed">Managed</option>
                        <option value="plugin">From plugins</option><option value="unmanaged">Existing sources</option>
                    </select>
                </div>
                <div><label className="form-label" htmlFor="skill-sort">Sort by name</label>
                    <select id="skill-sort" name="sort" className="form-select" defaultValue={filters.sort}>
                        <option value="asc">Ascending</option><option value="desc">Descending</option>
                    </select>
                </div>
                <button type="submit" className="btn btn-outline-primary">Apply</button>
            </Form>
            <div className="table-responsive" role="region" aria-labelledby="skill-inventory" tabIndex={0}>
                <table className="table table-hover access-table mb-0">
                    <thead><tr><th scope="col">Name</th><th scope="col">Source</th><th scope="col">State</th></tr></thead>
                    <tbody>{rows.map(row => <tr key={row.qualified_id}>
                        <td><Link href={'/v2' + row.detail_path + (query ? '?' + query : '')}>{row.name}</Link>
                            <div className="small text-body-secondary text-break"><code>{row.qualified_id}</code></div>
                        </td>
                        <td>{row.source_label}
                            <div className="small text-body-secondary">{row.ownership}</div>
                            {row.plugin_path && <Link href={'/v2' + row.plugin_path}>Owning plugin</Link>}
                        </td>
                        <td>{row.pending ? 'Recovery pending' : row.enabled ? 'Enabled' : 'Disabled'}</td>
                    </tr>)}
                    {!rows.length && <tr><td colSpan={3} className="empty-table-message">No skills match these filters.</td></tr>}
                    </tbody>
                </table>
            </div>
            <nav className="card-body action-row" aria-label="Pagination">
                {previous && <Link href={previous} className="btn btn-outline-secondary">Previous page</Link>}
                <span>Page {filters.page}</span>
                {next && <Link href={next} className="btn btn-outline-secondary">Next page</Link>}
            </nav>
        </section>
    </Layout>;
}
