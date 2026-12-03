import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';

const path = '/v2/audit';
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
        {options && <Form action={path} method="get" className="card mb-3 audit-filters" key={JSON.stringify(filters)}
            aria-describedby={error ? 'audit-filter-error' : undefined}>
            <div className="card-body"><div className="row g-2 align-items-end">
                {filters.limit > 0 && <input type="hidden" name="limit" value={filters.limit} />}
                <div className="col-12 col-md-6">
                    <label htmlFor="audit-action" className="form-label">Action</label>
                    <select id="audit-action" name="action" className="form-select" defaultValue={filters.action}>
                        <option value="">All security actions</option><AuditOptions entries={options.actions} />
                    </select>
                </div>
                <div className="col-6 col-md-3">
                    <label htmlFor="audit-outcome" className="form-label">Outcome</label>
                    <select id="audit-outcome" name="outcome" className="form-select" defaultValue={filters.outcome}>
                        <option value="">All</option><option value="succeeded">Succeeded</option><option value="denied">Denied</option>
                    </select>
                </div>
                <div className="col-6 col-md-3">
                    <label htmlFor="audit-target" className="form-label">Target</label>
                    <select id="audit-target" name="target" className="form-select" defaultValue={filters.target}>
                        <option value="">All</option><AuditOptions entries={options.targets} />
                    </select>
                </div>
                <div className="col-12"><details open={!!(filters.actor || filters.from || filters.to) || undefined}>
                    <summary>Dates and actor ID</summary>
                    <div className="row g-2 align-items-end mt-1">
                        <div className="col-6 col-md-3"><label htmlFor="audit-from" className="form-label">From</label>
                            <input id="audit-from" name="from" type="date" className="form-control" defaultValue={filters.from} />
                        </div>
                        <div className="col-6 col-md-3"><label htmlFor="audit-to" className="form-label">Through</label>
                            <input id="audit-to" name="to" type="date" className="form-control" defaultValue={filters.to} />
                        </div>
                        <div className="col-12 col-md-6"><label htmlFor="audit-actor" className="form-label">Actor ID</label>
                            <input id="audit-actor" name="actor" className="form-control" defaultValue={filters.actor} maxLength={128} autoComplete="off"
                                aria-describedby="audit-actor-help" />
                            <div className="form-text" id="audit-actor-help">For a service account, enter service-account: followed by its name.</div>
                        </div>
                    </div>
                </details></div>
                <div className="col-12 action-row"><button type="submit" className="btn btn-primary">Filter events</button>
                    {(filters.action || filters.outcome || filters.target || filters.actor || filters.from || filters.to) &&
                        <Link href={path} className="btn btn-outline-secondary">Clear filters</Link>}
                </div>
            </div></div>
        </Form>}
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
