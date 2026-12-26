import { GridFilters, GridPagination, GridSearch, SortHeading } from '../GridFilters';
import { IntegrationID } from '../Destination';
import { Link } from '@inertiajs/react';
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
        <Layout title="Aliases" action={<Link href="/aliases?new=1" className="btn btn-primary">Add alias</Link>}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title" id="alias-inventory">Managed destinations</h2>
                    <span className="count-badge">{total}</span>
                </header>
                <GridFilters action="/aliases" key={JSON.stringify(filters)} sort={filters.sort}>
                    <GridSearch label="Search aliases" value={filters.q} />
                </GridFilters>
                <div className="table-responsive" role="region" aria-labelledby="alias-inventory" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr><SortHeading filters={filters} label="Sort by alias">Alias</SortHeading><th scope="col">Current locator</th></tr></thead>
                        <tbody>
                            {rows.map(alias => <tr key={alias.name}>
                                <td><Link href={'/aliases/' + encodeURIComponent(alias.name) + (query ? '?' + query : '')}>{alias.name}</Link></td>
                                <td className="text-break">{alias.locator_ref}<IntegrationID id={alias.integration_id} /></td>
                            </tr>)}
                            {!rows.length && <tr><td colSpan={2} className="empty-table-message">{filters.q ? 'No aliases match the search.' : 'No aliases yet.'}</td></tr>}
                        </tbody>
                    </table>
                </div>
                <GridPagination previous={previous} page={filters.page} next={next} />
            </section>
        </Layout>
    );
}
