import { Form, Head } from '@inertiajs/react';

export default function Setup({ message }: { message: string }) {
    return <main className="login-page setup-page align-items-center" id="main-content">
        <Head title="Set up Balda · Balda Backoffice" />
        <section className="login-box" aria-labelledby="setup-heading">
            <div className="card card-body mb-0">
                <header>
                    <h1 className="h2" id="setup-heading">Set up Balda</h1>
                    <p className="mt-1 mb-0">Create a password for your administrator account, <strong>superuser</strong>.</p>
                </header>
                {message && <p role="alert" className="alert alert-danger">{message}</p>}
                <Form action="/setup" method="post" resetOnSuccess resetOnError>
                    {({ processing }) => <>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="code">Setup code</label>
                            <input className="form-control" type="password" name="code" id="code"
                                autoComplete="one-time-code" aria-describedby="code-help" required />
                            <div className="form-text" id="code-help">Run this in your Compose directory.
                                The code expires in 10 minutes.
                                <code className="d-block mt-2 rounded-3">docker compose exec core /usr/local/bin/balda <span className="text-nowrap">setup-code</span></code>
                            </div>
                        </div>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="password">New password</label>
                            <input className="form-control" type="password" id="password" name="password"
                                autoComplete="new-password" aria-describedby="password-help" required />
                            <div className="form-text" id="password-help">Use 12–72 bytes. Some characters take more than one byte.</div>
                        </div>
                        <div className="mb-3">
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
        </section>
    </main>;
}
