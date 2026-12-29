import { Form, Link, router } from '@inertiajs/react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

type Flow = 'browser' | 'device';
type Pending = {
    redirect?: string;
    device?: { verification_uri: string; verification_uri_complete: string; user_code: string };
    devicePath?: string;
    pollPath: string;
    cancelPath: string;
    expiresAt: string;
};
const outcomes = {
    authorized: 'Authorization saved. Check the connection for tool availability.',
    denied: 'Authorization was denied. Start a new attempt to try again.',
    expired: 'This authorization expired. Start a new attempt to try again.',
    ended: 'This attempt ended. Check the connection before trying again.',
    forbidden: 'Your permissions or session changed. Sign in again to start a new attempt.',
    conflict: 'The connection changed. Reopen it before trying again.',
    invalid: 'The authorization response was invalid. Start a new attempt.',
    failed: 'Authorization failed. Check the connection before trying again.',
};
type Outcome = keyof typeof outcomes;
type Attempt = { id: string; device: boolean; expires_at: string };
export type AuthorizationSettings = {
    authorization_enabled: boolean; authorization_available: boolean; can_disconnect: boolean; can_retry: boolean;
    client_id: string; scopes: string; attempt?: Attempt;
};

export function AuthorizationFields({ clientID = '', scopes = '', creating = false }: {
    clientID?: string; scopes?: string; creating?: boolean;
}) {
    const [client, setClient] = useState(clientID);
    return <>
        <details className="mt-3 mb-3">
            <summary>OAuth client settings</summary>
            <div className="row g-3 mt-1">
                <div className="col-md-6">
                    <label className="form-label" htmlFor="mcp-client-id">Client ID</label>
                    <input className="form-control" id="mcp-client-id" name="client_id" value={client} onChange={event => setClient(event.target.value)} maxLength={1024}
                        aria-describedby="mcp-client-id-hint" />
                </div>
                <div className="col-md-6">
                    <label className="form-label" htmlFor="mcp-client-method">Client authentication</label>
                    <select className="form-select" id="mcp-client-method" name="client_auth_method" defaultValue="none">
                        <option value="none">Public client</option>
                        <option value="client_secret_basic">Client secret via HTTP Basic</option>
                        <option value="client_secret_post">Client secret in token request</option>
                    </select>
                </div>
                <div className="col-md-6">
                    <label className="form-label" htmlFor="mcp-client-secret">Client secret</label>
                    <input className="form-control" id="mcp-client-secret" name="client_secret" type="password" autoComplete="new-password" maxLength={16384} />
                </div>
                <div className="col-md-6">
                    <label className="form-label" htmlFor="mcp-scopes">OAuth scopes, one per line</label>
                    <textarea className="form-control" id="mcp-scopes" name="scopes" rows={2} defaultValue={scopes} />
                </div>
            </div>
        </details>
        <div className="form-actions">
            <button className="btn btn-primary" type="submit" value="browser">
                {creating ? 'Create and authorize in browser' : 'Authorize in browser'}
            </button>
            <button className="btn btn-outline-secondary" type="submit" value="device" disabled={!client.trim()} aria-describedby="mcp-client-id-hint">
                {creating ? 'Create with device code' : 'Authorize with device code'}
            </button>
        </div>
        <p className="form-text mb-0" id="mcp-client-id-hint">
            Device codes require server support and a registered client ID in OAuth client settings.
        </p>
    </>;
}

