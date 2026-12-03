import { Form, Head, Link } from '@inertiajs/react';

export default function SessionRefresh({ action, message }: { action: string; message?: string }) {
    return <main className="login-page" id="main-content">
        <Head title="Restore session · Balda Backoffice" />
        <section className="login-box" aria-labelledby="refresh-heading"><div className="card">
            <header className="card-header"><h1 className="h3" id="refresh-heading">Restore session</h1></header>
            <div className="card-body">
                {message && <p className="alert alert-danger" role="alert">{message}</p>}
                <Form action={action} method="post" className="action-row">
                    {({ processing }) => <>
                        <button className="btn btn-primary" type="submit" disabled={processing}>Restore session</button>
                        <Link href="/v2/login" className="btn btn-outline-secondary">Sign in</Link>
                    </>}
                </Form>
            </div>
        </div></section>
    </main>;
}
