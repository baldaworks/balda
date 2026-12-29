import { Form, Link, usePage } from '@inertiajs/react';
import type { ReactNode } from 'react';

type FilterProps = {
    action: string;
    children: ReactNode;
    id?: string;
    submit?: string;
    sort?: string;
    below?: ReactNode;
    errorId?: string;
    standalone?: boolean;
};

export function GridFilters({ action, children, id, submit = 'Apply', sort, below, errorId, standalone }: FilterProps) {
    return <Form method="get" action={action} id={id} aria-describedby={errorId}
        className={standalone ? 'card mb-4' : 'border-bottom'}>
        <div className="card-body grid-filters">
            {sort && <input type="hidden" name="sort" value={sort} />}
            <div className="row g-3 align-items-end">
                {children}
                <div className="col-12 col-md-auto d-flex gap-2">
                    <button type="submit" className="btn btn-primary flex-grow-1 text-nowrap">
                        <i className="bi bi-funnel me-1" aria-hidden="true" />{submit}
                    </button>
                    <Link href={action} className="btn btn-outline-secondary" aria-label="Reset" title="Reset filters">
                        <i className="bi bi-arrow-counterclockwise" aria-hidden="true" />
                    </Link>
                </div>
            </div>
            {below}
        </div>
    </Form>;
}

export function GridSearch({ label, value, maxLength = 100, placeholder, describedBy }: {
    label: string; value: string; maxLength?: number; placeholder?: string; describedBy?: string;
}) {
    return <label className="col-12 col-xl grid-search">
        <span className="form-label d-block">{label}</span>
        <span className="position-relative d-block">
            <i className="bi bi-search position-absolute top-50 translate-middle-y ms-3 text-body-secondary pe-none" aria-hidden="true" />
            <input type="search" className="form-control ps-5" name="q" defaultValue={value} maxLength={maxLength}
                placeholder={placeholder} aria-describedby={describedBy} />
        </span>
    </label>;
}

export function GridSelect({ label, name, value, children }: {
    label: string; name: string; value: string; children: ReactNode;
}) {
    return <label className="col-12 col-md">
        <span className="form-label d-block">{label}</span>
        <select className="form-select" name={name} defaultValue={value}>{children}</select>
    </label>;
}

export function SortHeading({ filters, children, label }: {
    filters: { sort: string; page: number; [key: string]: string | number }; children: ReactNode; label: string;
}) {
    const path = usePage().url.split('?')[0];
    const { page: _page, sort, ...applied } = filters;
    const ascending = sort === 'asc';
    return <th scope="col" aria-sort={ascending ? 'ascending' : 'descending'}>
        <Link className="text-decoration-none" href={path} data={{ ...applied, sort: ascending ? 'desc' : 'asc' }} aria-label={label}>
            {children} <i className={ascending ? 'bi bi-arrow-up' : 'bi bi-arrow-down'} aria-hidden="true" />
        </Link>
    </th>;
}

export function GridPagination({ previous, page, next }: { previous?: string; page: number; next?: string }) {
    if (!previous && !next) return null;
    return <nav className="card-body" aria-label="Pagination">
        <ul className="pagination pagination-sm justify-content-end mb-0">
            {previous && <li className="page-item"><Link href={previous} className="page-link">Previous page</Link></li>}
            <li className="page-item disabled"><span className="page-link" aria-current="page">Page {page}</span></li>
            {next && <li className="page-item"><Link href={next} className="page-link">Next page</Link></li>}
        </ul>
    </nav>;
}