export function useMCPAuthorization(csrf: string, attempt?: Attempt) {
    const [pending, setPending] = useState<Pending | undefined>(() => {
        if (!attempt) return;
        const id = encodeURIComponent(attempt.id);
        return {
            expiresAt: attempt.expires_at,
            cancelPath: '/mcp/oauth/attempts/' + id + '/cancel',
            pollPath: '/mcp/oauth/attempts/' + id + '/status',
            devicePath: attempt.device ? '/mcp/oauth/device/' + id : undefined,
        };
    });
    const [outcome, setOutcome] = useState<Outcome>();
    const [error, setError] = useState('');
    const [savedConnection, setSavedConnection] = useState('');
    const [busy, setBusy] = useState(false);
    const submitting = useRef(false);

    useEffect(() => {
        if (!pending) return;
        const { pollPath } = pending;
        const controller = new AbortController();
        const { signal } = controller;
        let timer: number;
        function finish(status: Outcome) {
            if (signal.aborted) return;
            setPending(undefined);
            setOutcome(status);
            setError('');
            if (!savedConnection) router.reload({ only: ['connection', 'csrf'] });
        }
        async function poll() {
            try {
                const response = await fetch(pollPath, {
                    signal: AbortSignal.any([signal, AbortSignal.timeout(15000)]),
                    headers: { Accept: 'application/json' }, cache: 'no-store',
                });
                if (signal.aborted) return;
                if (response.redirected || response.status === 401) {
                    router.visit('/login');
                    return;
                }
                if (response.status === 403) return finish('forbidden');
                if (response.status === 404) return finish('ended');
                if (!response.ok) throw new Error();
                const { status } = await response.json();
                if (signal.aborted) return;
                if (status !== 'pending') return finish(Object.hasOwn(outcomes, status) ? status : 'failed');
                setError('');
            } catch {
                if (signal.aborted) return;
                setError('Could not check authorization. Retrying automatically.');
            }
            // A provider may finish processing a code just after its displayed expiry.
            timer = window.setTimeout(poll, 3000);
        }
        timer = window.setTimeout(poll, 2000);
        return () => {
            controller.abort();
            window.clearTimeout(timer);
        };
    }, [pending, savedConnection]);

    async function start(form: HTMLFormElement, flow: Flow, request: { connection_id?: string; definition?: object }) {
        if (submitting.current || pending || savedConnection) return;
        const fields = new FormData(form);
        const scopes = String(fields.get('scopes') ?? '').replaceAll('\r\n', '\n');
        const body = {
            ...request, flow, scopes: scopes === '' ? [] : scopes.split('\n'),
            client_id: String(fields.get('client_id') ?? '').trim(),
            client_auth_method: fields.get('client_auth_method') ?? 'none',
            client_secret: fields.get('client_secret') ?? '',
        };
        const secret = form.elements.namedItem('client_secret');
        if (secret instanceof HTMLInputElement) secret.value = '';
        setOutcome(undefined);
        if (flow === 'device' && !body.client_id) {
            setError('Enter a registered client ID in OAuth client settings to use a device code.');
            return;
        }
        submitting.current = true;
        setError('');
        setBusy(true);
        try {
            const response = await fetch('/mcp/oauth/attempts', {
                method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf },
                body: JSON.stringify(body),
            });
            if (response.redirected || response.status === 401) {
                router.visit('/login');
                return;
            }
            const result = await response.json();
            if (response.status === 202) setSavedConnection(result.connection);
            if (!response.ok || response.status === 202) {
                setError(result.message || 'The authorization could not start.');
                return;
            }
            if (request.definition) setSavedConnection(result.connectionPath);
            const pollPath = result.device ? result.pollPath : result.statusPath;
            if (!pollPath || !result.cancelPath || !result.expiresAt || !(result.redirect || result.device)) {
                setError('The response was incomplete. Open the connection to check this attempt.');
                return;
            }
            setPending({
                pollPath, cancelPath: result.cancelPath, expiresAt: result.expiresAt, redirect: result.redirect,
                device: result.device, devicePath: result.device && result.statusPath,
            });
        } catch {
            setError('The response was unavailable. Check the current connection before retrying.');
        } finally {
            submitting.current = false;
            setBusy(false);
        }
    }

    return { pending, outcome, error, savedConnection, busy, start };
}

function AuthorizationLink({ url }: { url: string }) {
    const [copy, setCopy] = useState<'copied' | 'manual'>();
    async function copyLink() {
        try {
            await navigator.clipboard.writeText(url);
            setCopy('copied');
        } catch {
            setCopy('manual');
        }
    }

    return <>
        <p>Open this one-time link in the browser you want to use, or share it with the person authorizing access for this installation.</p>
        <div className="form-actions mt-2">
            <a className="btn btn-primary" href={url} target="_blank" rel="noreferrer">Open authorization</a>
            <button type="button" className="btn btn-outline-primary" onClick={copyLink}>Copy authorization link</button>
        </div>
        {copy === 'copied' && <p className="mt-2 mb-0" role="status">Authorization link copied.</p>}
        {copy === 'manual' && <label className="form-label mt-2 d-block">Clipboard unavailable. Copy this link manually.
            <input className="form-control" readOnly autoComplete="off" value={url} onFocus={event => event.currentTarget.select()} />
        </label>}
    </>;
}

