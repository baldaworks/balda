import { Link, usePage } from '@inertiajs/react';
import ConfirmAction from '../ConfirmAction';
import Layout from '../Layout';
import ProviderEditor, { type SSHOption, type Provider as ProviderData } from '../ProviderEditor';

export default function Provider({ csrf, provider, list, connections, options }: { csrf: string; options?: string[]; connections?: SSHOption[]; provider: ProviderData; list: string }) {
    const { row, driver, settings, capabilities } = provider;
    const error = usePage().props.errors.provider;
    const current = provider.default_provider_id;
    const isDefault = current === row.id;
    const pool = row.type === 'pool';
    const noun = pool ? 'pool' : 'provider';
    const query = list.slice('/providers'.length);
    const path = '/providers/' + encodeURIComponent(row.id);
    return (
        <Layout title={row.id} action={<Link href={list} className="btn btn-outline-secondary">All {noun}s</Link>}>
            {error && <p role="alert" className="alert alert-danger">{error}</p>}
            <section className="card mb-4">
                <header className="card-header"><h2 className="card-title">Current state</h2>{isDefault && <span className="badge text-bg-primary">Default</span>}</header>
                <div className="card-body">
                    <dl className="fact-list">
                        <dt>Type</dt><dd>{row.type}</dd>
                        <dt>Source</dt><dd>{row.source}{row.read_only && ' · Read-only'}</dd>
                        <dt>State</dt><dd>{row.state}</dd>
                        <dt>Revision</dt><dd><code>{row.revision || '—'}</code></dd>
                        {row.ssh_connection_id && <><dt>SSH connection</dt><dd>
                            <Link href={'/ssh-connections/' + encodeURIComponent(row.ssh_connection_id)}>
                                {connections?.find(c => c.id === row.ssh_connection_id)?.name || row.ssh_connection_id}
                            </Link>
                        </dd></>}
                        <dt>Live capabilities</dt>
                        <dd>
                            {row.ssh_connection_id ? 'Use /model in chat to inspect the remote session.' : capabilities?.status === 'ready' ? <>
                                <div>Fast forward: {capabilities.fast_forward ? 'Supported' : 'Unsupported'}</div>
                                <div>Models reported by an active session on this revision</div>
                                {capabilities.models.length ? <ul className="mb-0 text-break">
                                    {capabilities.models.map(id => <li key={id}><code>{id}</code></li>)}
                                </ul> : 'No models reported'}
                            </> : capabilities?.status === 'inactive' ? 'No active runtime for this revision'
                                : capabilities?.status === 'unsupported' ? 'Session control unsupported'
                                : 'Runtime inspection unavailable'}
                        </dd>
                        <dt>Reproducible</dt><dd>{row.reproducible ? 'Yes' : 'No'}</dd>
                        {row.model_or_mode && <><dt>Model or mode</dt><dd>{row.model_or_mode}</dd></>}
                        {row.members && <><dt>Pool members</dt><dd>{row.members}</dd></>}
                        {provider.has_api_key && <><dt>API key</dt><dd>Configured</dd></>}
                        {provider.environment_names.length > 0 && <><dt>Environment names</dt><dd>{provider.environment_names.join(', ')}</dd></>}
                        {row.read_only && settings.mcp_servers && <><dt>MCP servers</dt><dd className="archive-text">{settings.mcp_servers}</dd></>}
                    </dl>
                    {isDefault && <p className="mb-0">Default for new conversations. <Link href="/integrations/new">Add integration</Link> · <Link href={list}>Choose another default</Link> to replace this {noun}.{!row.read_only && ' The default cannot be disabled or deleted.'}</p>}
                    {provider.default_unavailable && <p className="alert alert-warning text-break">Default provider {current} is unavailable.</p>}
                    {!isDefault && row.enabled && !row.deleted && <ConfirmAction action={path + '/default' + query}
                        data={{ confirm: 'true', expected_version: row.version }} label="Make default">
                        <span className="d-block text-break mb-2">{current && <><strong>{current}</strong> → </>}<strong>{row.id}</strong></span>
                        New conversations only. Existing conversations keep their provider.
                    </ConfirmAction>}
                </div>
            </section>
            {!row.read_only && !row.deleted && <>
                <section className="card mb-4">
                    <ProviderEditor csrf={csrf} connections={connections} options={options} title={'Edit ' + noun} list={list} driver={driver} version={row.version} provider={provider} key={row.version} />
                </section>
                {(!isDefault || !row.enabled) && <section className="card">
                    <header className="card-header"><h2 className="card-title">Availability</h2></header>
                    <div className="card-body action-row">
                        <ConfirmAction action={path + '/selection' + query} data={{ confirm: 'true', expected_version: row.version, enabled: String(!row.enabled) }}
                            label={(row.enabled ? 'Disable ' : 'Enable ') + noun}>
                            {row.enabled ? 'Disable' : 'Enable'} {noun} <strong>{row.id}</strong>?
                        </ConfirmAction>
                        {!isDefault && <ConfirmAction action={path + '/delete' + query} data={{ confirm: 'true', expected_version: row.version }} label={'Delete ' + noun} danger>
                            Delete {noun} <strong>{row.id}</strong>?
                        </ConfirmAction>}
                    </div>
                </section>}
            </>}
        </Layout>
    );
}
