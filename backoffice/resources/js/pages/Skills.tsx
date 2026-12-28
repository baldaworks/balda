import { GridFilters, GridPagination, GridSearch, GridSelect, SortHeading } from '../GridFilters';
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
            <p className="mb-0">{conflict || skill}</p>{conflict && <a href="/skills">Reopen Skills</a>}
        </div>}
        <SkillCatalogStatus metadata={metadata} />
        {!metadata.pending && !conflict && <Form action="/skills/refresh" method="post" className="mb-4">
            {({ processing }) => <>
                <input type="hidden" name="expected_state" value={metadata.expected_state} />
                <button type="submit" className="btn btn-outline-secondary" disabled={processing}>Refresh sources</button>
            </>}
        </Form>}
        <section className="card">
            <header className="card-header"><h2 className="card-title" id="skill-inventory">Skill inventory</h2><span className="count-badge">{total}</span></header>
            <GridFilters action="/skills" key={JSON.stringify(filters)} sort={filters.sort}>
                <GridSearch label="Search skills" value={filters.q} />
                <GridSelect name="ownership" label="Ownership" value={filters.ownership}>
                    <option value="all">All skills</option><option value="managed">Managed</option>
                    <option value="plugin">From plugins</option><option value="unmanaged">Existing sources</option>
                </GridSelect>
            </GridFilters>
            <div className="table-responsive" role="region" aria-labelledby="skill-inventory" tabIndex={0}>
                <table className="table table-hover access-table mb-0">
                    <thead><tr><SortHeading filters={filters} label="Sort by name">Name</SortHeading><th scope="col">Source</th><th scope="col">State</th></tr></thead>
                    <tbody>{rows.map(row => <tr key={row.qualified_id}>
                        <td><Link href={row.detail_path + (query ? '?' + query : '')}>{row.name}</Link>
                            <div className="small text-body-secondary text-break"><code>{row.qualified_id}</code></div>
                        </td>
                        <td>{row.source_label}
                            <div className="small text-body-secondary">{row.ownership}</div>
                            {row.plugin_path && <Link href={row.plugin_path}>Owning plugin</Link>}
                        </td>
                        <td>{row.pending ? 'Recovery pending' : row.enabled ? 'Enabled' : 'Disabled'}</td>
                    </tr>)}
                    {!rows.length && <tr><td colSpan={3} className="empty-table-message">No skills match these filters.</td></tr>}
                    </tbody>
                </table>
            </div>
            <GridPagination previous={previous} page={filters.page} next={next} />
        </section>
    </Layout>;
}
