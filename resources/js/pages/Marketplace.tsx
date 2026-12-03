import { Form, Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import { PluginTabs, type MarketplaceRow } from './Marketplaces';

type MarketplaceDetail = {
    row: MarketplaceRow; failure: string; diagnostics: string;
    candidates: {
        name: string; version: string; description: string; revision: string; review_label: string;
        diagnostic: string; reviewable: boolean; installed_path: string; installed: boolean; declares_balda_extension: boolean;
    }[];
};

export default function Marketplace({ detail, draft, list, formPath, refreshPath, removePath }: {
    detail?: MarketplaceDetail; draft?: { name: string; ref: string; sparse: string };
    list: string; formPath?: string; refreshPath?: string; removePath?: string;
}) {
    const { plugin, conflict } = usePage().props.errors;
    const row = detail?.row;
    return <Layout title={row?.name ?? 'Add marketplace'} action={<Link href={list} className="btn btn-outline-secondary">All marketplaces</Link>}>
        <div data-plugins>
            <PluginTabs marketplaces />
            {(plugin || conflict) && <div role="alert" className="alert alert-danger" id="marketplace-error">
                <p className="mb-0">{conflict || plugin}</p>
                {conflict && row && <a href={'/v2' + row.detail_path}>Reopen marketplace</a>}
            </div>}
            {!detail && <section className="card">
                <header className="card-header"><h2 className="card-title">New marketplace</h2></header>
                <div className="card-body">
                    <Form method="post" action={formPath!} autoComplete="off" resetOnError={['source']}
                        aria-describedby={plugin ? 'marketplace-error' : undefined}>
                        {({ processing }) => <>
                            <div className="row g-3">
                                <div className="col-md-5">
                                    <label className="form-label" htmlFor="plugin-marketplace-name">Name</label>
                                    <input id="plugin-marketplace-name" name="name" className="form-control" defaultValue={draft?.name} required
                                        maxLength={64} pattern={'(?!.*\\.\\.)[A-Za-z0-9][A-Za-z0-9._\\-]{0,63}'} placeholder="team-tools" />
                                </div>
                                <div className="col-md-7">
                                    <label className="form-label" htmlFor="plugin-marketplace-source">Source</label>
                                    <input id="plugin-marketplace-source" name="source" className="form-control" required
                                        placeholder="https://example.org/team/plugins.git" aria-describedby="market-source-help" />
                                    <p className="form-text" id="market-source-help">Enter a Git repository or a directory on the Core host.</p>
                                </div>
                                <div className="col-md-5">
                                    <label className="form-label" htmlFor="plugin-marketplace-ref">Ref</label>
                                    <input id="plugin-marketplace-ref" name="ref" className="form-control" defaultValue={draft?.ref} placeholder="main" />
                                </div>
                                <div className="col-md-7">
                                    <label className="form-label" htmlFor="plugin-marketplace-sparse">Sparse paths</label>
                                    <textarea id="plugin-marketplace-sparse" name="sparse" className="form-control" rows={3}
                                        defaultValue={draft?.sparse} aria-describedby="market-sparse-help" />
                                    <p className="form-text" id="market-sparse-help">Optional Git checkout paths, one per line.</p>
                                </div>
                            </div>
                            <div className="action-row mt-3"><button type="submit" className="btn btn-primary" disabled={processing}>Add marketplace</button>
                                <Link href={list} className="btn btn-outline-secondary">Cancel</Link></div>
                        </>}
                    </Form>
                </div>
            </section>}
            {detail && <MarketplaceDefinition detail={detail} list={list} refreshPath={refreshPath!} removePath={removePath!} conflict={!!conflict} />}
        </div>
    </Layout>;
}

function MarketplaceDefinition({ detail, list, refreshPath, removePath, conflict }: {
    detail: MarketplaceDetail; list: string; refreshPath: string; removePath: string; conflict: boolean;
}) {
    const { row, failure, diagnostics, candidates } = detail;
    return <>
        {failure && <p className="alert alert-warning" role="alert">{failure}</p>}
        <section className="card mb-4">
            <header className="card-header"><h2 className="card-title">Marketplace definition</h2></header>
            <div className="card-body">
                <dl className="fact-list">
                    <dt>Source</dt><dd className="text-break">{row.source}</dd>
                    <dt>Ref</dt><dd>{row.ref || '—'}</dd>
                    <dt>Sparse paths</dt><dd className="preserve-lines text-break">{row.sparse || '—'}</dd>
                    <dt>Last refresh attempt</dt><dd>{row.last_attempt || 'Not refreshed'}</dd>
                    <dt>Last successful refresh</dt><dd>{row.last_successful || 'No successful refresh'}</dd>
                    <dt>Resolved revision</dt><dd className="text-break">{row.resolved_revision || '—'}</dd>
                </dl>
                <Form method="post" action={refreshPath}>
                    {({ processing }) => <>
                        <input name="expected_state" type="hidden" value={row.expected_state} />
                        <button className="btn btn-outline-primary" type="submit" disabled={processing || conflict}>Refresh marketplace</button>
                    </>}
                </Form>
            </div>
        </section>
        <section className="card mb-4">
            <header className="card-header"><h2 id="discovered-plugins" className="card-title">Discovered plugins</h2></header>
            {diagnostics && <p className="alert alert-warning m-3">{diagnostics}</p>}
            <div className="table-responsive" role="region" aria-labelledby="discovered-plugins" tabIndex={0}>
                <table className="table table-hover plugins-discovery-table mb-0">
                    <thead><tr><th scope="col">Name</th><th scope="col">Version</th><th scope="col">Description</th><th scope="col">Revision</th><th scope="col">Review</th></tr></thead>
                    <tbody>
                        {candidates.map(candidate => <tr key={candidate.name}>
                            <td className="text-break">{candidate.name}{candidate.declares_balda_extension && <span className="badge text-bg-secondary ms-2">Balda extension</span>}</td>
                            <td>{candidate.version}</td><td className="text-break">{candidate.description}</td><td className="text-break">{candidate.revision}</td>
                            <td>{candidate.installed
                                ? <Link href={'/v2' + candidate.installed_path}>Open installed plugin</Link>
                                : candidate.reviewable && !conflict
                                    ? <Link href={'/v2/plugins/install?' + new URLSearchParams({ marketplace: row.name, plugin: candidate.name })}>Review install</Link>
                                    : candidate.review_label}
                                {candidate.diagnostic && <div>{candidate.diagnostic}</div>}
                            </td>
                        </tr>)}
                        {!candidates.length && <tr><td colSpan={5} className="empty-table-message">No discovered plugins.</td></tr>}
                    </tbody>
                </table>
            </div>
        </section>
        <section className="card">
            <header className="card-header"><h2 className="card-title">Remove marketplace</h2></header>
            <div className="card-body">
                <p>Remove this definition from future discovery. Installed plugins and their retained revisions remain available.</p>
                <Form method="post" action={removePath}>
                    {({ processing }) => <>
                        <input name="expected_state" type="hidden" value={row.expected_state} />
                        <label className="form-check mb-3"><input className="form-check-input" type="checkbox" name="confirm" value="true" required />
                            <span className="form-check-label">Confirm removal</span></label>
                        <div className="action-row"><button className="btn btn-outline-danger" type="submit" disabled={processing || conflict}>Remove marketplace</button>
                            <Link href={list} className="btn btn-outline-secondary">Cancel</Link></div>
                    </>}
                </Form>
            </div>
        </section>
    </>;
}
