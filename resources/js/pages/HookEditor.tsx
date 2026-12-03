import { Form, Link, usePage } from '@inertiajs/react';
import { useState } from 'react';
import Layout from '../Layout';
import type { HookMetadata } from './Hooks';

type HookDefinition = {
    name: string;
    event: string;
    command: string;
    args: string[];
    provider: string;
    matcher: string;
    enabled: boolean;
    timeout_seconds: number;
    expected_version: string;
};

export default function HookEditor({ definition, metadata, list = '/v2/hooks' }: {
    definition?: HookDefinition; metadata: HookMetadata; list?: string;
}) {
    const { hook: invalid, conflict } = usePage().props.errors;
    const [version] = useState(definition?.expected_version ?? metadata.version);
    const message = conflict || invalid;
    const path = definition ? '/v2/hooks/' + encodeURIComponent(definition.name) : '/v2/hooks';
    const describedBy = message ? 'hook-error' : undefined;
    return (
        <Layout title={definition ? 'Edit agent hook' : 'Add agent hook'}
            action={<Link href={list} className="btn btn-outline-secondary">All hooks</Link>}>
            {message && <div className="alert alert-danger" id="hook-error" role="alert">
                <p className="mb-0">{message}</p>
                {conflict && <a href={definition ? path : path + '?new=1'}>Reopen form</a>}
            </div>}
            {metadata.capabilities && <p className="alert alert-info">{metadata.capabilities}</p>}
            <section className="card mb-4">
                <header className="card-header"><h2 className="card-title">Hook configuration</h2></header>
                <div className="card-body">
                    <p>Enabled commands run with Balda's operating-system permissions and receive event data as JSON on standard input. Native adapter activation requires a new session.</p>
                    <Form action={path} method="post" autoComplete="off" aria-describedby={describedBy}>
                        {({ processing }) => <>
                            <input type="hidden" name="expected_version" value={version} />
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-name">Name</label>
                                <input className="form-control" id="hook-name" name="name" defaultValue={definition?.name} maxLength={64}
                                    pattern={'[a-z][a-z0-9\\-]*'} required readOnly={!!definition} />
                            </div>
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-event">Event</label>
                                <select className="form-select" id="hook-event" name="event" defaultValue={definition?.event ?? 'UserPromptSubmit'}>
                                    {metadata.events.map(event => <option key={event}>{event}</option>)}
                                </select>
                            </div>
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-command">Executable</label>
                                <input className="form-control" id="hook-command" name="command" defaultValue={definition?.command} maxLength={4096}
                                    required aria-describedby="hook-command-hint" />
                                <p className="form-text" id="hook-command-hint">Use an executable path or a command available in Balda's PATH.</p>
                            </div>
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-args">Arguments</label>
                                <textarea className="form-control" id="hook-args" name="args" rows={4} required
                                    defaultValue={JSON.stringify(definition?.args ?? [])} aria-describedby="hook-args-hint" />
                                <p className="form-text" id="hook-args-hint">A JSON array of strings.</p>
                            </div>
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-provider">Provider ID</label>
                                <input className="form-control" id="hook-provider" name="provider" defaultValue={definition?.provider} maxLength={128}
                                    aria-describedby="hook-provider-hint" />
                                <p className="form-text" id="hook-provider-hint">Leave empty to match all providers.</p>
                            </div>
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-matcher">Matcher</label>
                                <input className="form-control" id="hook-matcher" name="matcher" defaultValue={definition?.matcher} maxLength={256}
                                    aria-describedby="hook-matcher-hint" />
                                <p className="form-text" id="hook-matcher-hint">Regular expression for the tool name on tool events or the source on lifecycle events. Leave empty to match every event.</p>
                            </div>
                            <div className="mb-3">
                                <label className="form-label" htmlFor="hook-timeout">Timeout in seconds</label>
                                <input className="form-control" id="hook-timeout" name="timeout_seconds" type="number" min={0} step={1}
                                    defaultValue={definition?.timeout_seconds ?? 10} aria-describedby="hook-timeout-hint" required />
                                <p className="form-text" id="hook-timeout-hint">Use 0 for no Balda hook deadline. Session cancellation, shutdown and native engine deadlines still apply.</p>
                            </div>
                            <div className="form-check mb-4">
                                <label className="form-check-label">
                                    <input className="form-check-input" type="checkbox" name="enabled" value="true" defaultChecked={definition?.enabled} />
                                    Enable this hook
                                </label>
                            </div>
                            <div className="action-row">
                                <button type="submit" className="btn btn-primary" disabled={processing || !!conflict}>{definition ? 'Save hook' : 'Create hook'}</button>
                                <Link href={list} className="btn btn-outline-secondary">Cancel</Link>
                            </div>
                        </>}
                    </Form>
                </div>
            </section>
            {definition && <section className="card">
                <header className="card-header"><h2 className="card-title">Delete hook</h2></header>
                <div className="card-body">
                    <p>Running hook invocations finish with the configuration they selected.</p>
                    <Form action={path + '/delete'} method="post" aria-describedby={describedBy}>
                        {({ processing }) => <>
                            <input type="hidden" name="expected_version" value={version} />
                            <div className="form-check mb-2">
                                <label className="form-check-label">
                                    <input className="form-check-input" type="checkbox" name="confirm" value="true" required />
                                    Confirm deletion
                                </label>
                            </div>
                            <button type="submit" className="btn btn-outline-danger" disabled={processing || !!conflict}>Delete hook</button>
                        </>}
                    </Form>
                </div>
            </section>}
        </Layout>
    );
}
