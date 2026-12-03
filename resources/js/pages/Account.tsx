import { Form, Link, usePage } from '@inertiajs/react';
import { Fragment, useState } from 'react';
import Layout from '../Layout';
import PasskeySettings, { type PasskeyOptions, type PasskeyStatus } from '../PasskeySettings';
import PasswordForm from '../PasswordForm';

type Binding = {
    channel: string; principal: string; display_name: string; provider_username: string; provider_first_name: string;
};

type Props = {
    profile: { username: string; display_name: string; role: string; bindings: Binding[] };
    sessions: {
        id: string; current: boolean; assurance: string; created_at: string; last_seen_at: string; expires_at: string;
        device: string; peer: string;
    }[];
    next?: string;
    passkey?: PasskeyStatus;
    passkeyOptions?: PasskeyOptions;
};

export default function Account({ profile, sessions, next, passkey, passkeyOptions }: Props) {
    const [confirm, setConfirm] = useState<string>();
    const sessionError = usePage().props.errors.sessions;
    return (
        <Layout title="Account" description="Your profile, browser credential and active sessions.">
            <div className="detail-grid mb-4">
                <section className="card">
                    <header className="card-header"><h2 className="card-title">Profile</h2></header>
                    <div className="card-body">
                        <dl className="fact-list">
                            <dt>Display name</dt><dd>{profile.display_name}</dd>
                            <dt>Username</dt><dd>{profile.username}</dd>
                            <dt>Role</dt><dd>{profile.role}</dd>
                            <dt>Chat bindings</dt>
                            <dd>{profile.bindings.length === 0 ? 'Unbound' : profile.bindings.map(binding => (
                                <div key={binding.channel + ':' + binding.principal}>
                                    <code>{binding.channel}:{binding.principal}</code>{binding.display_name && ' · ' + binding.display_name}
                                    {binding.channel === 'telegram' && <div>
                                        Telegram username {binding.provider_username ? '@' + binding.provider_username : '—'} · First name {binding.provider_first_name || '—'}
                                    </div>}
                                </div>
                            ))}</dd>
                        </dl>
                    </div>
                </section>
                <section className="card">
                    <header className="card-header"><h2 className="card-title">Change password</h2></header>
                    <PasswordForm />
                </section>
            </div>
            {passkey && <PasskeySettings status={passkey} options={passkeyOptions} />}
            <section className="card" aria-labelledby="sessions-heading">
                <header className="card-header"><h2 className="card-title" id="sessions-heading">Browser sessions</h2></header>
                {sessionError && <div className="card-body"><p className="alert alert-danger mb-0" role="alert">{sessionError}</p></div>}
                <div className="table-responsive" role="region" aria-labelledby="sessions-heading" tabIndex={0}>
                    <table className="table table-hover access-table mb-0">
                        <thead><tr>
                            <th scope="col">Session</th><th scope="col">Created</th><th scope="col">Last seen</th>
                            <th scope="col">Expires</th><th scope="col">Actions</th>
                        </tr></thead>
                        <tbody>
                            {sessions.map(session => <Fragment key={session.id}>
                                <tr>
                                    <td>{session.current ? 'Current browser' : session.device || 'Browser session'}
                                        {session.peer && <div className="small text-body-secondary">{session.peer}</div>}
                                        {session.assurance === 'restricted' && <div className="small">Password change required</div>}
                                    </td>
                                    <td className="text-nowrap">{session.created_at}</td>
                                    <td className="text-nowrap">{session.last_seen_at}</td>
                                    <td className="text-nowrap">{session.expires_at}</td>
                                    <td><button type="button" className="btn btn-outline-danger btn-sm"
                                        aria-expanded={confirm === session.id} onClick={() => setConfirm(session.id)}>Revoke session</button></td>
                                </tr>
                                {confirm === session.id && <tr><td colSpan={5}>
                                    <Form action={'/v2/account/sessions/' + encodeURIComponent(session.id) + '/revoke'} method="post"
                                        onSuccess={() => setConfirm(undefined)}>
                                        {({ processing }) => <>
                                            <input type="hidden" name="confirm_current" value={String(session.current)} />
                                            <p>{session.current ? 'Sign out of this browser?' : 'Sign out of this session?'}</p>
                                            <div className="action-row">
                                                <button type="button" className="btn btn-outline-secondary" onClick={() => setConfirm(undefined)} disabled={processing}>Cancel</button>
                                                <button type="submit" className="btn btn-danger" disabled={processing}>Confirm revocation</button>
                                            </div>
                                        </>}
                                    </Form>
                                </td></tr>}
                            </Fragment>)}
                            {sessions.length === 0 && <tr><td colSpan={5} className="empty-table-message">No active sessions.</td></tr>}
                        </tbody>
                    </table>
                </div>
                {next && <div className="card-body"><Link className="btn btn-outline-secondary" href={next}>More sessions</Link></div>}
            </section>
        </Layout>
    );
}
