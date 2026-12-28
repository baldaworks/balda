import { Form, Head } from '@inertiajs/react';

export default function Setup({ message }: { message: string }) {
    return <main className="login-page" id="main-content">
        <Head title="Set up Balda · Balda Backoffice" />
        <section className="login-box" aria-labelledby="setup-heading"><div className="card">
            <header className="card-header">
                <h1 className="h3" id="setup-heading">Set up Balda</h1>
            </header>
            <div className="card-body">
                <p>Create a password for your administrator account, <strong>superuser</strong>.</p>
                {message && <p role="alert" className="alert alert-danger">{message}</p>}
                <Form action="/setup" method="post" resetOnSuccess resetOnError>
                    {({ processing }) => <>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="code">Setup code</label>
                            <input className="form-control" type="password" name="code" id="code"
                                autoComplete="one-time-code" aria-describedby="code-help" required />
                            <div className="form-text" id="code-help">Run this in your Compose directory.
                                The code expires in 10 minutes.
                                <code className="d-block text-break mt-2">docker compose exec core /usr/local/bin/balda setup-code</code>
                            </div>
                        </div>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="password">New password</label>
                            <input className="form-control" type="password" id="password" name="password"
                                autoComplete="new-password" aria-describedby="password-help" required />
                            <div className="form-text" id="password-help">Use 12–72 bytes. Some characters take more than one byte.</div>
                        </div>
                        <div className="mb-4">
                            <label className="form-label" htmlFor="password_confirmation">Confirm password</label>
                            <input className="form-control" type="password" name="password_confirmation"
                                id="password_confirmation" autoComplete="new-password" required />
                        </div>
                        <button className="btn btn-primary w-100" type="submit" disabled={processing}>
                            {processing ? 'Setting up…' : 'Create account and sign in'}
                        </button>
                    </>}
                </Form>
            </div>
        </div></section>
    </main>;
}
