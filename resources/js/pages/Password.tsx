import { Head, Link } from '@inertiajs/react';
import PasswordForm from '../PasswordForm';

export default function Password() {
    return (
        <main className="login-page">
            <Head title="Change password · Balda Backoffice" />
            <section className="card login-card">
                <header className="card-header"><h1 className="card-title">Change password</h1></header>
                <PasswordForm required />
                <div className="card-body">
                    <Link href="/v2/logout" method="post" as="button" className="btn btn-outline-secondary">Sign out</Link>
                </div>
            </section>
        </main>
    );
}
