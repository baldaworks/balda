import { useEffect, useId, useRef, useState } from 'react';

type Choice = { group_id: string; group: string; name: string; value: string; description: string };
type Option = {
    id: string; name: string; category: string; description: string; explicit: boolean;
    kind: string; choices: Choice[]; selection?: string; boolean?: boolean;
};
type Snapshot = {
    handle: string; revision: number; expires_at: number; fields: Option[]; conflicts: string[]; legacy_mode: string;
};
type Change = { id: string; selection?: string; boolean?: boolean; reset?: boolean };
const endpoint = '/providers/probes';

export function useAgentOptions(csrf: string, edit: boolean, back?: (checked: boolean) => void) {
    const [snapshot, setSnapshot] = useState<Snapshot>();
    const [busy, setBusy] = useState(false);
    const [message, setMessage] = useState('');
    const current = useRef<Snapshot | undefined>(undefined);
    const seq = useRef(0);
    const headers = { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf };
    function close(id?: string) {
        if (id) void fetch(endpoint + '/' + encodeURIComponent(id), { method: 'DELETE', headers, keepalive: true, redirect: 'error' }).catch(() => {});
    }
    function disconnect(reason = '') {
        ++seq.current;
        close(current.current?.handle);
        current.current = undefined;
        setSnapshot(undefined);
        setBusy(false);
        setMessage(reason);
        back?.(false);
    }
    useEffect(() => {
        const leave = () => disconnect('Reconnect to read the current settings.');
        window.addEventListener('pagehide', leave);
        return () => {
            window.removeEventListener('pagehide', leave);
            ++seq.current;
            close(current.current?.handle);
        };
    }, []);
    async function request(method: 'POST' | 'PATCH' | 'GET', data?: object) {
        const before = current.current;
        const generation = ++seq.current;
        if (method !== 'GET') { setBusy(true); setMessage(''); }
        try {
            const url = endpoint + (before ? '/' + encodeURIComponent(before.handle) : '');
            const response = await fetch(url, { method, headers, redirect: 'error', cache: 'no-store', body: JSON.stringify(data) });
            if (!response.ok) throw response.status;
            const next: Snapshot = await response.json();
            if (seq.current !== generation) {
                if (method === 'POST') close(next.handle);
                return;
            }
            if (before && (next.handle !== before.handle || next.revision <= before.revision)) return;
            current.current = next;
            setSnapshot(next);
            if (method === 'GET') { back?.(false); setMessage('The agent updated its settings. Review the new values.'); }
        } catch (status) {
            if (seq.current !== generation) return;
            if (before && (status === 409 || status === 422)) {
                setMessage('The agent did not confirm this change. Review the current options.');
                back?.(false);
                return;
            }
            disconnect(status === 410 || status === 404 ? 'Connection expired. Reconnect to continue.' :
                status === 429 ? 'Too many connections. Close another setup and try again.' :
                status === 409 ? 'Provider or connection changed. Check the ID and reload.' :
                'Could not connect. Check the agent installation and sign-in, then try again.');
        } finally {
            if (seq.current === generation && method !== 'GET') setBusy(false);
        }
    }
    useEffect(() => {
        if (!snapshot || busy) return;
        let polling = false;
        const timer = window.setInterval(async () => {
            if (polling || document.hidden || current.current !== snapshot) return;
            polling = true;
            try { await request('GET'); } finally { polling = false; }
        }, 4000);
        return () => window.clearInterval(timer);
    }, [snapshot, busy]);
    function connect(form: HTMLFormElement) {
        if (!form.reportValidity()) return;
        const data = new FormData(form);
        void request('POST', { id: data.get('id'), type: data.get('type'), edit,
            expected_version: data.get('expected_version'), registry_id: data.get('registry_id') || '',
            binary_path: data.get('binary_path') || '', ssh_connection_id: data.get('ssh_connection_id') || '' });
    }
    function change(value: Change) {
        if (snapshot && !busy) void request('PATCH', { ...value, revision: snapshot.revision });
    }
    return { snapshot, busy, message, connect, disconnect, change };
}

