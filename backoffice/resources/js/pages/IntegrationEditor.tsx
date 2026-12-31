import { Link, useForm, usePage } from '@inertiajs/react';
import { type FormEvent, useRef, useState } from 'react';
import JobProviderSelect, { type JobProvider, unavailableProvider } from '../JobProviderSelect';
import Layout from '../Layout';
import { type Connection, type Transport, transportIcons, transports } from '../IntegrationControls';

type Props = { providers: JobProvider[]; defaultProviderID: string; item?: Connection; action: string; list: string; webhookAvailable: boolean; callbacks?: boolean };
const descriptions = { telegram: 'Webhook or long polling', slackagent: 'Assistant events and commands',
    mattermost: 'WebSocket and optional slash commands', zulip: 'Outgoing webhook and REST replies' };

export default function IntegrationEditor(props: Props) {
    const callbacks = props.callbacks ?? true;
    const available = (type: Transport) => callbacks || type === 'telegram' || type === 'mattermost';
    const [kind, choose] = useState<Transport | undefined>(props.item?.channel_type);
    if (!props.item && !props.defaultProviderID) return <Layout title="Add integration"
        action={<Link href={props.list} className="btn btn-outline-secondary">All integrations</Link>}>
        <section className="card form-card"><div className="card-body">
            <h2 className="h5">No default provider configured</h2>
            <p>Choose a default provider before adding a messaging integration.</p>
            <Link href="/providers" className="btn btn-primary">Set up provider</Link>
        </div></section>
    </Layout>;
    return <Layout title={props.item ? 'Edit integration' : 'Add integration'}
        description="Configure a messaging transport and verify its connection."
        action={<Link href={props.list} className="btn btn-outline-secondary">All integrations</Link>}>
        {!props.item && <ol className="action-row integration-steps">
            {['Transport', 'Settings', 'Connection'].map((name, index) => <li key={name} aria-current={index === (kind ? 1 : 0) ? 'step' : undefined}>
                {index > 0 && <i className="bi bi-chevron-right me-2" aria-hidden="true" />}{index + 1}. {name}
            </li>)}
        </ol>}
        {!callbacks && <p className="alert alert-info">Simple supports Telegram polling and Mattermost WebSocket. Incoming webhooks and slash commands require Advanced.</p>}
        {kind && !available(kind) ? null : kind ? <Settings key={props.item?.id ?? kind} {...props}
            webhookAvailable={callbacks && props.webhookAvailable} kind={kind} change={() => choose(undefined)} /> :
            <section className="card form-card">
                <header className="card-header"><h2 className="card-title">Choose a transport</h2></header>
                <div className="card-body detail-grid">
                    {(Object.keys(transports) as Transport[]).filter(available).map(type =>
                        <button type="button" key={type} className="integration-option" onClick={() => choose(type)}>
                            <i className={'bi bi-' + transportIcons[type]} aria-hidden="true" />
                            <span><strong>{transports[type]}</strong><small className="d-block">{callbacks ? descriptions[type] : type === 'telegram' ? 'Long polling' : 'WebSocket'}</small></span>
                        </button>)}
                </div>
            </section>}
    </Layout>;
}

