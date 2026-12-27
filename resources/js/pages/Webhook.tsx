import { Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import type { JobProvider } from '../JobProviderSelect';
import { RotateWebhook, WebhookDefinitionForm, WebhookSelection, WebhookTestForm, type WebhookEditor } from '../WebhookForms';

type HistoryRow = { job_id: string; source: string; requested: string; state: string; delivery_state: string };
type HistoryDetail = HistoryRow & {
    input: string; input_available: boolean; output: string; has_report_to: boolean; report_to: string; delivery_payload: string;
};

function requestPath(path: string, id: string) {
    return path + (path.includes('?') ? '&' : '?') + 'job_id=' + encodeURIComponent(id);
}

function RequestHistory({ history, historyPath, nextHistory, detail }: {
    history: HistoryRow[]; historyPath: string; nextHistory?: string; detail?: HistoryDetail;
}) {
    return <>
        <section className="card mt-4">
            <header className="card-header"><h2 className="card-title" id="request-history">Request history</h2></header>
            <div className="table-responsive" role="region" aria-labelledby="request-history" tabIndex={0}>
                <table className="table table-hover record-table mb-0">
                    <thead><tr><th scope="col">Received</th><th scope="col">Source</th><th scope="col">Execution</th><th scope="col">Delivery</th></tr></thead>
                    <tbody>
                        {history.map(row => <tr key={row.job_id}>
                            <td><span className="d-md-none record-label">Received</span><Link href={requestPath(historyPath, row.job_id)}><time dateTime={row.requested}>{row.requested}</time></Link></td>
                            <td><span className="d-md-none record-label">Source</span>{row.source}</td>
                            <td><span className="d-md-none record-label">Execution</span>{row.state}</td>
                            <td><span className="d-md-none record-label">Delivery</span>{row.delivery_state}</td>
                        </tr>)}
                        {!history.length && <tr><td colSpan={4} className="empty-table-message">No accepted requests yet.</td></tr>}
                    </tbody>
                </table>
            </div>
            {nextHistory && <div className="card-body"><Link href={nextHistory}>Older requests</Link></div>}
        </section>
        {detail && <section className="card mt-4">
            <header className="card-header"><h2 className="card-title">Request detail</h2></header>
            <div className="card-body">
                <dl className="fact-list">
                    <dt>Source</dt><dd>{detail.source}</dd>
                    <dt>Execution</dt><dd>{detail.state}</dd>
                    <dt>Delivery</dt><dd>{detail.delivery_state}</dd>
                    {detail.has_report_to && <><dt>Report to</dt><dd>{detail.report_to}</dd></>}
                </dl>
                <h3 className="h6">Input</h3>
                {detail.input_available ? <pre className="archive-text">{detail.input}</pre> : <p>Input unavailable.</p>}
                <h3 className="h6">Output</h3>
                <pre className="archive-text">{detail.output || '—'}</pre>
                {detail.delivery_payload && <><h3 className="h6">Delivery payload</h3><pre className="archive-text">{detail.delivery_payload}</pre></>}
            </div>
        </section>}
    </>;
}

export default function Webhook({ editor, providers = [], list, formPath, csrf, urlPrefix, missingPublicOrigin, selectPath, deletePath, rotatePath,
    testPath, history = [], historyPath, nextHistory, historyDetail }: {
    editor?: WebhookEditor; list: string; formPath: string; csrf: string; urlPrefix: string; missingPublicOrigin: boolean;
    providers?: JobProvider[];
    selectPath?: string; deletePath?: string; rotatePath?: string; testPath?: string;
    history?: HistoryRow[]; historyPath?: string; nextHistory?: string; historyDetail?: HistoryDetail;
}) {
    const { webhook, conflict, test } = usePage().props.errors;
    const error = conflict || webhook;
    const row = editor?.row;
    const editable = !row || (!row.read_only && !row.deleted);
    const revision = row?.version ?? 'new';
    return <Layout title={editor?.name ?? 'Add webhook'} action={<Link href={list} className="btn btn-outline-secondary">All webhooks</Link>}>
        {error && <div role="alert" className="alert alert-danger" id="webhook-error">
            <p>{error}</p>
            {conflict && <a href={formPath}>Reopen webhook</a>}
        </div>}
        {missingPublicOrigin && <p className="alert alert-info">Webhook addresses are relative to the instance because no public origin is configured.</p>}
        {editor && <section className="card mb-4">
            <header className="card-header"><h2 className="card-title">{row?.deleted ? 'Archived webhook' : 'Route information'}</h2></header>
            <div className="card-body">
                <dl className="fact-list">
                    <dt>URL</dt><dd className="text-break"><code>{row?.url}</code></dd>
                    <dt>Source</dt><dd>{row?.source}{row?.read_only && ' · Read-only'}</dd>
                    <dt>State</dt><dd>{row?.state}</dd>
                    <dt>Authentication</dt><dd>{editor.auth_label}</dd>
                    <dt>Provider</dt><dd className="text-break">{editor.provider_id || 'Automatic'}</dd>
                    <dt>Report to</dt><dd className="text-break">{row?.report_to}</dd>
                    {!editable && <>
                        <dt>Wait for delivery</dt><dd>{editor.ack_on_delivery ? 'Yes' : 'No'}</dd>
                        <dt>Deduplicate by</dt><dd>{editor.dedupe_source}{editor.dedupe_header && ' · ' + editor.dedupe_header}</dd>
                    </>}
                </dl>
                {!editable && <><h3 className="h6">Prompt template</h3><pre className="archive-text">{editor.prompt_template}</pre></>}
            </div>
        </section>}
        {editable && <section className="card mb-4">
            <header className="card-header"><h2 className="card-title">Webhook definition</h2></header>
            <div className="card-body">
                <WebhookDefinitionForm key={revision} editor={editor} providers={providers} path={formPath} list={list} urlPrefix={urlPrefix} csrf={csrf}
                    conflict={!!conflict} errorID={error ? 'webhook-error' : undefined} />
            </div>
        </section>}
        {editable && editor && selectPath && rotatePath && deletePath && <section className="card">
            <header className="card-header"><h2 className="card-title">Availability and secret</h2></header>
            <div className="card-body">
                <p>After rotation, update senders with the new secret. Request history remains available after deletion.</p>
                <div className="action-row">
                    <WebhookSelection editor={editor} path={selectPath} conflict={!!conflict} />
                    <RotateWebhook key={revision} editor={editor} path={rotatePath} csrf={csrf} conflict={!!conflict} />
                    <WebhookSelection editor={editor} path={deletePath} remove conflict={!!conflict} />
                </div>
            </div>
        </section>}
        {editor && !row?.deleted && testPath && <WebhookTestForm key={revision} editor={editor} path={testPath} conflict={!!conflict} error={test} />}
        {editor && historyPath && <RequestHistory history={history} historyPath={historyPath} nextHistory={nextHistory} detail={historyDetail} />}
    </Layout>;
}
