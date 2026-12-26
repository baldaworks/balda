import { Form, Link, usePage } from '@inertiajs/react';
import { Fragment } from 'react';
import ConfirmAction from '../ConfirmAction';
import Layout from '../Layout';
import MCPAuthorization from '../MCPAuthorization';
import MCPForm, { transportLabels, type MCPEditor } from '../MCPForm';

export default function MCPConnection({ connection, providerChoices, list, formPath, selectPath, deletePath, diagnosticPath, probeMessage, authorizationEnabled = false, csrf }: {
    connection?: MCPEditor; providerChoices: string[]; list: string; formPath: string; probeMessage: string; authorizationEnabled?: boolean; csrf: string;
    selectPath?: string; deletePath?: string; diagnosticPath?: string;
}) {
    const row = connection?.row;
    const { mcp, conflict } = usePage().props.errors;
    const message = conflict || mcp;
    const editable = !row || (!row.read_only && !row.deleted);
    return (
        <Layout title={row?.public_id ?? 'Add MCP server'} action={<Link href={list} className="btn btn-outline-secondary">All MCP servers</Link>}>
            {message && <div className="alert alert-danger" role="alert" id="mcp-error">
                <p className="mb-0">{message}</p>
                {conflict && <a href={formPath}>Reopen connection</a>}
            </div>}
            {probeMessage && <p className="alert alert-info" role="status">{probeMessage}</p>}
            {row && <section className="card mb-4">
                <header className="card-header">
                    <h2 className="card-title">Current state</h2>
                    {connection.diagnostic_available && diagnosticPath && <Form action={diagnosticPath} method="post">
                        {({ processing }) => <button type="submit" className="btn btn-link" disabled={processing}>Refresh state</button>}
                    </Form>}
                </header>
                <div className="card-body">
                    <dl className="fact-list">
                        <dt>Source</dt><dd>{row.source}{row.read_only && ' · Read-only'}</dd>
                        <dt>Transport</dt><dd>{transportLabels[row.transport] ?? row.transport}</dd>
                        <dt>Endpoint</dt><dd className="text-break">{row.endpoint}</dd>
                        <dt>Provider targets</dt><dd>{row.targets}</dd>
                        <dt>Availability</dt><dd>{row.state}{row.ready && ` · ${row.tool_count} tools`}</dd>
                        <dt>Revision</dt><dd><code>{row.revision || '—'}</code></dd>
                        {row.authorization && <><dt>Authorization</dt><dd>{row.authorization}</dd></>}
                        {row.last_diagnostic && <>
                            <dt>Last diagnostic</dt><dd>
                                {row.last_diagnostic.succeeded ? `Succeeded · ${row.last_diagnostic.tool_count} tools` : 'Failed'}
                                {' · '}<time dateTime={row.last_diagnostic.checked_at}>{row.last_diagnostic.checked_at}</time>
                            </dd>
                        </>}
                    </dl>
                    {row.recovery && <p className="mb-0">{row.recovery}</p>}
                </div>
            </section>}
            {row?.deleted && <section className="card">
                <header className="card-header"><h2 className="card-title">Retained definition</h2></header>
                <div className="card-body">
                    <p className="mb-0">This connection was deleted. Current sessions retain their revisions until they are released.</p>
                </div>
            </section>}
            {row?.read_only && connection && <section className="card">
                <header className="card-header"><h2 className="card-title">Configuration definition</h2></header>
                <div className="card-body">
                    <p>Edit this definition in the host configuration.</p>
                    <dl className="fact-list">
                        {connection.env.map(binding => <Fragment key={'env:' + binding.key}>
                            <dt>Environment <code>{binding.key}</code></dt><dd>{binding.kind}</dd>
                        </Fragment>)}
                        {connection.headers.map(binding => <Fragment key={'header:' + binding.key}>
                            <dt>Header <code>{binding.key}</code></dt><dd>{binding.kind}</dd>
                        </Fragment>)}
                    </dl>
                </div>
            </section>}
            {row && connection?.authorization_available && <MCPAuthorization settings={connection}
                id={row.id} revision={row.revision} csrf={csrf} conflict={!!conflict} />}
            {editable && <section className="card mb-4">
                <header className="card-header"><h2 className="card-title">Connection definition</h2></header>
                <div className="card-body">
                    <MCPForm key={row?.id} connection={connection} providerChoices={providerChoices} path={formPath}
                        authorizationEnabled={authorizationEnabled} csrf={csrf} list={list} conflict={!!conflict} describedBy={message && 'mcp-error'} />
                </div>
            </section>}
            {editable && row && selectPath && deletePath && <section className="card">
                <header className="card-header"><h2 className="card-title">Selection and deletion</h2></header>
                <div className="card-body">
                    <p>Changes apply to new sessions. Existing sessions retain their selected revision.</p>
                    <div className="action-row">
                        <ConfirmAction action={selectPath} data={{ confirm: 'true', expected_version: row.version, enabled: String(!row.enabled) }}
                            label={row.enabled ? 'Disable connection' : 'Enable connection'} disabled={!!conflict}>
                            {row.enabled ? 'Disable' : 'Enable'} <strong>{row.public_id}</strong> for new sessions?
                        </ConfirmAction>
                        <ConfirmAction action={deletePath} data={{ confirm: 'true', expected_version: row.version, enabled: 'false' }}
                            label="Delete connection" danger disabled={!!conflict}>
                            Delete <strong>{row.public_id}</strong>? Existing sessions retain their selected revision.
                        </ConfirmAction>
                    </div>
                </div>
            </section>}
        </Layout>
    );
}
