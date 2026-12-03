import { Form, Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import type { Alias } from './Aliases';

export default function AliasEditor({ alias, list = '/v2/aliases' }: { alias?: Alias; list?: string }) {
    const { alias: invalid, conflict } = usePage().props.errors;
    const message = conflict || invalid;
    const describedBy = message ? 'alias-form-error' : undefined;
    const path = alias ? '/v2/aliases/' + encodeURIComponent(alias.name) : '/v2/aliases';
    return (
        <Layout title={alias?.name ?? 'Add alias'} action={<Link href={list} className="btn btn-outline-secondary">All aliases</Link>}>
            {message && <div className="alert alert-danger" role="alert" id="alias-form-error">
                <p className="mb-0">{message}</p>
                {conflict && <a href={path}>Reopen alias</a>}
            </div>}
            <section className="card mb-4">
                <header className="card-header"><h2 className="card-title">{alias ? 'Destination mapping' : 'New alias'}</h2></header>
                <div className="card-body">
                    <p>A schedule run or webhook request selects the current locator when accepted. Earlier work keeps the locator it selected.</p>
                    <Form action={path} method="post" autoComplete="off" aria-describedby={describedBy}>
                        {({ processing }) => <>
                            {alias && <input type="hidden" name="expected_version" value={alias.version} />}
                            <div className="row g-3">
                                <div className="col-md-6">
                                    <label className="form-label" htmlFor="alias-name">Alias name</label>
                                    <input id="alias-name" className="form-control" name={alias ? undefined : 'name'}
                                        value={alias?.name} readOnly={!!alias} required maxLength={64}
                                        pattern={'[a-z][a-z0-9_\\-]*'} placeholder="main_chat" aria-describedby="alias-name-hint" />
                                    <p className="form-text" id="alias-name-hint">Start with a lowercase letter. Use lowercase letters, digits, underscores and hyphens. Names are fixed after creation.</p>
                                </div>
                                <div className="col-md-6">
                                    <label className="form-label" htmlFor="alias-locator">Public locator</label>
                                    <input id="alias-locator" name="locator_ref" className="form-control" defaultValue={alias?.locator_ref}
                                        key={alias?.version} required maxLength={512} placeholder="telegram:-1003953132277:0"
                                        aria-describedby={invalid ? 'alias-locator-hint alias-form-error' : 'alias-locator-hint'} />
                                    <p className="form-text" id="alias-locator-hint">Use <code>&lt;channel_type&gt;:&lt;address_key&gt;</code>. The address can be created later.</p>
                                </div>
                            </div>
                            <button type="submit" className="btn btn-primary mt-3" disabled={processing || !!conflict}>
                                {alias ? 'Save destination' : 'Create alias'}
                            </button>
                        </>}
                    </Form>
                </div>
            </section>
            {alias && <section className="card">
                <header className="card-header"><h2 className="card-title">Delete alias</h2></header>
                <div className="card-body">
                    <p>Future requests using this name will fail until it is created again. Already accepted work keeps its selected destination.</p>
                    <Form action={path + '/delete'} method="post" aria-describedby={describedBy}>
                        {({ processing }) => <>
                            <input type="hidden" name="expected_version" value={alias.version} />
                            <div className="form-check mb-2">
                                <label className="form-check-label">
                                    <input className="form-check-input" name="confirm" type="checkbox" value="true" required />
                                    Confirm deletion
                                </label>
                            </div>
                            <button type="submit" className="btn btn-outline-danger" disabled={processing || !!conflict}>Delete alias</button>
                        </>}
                    </Form>
                </div>
            </section>}
        </Layout>
    );
}
