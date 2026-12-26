import { Form, Head, router } from '@inertiajs/react';
import { useState } from 'react';

type Props = { message?: string; options?: { publicKey: PublicKeyCredentialRequestOptionsJSON } };

export default function Login({ message, options }: Props) {
    const [feedback, setFeedback] = useState('');
    const [busy, setBusy] = useState(false);
    const title = options ? 'Verify your passkey' : 'Sign in';
    async function verify() {
        if (!options) return;
        if (!window.isSecureContext || !window.PublicKeyCredential?.parseRequestOptionsFromJSON) {
            setFeedback('Open Backoffice in a supported browser over HTTPS to use your passkey.');
            return;
        }
        setBusy(true);
        try {
            const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey);
            const credential = await navigator.credentials.get({ publicKey });
            if (!(credential instanceof PublicKeyCredential)) throw new Error();
            router.post('/login/verify', { assertion: JSON.stringify(credential.toJSON()) }, {
                onFinish: () => setBusy(false),
            });
        } catch {
            setFeedback('Verification did not finish. Select Continue to try again.');
            setBusy(false);
        }
    }

    return <main className="login-page" id="main-content">
        <Head title={title + ' · Balda Backoffice'} />
        <section className="login-box" aria-labelledby="login-heading"><div className="card">
            <header className="card-header"><h1 className="h3" id="login-heading">{title}</h1></header>
            <div className="card-body">
                {(feedback || message) && <p role="alert" className="alert alert-danger">{feedback || message}</p>}
                {options ? <>
                    <p>Use your passkey and confirm your identity on the authenticator.</p>
                    <button type="button" className="btn btn-primary w-100" disabled={busy} onClick={verify}>Continue with passkey</button>
                </> : <Form action="/login" method="post" resetOnError={['password']}>
                    {({ processing }) => <>
                        <div className="mb-3"><label className="form-label" htmlFor="username">Username</label>
                            <input className="form-control" id="username" name="username" autoComplete="username" required /></div>
                        <div className="mb-3"><label className="form-label" htmlFor="password">Password</label>
                            <input className="form-control" type="password" id="password" name="password" autoComplete="current-password" required /></div>
                        <button className="btn btn-primary w-100" disabled={processing} type="submit">Sign in</button>
                    </>}
                </Form>}
                {!options && <p className="small mb-0 mt-3">Lost your password? Ask an administrator to reset it.</p>}
            </div>
        </div></section>
    </main>;
}
