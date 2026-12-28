import { Form, Link, router, usePage } from '@inertiajs/react';
import { useState } from 'react';

export type PasskeyStatus = {
    enabled: boolean;
    available: boolean;
    created_at: string;
    last_used_at: string;
};

export type PasskeyOptions = { publicKey: PublicKeyCredentialCreationOptionsJSON };
type Mode = 'enable' | 'replace' | 'disable';

function AuthorizePasskey({ mode, cancel }: { mode: Mode; cancel: () => void }) {
    const disable = mode === 'disable';
    const label = disable ? 'Disable passkey' : mode === 'replace' ? 'Replace passkey' : 'Register passkey';

    return (
        <Form action={disable ? '/account/passkey/disable' : '/account/passkey/start'}
            method="post" resetOnError={['password']} resetOnSuccess={['password']} onSuccess={cancel}>
            {({ processing }) => <>
                <input type="hidden" name="mode" value={mode} />
                <div className="mb-3">
                    <label className="form-label" htmlFor="passkey-password">Current password</label>
                    <input id="passkey-password" className="form-control" name="password" type="password"
                        autoComplete="current-password" required />
                </div>
                {mode !== 'enable' && <div className="form-check mb-3">
                    <input className="form-check-input" id="passkey-confirmation" name="confirm" type="checkbox" value="true" required />
                    <label className="form-check-label" htmlFor="passkey-confirmation">
                        Confirm {disable ? 'disabling' : 'replacing'} this passkey. Other sessions will be signed out.
                    </label>
                </div>}
                <div className="action-row">
                    <button className="btn btn-outline-secondary" type="button" disabled={processing} onClick={cancel}>Cancel</button>
                    <button className="btn btn-primary" type="submit" disabled={processing}>{label}</button>
                </div>
            </>}
        </Form>
    );
}

export default function PasskeySettings({ status, options }: { status: PasskeyStatus; options?: PasskeyOptions }) {
    const [mode, setMode] = useState<Mode>();
    const [busy, setBusy] = useState(false);
    const [feedback, setFeedback] = useState('');
    const error = usePage().props.errors.passkey;
    const canRegister = typeof PublicKeyCredential !== 'undefined' &&
        typeof PublicKeyCredential.parseCreationOptionsFromJSON === 'function';

    async function register() {
        if (busy || !canRegister || !options) return;
        setFeedback('');
        setBusy(true);
        try {
            const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(options.publicKey);
            const key = await navigator.credentials.create({ publicKey });
            if (!(key instanceof PublicKeyCredential)) {
                throw new Error('The authenticator did not complete registration.');
            }
            router.post('/account/passkey/finish', { attestation: JSON.stringify(key.toJSON()) }, {
                onSuccess: () => setMode(undefined),
                onFinish: () => setBusy(false),
            });
        } catch {
            setFeedback('Passkey registration did not complete. Retry or cancel registration.');
            setBusy(false);
        }
    }

    return (
        <section className="card mb-4" aria-labelledby="passkey-heading">
            <header className="card-header"><h2 className="card-title" id="passkey-heading">Two-factor authentication</h2></header>
            <div className="card-body">
                <p>Passkey <strong>{status.enabled ? 'enabled' : 'disabled'}</strong></p>
                {status.available && <p>{status.enabled
                    ? 'If your key only works after entering a password, replace it to sign in with your passkey alone.'
                    : 'Register a passkey to sign in without a username or password. Password sign-in will also require this key.'}</p>}
                {status.created_at && <p>Registered {status.created_at}{status.last_used_at && '. Last used ' + status.last_used_at}.</p>}
                {(error || feedback) && <p className="alert alert-danger" role="alert">{error || feedback}</p>}
                {options ? <div className="action-row">
                    {!canRegister && <p>Use a browser that supports passkey registration.</p>}
                    <Link className="btn btn-outline-secondary" href="/account/passkey/cancel" method="post" as="button" disabled={busy}>Cancel registration</Link>
                    <button className="btn btn-primary" type="button" disabled={busy || !canRegister} onClick={register}>
                        {busy ? 'Waiting for authenticator…' : 'Continue registration'}
                    </button>
                </div> : !status.available ? <p role="status">Passkeys require a supported browser and the configured secure Backoffice domain.</p>
                    : mode ? <AuthorizePasskey mode={mode} cancel={() => setMode(undefined)} />
                    : <div className="action-row">
                        {status.enabled ? <>
                            <button className="btn btn-outline-primary" type="button" onClick={() => setMode('replace')}>Replace passkey</button>
                            <button className="btn btn-outline-danger" type="button" onClick={() => setMode('disable')}>Disable passkey</button>
                        </> : <button className="btn btn-outline-primary" type="button" disabled={!canRegister} onClick={() => setMode('enable')}>Enable passkey</button>}
                    </div>}
            </div>
        </section>
    );
}
