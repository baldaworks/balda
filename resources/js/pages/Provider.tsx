import { Link, usePage } from '@inertiajs/react';
import ConfirmAction from '../ConfirmAction';
import Layout from '../Layout';
import ProviderEditor, { type Provider as ProviderData } from '../ProviderEditor';

export default function Provider({ provider, list }: { provider: ProviderData; list: string }) {
    const { row, driver, settings, capabilities } = provider;
    const error = usePage().props.errors.provider;
    const path = '/providers/' + encodeURIComponent(row.id);
    return (
        <Layout title={row.id} action={<Link href={list} className="btn btn-outline-secondary">All providers</Link>}>
            {error && <p role="alert" className="alert alert-danger">{error}</p>}
            <section className="card mb-4">
                <header className="card-header"><h2 className="card-title">Current state</h2></header>
                <div className="card-body">
                    <dl className="fact-list">
                        <dt>Type</dt><dd>{row.type}</dd>
                        <dt>Source</dt><dd>{row.source}{row.read_only && ' · Read-only'}</dd>
                        <dt>State</dt><dd>{row.state}</dd>
                        <dt>Revision</dt><dd><code>{row.revision || '—'}</code></dd>
                        <dt>Live capabilities</dt>
                        <dd>
                            {capabilities?.status === 'ready' ? <>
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
                </div>
            </section>
            {!row.read_only && !row.deleted && <>
                <section className="card mb-4">
                    <header className="card-header"><h2 className="card-title">Edit provider</h2></header>
                    <ProviderEditor driver={driver} version={row.version} provider={provider} key={row.version} />
                </section>
                <section className="card">
                    <header className="card-header"><h2 className="card-title">Availability</h2></header>
                    <div className="card-body action-row">
                        <ConfirmAction action={path + '/selection'} data={{ confirm: 'true', expected_version: row.version, enabled: String(!row.enabled) }}
                            label={row.enabled ? 'Disable provider' : 'Enable provider'}>
                            {row.enabled ? 'Disable' : 'Enable'} provider <strong>{row.id}</strong>?
                        </ConfirmAction>
                        <ConfirmAction action={path + '/delete'} data={{ confirm: 'true', expected_version: row.version }} label="Delete provider" danger>
                            Delete provider <strong>{row.id}</strong>?
                        </ConfirmAction>
                    </div>
                </section>
            </>}
        </Layout>
    );
}
