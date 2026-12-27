import { Link, router, useForm } from '@inertiajs/react';
import ConfirmAction from './ConfirmAction';
import JobProviderSelect, { type JobProvider, unavailableProvider } from './JobProviderSelect';
import { useEffect, useState, type FormEvent } from 'react';

type DedupeSource = 'request_id' | 'body_sha256' | 'header';
export type WebhookRow = {
    name: string; url: string; source: string; report_to: string; state: string; version: string;
    enabled: boolean; read_only: boolean; deleted: boolean;
};
export type WebhookEditor = {
    row: WebhookRow; name: string; url_prefix: string; prompt_template: string; report_to: string;
    provider_id?: string;
    ack_on_delivery: boolean; dedupe_source: DedupeSource; dedupe_header: string; auth_label: string; test_key: string;
};
type Secret = { secret: string; url: string; path: string };

const dedupeOptions = { request_id: 'Request ID', body_sha256: 'Request body', header: 'Header' };

function useSecretReveal(csrf: string) {
    const [secret, setSecret] = useState<Secret>();
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    useEffect(() => {
        const clearAfterRestore = (event: PageTransitionEvent) => {
            if (event.persisted) setSecret(undefined);
        };
        window.addEventListener('pageshow', clearAfterRestore);
        return () => window.removeEventListener('pageshow', clearAfterRestore);
    }, []);

    async function reveal(path: string, input: object) {
        if (busy || secret) return;
        setBusy(true);
        setError('');
        try {
            const response = await fetch(path, {
                method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf },
                body: JSON.stringify(input),
            });
            if (response.redirected) {
                router.visit('/login');
                return;
            }
            const result = await response.json();
            if (!response.ok) {
                setError(result.message || 'The webhook operation could not complete.');
                return;
            }
            setSecret(result);
        } catch {
            setError('Check the webhook before retrying. The change may have been saved.');
        } finally {
            setBusy(false);
        }
    }

    return { secret, error, busy, reveal };
}

function SecretResult({ result }: { result: ReturnType<typeof useSecretReveal> }) {
    const [copied, setCopied] = useState(false);
    const { secret, error } = result;
    return <>
        {error && <p className="alert alert-danger mt-3" role="alert">{error}</p>}
        {secret && <div className="alert alert-info mt-3" role="status">
            <p>Save this secret for senders using <code>X-Balda-Webhook-Secret</code>. It is displayed once.</p>
            <p className="text-break"><code>{secret.url}</code></p>
            <label className="form-label w-100">Webhook secret
                <input className="form-control" value={secret.secret} readOnly onFocus={event => event.currentTarget.select()} />
            </label>
            <div className="action-row">
                <button type="button" className="btn btn-outline-primary" onClick={async () => {
                    try {
                        await navigator.clipboard.writeText(secret.secret);
                        setCopied(true);
                    } catch {
                        setCopied(false);
                    }
                }}>{copied ? 'Copied' : 'Copy secret'}</button>
                <Link className="btn btn-primary" href={secret.path}>Open webhook</Link>
            </div>
        </div>}
    </>;
}

export function WebhookDefinitionForm({ editor, providers, path, list, urlPrefix, csrf, conflict, errorID }: {
    editor?: WebhookEditor; path: string; list: string; urlPrefix: string; csrf: string; conflict: boolean; errorID?: string;
    providers: JobProvider[];
}) {
    const form = useForm({
        name: editor?.name ?? '', expected_version: editor?.row.version ?? '0', prompt_template: editor?.prompt_template ?? '',
        provider_id: editor?.provider_id ?? '',
        report_to: editor?.report_to ?? '', ack_on_delivery: editor?.ack_on_delivery ?? false,
        dedupe_source: editor?.dedupe_source ?? 'request_id', dedupe_header: editor?.dedupe_header ?? '',
    });
    const secret = useSecretReveal(csrf);
    const unavailable = unavailableProvider(providers, form.data.provider_id);
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (form.processing || secret.busy || conflict || unavailable) return;
        const fields = {
            ...form.data,
            dedupe_header: form.data.dedupe_source === 'header' ? form.data.dedupe_header : '',
        };
        if (editor) {
            form.transform(() => fields);
            form.post(path);
        } else {
            void secret.reveal(path, fields);
        }
    }
    return <>
        <form onSubmit={submit} autoComplete="off" aria-describedby={errorID} hidden={!!secret.secret}>
            <fieldset disabled={form.processing || secret.busy || conflict}>
                <div className="row g-3">
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="webhook-name">Route name</label>
                        <input className="form-control" id="webhook-name" value={form.data.name} readOnly={!!editor}
                            onChange={event => form.setData('name', event.target.value)} maxLength={64}
                            pattern={'[a-z0-9][a-z0-9_\\-]*'} required aria-describedby="webhook-name-hint" />
                        <p className="form-text" id="webhook-name-hint">The route name is fixed after creation.</p>
                    </div>
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="webhook-url">Webhook URL</label>
                        <input className="form-control" id="webhook-url" value={urlPrefix + form.data.name} readOnly />
                    </div>
                    <JobProviderSelect providers={providers} value={form.data.provider_id} unavailable={unavailable} error={form.errors.provider_id}
                        onChange={id => {
                            form.clearErrors('provider_id');
                            form.setData('provider_id', id);
                        }} />
                    <div className="col-12">
                        <label className="form-label" htmlFor="webhook-report">Report to</label>
                        <input className="form-control" id="webhook-report" value={form.data.report_to} maxLength={512}
                            onChange={event => form.setData('report_to', event.target.value)} placeholder="telegram:123456:0 or main_chat"
                            aria-describedby="webhook-report-hint" />
                        <p className="form-text" id="webhook-report-hint">Enter a public locator or alias. Leave empty to keep output in request history.</p>
                    </div>
                    <div className="col-12">
                        <label className="form-label" htmlFor="webhook-prompt">Prompt template</label>
                        <textarea className="form-control" id="webhook-prompt" value={form.data.prompt_template}
                            onChange={event => form.setData('prompt_template', event.target.value)} rows={6}
                            placeholder="{{.RawBody}}" maxLength={16384} required aria-describedby="webhook-prompt-hint" />
                        <p className="form-text" id="webhook-prompt-hint">Use <code>{'{{.RawBody}}'}</code> to include the exact request body.</p>
                    </div>
                    <div className="col-12">
                        <label className="form-check mb-0">
                            <input className="form-check-input" type="checkbox" checked={form.data.ack_on_delivery}
                                onChange={event => form.setData('ack_on_delivery', event.target.checked)} />
                            Wait for delivery before acknowledging the request
                        </label>
                    </div>
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="webhook-dedupe">Deduplicate by</label>
                        <select className="form-select" id="webhook-dedupe" value={form.data.dedupe_source}
                            onChange={event => form.setData('dedupe_source', event.target.value as DedupeSource)}>
                            {Object.entries(dedupeOptions).map(([key, value]) => <option key={key} value={key}>{value}</option>)}
                        </select>
                    </div>
                    {form.data.dedupe_source === 'header' && <div className="col-md-6">
                        <label className="form-label" htmlFor="webhook-header">Deduplication header</label>
                        <input className="form-control" id="webhook-header" value={form.data.dedupe_header} maxLength={128}
                            onChange={event => form.setData('dedupe_header', event.target.value)} placeholder="X-Event-ID" required />
                    </div>}
                </div>
                <div className="form-actions">
                    <button className="btn btn-primary" type="submit" disabled={unavailable}>{editor ? 'Save webhook' : 'Create webhook'}</button>
                    <Link className="btn btn-outline-secondary" href={list}>Cancel</Link>
                </div>
            </fieldset>
        </form>
        <SecretResult result={secret} />
    </>;
}