export function AuthorizationResult({ result }: { result: ReturnType<typeof useMCPAuthorization> }) {
    const { pending, outcome, error, savedConnection } = result;
    const device = pending?.device;
    const instructions = useRef<HTMLDivElement>(null);
    useEffect(() => {
        if (pending?.redirect || pending?.device) instructions.current?.scrollIntoView({ block: 'nearest' });
    }, [pending]);
    return <>
        {result.busy && <p role="status" className="mt-3">Starting authorization…</p>}
        {error && <p role="alert" className="alert alert-danger mt-3">{error}</p>}
        {outcome && <p role="status" className={'alert mt-3 ' + (outcome === 'authorized' ? 'alert-success' : 'alert-warning')}>
            {outcomes[outcome]}
        </p>}
        {pending && <div className="alert alert-info mt-3" ref={instructions}>
            <p role="status">Waiting for authorization until <time dateTime={pending.expiresAt}>{new Date(pending.expiresAt).toLocaleString()}</time>.</p>
            {pending.redirect && <AuthorizationLink url={pending.redirect} />}
            {device && <>
                <label className="form-label d-block">Device code
                    <input className="form-control" value={device.user_code} readOnly autoComplete="off" onFocus={event => event.currentTarget.select()} />
                </label>
                <p>Enter this code at <span className="text-break">{device.verification_uri}</span>.</p>
                <a className="btn btn-primary" href={device.verification_uri_complete || device.verification_uri}
                    target="_blank" rel="noreferrer">Open external service</a>
            </>}
            {!pending.redirect && !device && <p>If you lost the instructions, cancel this attempt and start again.</p>}
            <Form className="action-row mt-3" method="post" action={pending.cancelPath} options={{ preserveState: false }}>
                {({ processing }) => <>
                    {pending.devicePath && <Link href={pending.devicePath}>View authorization status</Link>}
                    <button className="btn btn-outline-secondary" type="submit" disabled={processing}>Cancel authorization</button>
                </>}
            </Form>
        </div>}
        {savedConnection && <Link href={savedConnection}>Open saved connection</Link>}
    </>;
}

export default function MCPAuthorization({ settings, id, revision, csrf, conflict }: {
    settings: AuthorizationSettings; id: string; revision: string; csrf: string; conflict: boolean;
}) {
    const authorization = useMCPAuthorization(csrf, settings.attempt);
    const path = '/mcp/connections/' + encodeURIComponent(id) + '/oauth';
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        const submitter = (event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null;
        void authorization.start(event.currentTarget, submitter?.value === 'device' ? 'device' : 'browser', { connection_id: id });
    }
    return <section className="card mb-4">
        <header className="card-header"><h2 className="card-title">Worker authorization</h2></header>
        <div className="card-body">
            {!authorization.pending && <form onSubmit={submit} autoComplete="off">
                <fieldset disabled={authorization.busy || conflict}>
                    <AuthorizationFields key={settings.client_id} clientID={settings.client_id} scopes={settings.scopes} />
                </fieldset>
            </form>}
            <AuthorizationResult result={authorization} />
            {!authorization.pending && settings.can_retry && <Form action={path + '/retry'} method="post" className="mt-3">
                {({ processing }) => <>
                    <input type="hidden" name="expected_revision" value={revision} />
                    <button className="btn btn-outline-primary" type="submit" disabled={processing || conflict}>Retry tool attachment</button>
                </>}
            </Form>}
            {settings.can_disconnect && <Form action={path + '/disconnect'} method="post" className="mt-3">
                {({ processing }) => <>
                    <div className="form-check mb-2"><label className="form-check-label">
                        <input className="form-check-input" type="checkbox" name="confirm" value="true" required />
                        Confirm revocation for all sessions using this connection
                    </label></div>
                    <button className="btn btn-outline-danger" type="submit" disabled={processing || conflict}>Revoke authorization</button>
                </>}
            </Form>}
        </div>
    </section>;
}
