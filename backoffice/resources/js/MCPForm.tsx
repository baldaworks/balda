import { Link, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';
import { AuthorizationFields, AuthorizationResult, useMCPAuthorization, type AuthorizationSettings } from './MCPAuthorization';

export const transportLabels = { stdio: 'Local process (stdio)', http: 'Streamable HTTP', sse: 'SSE' };
type Transport = keyof typeof transportLabels;
type ValueKind = 'literal' | 'protected' | 'environment';
type ValueOperation = 'keep' | 'set' | 'remove';
type Binding = { key: string; kind: ValueKind };
type ValueEdit = Binding & { operation: ValueOperation; value: string };
export type MCPRow = {
    id: string; public_id: string; source: string; transport: Transport; endpoint: string; targets: string;
    state: string; authorization: string; recovery: string; enabled: boolean; ready: boolean; read_only: boolean;
    deleted: boolean; version: string; revision: string; tool_count: number;
    last_diagnostic?: { succeeded: boolean; tool_count: number; checked_at: string };
};
export type MCPEditor = AuthorizationSettings & {
    row: MCPRow; command: string; directory: string; args: string; url: string; targets_all: boolean; providers: string[];
    env: Binding[]; headers: Binding[]; diagnostic_available: boolean;
};

function EditBindings({ kind, rows, onChange, available, savedRows }: {
    kind: 'env' | 'header'; rows: ValueEdit[]; onChange: (rows: ValueEdit[]) => void; available: boolean; savedRows: number;
}) {
    const title = kind === 'env' ? 'Environment values' : 'Headers';
    function update(index: number, patch: Partial<ValueEdit>) {
        onChange(rows.map((row, i) => i === index ? { ...row, ...patch } : row));
    }
    return (
        <fieldset className="mt-4">
            <legend className="h5">{title}</legend>
            <p className="form-text">
                {available ? 'Keep retains the current value. Replace writes a new value. Remove deletes it.'
                    : 'Remove these bindings to switch to this transport.'}
            </p>
            {rows.map((row, index) => {
                const id = `${kind}-${index}`;
                return <div className="row g-3 mb-3" key={id}>
                    <div className="col-sm-6 col-xl-3">
                        <label className="form-label" htmlFor={id + '-key'}>Key</label>
                        <input id={id + '-key'} className="form-control" value={row.key}
                            readOnly={index < savedRows || !available}
                            onChange={event => update(index, { key: event.target.value })} maxLength={256} />
                    </div>
                    <div className="col-sm-6 col-xl-2">
                        <label className="form-label" htmlFor={id + '-operation'}>Operation</label>
                        <select id={id + '-operation'} className="form-select" value={row.operation}
                            onChange={event => update(index, { operation: event.target.value as ValueOperation, value: '' })}>
                            <option value="keep" disabled={index >= savedRows}>Keep</option>
                            <option value="set" disabled={!available}>Replace</option>
                            <option value="remove" disabled={index >= savedRows}>Remove</option>
                        </select>
                    </div>
                    <div className="col-sm-6 col-xl-4">
                        <label className="form-label" htmlFor={id + '-kind'}>Value source</label>
                        <select id={id + '-kind'} className="form-select" value={row.kind} disabled={row.operation !== 'set' || !available}
                            onChange={event => update(index, { kind: event.target.value as ValueKind, value: '' })}>
                            <option value="literal">Literal</option><option value="protected">Protected</option>
                            <option value="environment">Deployment variable</option>
                        </select>
                    </div>
                    <div className="col-sm-6 col-xl-3">
                        <label className="form-label" htmlFor={id + '-value'}>Replacement value</label>
                        <input id={id + '-value'} className="form-control" type="password" autoComplete="new-password"
                            value={row.value} disabled={row.operation !== 'set' || !available}
                            onChange={event => update(index, { value: event.target.value })} />
                    </div>
                    {index >= savedRows && <div className="col-12">
                        <button type="button" className="btn btn-sm btn-outline-secondary"
                            onClick={() => onChange(rows.filter((_, i) => i !== index))}>Remove row</button>
                    </div>}
                </div>;
            })}
            {available && rows.length < 258 && <button type="button" className="btn btn-outline-secondary"
                onClick={() => onChange([...rows, { key: '', kind: 'protected', operation: 'set', value: '' }])}>
                {kind === 'env' ? 'Add environment value' : 'Add header'}
            </button>}
        </fieldset>
    );
}

function edit(bindings: Binding[] = []): ValueEdit[] {
    return bindings.map(binding => ({ ...binding, operation: 'keep', value: '' }));
}

function fieldsFor(connection?: MCPEditor) {
    return {
        public_id: connection?.row.public_id ?? '',
        expected_version: connection?.row.version ?? '0',
        transport: connection?.row.transport ?? 'stdio',
        command: connection?.command ?? '',
        directory: connection?.directory ?? '',
        args: connection?.args ?? '',
        url: connection?.url ?? '',
        targets_all: connection?.targets_all ?? true,
        providers: connection?.providers ?? [],
        env: edit(connection?.env),
        headers: edit(connection?.headers),
    };
}

export default function MCPForm({ connection, providerChoices, path, list, conflict, describedBy, authorizationEnabled, csrf }: {
    connection?: MCPEditor; providerChoices: string[]; path: string; list: string; conflict: boolean; describedBy?: string; authorizationEnabled: boolean; csrf: string;
}) {
    const form = useForm(fieldsFor(connection));
    const authorization = useMCPAuthorization(csrf);
    const local = form.data.transport === 'stdio';
    const providerIDs = Array.from(new Set([...providerChoices, ...form.data.providers]));

    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        const submitter = (event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null;
        const probe = submitter?.value === 'probe';
        const target = probe ? path + (path.includes('?') ? '&' : '?') + 'probe=1' : path;
        const transform = (fields: ReturnType<typeof fieldsFor>) => ({
            ...fields,
            command: local ? fields.command : '', directory: local ? fields.directory : '', args: local ? fields.args : '',
            url: local ? '' : fields.url, providers: fields.targets_all ? [] : fields.providers,
            env: fields.env.filter(row => row.key || row.value), headers: fields.headers.filter(row => row.key || row.value),
        });
        const clearValues = () => form.setData(fields => ({
            ...fields,
            env: fields.env.map(row => ({ ...row, value: '' })),
            headers: fields.headers.map(row => ({ ...row, value: '' })),
        }));
        if (submitter?.value === 'browser' || submitter?.value === 'device') {
            void authorization.start(event.currentTarget, submitter.value, { definition: transform(form.data) });
            clearValues();
            return;
        }
        form.transform(transform);
        form.post(target, {
            onSuccess: page => {
                if (!probe && page.props.connection) {
                    const saved = fieldsFor(page.props.connection as MCPEditor);
                    form.setDefaults(saved);
                    form.setData(saved);
                }
            },
            onFinish: clearValues,
        });
    }

    return (<>
        <form onSubmit={submit} autoComplete="off" aria-describedby={describedBy}>
            <fieldset disabled={form.processing || conflict || authorization.busy || !!authorization.device || !!authorization.savedConnection}>
                <div className="row g-3">
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="mcp-id">Server ID</label>
                        <input id="mcp-id" className="form-control" value={form.data.public_id} maxLength={128} required
                            pattern={'[A-Za-z0-9][A-Za-z0-9._\\-]*'} readOnly={!!connection}
                            onChange={event => form.setData('public_id', event.target.value)} />
                    </div>
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="mcp-transport">Transport</label>
                        <select id="mcp-transport" className="form-select" value={form.data.transport}
                            onChange={event => form.setData('transport', event.target.value as Transport)}>
                            {Object.entries(transportLabels).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
                        </select>
                    </div>
                </div>
                {local ? <div className="row g-3 mt-2">
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="mcp-command">Command</label>
                        <input id="mcp-command" className="form-control" value={form.data.command} required
                            onChange={event => form.setData('command', event.target.value)} />
                    </div>
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="mcp-directory">Working directory</label>
                        <input id="mcp-directory" className="form-control" value={form.data.directory}
                            onChange={event => form.setData('directory', event.target.value)} />
                    </div>
                    <div className="col-12">
                        <label className="form-label" htmlFor="mcp-args">Arguments, one per line</label>
                        <textarea id="mcp-args" className="form-control" rows={3} value={form.data.args}
                            onChange={event => form.setData('args', event.target.value)} />
                    </div>
                </div> : <div className="mt-3">
                    <label className="form-label" htmlFor="mcp-url">Server URL</label>
                    <input id="mcp-url" className="form-control" type="url" value={form.data.url} required
                        onChange={event => form.setData('url', event.target.value)} aria-describedby="mcp-url-hint" />
                    <p className="form-text" id="mcp-url-hint">Put credentials in a protected header or deployment variable.</p>
                </div>}
                <fieldset className="mt-4">
                    <legend className="h5">Provider targets</legend>
                    <div className="form-check"><label className="form-check-label">
                        <input type="checkbox" className="form-check-input" checked={form.data.targets_all}
                            onChange={event => form.setData('targets_all', event.target.checked)} />
                        All providers
                    </label></div>
                    {!form.data.targets_all && providerIDs.map(id => <div className="form-check" key={id}>
                        <label className="form-check-label text-break">
                            <input type="checkbox" className="form-check-input" checked={form.data.providers.includes(id)}
                                onChange={event => form.setData('providers', event.target.checked
                                    ? [...form.data.providers, id] : form.data.providers.filter(provider => provider !== id))} />
                            {id}
                        </label>
                    </div>)}
                </fieldset>
                {(local || form.data.env.some(row => row.key)) && <EditBindings kind="env" available={local}
                    rows={form.data.env} savedRows={connection?.env.length ?? 0} onChange={rows => form.setData('env', rows)} />}
                {(!local || form.data.headers.some(row => row.key)) && <EditBindings kind="header" available={!local}
                    rows={form.data.headers} savedRows={connection?.headers.length ?? 0} onChange={rows => form.setData('headers', rows)} />}
                <div className="form-actions">
                    <button type="submit" className="btn btn-primary">{connection ? 'Save definition' : 'Create server'}</button>
                    <button type="submit" className="btn btn-outline-secondary" value="probe">Probe candidate</button>
                    <Link href={list} className="btn btn-outline-secondary">Cancel</Link>
                </div>
                {!connection && !local && authorizationEnabled && <fieldset className="mt-4">
                    <legend className="h5">Worker authorization</legend>
                    <AuthorizationFields />
                    <div className="form-actions">
                        <button className="btn btn-primary" type="submit" value="browser">Create and authorize in browser</button>
                        <button className="btn btn-outline-secondary" type="submit" value="device">Create with device code</button>
                    </div>
                </fieldset>}
            </fieldset>
        </form>
        <AuthorizationResult result={authorization} />
    </>);
}
