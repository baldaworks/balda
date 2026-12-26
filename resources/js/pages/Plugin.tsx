import { Form, Link, usePage } from '@inertiajs/react';
import ConfirmAction from '../ConfirmAction';
import Layout from '../Layout';
import { PluginTabs } from './Marketplaces';
import type { InstalledPlugin } from './Plugins';

type PackageHook = {
    recent: { started_at: string; source: string; outcome: string; duration: string }[];
    name: string; event: string; digest: string; version: number; enabled: boolean;
    manifest_providers: string[]; manifest_matcher: string; manifest_timeout: number;
    providers: string[]; matcher: string; timeout_seconds: number;
};

type Detail = {
    hooks?: PackageHook[];
    row: InstalledPlugin; expected_state: string; current_catalog: string; runtime_health: string;
    origin_available: boolean; removed: boolean; can_enable: boolean; revision_current: boolean;
    desired_mcp_servers: number; ready_mcp_servers: number; degraded_mcp_servers: number; diagnostics: string[];
    revisions: { version: string; revision: string; retained_at: string; available: boolean; current: boolean }[];
    contributions: { label: string; items: { name: string; description: string; transport: string }[] }[];
};

function PluginAction({ action, expected, label, confirm, revision, danger, conflict }: {
    action: string; expected: string; label: string; confirm?: string; revision?: string; danger?: boolean; conflict: boolean;
}) {
    if (confirm) {
        return <ConfirmAction action={action} data={{ confirm: 'true', expected_state: expected, ...(revision ? { revision } : {}) }}
            label={label} danger={danger} disabled={conflict}>
            {confirm}. Existing sessions keep their retained revisions.
        </ConfirmAction>;
    }
    return <Form action={action} method="post">
        {({ processing }) => <>
            <input type="hidden" name="expected_state" value={expected} />
            {revision && <input type="hidden" name="revision" value={revision} />}
            <button className={'btn ' + (danger ? 'btn-outline-danger' : 'btn-outline-primary')} type="submit" disabled={processing || conflict}>{label}</button>
        </>}
    </Form>;
}

