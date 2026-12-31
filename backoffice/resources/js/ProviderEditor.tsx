import { AgentLaunch } from './AgentLaunch';
import { AgentOptions, optionLabel, useAgentOptions } from './AgentOptions';
import { Form, Link } from '@inertiajs/react';
import { createContext, useContext, useEffect, useRef, useState } from 'react';

export type SSHOption = { id: string; name: string };

export type ProviderType = {
    automatic_command?: string[];
    installed_command?: string[];
    custom_binaries?: string[];
    supports_ssh?: boolean;
    type: string;
    driver_class: string;
    show_api_key: boolean;
    require_api_key: boolean;
    show_environment: boolean;
    show_reasoning: boolean;
    show_timeout: boolean;
    show_bridge_version: boolean;
    show_registry_id: boolean;
};

export type ProviderRow = {
    ssh_connection_id?: string;
    id: string;
    type: string;
    source: string;
    model_or_mode: string;
    members: string;
    state: string;
    revision: string;
    reproducible: boolean;
    read_only: boolean;
    deleted: boolean;
    enabled: boolean;
    version: string;
};

type Settings = {
    binary_path?: string;
    model: string;
    reasoning_effort: string;
    mode: string;
    timeout: string;
    bridge_version: string;
    registry_id: string;
    model_config_id: string;
    reasoning_effort_config_id: string;
    extra_args: string;
    inherit_env: string;
    pool_members: string;
    mcp_servers: string;
    system_instructions: string;
};

export type Provider = {
    default_provider_id?: string;
    default_unavailable?: boolean;
    capabilities?: { status: string; models: string[]; fast_forward: boolean };
    row: ProviderRow; driver: ProviderType; settings: Settings; has_api_key: boolean; environment_names: string[];
};

const FieldErrors = createContext<Record<string, string>>({});

function Field({ name, title, value, lines, required, hint, choices, readOnly }: {
    name: string; title: string; value?: string; lines?: number; required?: boolean; hint?: string;
    choices?: Map<string, string>; readOnly?: boolean;
}) {
    const id = 'provider-' + name;
    const error = useContext(FieldErrors)[name];
    const input = {
        id, name, required, readOnly, defaultValue: value, className: 'form-control' + (error ? ' is-invalid' : ''),
        'aria-invalid': !!error, 'aria-describedby': error ? id + '-error' : hint ? id + '-hint' : undefined,
    };
    return (
        <div className={lines ? 'col-12' : 'col-md-6'}>
            <label htmlFor={id} className="form-label">{title}</label>
            {lines ? <textarea {...input} rows={lines} /> :
                <input {...input} list={choices?.size ? id + '-choices' : undefined} />}
            {!!choices?.size && <datalist id={id + '-choices'}>{Array.from(choices, ([id, name]) =>
                <option key={id} value={id} label={name} />)}</datalist>}
            {error && <div className="invalid-feedback" id={id + '-error'}>{error}</div>}
            {hint && <div className="form-text" id={id + '-hint'}>{hint}</div>}
        </div>
    );
}

function RegistryField() {
    const [choices, setChoices] = useState<Map<string, string>>();
    useEffect(() => {
        const request = new AbortController();
        const timer = setTimeout(() => request.abort(), 8000);
        let active = true;
        async function load() {
            const entries = new Map<string, string>();
            try {
                const response = await fetch('https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json', {
                    credentials: 'omit', referrerPolicy: 'no-referrer', signal: request.signal, redirect: 'error',
                });
                if (!response.ok) throw new Error();
                const { agents } = await response.json();
                for (const agent of agents) {
                    if (typeof agent?.id !== 'string' || !/^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,251}$/.test(agent.id)) continue;
                    entries.set('acp/' + agent.id, typeof agent.name === 'string' ? agent.name : agent.id);
                }
            } catch {
                entries.clear();
            } finally {
                clearTimeout(timer);
                if (active) setChoices(entries);
            }
        }
        void load();
        return () => { active = false; clearTimeout(timer); request.abort(); };
    }, []);
    const hint = !choices ? 'Loading the ACP catalog… You can also enter an ID.' : choices.size
        ? 'Choose an ACP agent or enter an ID from another registry, e.g. team/agent.'
        : 'ACP catalog unavailable. Enter the agent ID or registry/agent.';
    return <Field name="registry_id" title="Registry ID" required choices={choices} hint={hint} />;
}

