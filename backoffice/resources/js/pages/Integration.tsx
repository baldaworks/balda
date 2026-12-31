import BindingChannel, { type Channel } from '../BindingChannel';
import { Link, router } from '@inertiajs/react';
import { useState } from 'react';
import Layout from '../Layout';
import { Actions, type Connection, IntegrationError, Status, transports, useConnectionStatus } from '../IntegrationControls';

function Endpoint({ name, url }: Connection['endpoints'][number]) {
    const [notice, setNotice] = useState('');
    return <div className="mb-3">
        <label className="form-label text-capitalize" htmlFor={name}>{name} URL</label>
        <div className="input-group">
            <input className="form-control" id={name} value={url} readOnly onFocus={e => e.target.select()} />
            <button className="btn btn-outline-secondary" onClick={async () => {
                try { await navigator.clipboard.writeText(url); setNotice('Copied'); }
                catch { setNotice('Select the URL and copy it manually.'); }
            }}>Copy</button>
        </div><small role="status">{notice}</small>
    </div>;
}

type Binding = { linked: true } | { linked?: false; userID: string; version: string; channel: Channel; csrf: string };

export default function Integration({ item, list, query, binding }: { binding?: Binding | null; item: Connection; list: string; query: string }) {
    useConnectionStatus(item.status === 'Connecting');
    const telegram = item.channel_type === 'telegram';
    return <Layout title={item.display_name} description={transports[item.channel_type]}
        action={<Link className="btn btn-outline-secondary" href={list}>All integrations</Link>}>
        <IntegrationError />
        <section className="card form-card">
            <header className="card-header action-row justify-content-between">
                <h2 className="card-title">Connection</h2><Status status={item.status} />
            </header>
            <div className="card-body">
                {item.status === 'Error' && <p className="alert alert-danger" role="alert">
                    Settings saved. {item.failure_code === 'identity' ? 'Check the bot credentials.' :
                    item.failure_code === 'registration' ? 'The receiver could not start. Check the provider configuration and retry.' :
                    'The connection stopped. Retry or edit the settings.'}
                </p>}
                <dl className="fact-list mb-3">
                    <dt>Provider</dt><dd className="text-break">{item.provider_id || 'Use default'}</dd>
                    <dt>Integration ID</dt><dd><code>{item.id}</code></dd>
                    {telegram && <><dt>Delivery mode</dt><dd>{item.settings.mode}</dd>
                        <dt>Direct messages</dt><dd>{item.settings.direct ? 'On' : 'Off'}</dd>
                        <dt>Groups</dt><dd>{item.settings.groups ? 'On' : 'Off'}</dd></>}
                    {item.settings.server_url && <><dt>Server</dt><dd>{item.settings.server_url}</dd></>}
                </dl>
                {item.endpoints.length > 0 && <>
                    <p>{telegram ? 'Balda registers the webhook automatically when enabled.' : 'Use these callback URLs in the provider settings.'}</p>
                    {item.endpoints.map(ep => <Endpoint key={ep.name} {...ep} />)}
                </>}
            </div>
            <footer className="card-footer"><Actions item={item} query={query} detail /></footer>
        </section>
        {telegram && item.status === 'Connected' && item.enabled && item.settings.direct !== false && binding !== undefined &&
            <section className="form-card mt-4" aria-label="Telegram account">
                {binding?.linked ? <p role="status" className="alert alert-success">Telegram account linked. Send a message to the bot to start a conversation.</p> : <>
                    <h2 className="h5">Link my Telegram account</h2>
                    {binding?.channel ? <>
                        <p>Generate a one-time invitation and send the command to this bot in a private chat.</p>
                        <BindingChannel key={item.id} channel={binding.channel} base={'/access/users/' + encodeURIComponent(binding.userID)}
                            version={binding.version} csrf={binding.csrf} />
                    </> : <p>Account linking is unavailable. Check the bot connection and try again.</p>}
                    <button type="button" className="btn btn-outline-secondary mt-2"
                        onClick={() => router.reload({ only: ['binding', 'item'] })}>Check linking status</button>
                </>}
            </section>}
    </Layout>;
}
