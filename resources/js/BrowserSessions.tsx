import { Form, Link, usePage } from '@inertiajs/react';
import { Fragment, useState } from 'react';

export type BrowserSession = {
        id: string; current: boolean; assurance: string; created_at: string; last_seen_at: string; expires_at: string;
        device: string; peer: string;
};

export default function BrowserSessions({ sessions, next, prefix }: {
    sessions: BrowserSession[]; next?: string; prefix: string;
}) {
    const [confirm, setConfirm] = useState<string>();
    const sessionError = usePage().props.errors.sessions;
    return (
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
                                <Form action={prefix + '/' + encodeURIComponent(session.id) + '/revoke'} method="post"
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
    );
}
