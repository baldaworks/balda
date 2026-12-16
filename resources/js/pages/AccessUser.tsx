import { IntegrationID } from '../Destination';
import { Form, Link, usePage } from '@inertiajs/react';
import AccessEditor, { type AccessUser as User } from '../AccessEditor';
import BindingChannel, { type Channel } from '../BindingChannel';
import BrowserSessions, { type BrowserSession } from '../BrowserSessions';
import Layout from '../Layout';

type Props = { user: User; own: boolean; channels: Channel[]; sessions: BrowserSession[]; nextSession?: string; csrf: string };

export default function AccessUser({ user, own, channels, sessions, nextSession, csrf }: Props) {
    const base = '/v2/access/users/' + encodeURIComponent(user.id);
    const error = usePage().props.errors.access;
    return (
        <Layout title={user.display_name || user.username} action={<Link href="/v2/access" className="btn btn-outline-secondary">All users</Link>}>
            {error && <p className="alert alert-danger" role="alert">{error}</p>}
            <div className="detail-grid mb-4">
                <section className="card">
                    <header className="card-header"><h2 className="card-title">User profile</h2></header>
                    <AccessEditor key={user.version} user={user} />
                </section>
                <section className="card">
                    <header className="card-header"><h2 className="card-title">Reset temporary password</h2></header>
                    <Form action={base + '/credential'} method="post" resetOnError={['temporary_password']} resetOnSuccess={['temporary_password']}>
                        {({ processing }) => <>
                            <input type="hidden" name="expected_user_version" value={user.version} />
                            <input type="hidden" name="expected_credential_version" value={user.credential_version} />
                            <div className="card-body">
                                <label className="form-label" htmlFor="reset-password">Temporary password</label>
                                <input className="form-control mb-3" id="reset-password" type="password" name="temporary_password" autoComplete="new-password" required />
                                <div className="form-check">
                                    <input id="confirm-reset" className="form-check-input" name="confirm" type="checkbox" value="true" required />
                                    <label className="form-check-label" htmlFor="confirm-reset">
                                        {own ? 'Confirm resetting your password and signing out.' : 'Confirm resetting the password and revoking this user’s sessions.'}
                                    </label>
                                </div>
                            </div>
                            <footer className="card-footer action-row justify-content-end">
                                <button type="submit" className="btn btn-outline-danger" disabled={processing}>Reset password</button>
                            </footer>
                        </>}
                    </Form>
                </section>
            </div>
            <section className="card mb-4" aria-labelledby="bindings-heading">
                <header className="card-header"><h2 className="card-title" id="bindings-heading">Chat bindings</h2></header>
                <div className="card-body">
                    {!user.bindings.length && <p>Unbound</p>}
                    <div className="card-grid">
                        {user.bindings.map(binding => <div key={binding.id} className="session-card">
                            <p><code>{binding.channel}:{binding.principal}</code> {binding.display_name}</p><IntegrationID id={binding.integration_id} />
                            {binding.channel === 'telegram' && <p>
                                Telegram username {binding.provider_username ? '@' + binding.provider_username : '—'} · First name {binding.provider_first_name || '—'}
                            </p>}
                            <Form action={base + '/bindings/' + encodeURIComponent(binding.id) + '/remove'} method="post">
                                {({ processing }) => <>
                                    <input type="hidden" name="expected_version" value={user.version} />
                                    <div className="form-check">
                                        <input id={'impact-' + binding.id} className="form-check-input" name="confirm_bot_impact" type="checkbox" value="true" required />
                                        <label className="form-check-label" htmlFor={'impact-' + binding.id}>Confirm removing bot access for this binding.</label>
                                    </div>
                                    <button className="btn btn-outline-danger mt-2" type="submit" disabled={processing}>Remove binding</button>
                                </>}
                            </Form>
                        </div>)}
                    </div>
                    {channels.length > 0 && <div className="card-grid mt-3">{channels.map(channel => (
                        <BindingChannel key={user.id + ":" + channel.channel} channel={channel} base={base} version={user.version} csrf={csrf} />
                    ))}</div>}
                </div>
            </section>
            <BrowserSessions sessions={sessions} prefix={base + '/sessions'} next={nextSession} />
        </Layout>
    );
}
