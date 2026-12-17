import { IntegrationID } from '../Destination';
import { Form, Link } from '@inertiajs/react';
import Layout from '../Layout';

const path = '/v2/chat-sessions';

export type ChatSession = {
    label: string; channel: string; locator: string; integration_id?: string; title: string; audience: string; subdivision: string;
    subdivision_label: string; person: string; status: string; end_reason: string; started: string; activity: string;
    ended: string; coverage_start: string; detail_path: string; message_count: number; partial: boolean;
};

export default function ChatArchive({ page, filters, error }: {
    page?: { rows: ChatSession[]; older_path: string }; filters: { q: string; channel: string; status: string }; error?: string;
}) {
    return <Layout title="Chat sessions" description="Browse current sessions and archived user and agent chats.">
        {error && <div id="archive-error" className="alert alert-danger" role="alert">
            <p className="mb-0">{error}</p><a href={path}>Open Chat sessions</a>
        </div>}
        <Form action={path} method="get" className="card mb-4" key={JSON.stringify([filters.q, filters.channel, filters.status])}
            aria-describedby={error ? 'archive-error' : undefined}>
            <div className="card-body">
                <div className="row g-3 align-items-end">
                    <div className="col-xl-5">
                        <label htmlFor="archive-query" className="form-label">Search session metadata</label>
                        <input id="archive-query" className="form-control" name="q" maxLength={200} defaultValue={filters.q}
                            placeholder="Label, location or locator" aria-describedby="archive-search-hint" />
                        <p className="form-text mb-0" id="archive-search-hint">Search is case-sensitive and uses session metadata.</p>
                    </div>
                    <div className="col-sm-4 col-xl-3">
                        <label htmlFor="archive-channel" className="form-label">Channel</label>
                        <select id="archive-channel" className="form-select" name="channel" defaultValue={filters.channel}>
                            <option value="">All channels</option><option value="telegram">Telegram</option><option value="slackagent">Slack</option>
                            <option value="zulip">Zulip</option><option value="mattermost">Mattermost</option>
                        </select>
                    </div>
                    <div className="col-sm-4 col-xl-2">
                        <label htmlFor="archive-status" className="form-label">Status</label>
                        <select id="archive-status" className="form-select" name="status" defaultValue={filters.status}>
                            <option value="">All statuses</option><option value="active">Active</option><option value="ended">Archived</option>
                            <option value="pending">Pending</option><option value="uncertain">Uncertain</option>
                        </select>
                    </div>
                    <div className="col-sm-4 col-xl-2 action-row">
                        <button type="submit" className="btn btn-primary">Filter</button>
                        {(filters.q || filters.channel || filters.status) && <Link href={path} className="btn btn-outline-secondary">Clear</Link>}
                    </div>
                </div>
            </div>
        </Form>
        {page && page.rows.length > 0 && <section className="card">
            <div className="table-responsive" role="region" aria-label="Chat sessions table" tabIndex={0}>
                <table className="table align-middle mb-0 archive-table">
                    <thead><tr><th scope="col">Session / location</th><th scope="col">Channel / people</th><th scope="col">Status</th>
                        <th scope="col">Messages</th><th scope="col">Latest activity</th></tr></thead>
                    <tbody>{page.rows.map(row => <tr key={row.detail_path}>
                        <td><Link href={'/v2' + row.detail_path}>{row.label}</Link>
                            <div className="text-body-secondary small">{row.title}{row.subdivision_label && ' · ' + row.subdivision_label}</div>
                            <div className="small">{row.locator}</div>
                        </td>
                        <td>{row.channel}<IntegrationID id={row.integration_id} /><div className="small">{row.audience} · {row.subdivision}</div>
                            <div className="text-body-secondary small">{row.person}</div>
                        </td>
                        <td>{row.status}{row.end_reason && <div className="small text-body-secondary">{row.end_reason}</div>}
                            {row.partial && <div className="small text-warning">Partial coverage</div>}
                        </td>
                        <td>{row.message_count}</td><td>{row.activity}</td>
                    </tr>)}</tbody>
                </table>
            </div>
        </section>}
        {page && !page.rows.length && <section className="card"><div className="card-body">
            <h2 className="h5">No chat sessions</h2>
            <p className="mb-0 text-body-secondary">No captured sessions match these filters.</p>
        </div></section>}
        {page?.older_path && <Link className="btn btn-outline-secondary mt-3" href={'/v2' + page.older_path}>Older sessions</Link>}
    </Layout>;
}
