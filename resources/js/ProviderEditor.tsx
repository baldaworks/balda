import { Form, Link, usePage } from '@inertiajs/react';
import { useState } from 'react';

export type ProviderType = {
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
    capabilities?: { status: string; models: string[]; fast_forward: boolean };
    row: ProviderRow; driver: ProviderType; settings: Settings; has_api_key: boolean; environment_names: string[];
};

function Field({ name, title, value, lines, required }: {
    name: string; title: string; value?: string; lines?: number; required?: boolean;
}) {
    const field = 'provider-' + name;
    return (
        <div className={lines ? 'col-12' : 'col-md-6'}>
            <label htmlFor={field} className="form-label">{title}</label>
            {lines
                ? <textarea id={field} name={name} className="form-control" rows={lines} defaultValue={value} required={required} />
                : <input id={field} name={name} className="form-control" defaultValue={value} required={required} />}
        </div>
    );
}

function ProtectedFields({ driver, provider }: { driver: ProviderType; provider?: Provider }) {
    const [apiKey, setAPIKey] = useState(driver.require_api_key ? 'replace' : 'keep');
    const [environment, setEnvironment] = useState('keep');
    return (
        <>
            {driver.show_api_key && <div className="col-12">
                <label className="form-label" htmlFor="provider-api-key-action">API key</label>
                {provider?.has_api_key && <p className="form-text">An API key is configured.</p>}
                <select className="form-select" id="provider-api-key-action" name="api_key_action" value={apiKey}
                    onChange={e => setAPIKey(e.target.value)}>
                    {!driver.require_api_key && <option value="keep">Keep current value</option>}
                    <option value="replace">Set new API key</option>
                    {driver.type !== 'openai' && <option value="clear">Clear API key</option>}
                </select>
                {apiKey === 'replace' && <div className="mt-2">
                    <label className="form-label" htmlFor="provider-api-key">New API key</label>
                    <input type="password" className="form-control" id="provider-api-key" name="api_key" autoComplete="off"
                        required={driver.require_api_key} />
                </div>}
            </div>}
            {driver.show_environment && <div className="col-12">
                <label className="form-label" htmlFor="provider-environment-action">Environment variables</label>
                {provider?.environment_names.length ? <p className="form-text">
                    Configured names <code>{provider.environment_names.join(', ')}</code>
                </p> : null}
                <select className="form-select" id="provider-environment-action" name="environment_action" value={environment}
                    onChange={e => setEnvironment(e.target.value)}>
                    <option value="keep">Keep current values</option>
                    <option value="replace">Replace environment</option>
                    <option value="clear">Clear environment</option>
                </select>
                {environment === 'replace' && <div className="mt-2">
                    <label className="form-label" htmlFor="provider-environment">New environment</label>
                    <textarea name="environment" id="provider-environment" className="form-control" rows={4} autoComplete="off"
                        aria-describedby="provider-environment-hint" />
                    <div className="form-text" id="provider-environment-hint">Enter one NAME=value pair per line.</div>
                </div>}
            </div>}
        </>
    );
}

export default function ProviderEditor({ driver, version, provider }: { driver: ProviderType; version: string; provider?: Provider }) {
    const settings = provider?.settings;
    const error = usePage().props.errors.provider;
    const acp = driver.driver_class === 'acp';
    const hosted = driver.driver_class === 'hosted';
    return (
        <Form action={'/providers' + (provider ? '/' + encodeURIComponent(provider.row.id) : '')}
            method="post" resetOnError={['api_key', 'environment']} resetOnSuccess={['api_key', 'environment']}>
            {({ processing }) => <>
                <input type="hidden" name="type" value={driver.type} />
                <input type="hidden" name="expected_version" value={version} />
                <div className="card-body">
                    <div className="row g-3">
                        {!provider && error && <div className="col-12"><p className="alert alert-danger mb-0" role="alert">{error}</p></div>}
                        <div className="col-md-6">
                            <label className="form-label" htmlFor="provider-id">Provider ID</label>
                            <input id="provider-id" name="id" className="form-control" readOnly={!!provider}
                                defaultValue={provider?.row.id} required />
                        </div>
                        {(acp || hosted) && <Field name="model" title="Model" value={settings?.model} required={hosted} />}
                        {driver.show_reasoning && <Field name="reasoning_effort" title="Reasoning effort" value={settings?.reasoning_effort} />}
                        {driver.show_timeout && <Field name="timeout" title="Timeout" value={settings?.timeout} />}
                        {acp && <>
                            <Field name="mode" title="Mode" value={settings?.mode} />
                            <Field name="model_config_id" title="Model config ID" value={settings?.model_config_id} />
                            <Field name="reasoning_effort_config_id" title="Reasoning effort config ID" value={settings?.reasoning_effort_config_id} />
                            <div className="col-md-6">
                                <label className="form-label" htmlFor="provider-inherit-env">Inherit environment</label>
                                <select className="form-select" name="inherit_env" id="provider-inherit-env" defaultValue={settings?.inherit_env || 'default'}>
                                    <option value="default">Default</option><option value="yes">Yes</option><option value="no">No</option>
                                </select>
                            </div>
                            <Field name="extra_args" title="Extra arguments" value={settings?.extra_args} lines={3} />
                        </>}
                        {driver.show_bridge_version && <Field name="bridge_version" title="Bridge version" value={settings?.bridge_version} />}
                        {driver.show_registry_id && <Field name="registry_id" title="Registry ID" value={settings?.registry_id} />}
                        {driver.driver_class === 'pool' && <Field name="pool_members" title="Pool members" value={settings?.pool_members} lines={3} required />}
                        <Field name="mcp_servers" title="MCP servers" value={settings?.mcp_servers} lines={3} />
                        <Field name="system_instructions" title="System instructions" value={settings?.system_instructions} lines={4} />
                        <ProtectedFields driver={driver} provider={provider} />
                    </div>
                    <div className="form-actions">
                        <button className="btn btn-primary" type="submit" disabled={processing}>Save provider</button>
                        <Link href="/providers" className="btn btn-outline-secondary">Cancel</Link>
                    </div>
                </div>
            </>}
        </Form>
    );
}
