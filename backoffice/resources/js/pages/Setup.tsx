import { Form, Head } from '@inertiajs/react';
import { useEffect, useRef, useState } from 'react';
import { attachTooltip } from '../IntegrationControls';
import { forgetSetupLink, initialCode, readSetupLink } from '../setupLink';

const command = 'docker compose exec core /usr/local/bin/balda setup-code';

function generatePassword() {
    try {
        const bytes = crypto.getRandomValues(new Uint8Array(24));
        return btoa(String.fromCharCode(...bytes)).replaceAll('+', '-').replaceAll('/', '_');
    } catch {
        return '';
    }
}

function Action({ label, icon, click }: { label: string; icon: string; click: () => void }) {
    return <button type="button" className="btn connection-button" ref={attachTooltip}
        data-bs-custom-class="pe-none" data-bs-placement="top" onClick={click}>
        <i className={'bi bi-' + icon} aria-hidden="true" /><span className="visually-hidden">{label}</span>
    </button>;
}

export default function Setup({ field, message }: { field: string; message: string }) {
    const [token, setToken] = useState(initialCode);
    const [password, setPassword] = useState(generatePassword);
    const [generated, setGenerated] = useState(Boolean(password));
    const [visible, setVisible] = useState(false);
    const [notice, setNotice] = useState('');
    const [error, setError] = useState('');
    const codeInput = useRef<HTMLInputElement>(null);
    const passwordInput = useRef<HTMLInputElement>(null);
    const busy = useRef(false);
    const [finished, setFinished] = useState(false);

    // The code input may mount while Inertia still has the fieldset disabled.
    useEffect(() => {
        if (!finished) return;
        if (field === 'code' && codeInput.current) {
            codeInput.current.value = '';
            codeInput.current.focus();
        } else if (field === 'password') {
            passwordInput.current?.focus();
        }
    }, [finished, field]);

    useEffect(() => {
        forgetSetupLink();
        function followLink() {
            setToken(readSetupLink());
        }
        function restore(event: PageTransitionEvent) {
            if (event.persisted) location.reload();
        }
        function discard() {
            setToken('');
            setPassword('');
            if (codeInput.current) codeInput.current.value = '';
            if (passwordInput.current) passwordInput.current.value = '';
        }
        window.addEventListener('hashchange', followLink);
        window.addEventListener('pagehide', discard);
        window.addEventListener('pageshow', restore);
        return () => {
            window.removeEventListener('hashchange', followLink);
            window.removeEventListener('pagehide', discard);
            window.removeEventListener('pageshow', restore);
        };
    }, []);

    function regenerate() {
        const next = generatePassword();
        if (!next) {
            setNotice('Could not generate a password. Enter your own.');
            return;
        }
        setPassword(next);
        setGenerated(true);
        setVisible(false);
        setError('');
        setNotice('New password generated.');
    }

    async function copy(kind: 'command' | 'password') {
        const value = kind === 'command' ? command : passwordInput.current?.value;
        if (!value) return;
        try {
            await navigator.clipboard.writeText(value);
            setNotice(kind === 'command' ? 'Command copied.' : 'Password copied.');
        } catch {
            setNotice('Clipboard unavailable. Select and copy the ' + kind + ' manually.');
        }
    }

    function validate() {
        if (busy.current) return false;
        const size = new TextEncoder().encode(passwordInput.current?.value).length;
        if (size < 12 || size > 72) {
            setError('Use 12–72 bytes. Some characters take more than one byte.');
            passwordInput.current?.focus();
            return false;
        }
        setNotice('');
        setVisible(false);
        busy.current = true;
        setFinished(false);
    }

    return <main className="login-page setup-page align-items-center" id="main-content">
        <Head title="Welcome to Balda · Balda Backoffice" />
        <section className="login-box" aria-labelledby="setup-heading">
            <div className="card card-body mb-0">
                <header>
                    <h1 className="h2" id="setup-heading">Welcome to Balda</h1>
                    <p className="mt-1 mb-0">Create your administrator account.</p>
                </header>
                {message && field !== 'password' && <p role="alert" id="setup-error" className="alert alert-danger">{message}</p>}
                <Form action="/setup" method="post" options={{ replace: true }}
                    transform={data => ({ code: token || data.code, password: data.password })}
                    onBefore={validate}
                    onSuccess={page => {
                        if (page.component !== 'Setup') return;
                        if (page.props.field === 'code') {
                            setToken('');
                        } else if (page.props.field === 'password') {
                            setError(String(page.props.message));
                        }
                    }}
                    onFinish={() => {
                        busy.current = false;
                        setFinished(true);
                    }}>
                    {({ processing }) => <fieldset disabled={processing}>
                        {!token && <div className="mb-3">
                            <div className="form-text mb-3" id="code-help">
                                Run this in your Compose directory, then paste the code below. It expires in 10 minutes.
                                <div className="d-flex align-items-center gap-2 mt-2">
                                    <code className="rounded-3">{command}</code>
                                    <Action label="Copy command" icon="copy" click={() => copy('command')} />
                                </div>
                            </div>
                            <label className="form-label" htmlFor="code">Setup code</label>
                            <input ref={codeInput} className="form-control" type="password" name="code" id="code"
                                autoComplete="one-time-code" aria-invalid={field === 'code'}
                                aria-describedby={field === 'code' ? 'setup-error code-help' : 'code-help'} required />
                        </div>}
                        <div className="mb-3">
                            <label className="form-label" htmlFor="username">Username</label>
                            <input className="form-control" id="username" name="username" autoComplete="username" value="superuser" readOnly />
                        </div>
                        <label className="form-label" htmlFor="password">Password</label>
                        <div className="d-flex gap-2">
                            <input ref={passwordInput} className="form-control" type={visible ? 'text' : 'password'}
                                id="password" name="password" autoComplete="new-password" required
                                aria-describedby="password-help" aria-invalid={Boolean(error)}
                                value={password} onChange={event => {
                                    setPassword(event.target.value);
                                    setGenerated(false);
                                    setError('');
                                    setNotice('');
                                }} />
                            <Action label={visible ? 'Hide password' : 'Show password'} icon={visible ? 'eye-slash' : 'eye'}
                                click={() => setVisible(!visible)} />
                            <Action label="Copy password" icon="copy" click={() => copy('password')} />
                            <Action label="Generate new password" icon="arrow-clockwise" click={regenerate} />
                        </div>
                        <div id="password-help" className="form-text">
                            {error ? <span role="alert" className="text-danger">{error}</span> :
                                generated ? 'We generated a password for you. You can use your own.' : 'Use 12–72 bytes. Some characters take more than one byte.'}
                        </div>
                        <div role="status" className="form-text">{notice}</div>
                        <button className="btn btn-primary w-100 mt-3" type="submit" disabled={processing}>
                            {processing ? 'Setting up…' : 'Get started'}
                        </button>
                    </fieldset>}
                </Form>
            </div>
        </section>
    </main>;
}
