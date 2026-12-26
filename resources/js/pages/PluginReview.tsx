import { Form, Link, usePage } from '@inertiajs/react';
import { useState } from 'react';
import Layout from '../Layout';
import { marketplacesPath, PluginTabs } from './Marketplaces';

type Review = {
    name: string; version: string; marketplace: string; description: string; revision: string;
    expected_state: string; candidate_token: string; diagnostics: string[];
    capabilities: { commands: number; skills: number; mcp_servers: number; diagnostics: number };
};

function InstallChoices({ selection, markets, candidates }: {
    selection: { marketplace: string; plugin: string }; markets: string[]; candidates: { name: string; version: string }[];
}) {
    const [market, setMarket] = useState(selection.marketplace);
    return <Form method="get" action="/plugins/install">
        <label htmlFor="plugin-market" className="form-label">Marketplace</label>
        <select id="plugin-market" name="marketplace" className="form-select mb-3" value={market} onChange={e => setMarket(e.target.value)} required>
            <option value="">Choose marketplace</option>
            {markets.map(name => <option key={name} value={name}>{name}</option>)}
        </select>
        {market && market === selection.marketplace && candidates.length > 0 && <>
            <label htmlFor="plugin-choice" className="form-label">Plugin</label>
            <select id="plugin-choice" name="plugin" className="form-select mb-3" defaultValue={selection.plugin}>
                <option value="">Choose plugin</option>
                {candidates.map(item => <option key={item.name} value={item.name}>{item.name} · {item.version}</option>)}
            </select>
        </>}
        <button type="submit" className="btn btn-primary">Review selection</button>
    </Form>;
}

export default function PluginReview({ upgrade, selection, markets = [], candidates = [], candidate, marketPath, existing, reviewError, cancel, action }: {
    upgrade?: boolean; selection?: { marketplace: string; plugin: string }; markets?: string[]; candidates?: { name: string; version: string }[];
    candidate?: Review; marketPath?: string; existing?: string; reviewError?: string; cancel: string; action: string;
}) {
    const { conflict, plugin } = usePage().props.errors;
    const error = conflict || plugin || reviewError;
    const title = upgrade ? 'Review upgrade' : 'Install plugin';
    return <Layout title={title} action={<Link href={cancel} className="btn btn-outline-secondary">{upgrade ? 'Back to plugin' : 'All plugins'}</Link>}>
        <div data-plugins>
            <PluginTabs marketplaces={false} />
            {error && <div className="alert alert-danger" role="alert">
                <p className="mb-0">{error}</p>
                {conflict && <a href={window.location.pathname + window.location.search}>Reopen review</a>}
            </div>}
            {(!upgrade || candidate) && <section className="card">
                <header className="card-header"><h2 className="card-title">{upgrade ? 'Selected revision' : 'Review installation'}</h2></header>
                <div className="card-body">
                    {!!markets.length && selection && <InstallChoices key={selection.marketplace + '/' + selection.plugin} selection={selection} markets={markets} candidates={candidates} />}
                    {!upgrade && !markets.length && <p className="mt-3">No marketplaces available. <Link href={marketplacesPath + '/new'}>Add marketplace</Link>.</p>}
                    {marketPath && <p className="mt-3"><Link href={marketPath}>Open marketplace to refresh discovery</Link></p>}
                    {existing && <p>This plugin is already installed. <Link href={existing}>Open installed plugin</Link>.</p>}
                    {candidate && <div className={upgrade ? '' : 'border-top pt-3 mt-3'}>
                        <dl className="fact-list">
                            <dt>Name</dt><dd>{candidate.name}</dd><dt>Version</dt><dd>{candidate.version}</dd>
                            <dt>Marketplace</dt><dd>{candidate.marketplace}</dd><dt>Revision</dt><dd className="text-break">{candidate.revision}</dd>
                            <dt>Capabilities</dt><dd>{candidate.capabilities.commands} commands · {candidate.capabilities.skills} skills · {candidate.capabilities.mcp_servers} MCP servers · {candidate.capabilities.diagnostics} diagnostics</dd>
                        </dl>
                        {candidate.description && <p className="text-break">{candidate.description}</p>}
                        {!!candidate.diagnostics.length && <ul>{candidate.diagnostics.map((label, i) => <li key={i}>{label}</li>)}</ul>}
                        <Form method="post" action={action} className="form-actions">
                            {({ processing }) => <>
                                <input type="hidden" name="expected_state" value={candidate.expected_state} />
                                <input type="hidden" name="candidate_token" value={candidate.candidate_token} />
                                {!upgrade && <><input type="hidden" name="name" value={candidate.name} />
                                    <input type="hidden" name="marketplace" value={candidate.marketplace} /></>}
                                <button className="btn btn-primary" type="submit" disabled={processing || !!conflict}>{upgrade ? 'Upgrade plugin' : 'Install plugin'}</button>
                                <Link className="btn btn-outline-secondary" href={cancel}>Cancel</Link>
                            </>}
                        </Form>
                    </div>}
                </div>
            </section>}
        </div>
    </Layout>;
}