function HookReview({ hook, detail, locked }: { hook: PackageHook; detail: Detail; locked: boolean }) {
    const { row } = detail;
    const status = hook.enabled ? 'Approved' : hook.version ? 'Disabled' : 'Unapproved';
    const providers = hook.manifest_providers.join(', ') || 'All providers';
    return <section className="card mb-4">
        <header className="card-header"><h2 className="card-title text-break">{hook.name} · {hook.event || "Descriptor unavailable"}</h2></header>
        <div className="card-body text-break">
            <dl>
                <dt>Revision</dt><dd><code>{row.revision}</code></dd>
                <dt>Descriptor SHA-256</dt><dd><code>{hook.digest}</code></dd>
                {hook.event && <><dt>Package limits</dt>
                <dd>{providers} · {hook.manifest_matcher || 'Any tool'} · {hook.manifest_timeout ? hook.manifest_timeout + ' s' : 'No timeout until caller cancellation'}</dd></>}
                <dt>{status}{!row.enabled && ' · Plugin disabled'}</dt>
                {hook.event && !!hook.version && <dd>{hook.providers.join(', ') || providers} · {[hook.manifest_matcher, hook.matcher].filter(Boolean).join(' AND ') || 'Any tool'} · {(hook.timeout_seconds || hook.manifest_timeout) ? (hook.timeout_seconds || hook.manifest_timeout) + ' s' : 'No timeout until caller cancellation'}</dd>}
            </dl>
            <h3 className="h6">Recent executions</h3>
            {hook.recent?.length ? <ul className="list-unstyled">
                {hook.recent.map((entry, i) => <li key={i}>
                    <time dateTime={entry.started_at}>{entry.started_at}</time> · {entry.source} · {entry.outcome}
                    {entry.duration && ' · ' + entry.duration}
                </li>)}
            </ul> : <p>No executions recorded for this revision.</p>}
            {hook.event ? <p className="form-text">Approval allows this revision to run code. Reset existing sessions to refresh native hook registrations.</p>
                : <p className="alert alert-warning">Package files are unavailable. Disable or revoke this approval to restore hook execution.</p>}
            {[...(hook.event ? ['approve'] : []), ...(hook.enabled ? ['disable'] : []), ...(hook.version ? ['revoke'] : [])].map(action =>
                <details key={action} className="border-top py-2">
                    <summary className={action === 'revoke' ? 'text-danger' : 'text-primary'}>
                        {action === 'approve' ? (hook.enabled ? 'Review and update approval' : 'Review and approve') : action === 'disable' ? 'Disable for the next event' : 'Revoke approval'}
                    </summary>
                    <Form action={row.detail_path + '/change-hook'} method="post">
                        {({ processing }) => <fieldset className="mt-3" disabled={locked || processing}>
                            <input type="hidden" name="expected_state" value={detail.expected_state} />
                            <input type="hidden" name="revision" value={row.revision} />
                            <input type="hidden" name="hook_name" value={hook.name} />
                            <input type="hidden" name="hook_action" value={action} />
                            <input type="hidden" name="hook_version" value={hook.version} />
                            <input type="hidden" name="digest" value={hook.digest} />
                            {action === 'approve' && <>
                                <label className="w-100 mb-2">Provider IDs, comma-separated
                                    <input className="form-control" name="providers" defaultValue={hook.providers.join(', ')} placeholder={providers} />
                                </label>
                                <label className="w-100 mb-2">Additional tool pattern
                                    <input className="form-control" name="matcher" maxLength={256} defaultValue={hook.matcher} />
                                </label>
                                <label className="w-100 mb-2">Timeout in seconds (0 inherits package limit)
                                    <input className="form-control" name="timeout_seconds" type="number" min={0} max={hook.manifest_timeout || undefined} defaultValue={hook.timeout_seconds} required />
                                </label>
                            </>}
                            <label className="form-check mb-3">
                                <input className="form-check-input" type="checkbox" name="confirm" value="true" required />
                                Confirm {action} for {hook.name} on this revision
                            </label>
                            <button type="submit" className={'btn ' + (action === 'revoke' ? 'btn-outline-danger' : 'btn-outline-primary')}>
                                {action === 'approve' ? 'Approve' : action === 'disable' ? 'Disable' : 'Revoke'}
                            </button>
                        </fieldset>}
                    </Form>
                </details>)}
        </div>
    </section>;
}

