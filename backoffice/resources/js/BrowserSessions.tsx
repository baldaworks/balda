import { Link, usePage } from '@inertiajs/react';
import ConfirmAction from './ConfirmAction';

export type BrowserSession = {
    id: string; current: boolean; assurance: string; created_at: string; last_seen_at: string; expires_at: string;
        device: string; peer: string;
};

export default function BrowserSessions({ sessions, next, prefix }: {
    sessions: BrowserSession[]; next?: string; prefix: string;
}) {
    const sessionError = usePage().props.errors.sessions;
    return (
        <section className="card" aria-labelledby="sessions-heading">
            <header className="card-header"><h2 className="card-title" id="sessions-heading">Browser sessions</h2></header>
            {sessionError && <div className="card-body"><p className="alert alert-danger mb-0" role="alert">{sessionError}</p></div>}
            <div className="table-responsive" role="region" aria-labelledby="sessions-heading" tabIndex={0}>
                <table className="table table-hover record-table mb-0">
                    <thead><tr>
                        <th scope="col">Session</th><th scope="col">Created</th><th scope="col">Last seen</th>
                        <th scope="col">Expires</th><th scope="col">Actions</th>
                    </tr></thead>
                    <tbody>
                        {sessions.map(session => <tr key={session.id}>
                            <td>{session.current ? 'Current browser' : session.device || 'Browser session'}
                                {session.peer && <div className="small text-body-secondary">{session.peer}</div>}
                                {session.assurance === 'restricted' && <div className="small">Password change required</div>}
                            </td>
                            <td><span className="d-md-none record-label">Created</span><span>{session.created_at}</span></td>
                            <td><span className="d-md-none record-label">Last seen</span><span>{session.last_seen_at}</span></td>
                            <td><span className="d-md-none record-label">Expires</span><span>{session.expires_at}</span></td>
                            <td>
                                <ConfirmAction label="Revoke session" confirmLabel="Confirm revocation" danger
                                    action={prefix + '/' + encodeURIComponent(session.id) + '/revoke'}
                                    data={{ confirm_current: String(session.current) }}>
                                    {session.current ? 'Sign out of this browser?' : 'Sign out of this session?'}
                                </ConfirmAction>
                            </td>
                        </tr>)}
                        {sessions.length === 0 && <tr><td colSpan={5} className="empty-table-message">No active sessions.</td></tr>}
                    </tbody>
                </table>
            </div>
            {next && <div className="card-body"><Link className="btn btn-outline-secondary" href={next}>More sessions</Link></div>}
        </section>
    );
}
