import { Fragment } from 'react';
import Layout from '../Layout';

type Agent = {
    provider_id: string;
    provider_type: string;
    profile: string;
    model: string;
    reasoning_effort: string;
    global_instruction: string;
};

export default function Agent({ agent }: { agent: Agent }) {
    const provider = [
        ['Profile', agent.profile], ['Provider ID', agent.provider_id], ['Provider type', agent.provider_type],
        ['Model', agent.model], ['Reasoning effort', agent.reasoning_effort],
    ];

    return (
        <Layout title="Agent" description="Effective agent configuration loaded at startup.">
            <div className="card-grid align-items-start">
                <article className="card">
                    <header className="card-header"><h2 className="card-title">Provider</h2></header>
                    <div className="card-body">
                        <dl className="fact-list">
                            {provider.map(([label, value]) => (
                                <Fragment key={label}>
                                    <dt>{label}</dt>
                                    <dd>{value ? <code>{value}</code> : 'Not configured'}</dd>
                                </Fragment>
                            ))}
                        </dl>
                    </div>
                </article>
                <article className="card">
                    <header className="card-header">
                        <h2 className="card-title">Global instruction</h2>
                        <span className="status-chip status-chip--info">Read-only</span>
                    </header>
                    <div className="card-body">
                        {agent.global_instruction
                            ? <pre className="archive-text mb-0">{agent.global_instruction}</pre>
                            : <p className="mb-0 text-secondary">No global instruction configured.</p>}
                    </div>
                </article>
            </div>
            <p className="mt-3 text-secondary">Change the host configuration and restart Balda to apply updates.</p>
        </Layout>
    );
}