export default function Plugin({ detail, list }: { detail: Detail; list: string }) {
    const { row, expected_state: expected } = detail;
    const { conflict, plugin } = usePage().props.errors;
    const path = row.detail_path;
    const mutable = !detail.removed && !row.recovery_pending;
    return <Layout title={row.name} action={<Link href={list} className="btn btn-outline-secondary">All plugins</Link>}>
        <div data-plugins>
            <PluginTabs marketplaces={false} />
            {(conflict || plugin) && <div role="alert" className="alert alert-danger">
                <p className="mb-0">{conflict || plugin}</p>
                {conflict && <a href={path}>Reopen plugin</a>}
            </div>}
            <section className="card mb-4">
                <header className="card-header"><h2 className="card-title">Plugin detail</h2></header>
                <div className="card-body">
                    <dl className="fact-list">
                        <dt>Name</dt><dd>{row.name}{row.declares_balda_extension && <span className="badge text-bg-secondary ms-2">Balda extension</span>}</dd>
                        <dt>Version</dt><dd>{row.version}</dd><dt>Marketplace</dt><dd>{row.marketplace || '—'}</dd>
                        <dt>Revision</dt><dd className="text-break">{row.revision}</dd>
                        <dt>Enabled</dt><dd>{row.enabled ? 'Enabled' : 'Disabled'}</dd>
                        <dt>Origin availability</dt><dd>{detail.origin_available ? 'Available' : 'Unavailable: upgrade cannot be reviewed'}</dd>
                        <dt>Activation outcome</dt><dd>{row.recovery_pending ? 'Accepted; recovery pending' : 'No pending activation'}{detail.removed && ' · Removed current selection'}</dd>
                        <dt>Current catalog</dt><dd>{detail.current_catalog}</dd>
                        <dt>Runtime health</dt><dd>{detail.runtime_health}{detail.revision_current && ' · ' + detail.ready_mcp_servers + '/' + detail.desired_mcp_servers + ' MCP attachments ready · ' + detail.degraded_mcp_servers + ' degraded'}</dd>
                    </dl>
                    {!!detail.diagnostics.length && <><h3 className="h6">Diagnostics</h3><ul>{detail.diagnostics.map((label, i) => <li key={i}>{label}</li>)}</ul></>}
                    <p className="form-text">Changes apply to new sessions. Existing and restored sessions keep their snapshot until an explicit normal Reset.</p>
                    {row.recovery_pending && <PluginAction action={path + '/recover-publication'} expected={expected} label="Recover publication" conflict={!!conflict} />}
                    {mutable && <div className="action-row">
                        {detail.origin_available && <Link className="btn btn-outline-primary" href={path + '/upgrade'}>Review upgrade</Link>}
                        {(row.enabled || detail.can_enable) && <PluginAction action={path + (row.enabled ? '/disable' : '/enable')} expected={expected}
                            label={row.enabled ? 'Disable plugin' : 'Enable plugin'} confirm={row.enabled ? 'Confirm disabling this plugin' : undefined}
                            conflict={!!conflict} />}
                        {!row.enabled && !detail.can_enable && <p>The selected revision is unavailable for enabling.</p>}
                    </div>}
                </div>
            </section>
            {detail.contributions.map((table, index) => <section className="card mb-4" key={table.label}>
                <header className="card-header"><h2 className="card-title" id={'plugin-contribution-'+index}>{table.label}</h2></header>
                <div className="table-responsive" role="region" aria-labelledby={'plugin-contribution-'+index} tabIndex={0}>
                    <table className="table mb-0">
                        <thead><tr><th scope="col">Name</th><th scope="col">{table.label === 'MCP servers' ? 'Transport' : 'Description'}</th></tr></thead>
                        <tbody>{table.items.map(item => <tr key={item.name}><td className="text-break">{item.name}</td>
                            <td className="text-break">{table.label === 'MCP servers' ? item.transport : item.description}</td></tr>)}
                        {!table.items.length && <tr><td colSpan={2}>No contributions.</td></tr>}</tbody>
                    </table>
                </div>
            </section>)}
            {detail.hooks?.map(hook => <HookReview key={hook.digest + ':' + hook.version} hook={hook} detail={detail} locked={!mutable || !!conflict} />)}
            <section className="card mb-4">
                <header className="card-header"><h2 className="card-title" id="retained-revisions">Retained revisions</h2></header>
                <p className="card-body mb-0">Rollback preserves the Enabled state.</p>
                <div className="table-responsive" role="region" aria-labelledby="retained-revisions" tabIndex={0}>
                    <table className="table plugins-revisions-table record-table mb-0">
                        <thead><tr><th scope="col">Version</th><th scope="col">Revision</th><th scope="col">Retained at</th><th scope="col">Status</th><th scope="col">Actions</th></tr></thead>
                        <tbody>{detail.revisions.map(item => <tr key={item.revision}>
                            <td><span className="d-md-none record-label">Version</span>{item.version}</td>
                            <td className="text-break"><span className="d-md-none record-label">Revision</span>{item.revision}</td>
                            <td><span className="d-md-none record-label">Retained at</span>{item.retained_at || '—'}</td>
                            <td><span className="d-md-none record-label">Status</span>{item.current ? 'Selected' : item.available ? 'Available' : 'Unavailable'}</td>
                            <td><span className="d-md-none record-label">Actions</span>{mutable && item.available && !item.current ? <PluginAction action={path + '/rollback'} expected={expected}
                                label="Rollback" confirm={'Confirm rollback to ' + item.version} revision={item.revision} conflict={!!conflict} /> : '—'}</td>
                        </tr>)}
                        {!detail.revisions.length && <tr><td colSpan={5}>No retained revisions.</td></tr>}</tbody>
                    </table>
                </div>
            </section>
            {mutable && <section className="card danger-zone">
                <header className="card-header"><h2 className="card-title">Remove plugin</h2></header>
                <div className="card-body">
                    <p>Remove {row.name} from new session catalogs. Existing sessions keep their retained revisions and data.</p>
                    <PluginAction action={path + '/remove'} expected={expected} label="Remove plugin" confirm={'Remove plugin ' + row.name} danger conflict={!!conflict} />
                </div>
            </section>}
        </div>
    </Layout>;
}
