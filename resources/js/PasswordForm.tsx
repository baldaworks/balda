import { Form, usePage } from '@inertiajs/react';

export default function PasswordForm({ required = false }: { required?: boolean }) {
    const error = usePage().props.errors.password;
    return (
        <Form action="/v2/account/password" method="post" resetOnError={['current_password', 'new_password']}
            resetOnSuccess={['current_password', 'new_password']}
            aria-describedby={error ? 'password-error' : undefined}>
            {({ processing }) => <>
                <div className="card-body">
                    {required && <p>Your temporary password must be replaced before you continue.</p>}
                    {error && <p id="password-error" className="alert alert-danger" role="alert">{error}</p>}
                    <label className="form-label" htmlFor="current-password">Current password</label>
                    <input className="form-control mb-3" id="current-password" name="current_password"
                        type="password" autoComplete="current-password" maxLength={1024} required />
                    <label className="form-label" htmlFor="new-password">New password</label>
                    <input className="form-control" id="new-password" name="new_password" type="password"
                        autoComplete="new-password" maxLength={1024} required />
                </div>
                <footer className="card-footer action-row justify-content-end">
                    <button className="btn btn-primary" type="submit" disabled={processing}>Change password</button>
                </footer>
            </>}
        </Form>
    );
}
