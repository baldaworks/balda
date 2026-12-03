import { Form, Link, router } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

type Flow = 'browser' | 'device';
type Device = {
    device: { verification_uri: string; verification_uri_complete: string; user_code: string };
    statusPath: string;
    cancelPath: string;
    connectionPath: string;
    expiresAt: string;
};
type Attempt = { id: string; device: boolean; expires_at: string };
export type AuthorizationSettings = {
    authorization_enabled: boolean; authorization_available: boolean; can_disconnect: boolean; can_retry: boolean;
    client_id: string; scopes: string; attempt?: Attempt;
};

export function AuthorizationFields({ clientID = '', scopes = '' }: { clientID?: string; scopes?: string }) {
    return <details className="mt-3 mb-3">
        <summary>OAuth client settings</summary>
        <div className="row g-3 mt-1">
            <div className="col-md-6">
                <label className="form-label" htmlFor="mcp-client-id">Client ID</label>
                <input className="form-control" id="mcp-client-id" name="client_id" defaultValue={clientID} maxLength={1024}
                    aria-describedby="mcp-client-id-hint" />
                <p className="form-text" id="mcp-client-id-hint">Device authorization requires a pre-registered client.</p>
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
    </details>;
}

export function useMCPAuthorization(csrf: string) {
    const [device, setDevice] = useState<Device>();
    const [error, setError] = useState('');
    const [savedConnection, setSavedConnection] = useState('');
    const [busy, setBusy] = useState(false);

    async function start(form: HTMLFormElement, flow: Flow, request: { connection_id?: string; definition?: object }) {
        if (busy || device || savedConnection) return;
        const fields = new FormData(form);
        const scopes = String(fields.get('scopes') ?? '').replaceAll('\r\n', '\n');
        const body = {
            ...request, flow, scopes: scopes === '' ? [] : scopes.split('\n'),
            client_id: fields.get('client_id') ?? '',
            client_auth_method: fields.get('client_auth_method') ?? 'none',
            client_secret: fields.get('client_secret') ?? '',
        };
        const secret = form.elements.namedItem('client_secret');
        if (secret instanceof HTMLInputElement) secret.value = '';
        setError('');
        setBusy(true);
        try {
            const response = await fetch('/v2/mcp/oauth/attempts', {
                method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf },
                body: JSON.stringify(body),
            });
            if (response.redirected) {
                router.visit('/v2/login');
                return;
            }
            const result = await response.json();
            if (response.status === 202) setSavedConnection(result.connection);
            if (!response.ok || response.status === 202) {
                setError(result.message || 'The authorization could not start.');
                return;
            }
            if (result.redirect) {
                const link = document.createElement('a');
                link.href = result.redirect;
                link.rel = 'noreferrer';
                link.click();
                return;
            }
            if (result.device) setDevice(result);
        } catch {
            setError('The response was unavailable. Check the current connection before retrying.');
        } finally {
            setBusy(false);
        }
    }

    return { device, error, savedConnection, busy, start };
}

export function AuthorizationResult({ result }: { result: ReturnType<typeof useMCPAuthorization> }) {
    const { device, error, savedConnection } = result;
    return <>
        {error && <div role="alert" className="alert alert-danger mt-3">
            <p className="mb-0">{error}</p>
            {savedConnection && <Link href={savedConnection}>Open saved connection</Link>}
        </div>}
        {device && <div className="alert alert-info mt-3" role="status">
            <p>Enter this code at the external service before <time dateTime={device.expiresAt}>{new Date(device.expiresAt).toLocaleString()}</time>.</p>
            <label className="form-label">Device code
                <input className="form-control" value={device.device.user_code} readOnly onFocus={event => event.currentTarget.select()} />
            </label>
            <div className="action-row">
                <a className="btn btn-primary" href={device.device.verification_uri_complete || device.device.verification_uri}
                    target="_blank" rel="noreferrer">Open external service</a>
                <Link className="btn btn-outline-primary" href={device.statusPath}>View authorization status</Link>
                <Link className="btn btn-outline-secondary" href={device.connectionPath}>Open connection</Link>
            </div>
            <Form className="mt-2" method="post" action={device.cancelPath}>
                {({ processing }) => <button className="btn btn-outline-secondary" type="submit" disabled={processing}>Cancel authorization</button>}
            </Form>
        </div>}
    </>;
}

export default function MCPAuthorization({ settings, id, revision, csrf, conflict }: {
    settings: AuthorizationSettings; id: string; revision: string; csrf: string; conflict: boolean;
}) {
    const authorization = useMCPAuthorization(csrf);
    const path = '/v2/mcp/connections/' + encodeURIComponent(id) + '/oauth';
    const attempt = settings.attempt;
    const attemptID = attempt && encodeURIComponent(attempt.id);
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        const submitter = (event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null;
        void authorization.start(event.currentTarget, submitter?.value === 'device' ? 'device' : 'browser', { connection_id: id });
    }
    return <section className="card mb-4">
        <header className="card-header"><h2 className="card-title">Worker authorization</h2></header>
        <div className="card-body">
            {attempt ? <div className="alert alert-info">
                <p>An authorization attempt is pending until <time dateTime={attempt.expires_at}>{new Date(attempt.expires_at).toLocaleString()}</time>.</p>
                {attempt.device && <Link href={'/v2/mcp/oauth/device/' + attemptID}>View authorization status</Link>}
                <Form action={'/v2/mcp/oauth/attempts/' + attemptID + '/cancel'} method="post" className="mt-2">
                    {({ processing }) => <button className="btn btn-outline-secondary" type="submit" disabled={processing}>Cancel authorization</button>}
                </Form>
            </div> : <form onSubmit={submit} autoComplete="off">
                <fieldset disabled={authorization.busy || conflict || !!authorization.device}>
                    <AuthorizationFields clientID={settings.client_id} scopes={settings.scopes} />
                    <div className="action-row">
                        <button className="btn btn-primary" type="submit" value="browser">Authorize in browser</button>
                        <button className="btn btn-outline-secondary" type="submit" value="device">Authorize with device code</button>
                    </div>
                </fieldset>
            </form>}
            <AuthorizationResult result={authorization} />
            {settings.can_retry && <Form action={path + '/retry'} method="post" className="mt-3">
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