export function RotateWebhook({ editor, path, csrf, conflict }: {
    editor: WebhookEditor; path: string; csrf: string; conflict: boolean;
}) {
    const result = useSecretReveal(csrf);
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        const confirmed = new FormData(event.currentTarget).get('confirm') === 'true';
        void result.reveal(path, { expected_version: editor.row.version, confirm: confirmed, enabled: editor.row.enabled });
    }
    return <div>
        <form onSubmit={submit} hidden={!!result.secret}>
            <div className="form-check mb-2"><label className="form-check-label">
                <input type="checkbox" className="form-check-input" name="confirm" value="true" required />
                Confirm secret rotation
            </label></div>
            <button type="submit" className="btn btn-outline-warning" disabled={result.busy || conflict}>Rotate secret</button>
        </form>
        <SecretResult result={result} />
    </div>;
}

export function WebhookSelection({ editor, path, remove, conflict }: {
    editor: WebhookEditor; path: string; remove?: boolean; conflict: boolean;
}) {
    const { version, enabled } = editor.row;
    const title = remove ? 'Delete webhook' : (enabled ? 'Disable webhook' : 'Enable webhook');
    return <ConfirmAction action={path} data={{ confirm: 'true', expected_version: version, enabled: String(!enabled) }}
        label={title} danger={remove} disabled={conflict}>
        {title} <strong>{editor.row.name}</strong>?
    </ConfirmAction>;
}

export function WebhookTestForm({ editor, path, conflict, error }: {
    editor: WebhookEditor; path: string; conflict: boolean; error?: string;
}) {
    const form = useForm({
        expected_version: editor.row.version, request_key: editor.test_key, body: '', confirm: false, confirm_disabled: false,
    });
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        form.post(path, {
            onSuccess: page => {
                const saved = page.props.editor as WebhookEditor | undefined;
                if (saved) form.setData({
                    expected_version: saved.row.version, request_key: saved.test_key, body: '', confirm: false, confirm_disabled: false,
                });
            },
        });
    }
    return <section className="card mt-4">
        <header className="card-header"><h2 className="card-title">Test POST</h2></header>
        <div className="card-body">
            <p>Submit a test request through the current route and inspect its execution in request history.</p>
            {error && <p id="webhook-test-error" className="alert alert-danger" role="alert">{error}</p>}
            <form onSubmit={submit} aria-describedby={error ? 'webhook-test-error' : undefined} autoComplete="off">
                <label className="form-label" htmlFor="webhook-test-body">Request body</label>
                <textarea className="form-control mb-3" id="webhook-test-body" value={form.data.body} maxLength={1048576}
                    onChange={event => form.setData('body', event.target.value)} rows={5} />
                <div className="form-check mb-2"><label className="form-check-label">
                    <input className="form-check-input" type="checkbox" checked={form.data.confirm} required
                        onChange={event => form.setData('confirm', event.target.checked)} />
                    Confirm Test POST
                </label></div>
                {!editor.row.enabled && <div className="form-check mb-2"><label className="form-check-label">
                    <input className="form-check-input" type="checkbox" checked={form.data.confirm_disabled} required
                        onChange={event => form.setData('confirm_disabled', event.target.checked)} />
                    Confirm sending through the disabled webhook
                </label></div>}
                <button type="submit" className="btn btn-outline-primary" disabled={form.processing || conflict}>Send test POST</button>
            </form>
        </div>
    </section>;
}
