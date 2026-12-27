import { Form, Head, router, useHttp, usePage } from '@inertiajs/react';
import { useEffect, useRef, useState } from 'react';

type Options = { publicKey: PublicKeyCredentialRequestOptionsJSON };
type Props = { message?: string; options?: Options };

export default function Login({ message, options }: Props) {
    const [feedback, setFeedback] = useState('');
    const [busy, setBusy] = useState(false);
    const [prompt, setPrompt] = useState(false);
    const controller = useRef<AbortController | null>(null);
    const challenge = useHttp<Record<string, never>, Options>({});
    const title = options ? 'Verify your passkey' : 'Sign in';
    const { errors } = usePage().props;
    const error = feedback || errors.passkey || message;
    useEffect(() => () => controller.current?.abort(), []);

    async function verify() {
        if (busy) return;
        setFeedback('');
        if (!window.isSecureContext || !window.PublicKeyCredential?.parseRequestOptionsFromJSON || !navigator.credentials?.get) {
            setFeedback('Open Backoffice in a supported browser over HTTPS to use your passkey.');
            return;
        }
        setBusy(true);
        let status = 0;
        let started = false;
        try {
            const request = options ?? await challenge.post('/login/passkey/start', {
                onHttpException: response => { status = response.status; },
            });
            started = true;
            const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(request.publicKey);
            controller.current = new AbortController();
            setPrompt(true);
            const credential = await navigator.credentials.get({ publicKey, signal: controller.current.signal });
            if (!(credential instanceof PublicKeyCredential) || controller.current.signal.aborted) throw new Error();
            router.post(options ? '/login/verify' : '/login/passkey/finish', { assertion: JSON.stringify(credential.toJSON()) }, {
                onFinish: () => setBusy(false),
            });
        } catch {
            if (started && !options) await challenge.post('/login/passkey/cancel').catch(() => undefined);
            if (options) setFeedback('Verification did not finish. Select Continue to try again.');
            else if (status === 429) setFeedback('Too many sign-in attempts. Try again in a minute.');
            else if (status === 419) setFeedback('Your session expired. Reload this page to try again.');
            else if (!started) setFeedback('Passkey sign-in is temporarily unavailable. Try again later.');
            else setFeedback('Passkey sign-in did not finish. Try again or sign in with your password.');
            setBusy(false);
        } finally {
            controller.current = null;
            setPrompt(false);
        }
    }

    return <main className="login-page" id="main-content">
        <Head title={title + ' · Balda Backoffice'} />
        <section className="login-box" aria-labelledby="login-heading"><div className="card">
            <header className="card-header"><h1 className="h3" id="login-heading">{title}</h1></header>
            <div className="card-body">
                {!busy && error && <p role="alert" className="alert alert-danger">{error}</p>}
                {options ? <>
                    <p>Use your passkey and confirm your identity on the authenticator.</p>
                    <button type="button" className="btn btn-primary w-100" disabled={busy} onClick={verify}>Continue with passkey</button>
                </> : <Form action="/login" method="post" resetOnError={['password']} onStart={() => setFeedback('')}>
                    {({ processing }) => <>
                        <div className="mb-3"><label className="form-label" htmlFor="username">Username</label>
                            <input className="form-control" id="username" name="username" autoComplete="username" required /></div>
                        <div className="mb-3"><label className="form-label" htmlFor="password">Password</label>
                            <input className="form-control" type="password" id="password" name="password" autoComplete="current-password" required /></div>
                        <button className="btn btn-primary w-100" disabled={processing || busy} type="submit">Sign in</button>
                        <button className="btn btn-outline-primary w-100 mt-3" disabled={processing || (busy && !prompt)} type="button"
                            onClick={prompt ? () => controller.current?.abort() : verify}>
                            <i className="bi bi-key me-2" aria-hidden="true" />{prompt ? 'Cancel passkey sign-in' : 'Sign in with passkey'}
                        </button>
                    </>}
                </Form>}
                {!options && <p className="small mb-0 mt-3">Lost your password? Ask an administrator to reset it.</p>}
            </div>
        </div></section>
    </main>;
}
