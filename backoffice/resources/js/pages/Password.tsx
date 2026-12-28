import { Head, Link } from '@inertiajs/react';
import PasswordForm from '../PasswordForm';

export default function Password() {
    return (
        <main className="login-page" id="main-content">
            <Head title="Change password · Balda Backoffice" />
            <section className="login-box" aria-labelledby="password-heading">
                <div className="card">
                    <header className="card-header"><h1 className="h3" id="password-heading">Change password</h1></header>
                    <PasswordForm required />
                    <div className="card-body pt-0">
                        <Link href="/logout" method="post" as="button" className="btn btn-link">Sign out</Link>
                    </div>
                </div>
            </section>
        </main>
    );
}
