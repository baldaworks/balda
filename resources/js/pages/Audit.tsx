import { GridFilters, GridSelect } from '../GridFilters';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';

const path = '/audit';
const day = new Intl.DateTimeFormat('en-GB', { day: '2-digit', month: 'short', year: 'numeric', timeZone: 'UTC' });
const clock = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit', timeZone: 'UTC', hourCycle: 'h23' });

type Option = { label: string; value: string };
type Event = {
    id: string; action: string; action_label: string; outcome: string; actor_name: string;
    actor_user_id: string; actor_session_id: string; actor_service_account: string;
    target_type: string; target_id: string; target_name: string; occurred_at: string;
};

function AuditOptions({ entries }: { entries: Option[] }) {
    return entries.map(entry => <option key={entry.value} value={entry.value}>{entry.label}</option>);
}

export default function Audit({ filters, options, events, error, next, latest }: {
    filters: { action: string; outcome: string; target: string; actor: string; from: string; to: string; limit: number };
    options?: { actions: Option[]; targets: Option[] }; events: Event[]; error?: string; next?: string; latest?: string;
}) {
    return <Layout title="Audit" description="Recent security events appear first. Times are shown in UTC.">
        {error && <div role="alert" id="audit-filter-error" className="alert alert-danger">
            <p className="mb-0">{error}</p><Link href={path}>Open Audit</Link>
        </div>}
        {options && <GridFilters action={path} standalone submit="Filter events" key={JSON.stringify(filters)}
            errorId={error ? 'audit-filter-error' : undefined}
            below={<details className="mt-3" open={!!(filters.actor || filters.from || filters.to) || undefined}>
                <summary>Dates and actor ID</summary>
                <div className="row g-3 mt-0">
                    <div className="col-12 col-sm-6 col-xl-3">
                        <label htmlFor="audit-from" className="form-label">From</label>
                        <input id="audit-from" name="from" type="date" className="form-control" defaultValue={filters.from} />
                    </div>
                    <div className="col-12 col-sm-6 col-xl-3">
                        <label htmlFor="audit-to" className="form-label">Through</label>
                        <input id="audit-to" name="to" type="date" className="form-control" defaultValue={filters.to} />
                    </div>
                    <div className="col-12 col-xl-6">
                        <label htmlFor="audit-actor" className="form-label">Actor ID</label>
                        <input id="audit-actor" name="actor" className="form-control" defaultValue={filters.actor} maxLength={128}
                            autoComplete="off" aria-describedby="audit-actor-help" />
                        <div className="form-text" id="audit-actor-help">For a service account, enter service-account: followed by its name.</div>
                    </div>
                </div>
            </details>}>
            {filters.limit > 0 && <input type="hidden" name="limit" value={filters.limit} />}
            <GridSelect name="action" label="Action" value={filters.action}>
                <option value="">All security actions</option><AuditOptions entries={options.actions} />
            </GridSelect>
            <GridSelect name="outcome" label="Outcome" value={filters.outcome}>
                <option value="">All</option><option value="succeeded">Succeeded</option><option value="denied">Denied</option>
            </GridSelect>
            <GridSelect name="target" label="Target" value={filters.target}>
                <option value="">All</option><AuditOptions entries={options.targets} />
            </GridSelect>
        </GridFilters>}
        {!error && <section className="card">
            <header className="card-header"><h2 className="card-title" id="audit-events">Security events</h2></header>
            <div className="table-responsive" role="region" aria-labelledby="audit-events" tabIndex={0}>
                <table className="table table-hover audit-table mb-0">
                    <thead><tr><th scope="col">Time (UTC)</th><th scope="col">Action</th><th scope="col">Actor</th>
                        <th scope="col">Target</th><th scope="col">Outcome</th><th scope="col">Details</th></tr></thead>
                    <tbody>
                        {events.map((event, index) => {
                            const at = new Date(event.occurred_at);
                            return <tr key={event.id + index}>
                                <td><time dateTime={event.occurred_at}>{day.format(at)}<br />{clock.format(at)}</time></td>
                                <td>{event.action_label}</td><td className="event-actor">{event.actor_name}</td>
                                <td className="event-target">{event.target_name}</td>
                                <td><span className={'status-chip ' + (event.outcome === 'denied' ? 'status-chip--warning' : 'status-chip--success')}>{event.outcome}</span></td>
                                <td><details><summary>Technical details</summary><dl className="mt-2 mb-0">
                                    <dt>Action code</dt><dd><code>{event.action}</code></dd>
                                    {event.actor_service_account
                                        ? <><dt>Service account</dt><dd><code>{event.actor_service_account}</code></dd></>
                                        : <><dt>Actor user ID</dt><dd><code>{event.actor_user_id || '—'}</code></dd>
                                            <dt>Actor session ID</dt><dd><code>{event.actor_session_id || '—'}</code></dd></>}
                                    <dt>Target</dt><dd><code>{event.target_type}:{event.target_id}</code></dd>
                                    <dt>Event ID</dt><dd><code>{event.id}</code></dd>
                                </dl></details></td>
                            </tr>;
                        })}
                        {!events.length && <tr><td colSpan={6} className="empty-table-message">No audit events match these filters. Adjust the filters or review an older page.</td></tr>}
                    </tbody>
                </table>
            </div>
        </section>}
        {(next || latest) && <nav className="action-row mt-3" aria-label="Audit pagination">
            {latest && <Link className="btn btn-outline-secondary" href={latest}>Latest events</Link>}
            {next && <Link className="btn btn-outline-primary" href={next}>Older events</Link>}
        </nav>}
    </Layout>;
}