export function optionLabel(f: Option) {
    if (f.kind === 'boolean') return f.boolean ? 'On' : 'Off';
    return f.choices.find(c => c.value === f.selection)?.name || f.selection || 'Unavailable';
}

function AgentField({ field: f, change }: {field: Option; change: (v: Change) => void}) {
    const id = useId();
    const groups = new Map<string, Choice[]>();
    for (const choice of f.choices) {
        const key = choice.group_id;
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key)!.push(choice);
    }
    const item = (c: Choice) => <option key={c.value} value={c.value} title={c.description}>{c.name || c.value}</option>;
    const supported = f.kind === 'select' || f.kind === 'boolean';
    return <div className="col-md-6 text-break">
        <label className="form-label" htmlFor={id}>{f.name}</label>
        {supported ? <select className="form-select" id={id} aria-describedby={id + '-hint'}
            value={f.explicit ? (f.kind === 'boolean' ? String(f.boolean) : f.selection) : ''}
            onChange={e => {
                const value = e.target.value;
                change(value === '' ? { id: f.id, reset: true } : f.kind === 'boolean'
                    ? { id: f.id, boolean: value === 'true' } : { id: f.id, selection: value });
            }}>
            <option value="">{f.explicit ? 'Use agent default' : 'Agent default · ' + optionLabel(f)}</option>
            {f.kind === 'boolean' ? <><option value="true">On</option><option value="false">Off</option></> :
                Array.from(groups, ([key, choices]) => key ? <optgroup key={key} label={choices[0].group || key}>{choices.map(item)}</optgroup> : choices.map(item))}
        </select> : <input className="form-control" id={id} disabled value="Unsupported option" />}
        <div className="form-text" id={id + '-hint'}>{f.description}</div>
    </div>;
}

export function AgentOptions({ agent }: {agent: ReturnType<typeof useAgentOptions>}) {
    const { snapshot: s, busy, message, change } = agent;
    const primary = (f: Option) => ['model', 'thought_level'].includes(f.category);
    const field = (f: Option) => <AgentField key={f.id} field={f} change={change} />;
    const extra = s?.fields.filter(f => !primary(f)) || [];
    return <div className="col-12" aria-busy={busy}>
        {busy && <div role="status"><span className="spinner-border spinner-border-sm me-2" />{s ? 'Updating settings…' : 'Connecting…'}</div>}
        {message && <div role="alert" className="alert alert-warning mb-2">{message}</div>}
        {!s && !busy && <p className="form-text mb-0">Connect to read the agent’s settings without sending a message.</p>}
        {s && <>
            <input type="hidden" name="probe_handle" value={s.handle} />
            <input type="hidden" name="probe_revision" value={s.revision} />
            <div className="action-row justify-content-between mb-3">
                <span className="badge text-bg-success">Connected</span>
                <button type="button" className="btn btn-link p-0" onClick={() => agent.disconnect()}>Disconnect</button>
            </div>
            {s.conflicts.length > 0 && <div role="alert" className="alert alert-warning">
                Some selections are no longer available. Choose again or reset them.
                {s.conflicts.map(id => <button key={id} type="button" className="btn btn-link text-break" onClick={() => change({ id, reset: true })}>
                    Reset {s.fields.find(f => f.id === id)?.name || id}
                </button>)}
            </div>}
            {!s.fields.length && <p className="mb-0">This agent has no configurable options. Its defaults will be used.{s.legacy_mode && ' Current mode: ' + s.legacy_mode}</p>}
            <div className="row g-3">{s.fields.filter(primary).map(field)}</div>
            {extra.length > 0 && <details className="mt-3">
                <summary>More agent settings ({extra.length})</summary>
                <div className="row g-3 mt-0">{extra.map(field)}</div>
            </details>}
        </>}
    </div>;
}