function ModelPicker({ driver, csrf, provider, busy, loading }: {
    driver: ProviderType; csrf: string; provider?: Provider; busy: (value: boolean) => void; loading: boolean;
}) {
    const hosted = driver.driver_class === 'hosted';
    const current = provider?.settings.model || '';
    const live = provider?.capabilities?.models || [];
    const [models, setModels] = useState(live);
    const [message, setMessage] = useState('');
    const [manual, setManual] = useState(false);
    const [model, setModel] = useState(current);
    const error = useContext(FieldErrors).model;
    async function load(form: HTMLFormElement) {
        const key = hosted ? String(new FormData(form).get('api_key') || '').trim() : '';
        if (hosted && !key) {
            setMessage('Enter a new API key to load models.');
            return;
        }
        busy(true);
        setMessage('');
        try {
            const response = await fetch('/providers/catalog/models', {
                method: 'POST', redirect: 'error',
                headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf },
                body: JSON.stringify({ type: driver.type, api_key: key || undefined }),
            });
            const result = response.ok && await response.json();
            if (!result?.models?.length) throw new Error();
            setModels(result.models);
            setModel(previous => result.models.includes(previous) ? previous : current);
        } catch {
            setMessage('Could not load models. Check the key or enter a model ID.');
        } finally {
            busy(false);
        }
    }
    return <div className="col-12">
        <label className="form-label" htmlFor="provider-model">Model</label>
        <div className="input-group">
            {manual ? <input className="form-control" name="model" id="provider-model" value={model}
                required onChange={event => setModel(event.target.value)} /> :
                <select className="form-select" name="model" id="provider-model" value={model} required={hosted}
                    aria-invalid={!!error} onChange={event => setModel(event.target.value)}>
                    <option value="">{hosted ? 'Select a model' : 'Provider default'}</option>
                    {current && !models.includes(current) && <option value={current}>{current} (saved)</option>}
                    {models.map(id => <option key={id} value={id}>{id}</option>)}
                </select>}
            {!manual && <button type="button" className="btn btn-outline-primary" disabled={loading}
                onClick={event => load(event.currentTarget.form!)}>{loading ? 'Loading…' : models.length ? 'Refresh models' : 'Load models'}</button>}
        </div>
        {(error || message) && <div role="alert" className="form-text text-danger">{error || message}</div>}
        {hosted && <button type="button" className="btn btn-link p-0 mt-1" onClick={() => {
            setManual(!manual); setModel(current); setMessage('');
        }}>{manual ? 'Use model list' : 'Enter model ID manually'}</button>}
    </div>;
}

function ProtectedFields({ driver, provider, onKeyChange }: { onKeyChange?: () => void; driver: ProviderType; provider?: Provider }) {
    const [apiKey, setAPIKey] = useState(driver.require_api_key ? 'replace' : 'keep');
    const [environment, setEnvironment] = useState('keep');
    const { environment: error, api_key: keyError } = useContext(FieldErrors);
    return (
        <>
            {driver.show_api_key && <div className="col-12">
                {!provider && driver.require_api_key ? <input type="hidden" name="api_key_action" value="replace" /> : <>
                <label className="form-label" htmlFor="provider-api-key-action">API key</label>
                {provider?.has_api_key && <p className="form-text">An API key is configured.</p>}
                <select className="form-select" id="provider-api-key-action" name="api_key_action" value={apiKey}
                    onChange={e => { setAPIKey(e.target.value); onKeyChange?.(); }}>
                    {!driver.require_api_key && <option value="keep">{provider?.has_api_key ? 'Keep current value' : 'No API key'}</option>}
                    <option value="replace">Set new API key</option>
                    {provider?.has_api_key && !['openai', 'deepseek'].includes(driver.type) && <option value="clear">Clear API key</option>}
                </select></>}
                {apiKey === 'replace' && <div className="mt-2">
                    <label className="form-label" htmlFor="provider-api-key">New API key</label>
                    <input type="password" className="form-control" id="provider-api-key" name="api_key" onChange={onKeyChange} autoComplete="off" required
                        aria-invalid={!!keyError} aria-describedby={keyError ? 'provider-api-key-error' : undefined} />
                    {keyError && <div className="invalid-feedback d-block" id="provider-api-key-error">{keyError}</div>}
                </div>}
            </div>}
            {driver.show_environment && <div className="col-12">
                <label className="form-label" htmlFor="provider-environment-action">Environment variables</label>
                {provider?.environment_names.length ? <p className="form-text">
                    Configured names <code>{provider.environment_names.join(', ')}</code>
                </p> : null}
                <select className="form-select" id="provider-environment-action" name="environment_action" value={environment}
                    onChange={e => setEnvironment(e.target.value)}>
                    <option value="keep">{provider?.environment_names.length ? 'Keep current values' : 'No environment overrides'}</option>
                    <option value="replace">Replace environment</option>
                    {!!provider?.environment_names.length && <option value="clear">Clear environment</option>}
                </select>
                {environment === 'replace' && <div className="mt-2">
                    <label className="form-label" htmlFor="provider-environment">New environment</label>
                    <textarea name="environment" id="provider-environment" className="form-control" rows={4} autoComplete="off" required
                        aria-invalid={!!error} aria-describedby={error ? 'provider-environment-error' : 'provider-environment-hint'} />
                    {error && <div className="invalid-feedback d-block" id="provider-environment-error">{error}</div>}
                    <div className="form-text" id="provider-environment-hint">Enter one NAME=value pair per line.</div>
                </div>}
            </div>}
        </>
    );
}

