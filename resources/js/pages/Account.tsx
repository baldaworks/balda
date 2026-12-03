import BrowserSessions, { type BrowserSession } from '../BrowserSessions';
import Layout from '../Layout';
import PasskeySettings, { type PasskeyOptions, type PasskeyStatus } from '../PasskeySettings';
import PasswordForm from '../PasswordForm';

type Binding = {
    channel: string; principal: string; display_name: string; provider_username: string; provider_first_name: string;
};

type Props = {
    profile: { username: string; display_name: string; role: string; bindings: Binding[] };
    sessions: BrowserSession[];
    next?: string;
    passkey?: PasskeyStatus;
    passkeyOptions?: PasskeyOptions;
};

export default function Account({ profile, sessions, next, passkey, passkeyOptions }: Props) {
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
            <BrowserSessions sessions={sessions} next={next} prefix="/v2/account/sessions" />
        </Layout>
    );
}
