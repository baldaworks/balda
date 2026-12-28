import { useState } from 'react';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import ProviderEditor, { type SSHOption, type ProviderType } from '../ProviderEditor';

const names: Record<string, string> = {
    opencode_acp: 'OpenCode', codex_acp: 'Codex', copilot_acp: 'GitHub Copilot', claude_code_acp: 'Claude Code',
    gemini_acp: 'Gemini', grok_acp: 'Grok', registry_acp: 'ACP Registry', agy_acp: 'Antigravity CLI',
    antigravity_acp: 'Antigravity', openai: 'OpenAI', deepseek: 'DeepSeek', aistudio: 'Google AI Studio',
    pool: 'Provider pool',
};

function label(driver: ProviderType) {
    return names[driver.type] || driver.type.replaceAll('_', ' ');
}

export default function ProviderNew({ types, version, list, connections }: { connections?: SSHOption[]; types: ProviderType[]; version: string; list: string }) {
    const [selected, setSelected] = useState('');
    const driver = types.find(type => type.type === selected);
    return (
        <Layout title="Add provider" action={<Link href={list} className="btn btn-outline-secondary">All providers</Link>}>
            <section className="card form-card">
                {driver ? <ProviderEditor connections={connections} driver={driver} version={version} key={driver.type} list={list}
                    title={label(driver) + ' settings'} change={() => setSelected('')} /> : <>
                    <header className="card-header"><h2 className="card-title">Choose a provider type</h2></header>
                    <div className="card-body detail-grid">
                        {types.map(type =>
                            <button type="button" key={type.type} className="integration-option" onClick={() => setSelected(type.type)}>
                                <i className={'bi bi-' + (type.driver_class === 'pool' ? 'collection' :
                                    type.driver_class === 'hosted' ? 'cloud' : 'terminal')} aria-hidden="true" />
                                <span className="text-break"><strong>{label(type)}</strong><small className="d-block">{type.type}</small></span>
                            </button>)}
                        {!types.length && <p className="mb-0">No provider types are available.</p>}
                    </div>
                    <footer className="card-footer form-actions mt-0">
                        <Link href={list} className="btn btn-outline-secondary">Cancel</Link>
                    </footer>
                </>}
            </section>
        </Layout>
    );
}
