import { IntegrationID } from './Destination';
import { Form, router } from '@inertiajs/react';
import { useState } from 'react';

export type Channel = {
    channel: string;
    channel_type?: string;
    integration_name?: string;
    integration_id?: string;
    bot_name: string;
    bot_username: string;
    endpoint: string;
    ready: boolean;
    disabled: boolean;
    active: boolean;
    pending: { id: string; version: string; expires_at: string; expired: boolean; current: boolean }[];
};

type Reveal = { command: string; dm_command: string; payload: string; bot_url: string; expires_at: string };
const channelName: Record<string, string> = { telegram: 'Telegram', slackagent: 'Slack Agent', zulip: 'Zulip', mattermost: 'Mattermost' };

function RevealValue({ label, value }: { label: string; value: string }) {
    const [copied, setCopied] = useState(false);
    if (!value) return null;
    return (
        <div className="mb-2">
            <label className="form-label">
                {label}
                <input className="form-control" value={value} readOnly onFocus={event => event.target.select()} />
            </label>
            <button type="button" className="btn btn-sm btn-outline-secondary ms-2" onClick={async () => {
                try {
                    await navigator.clipboard.writeText(value);
                    setCopied(true);
                } catch {
                    setCopied(false);
                }
            }}>{copied ? 'Copied' : 'Copy ' + label.toLowerCase()}</button>
        </div>
    );
}

export default function BindingChannel({ channel, base, version, csrf }: {
    channel: Channel; base: string; version: string; csrf: string;
}) {
    const [reveal, setReveal] = useState<Reveal>();
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const [replace, setReplace] = useState(false);
    const [issued, setIssued] = useState(false);
    const key = encodeURIComponent(channel.channel);
    const invite = base + '/invitations/' + key;

    async function issue() {
        if (busy || issued || channel.disabled || (channel.active && !replace)) return;
        setBusy(true);
        setError('');
        try {
            const response = await fetch(invite, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf },
                body: JSON.stringify({ expected_version: version, replace }),
            });
            if (response.redirected) {
                router.visit('/v2/login');
                return;
            }
            const result = await response.json();
            if (!response.ok) {
                setError(result.message || 'The invitation could not be created.');
                return;
            }
            setReveal(result);
            setIssued(true);
        } catch {
            setError('The invitation response was unavailable. Refresh the page and check the pending invitations before retrying.');
        } finally {
            setBusy(false);
        }
    }

    return (
        <section className="card">
            <header className="card-header"><h3 className="card-title">{channelName[channel.channel_type ?? channel.channel] ?? channel.channel}{channel.integration_name && ' · ' + channel.integration_name}</h3></header>
            <div className="card-body">
                <IntegrationID id={channel.integration_id} />
                {channel.bot_name && <p>{channel.bot_name}{channel.bot_username && ' (@' + channel.bot_username + ')'}</p>}
                {error && <p className="alert alert-danger" role="alert">{error}</p>}
                {!channel.ready && <Form action={base + '/channels/' + key + '/refresh'} method="post">
                    {({ processing }) => <button type="submit" className="btn btn-outline-secondary" disabled={processing}>Retry bot connection</button>}
                </Form>}
                {channel.disabled && <p>Enable the user before issuing an invitation.</p>}
                {channel.active && !issued && <div className="form-check">
                    <input className="form-check-input" type="checkbox" id={'replace-' + key} checked={replace}
                        onChange={e => setReplace(e.target.checked)} />
                    <label className="form-check-label" htmlFor={'replace-' + key}>Replace the pending invitation</label>
                </div>}
                {channel.ready && !channel.disabled && !issued && <button type="button" className="btn btn-outline-primary mt-2"
                    disabled={busy || (channel.active && !replace)} onClick={issue}>Generate invitation</button>}
                {reveal && <div className="session-card mt-3">
                    <p>This invitation is displayed once. It expires at {new Date(reveal.expires_at).toLocaleString()}.</p>
                    <RevealValue label="Invitation code" value={reveal.payload} />
                    <RevealValue label="Command" value={reveal.command} />
                    <RevealValue label="Direct message command" value={reveal.dm_command} />
                    {reveal.bot_url && <a className="btn btn-outline-primary me-2" href={reveal.bot_url} rel="noreferrer">Open bot</a>}
                    <button className="btn btn-outline-secondary" type="button" onClick={() => {
                        setReveal(undefined);
                        router.reload({ onSuccess: () => { setIssued(false); setReplace(false); } });
                    }}>Done</button>
                </div>}
                {!issued && channel.pending.map(invitation => <div key={invitation.id} className="session-card mt-3">
                    <p>{invitation.expired ? 'Expired invitation' : invitation.current ? 'Pending invitation' : 'Invitation for a previous connection'}
                        <br />Reference <code>{invitation.id}</code> · Expires {new Date(invitation.expires_at).toLocaleString()}
                    </p>
                    <Form action={invite + '/' + encodeURIComponent(invitation.id) + '/cancel'} method="post">
                        {({ processing }) => <>
                            <input type="hidden" name="version" value={invitation.version} />
                            <div className="form-check mb-2">
                                <input id={'cancel-' + invitation.id} className="form-check-input" name="confirm" type="checkbox" value="true" required />
                                <label className="form-check-label" htmlFor={'cancel-' + invitation.id}>Confirm cancelling this invitation</label>
                            </div>
                            <button type="submit" className="btn btn-outline-danger" disabled={processing}>Cancel invitation</button>
                        </>}
                    </Form>
                </div>)}
            </div>
        </section>
    );
}