function PoolMembers({ available, initial }: { available: string[]; initial?: string }) {
    const [members, setMembers] = useState(() => (initial || '').split(/[,\n]/).map(id => id.trim()).filter(Boolean));
    const [selected, select] = useState('');
    const remaining = available.filter(id => !members.includes(id));
    const error = useContext(FieldErrors).pool_members;
    function move(index: number, to: number) {
        const next = [...members];
        [next[index], next[to]] = [next[to], next[index]];
        setMembers(next);
    }
    return <div className="col-12">
        <input type="hidden" name="pool_members" value={members.join('\n')} />
        <label className="form-label" htmlFor="pool-picker">Available providers</label>
        <div className="d-flex gap-2 flex-wrap">
            <select id="pool-picker" className="form-select flex-fill w-auto mw-100" value={selected}
                disabled={!remaining.length} aria-invalid={!!error} onChange={event => select(event.target.value)}>
                <option value="">{remaining.length ? 'Choose a provider' : 'No more providers'}</option>
                {remaining.map(id => <option key={id}>{id}</option>)}
            </select>
            <button type="button" className="btn btn-outline-primary" disabled={!remaining.includes(selected)}
                onClick={() => { setMembers([...members, selected]); select(''); }}>Add member</button>
        </div>
        {error && <div className="invalid-feedback d-block" role="alert">{error}</div>}
        <div className="form-text">Only enabled providers without SSH can be added. {!available.length && <Link href="/providers?new=1">Add provider</Link>}</div>
        <h3 className="h6 mt-3">Members in order</h3>
        {!members.length && <p className="form-text mb-0">Add at least one provider to this pool.</p>}
        <ol className="list-group list-group-numbered">
            {members.map((id, index) => <li className="list-group-item d-flex gap-2 align-items-center" key={id}>
                <span className="flex-grow-1 text-break">{id}{!available.includes(id) && <small className="d-block text-muted">Unavailable</small>}</span>
                <div className="btn-group flex-shrink-0">
                    <button type="button" className="btn btn-outline-secondary" aria-label={'Move ' + id + ' up'}
                        disabled={!index} onClick={() => move(index, index - 1)}><i className="bi bi-arrow-up" /></button>
                    <button type="button" className="btn btn-outline-secondary" aria-label={'Move ' + id + ' down'}
                        disabled={index === members.length - 1} onClick={() => move(index, index + 1)}><i className="bi bi-arrow-down" /></button>
                    <button type="button" className="btn btn-outline-danger" aria-label={'Remove ' + id}
                        onClick={() => setMembers(members.filter(member => member !== id))}><i className="bi bi-trash" /></button>
                </div>
            </li>)}
        </ol>
    </div>;
}