function Settings({ providers, defaultProviderID, item, list, action, kind, change, webhookAvailable, callbacks = true }: Props & { kind: Transport; change: () => void }) {
    const { processing, transform, post, errors } = useForm<Record<string, string>>({});
    const { url } = usePage();
    const [checked, setChecked] = useState(false);
    const [mode, setMode] = useState(callbacks ? item?.settings.mode || (webhookAvailable ? 'webhook' : 'polling') : 'polling');
    const [commands, setCommands] = useState(callbacks && !!item?.settings.commands_enabled);
    const revision = useRef(item?.version);
    const stale = item && revision.current !== item.version;
    // A disabled radio is omitted by FormData. Require an explicit mode change.
    const webhookUnavailable = kind === 'telegram' && mode === 'webhook' && !webhookAvailable;
    const [provider, setProvider] = useState(item?.provider_id ?? '');
    const unavailable = unavailableProvider(providers, provider);
    const blocked = processing || stale || webhookUnavailable || unavailable;
    const options = item?.settings;
    const summary = useRef<HTMLParagraphElement>(null);
    const label = transports[kind];
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (blocked) return;
        const form = event.currentTarget;
        const check = (event.nativeEvent as SubmitEvent).submitter?.getAttribute('value') === 'check';
        const data = new FormData(form);
        const text = (key: string) => String(data.get(key) ?? '').trim();
        const settings: Record<string, string | boolean> = {};
        const secrets: Record<string, string> = {};
        for (const [name, value] of data) {
            if (name.startsWith('setting-')) settings[name.slice(8)] = String(value).trim();
            if (name.startsWith('secret-') && text(name)) secrets[name.slice(7)] = text(name);
        }
        form.querySelectorAll<HTMLInputElement>('input[data-switch]').forEach(input => {
            settings[input.name] = input.checked;
        });
        transform(() => ({ channel_type: kind, provider_id: provider, display_name: text('display_name'), enabled: data.has('enabled'),
            ...(item && { expected_version: revision.current }), ...secrets, settings }));
        setChecked(false);
        post(action + (check ? (action.includes('?') ? '&' : '?') + 'check=1' : ''), {
            preserveScroll: check ? true : 'errors',
            onSuccess: () => setChecked(check),
            onError: () => {
                form.querySelectorAll<HTMLInputElement>('input[type=password]').forEach(input => { input.value = ''; });
                requestAnimationFrame(() => summary.current?.focus());
            },
        });
    }
    function field(name: string, title: string, value = '', type = 'text') {
        const secret = type === 'password';
        const key = secret ? 'secret-' + name : name === 'display_name' ? name : 'setting-' + name;
        const error = errors[name];
        return <div>
            <label htmlFor={key} className="form-label">{title}</label>
            <input type={type} name={key} id={key} className={'form-control' + (error ? ' is-invalid' : '')}
                defaultValue={value} autoComplete={secret ? 'new-password' : 'off'}
                maxLength={name === 'display_name' ? 120 : undefined} readOnly={!!item && name === 'server_url'}
                required={!secret || !item} aria-invalid={!!error} aria-describedby={error ? key + '-error' : undefined} />
            {error && <span id={key + '-error'} className="invalid-feedback">{error}</span>}
            {secret && item && <div className="form-text">Leave blank to keep the saved value.</div>}
        </div>;
    }
    function secret(name: string, title: string) { return field(name, title, '', 'password'); }
    function toggle(name: string, title: string, initial = false) {
        return <label className="form-check form-switch mb-0">
            <input className="form-check-input" type="checkbox" name={name} data-switch="" defaultChecked={initial} />
            {title}
        </label>;
    }
    return <section className="card form-card">
        <header className="card-header action-row justify-content-between">
            <h2 className="card-title">{label} settings</h2>
            {!item && <button type="button" className="btn btn-link p-0" onClick={change} disabled={processing}>Change transport</button>}
        </header>
        <form onSubmit={submit} onChange={() => setChecked(false)} autoComplete="off">
            <fieldset disabled={processing} className="card-body d-grid gap-3">
                {Object.values(errors)[0] && <p ref={summary} tabIndex={-1} className="alert alert-danger mb-0" role="alert">
                    {Object.values(errors)[0]} {stale && <Link href={url}>Reload integration</Link>}
                </p>}
                {field('display_name', 'Name', item?.display_name)}
                <div>
                    <JobProviderSelect providers={providers} value={provider} unavailable={unavailable}
                        automatic={defaultProviderID ? 'Use default (' + defaultProviderID + ')' : 'No default configured'}
                        error={errors.provider_id} onChange={id => { setProvider(id); setChecked(false); }} />
                    <div className="form-text">Applies to new conversations only.</div>
                </div>
                {kind === 'telegram' && <>
                    {secret('token', 'Bot token')}
                    <div className="form-text mt-0">Use the bot token issued by @BotFather.</div>
                    <fieldset>
                        <legend className="form-label fs-6">Delivery mode</legend>
                        <div className="action-row">
                            {(callbacks ? ['webhook', 'polling'] : ['polling']).map(value => <label key={value} className="form-check mb-0">
                                <input type="radio" className="form-check-input" name="setting-mode" value={value} checked={mode === value}
                                    disabled={value === 'webhook' && !webhookAvailable} onChange={() => setMode(value)} />
                                {value === 'webhook' ? 'Webhook' : 'Polling'}
                            </label>)}
                        </div>
                        {callbacks && (webhookUnavailable
                            ? <div role="alert" className="alert alert-warning mt-2 mb-0">Restore the public HTTPS URL or select Polling before saving.</div>
                            : <div className="form-text">{webhookAvailable ? 'Balda registers the HTTPS webhook when enabled.' : 'Webhook requires a public HTTPS URL. You can use polling now.'}</div>)}
                    </fieldset>
                    <label>Formatting<select className="form-select mt-1" name="setting-formatting" defaultValue={options?.formatting || 'rich_markdown'}>
                        <option value="rich_markdown">Markdown</option><option value="rich_html">HTML</option><option value="none">Plain text</option>
                    </select></label>
                    {toggle('direct', 'Direct messages', options?.direct ?? true)}
                    {toggle('groups', 'Groups', options?.groups ?? true)}
                    {toggle('plan_updates', 'Plan updates', options?.plan_updates ?? true)}
                </>}
                {kind === 'slackagent' && <>
                    {secret('bot_token', 'Bot token')}{secret('signing_secret', 'Signing secret')}
                    {toggle('include_private_channels', 'Include private channels', options?.include_private_channels)}
                    {toggle('enable_streaming', 'Stream responses', options?.enable_streaming)}
                    {toggle('suggested_prompts', 'Show suggested prompts', options?.suggested_prompts)}
                    <small>To filter out private channels, grant channels:read and groups:read.</small>
                </>}
                {(kind === 'mattermost' || kind === 'zulip') && field('server_url', 'Server URL', options?.server_url, 'url')}
                {kind === 'mattermost' && <>
                    {field('bot_user_id', 'Bot user ID', options?.bot_user_id)}
                    {field('bot_username', 'Bot username', options?.bot_username)}
                    {secret('token', 'Access token')}
                    {callbacks && <label className="form-check form-switch mb-0"><input className="form-check-input" type="checkbox"
                        name="commands_enabled" data-switch="" checked={commands} onChange={e => setCommands(e.target.checked)} />Slash commands</label>}
                    {commands && secret('commands_token', 'Command token')}
                </>}
                {kind === 'zulip' && <>
                    {field('bot_email', 'Bot email', options?.bot_email, 'email')}
                    {secret('api_key', 'API key')}{secret('webhook_token', 'Webhook token')}
                </>}
                <label className="form-check form-switch border-top pt-3 mb-0">
                    <input type="checkbox" name="enabled" className="form-check-input" defaultChecked={item?.enabled ?? true} />
                    Enable integration
                </label>
                {checked && <div role="status" className="alert alert-success mb-0">Bot identity verified. Save to apply these settings.</div>}
            </fieldset>
            <footer className="card-footer form-actions mt-0">
                <button type="submit" value="check" className="btn btn-outline-secondary me-auto" disabled={blocked}>Check connection</button>
                <Link className="btn btn-outline-secondary" href={list}>Cancel</Link>
                <button type="submit" value="save" className="btn btn-primary" disabled={blocked}>Save integration</button>
            </footer>
        </form>
    </section>;
}
