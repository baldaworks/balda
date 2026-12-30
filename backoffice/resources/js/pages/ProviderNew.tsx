import { commandText } from '../AgentLaunch';
import { useState } from 'react';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import ProviderEditor, { type SSHOption, type ProviderType } from '../ProviderEditor';

const names: Record<string, string> = {
    generic_acp: 'Custom ACP',
    opencode_acp: 'OpenCode', codex_acp: 'Codex', copilot_acp: 'GitHub Copilot', claude_code_acp: 'Claude Code',
    gemini_acp: 'Gemini', grok_acp: 'Grok', registry_acp: 'ACP Registry', agy_acp: 'Antigravity CLI',
    antigravity_acp: 'Antigravity', openai: 'OpenAI', deepseek: 'DeepSeek', aistudio: 'Google AI Studio',
};

function label(driver: ProviderType) {
    return names[driver.type] || driver.type.replaceAll('_', ' ');
}

const groups = [
    { key: 'hosted', name: 'Cloud API', icon: 'cloud', hint: 'Connect to a hosted model using API credentials.' },
    { key: 'acp', name: 'ACP agent', icon: 'terminal', hint: 'Run an installed agent locally or over SSH.' },
];

export default function ProviderNew({ csrf, types, version, list, connections }: { csrf: string; connections?: SSHOption[]; types: ProviderType[]; version: string; list: string }) {
    const [kind, choose] = useState('');
    const [selected, select] = useState('');
    const [checked, setChecked] = useState(false);
    const group = groups.find(g => g.key === kind);
    const presets = types.filter(t => t.driver_class === kind);
    const driver = presets.find(t => t.type === selected);
    const step = !group ? 0 : !driver ? 1 : checked ? 3 : 2;
    return (
        <Layout title="Add provider" action={<Link href={list} className="btn btn-outline-secondary">All providers</Link>}>
            <div className="action-row justify-content-between mb-3">
                <span className="badge text-bg-light border" role="status">Step {step + 1} of 4</span>
                <ol className="action-row integration-steps mb-0" aria-label="Add provider">
                {['Type', 'Preset', 'Configuration', 'Check'].map((name, index) =>
                    <li key={name} aria-current={step === index ? 'step' : undefined}>
                        {index > 0 && <i className="bi bi-chevron-right me-2" aria-hidden="true" />}{name}
                    </li>)}
            </ol></div>
            <section className="card form-card">
                {driver && group ? <ProviderEditor csrf={csrf} connections={connections} driver={driver} version={version} key={driver.type} list={list}
                    title={label(driver)} checked={checked} onCheck={setChecked} change={() => select('')} /> : <>
                    <header className="card-header"><h2 className="card-title">
                        {group ? group.name + ' presets' : 'Choose a provider type'}
                    </h2></header>
                    <div className="card-body"><div className={'row row-cols-1 g-3 ' + (group ? 'row-cols-lg-3' : 'row-cols-lg-2')}>
                        {group ? presets.map(type =>
                            <div className="col" key={type.type}><button type="button" className="integration-option w-100 h-100 align-items-start flex-lg-column" onClick={() => select(type.type)}>
                                <i className={'bi bi-' + group.icon} aria-hidden="true" />
                                <span className="text-break"><strong>{label(type)}</strong>
                                    {type.automatic_command?.length ? <code className="d-block text-body">{commandText(type.automatic_command)}</code> : null}
                                    {type.supports_ssh && <small className="d-block">Local or SSH</small>}
                                </span>
                            </button></div>) : groups.filter(g => types.some(t => t.driver_class === g.key)).map(g =>
                            <div className="col" key={g.key}><button type="button" className="integration-option w-100 h-100 align-items-start flex-lg-column" onClick={() => choose(g.key)}>
                                <i className={'bi bi-' + g.icon} aria-hidden="true" />
                                <span className="text-break"><strong>{g.name}</strong><small className="d-block">{g.hint}</small></span>
                            </button></div>)}
                    </div>
                        {!types.length && <p className="mb-0">No provider types are available.</p>}
                    </div>
                    <footer className="card-footer form-actions mt-0">
                        {group && <button type="button" className="btn btn-outline-secondary" onClick={() => choose('')}>Back</button>}
                        <Link href={list} className="btn btn-outline-secondary">Cancel</Link>
                    </footer>
                </>}
            </section>
        </Layout>
    );
}