export default function ProviderEditor({ driver, version, provider, title, change, list, connections, checked, onCheck, options, csrf = '' }: {
    csrf?: string;
    options?: string[];
    connections?: SSHOption[]; checked?: boolean; onCheck?: (checked: boolean) => void;
    driver: ProviderType; version: string; provider?: Provider; title: string; change?: () => void; list: string;
}) {
    const fields = useRef<HTMLFieldSetElement>(null);
    const agent = useAgentOptions(csrf, !!provider, onCheck);
    const [advancedDirty, setAdvancedDirty] = useState(false);
    const blocked = agent.busy || !!agent.snapshot?.conflicts.length;
    const [review, setReview] = useState<[string, string][]>([]);
    const pool = driver.driver_class === 'pool';
    const [loading, setLoading] = useState(false);
    const [keyRevision, resetCatalog] = useState(0);
    const checking = !provider && !checked && !pool;
    function summarize() {
        const form = fields.current?.form;
        if (!form) return;
        const data = new FormData(form);
        const rows: [string, string][] = [['Preset', title], ['Provider ID', String(data.get('id'))]];
        if (acp) rows.push(['Run on', connections?.find(c => c.id === ssh)?.name || 'Balda Core']);
        if (acp) {
            const command = form.querySelector('#provider-command')?.textContent;
            if (command) rows.push(['Command', command]);
            const explicit = agent.snapshot?.fields.filter(f => f.explicit) || [];
            if (!explicit.length) rows.push(['Agent settings', 'Agent defaults']);
            for (const f of explicit) rows.push([f.name, optionLabel(f)]);
        }
        if (hosted) rows.push(['Model', String(data.get('model') || 'Provider default')]);
        if (driver.show_registry_id) rows.push(['Registry ID', String(data.get('registry_id'))]);
        if (driver.show_api_key) rows.push(['API key', data.get('api_key') ? 'Provided' : 'Not provided']);
        setReview(rows);
    }
    const initialSSH = provider?.row.ssh_connection_id || '';
    const [registry, setRegistry] = useState(provider?.settings.registry_id || '');
    const [ssh, setSSH] = useState(initialSSH);
    const settings = provider?.settings;
    const advanced = useRef<HTMLDetailsElement>(null);
    const acp = driver.driver_class === 'acp';
    const hosted = driver.driver_class === 'hosted';
    const path = '/providers' + (provider ? '/' + encodeURIComponent(provider.row.id) : '');
    const query = list.slice('/providers'.length);
    function showErrors(errors: Record<string, string>) {
        onCheck?.(false);
        const section = advanced.current;
        if (section && (errors.timeout || errors.environment)) section.open = true;
        requestAnimationFrame(() => fields.current?.closest('form')?.querySelector<HTMLElement>('[aria-invalid=true], [role=alert]')?.focus());
    }
    return (
        <Form action={(checking ? '/providers/check/configuration' : path) + query} method="post"
            onBefore={() => { if (blocked) return false; if (checking) summarize(); }}
            onSuccess={() => { if (checking) onCheck?.(true); }} onError={showErrors}
            resetOnError={['api_key', 'environment']} resetOnSuccess={checking ? false : ['api_key', 'environment']}>
            {({ processing, errors }) => <FieldErrors value={errors}>
                <header className="card-header action-row justify-content-between">
                    <h2 className="card-title">{checked ? 'Check configuration' : title}</h2>
                    {change && !checked && <button type="button" className="btn btn-link p-0" onClick={change} disabled={processing || loading || agent.busy}>Change preset</button>}
                </header>
                <input type="hidden" name="type" value={driver.type} />
                <input type="hidden" name="expected_version" value={version} />
                {checked && <div className="card-body">
                    <p role="status" className="alert alert-success">{agent.snapshot ? 'Agent connected. Review your selections before saving.' : 'Configuration fields checked. Nothing has been saved yet.'}</p>
                    <dl className="row">
                        {review.map(([key, value]) => <div className="col-md-6 mb-2" key={key}>
                            <dt>{key}</dt><dd className="text-break">{value}</dd>
                        </div>)}
                    </dl>
                    {!agent.snapshot && <p className="form-text mb-0">This check does not connect to the provider or verify credentials.</p>}
                </div>}
                <fieldset ref={fields} hidden={checked} className="card-body" disabled={processing || loading || agent.busy}
                    onChange={e => {
                        const input = e.target;
                        if (!(input instanceof HTMLInputElement || input instanceof HTMLSelectElement || input instanceof HTMLTextAreaElement)) return;
                        if (input.name === 'registry_id') setRegistry(input.value);
                        if (acp && (['id', 'registry_id', 'ssh_connection_id'].includes(input.name) || input.closest('[data-launch]'))) agent.disconnect();
                        if (acp && advanced.current?.contains(input)) setAdvancedDirty(true);
                    }}>
                    {!provider && errors.provider && <p className="alert alert-danger" tabIndex={-1} role="alert">{errors.provider}</p>}
                    <div className="row g-3">
                        <Field name="id" title={pool ? 'Pool ID' : 'Provider ID'} value={provider?.row.id ?? (pool ? '' : driver.type.replace(/_acp$/, ''))} readOnly={!!provider} required
                            hint={provider ? undefined : 'Choose a unique ID. It cannot be changed later.'} />
                        {driver.supports_ssh && <div className="col-md-6">
                            <label className="form-label" htmlFor="provider-ssh">Run on</label>
                            <select className="form-select" id="provider-ssh" name="ssh_connection_id"
                                value={ssh} required={!!initialSSH} onChange={event => setSSH(event.target.value)}>
                                {!initialSSH && <option value="">Local · Balda Core</option>}
                                {connections?.map(c => <option key={c.id} value={c.id}>SSH · {c.name}</option>)}
                            </select>
                            <Link className="form-text" href={connections?.length ? '/ssh-connections' : '/ssh-connections?new=1'}>
                                {connections?.length ? 'Manage SSH connections' : 'Add an SSH connection'}
                            </Link>
                        </div>}
                        {ssh && <div className="col-12"><div className="alert alert-info mb-0">
                            Sign in to the agent as the SSH user on the remote host. Local workspaces and Balda MCP tools are unavailable over SSH.
                        </div></div>}

                        {driver.show_registry_id && (provider
                            ? <Field name="registry_id" title="Registry ID" required readOnly value={settings?.registry_id} />
                            : <RegistryField />)}
                        {acp && <AgentLaunch driver={driver} initialSSH={initialSSH} initialPath={settings?.binary_path || ''}
                            ssh={ssh} registry={registry} />}
                        {pool && <PoolMembers available={options || []} initial={settings?.pool_members} />}
                        {driver.show_api_key && <ProtectedFields onKeyChange={() => resetCatalog(n => n + 1)} driver={driver} provider={provider} />}
                        {acp && <AgentOptions agent={agent} />}
                        {hosted && <ModelPicker key={keyRevision} loading={loading} driver={driver} csrf={csrf} provider={provider} busy={setLoading} />}
                    </div>
                    {!ssh && !agent.snapshot && (provider || pool) && <details ref={advanced} className="mt-4">
                        <summary>Advanced settings</summary>
                        <div className="row g-3 mt-0">
                            {driver.show_reasoning && hosted && ( <div className="col-md-6">
                                <label htmlFor="provider-reasoning" className="form-label">Reasoning effort</label>
                                <select className="form-select" id="provider-reasoning" name="reasoning_effort"
                                    defaultValue={settings?.reasoning_effort || ''}>
                                    <option value="">Default</option><option value="none">None</option>
                                </select>
                            </div>)}
                            {driver.show_timeout && <Field name="timeout" title="Timeout" hint="Use a positive duration, such as 30s or 2m." value={settings?.timeout} />}
                            {acp && <>
                                {(['model', 'mode', 'model_config_id', 'reasoning_effort', 'reasoning_effort_config_id'] as const).map(name =>
                                    <input key={name} type="hidden" name={name} value={settings?.[name] ?? ''} />)}
                                <div className="col-md-6">
                                    <label className="form-label" htmlFor="provider-inherit-env">Inherit environment</label>
                                    <select className="form-select" name="inherit_env" id="provider-inherit-env" defaultValue={settings?.inherit_env || 'default'}>
                                        <option value="default">Default</option><option value="yes">Yes</option><option value="no">No</option>
                                    </select>
                                </div>
                                <Field name="extra_args" title="Extra arguments" hint="Enter one argument per line." value={settings?.extra_args} lines={3} />
                            </>}
                            {driver.show_bridge_version && <Field name="bridge_version" title="Bridge version" value={settings?.bridge_version} />}
                            <Field name="mcp_servers" title="MCP servers" hint="Enter one server ID per line." value={settings?.mcp_servers} lines={3} />
                            <Field name="system_instructions" title="System instructions" value={settings?.system_instructions} lines={4} />
                            {driver.show_environment && <ProtectedFields driver={driver} provider={provider} />}
                        </div>
                    </details>}
                </fieldset>
                <footer className="card-footer form-actions mt-0">
                    {acp && !checked && !agent.snapshot && !advancedDirty && <button className="btn btn-primary" type="button"
                        disabled={processing || agent.busy} onClick={e => agent.connect(e.currentTarget.form!)}>
                        {agent.busy ? 'Connecting…' : agent.message ? 'Reconnect' : 'Connect'}
                    </button>}
                    <button className={acp && !checked && !agent.snapshot && !advancedDirty ? 'btn btn-outline-secondary' : 'btn btn-primary'} type="submit" disabled={processing || loading || blocked}>
                        {checking && acp && !agent.snapshot ? 'Use defaults' : checking ? 'Check configuration' : pool ? 'Save pool' : 'Save provider'}
                    </button>
                    {checked && <button className="btn btn-outline-secondary" type="button" disabled={processing}
                        onClick={() => onCheck?.(false)}>Back</button>}
                    <Link href={list} className="btn btn-outline-secondary">Cancel</Link>
                </footer>
            </FieldErrors>}
        </Form>
    );
}
