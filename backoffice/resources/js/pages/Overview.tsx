import { Fragment } from 'react';
import Layout from '../Layout';

type Integration = {
    id: string;
    name: string;
    mode: string;
    route_count: number;
    settings: { label: string; value: string }[];
    endpoints: { label: string; url: string }[];
};

export default function Overview({ integrations = [] }: { integrations?: Integration[] }) {
    return (
        <Layout title="Overview" description="Configured integrations and callbacks.">
            <div className="card-grid">
                {integrations.map(integration => (
                    <article className="card" key={integration.id}>
                        <header className="card-header">
                            <h2 className="card-title">{integration.name}</h2>
                            <span className="status-chip status-chip--info">{integration.settings.find(setting => setting.label === 'Status')?.value ?? 'Configured'}</span>
                        </header>
                        <div className="card-body">
                            <dl className="fact-list">
                                <dt>Mode</dt>
                                <dd>{integration.mode}</dd>
                                {integration.route_count > 0 && <><dt>Routes</dt><dd>{integration.route_count}</dd></>}
                                {integration.settings.filter(setting => setting.label !== 'Status').map(({ label, value }) => (
                                    <Fragment key={label}><dt>{label}</dt><dd>{value}</dd></Fragment>
                                ))}
                            </dl>
                            {integration.endpoints.length > 0 && (
                                <details className="mt-3">
                                    <summary>Callback locations</summary>
                                    <dl className="fact-list mt-3">
                                        {integration.endpoints.map(({ label, url }) => (
                                            <Fragment key={label}><dt>{label}</dt><dd><code>{url}</code></dd></Fragment>
                                        ))}
                                    </dl>
                                </details>
                            )}
                        </div>
                    </article>
                ))}
                {integrations.length === 0 && <div className="page-state">
                    <i className="bi bi-plug" aria-hidden="true" />
                    <div>
                        <h2 className="h5">No integrations configured</h2>
                        <p className="mb-0">An administrator can add a connection under Integrations.</p>
                    </div>
                </div>}
            </div>
        </Layout>
    );
}
