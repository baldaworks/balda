import ConfirmAction from '../ConfirmAction';
import { Form, Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import type { MemoryRow } from './Memory';

export default function MemoryFact({ editor, list, action, remove }: {
    editor?: { row: MemoryRow; expected_version: string } | null; list: string; action: string; remove: string;
}) {
    const { memory, conflict } = usePage().props.errors;
    const message = memory || conflict;
    const describedBy = message ? 'fact-form-error' : undefined;
    return <Layout title={editor ? 'Edit fact' : 'Add fact'} description="Changes apply on the next turn."
        action={<Link href={list} className="btn btn-outline-secondary">All facts</Link>}>
        {message && <div className="alert alert-danger" id="fact-form-error" role="alert">
            <p className="mb-0">{message}</p>
            {conflict && <a href={action}>Reopen this fact</a>}
        </div>}
        <section className="card mb-4">
            <header className="card-header"><h2 className="card-title">{editor ? 'Fact' : 'New fact'}</h2></header>
            <div className="card-body">
                <Form action={action} method="post" aria-describedby={describedBy} autoComplete="off">
                    {({ processing }) => <>
                        {editor && <input type="hidden" name="expected_version" value={editor.expected_version} />}
                        <label className="form-label" htmlFor="fact-text">Fact</label>
                        <textarea id="fact-text" name="fact" required rows={7} className="form-control"
                            placeholder="Enter a fact to remember" defaultValue={editor?.row.fact} />
                        <div className="form-actions">
                            <button type="submit" className="btn btn-primary" disabled={processing || !!conflict}>{editor ? 'Save fact' : 'Create fact'}</button>
                            <Link href={list} className="btn btn-outline-secondary">Cancel</Link>
                        </div>
                    </>}
                </Form>
            </div>
        </section>
        {editor && <section className="card danger-zone">
            <header className="card-header"><h2 className="card-title">Delete fact</h2></header>
            <div className="card-body">
                <p>Deleting removes this fact from current global memory. Conversation history remains.</p>
                <ConfirmAction action={remove} data={{ confirm: 'true', expected_version: editor.expected_version }}
                    label="Delete fact" danger disabled={!!conflict}>
                    Remove this fact from global memory? Conversation history will remain.
                </ConfirmAction>
            </div>
        </section>}
    </Layout>;
}
