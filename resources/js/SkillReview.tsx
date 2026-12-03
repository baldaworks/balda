import { Form, Link, router } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

export type SkillRow = {
    name: string; qualified_id: string; description: string; ownership: string; source_label: string; revision: string;
    current_revision: string; enabled: boolean; pending: boolean; detail_path: string; plugin_path: string; managed_id: string;
};

export type SkillMetadata = { expected_state: string; pending: boolean; diagnostics: string[] };
type Candidate = { handle: string; entry: SkillRow; skill_path: string; resolved_commit: string; expires_at: string };

export function SkillCatalogStatus({ metadata }: { metadata: SkillMetadata }) {
    return <>
        {metadata.diagnostics.map(message => <p key={message} className="alert alert-info">{message}</p>)}
        {metadata.pending && <section className="card mb-4">
            <header className="card-header"><h2 className="card-title">Recovery pending</h2></header>
            <div className="card-body">
                <p>The accepted selection is saved. Current and desired revisions can differ until publication completes.</p>
                <Form action="/v2/skills/retry-publication" method="post">
                    {({ processing }) => <button type="submit" className="btn btn-primary" disabled={processing}>Recover publication</button>}
                </Form>
            </div>
        </section>}
    </>;
}

export default function SkillReview({ skill, metadata, csrf, list, blocked }: {
    skill?: SkillRow; metadata: SkillMetadata; csrf: string; list: string; blocked: boolean;
}) {
    const [candidate, setCandidate] = useState<Candidate>();
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const [conflict, setConflict] = useState(false);
    const [expectedState] = useState(metadata.expected_state);
    const reopen = skill ? '/v2' + skill.detail_path : '/v2/skills/install';

    async function review(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (busy || blocked || conflict) return;
        const form = event.currentTarget;
        const fields = new FormData(form);
        const request = skill ? { managed_id: skill.managed_id } : {
            source: fields.get('source'), ref: fields.get('ref'), path: fields.get('path'),
        };
        const source = form.elements.namedItem('source');
        if (source instanceof HTMLInputElement) source.value = '';
        setBusy(true);
        setError('');
        try {
            const response = await fetch('/v2/skills/review', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': csrf },
                body: JSON.stringify({ ...request, expected_state: expectedState }),
            });
            if (response.redirected) {
                router.visit('/v2/login');
                return;
            }
            const result = await response.json();
            if (!response.ok) {
                if (response.status === 409) setConflict(true);
                setError(result.message || 'Skill review could not complete.');
                return;
            }
            setCandidate(result);
        } catch {
            setError('Skill review could not complete. Reopen Skills to check the current state.');
        } finally {
            setBusy(false);
        }
    }

    return <section className="card mb-4">
        <header className="card-header">
            <h2 className="card-title">{candidate ? (skill ? 'Review skill update' : 'Review skill installation') : (skill ? 'Review update' : 'Standalone source')}</h2>
        </header>
        <div className="card-body">
            {error && <div className="alert alert-danger" role="alert" id="skill-review-error">
                <p className="mb-0">{error}</p>{conflict && <a href={reopen}>Reopen current skill</a>}
            </div>}
            {candidate ? <>
                <h3 className="h5 text-break">{candidate.entry.name}</h3>
                <p className="text-break">{candidate.entry.description}</p>
                <dl className="fact-list">
                    <dt>Source</dt><dd>{candidate.entry.source_label}</dd>
                    <dt>Skill path</dt><dd>{candidate.skill_path}</dd>
                    <dt>Content revision</dt><dd className="text-break"><code>{candidate.entry.revision}</code></dd>
                    <dt>Resolved Git commit</dt><dd className="text-break"><code>{candidate.resolved_commit || 'Local source'}</code></dd>
                    <dt>After acceptance</dt><dd>{candidate.entry.enabled ? 'Enabled' : 'Disabled'}</dd>
                    <dt>Review expires</dt><dd><time dateTime={candidate.expires_at}>{new Date(candidate.expires_at).toLocaleString()}</time></dd>
                </dl>
                <p>Acceptance verifies the reviewed source and retains the complete skill directory and its resources.</p>
                <Form action="/v2/skills/accept" method="post">
                    {({ processing }) => <>
                        <input type="hidden" name="handle" value={candidate.handle} />
                        {skill && <input type="hidden" name="managed_id" value={skill.managed_id} />}
                        <div className="action-row">
                            <button type="submit" className="btn btn-primary" disabled={processing || blocked}>
                                {skill ? 'Accept update' : 'Install reviewed skill'}
                            </button>
                            <button type="button" className="btn btn-outline-secondary" onClick={() => setCandidate(undefined)}>Cancel review</button>
                        </div>
                    </>}
                </Form>
            </> : <form onSubmit={review} autoComplete="off" aria-describedby={error ? 'skill-review-error' : undefined}>
                <fieldset disabled={busy || blocked || conflict}>
                    {!skill && <>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="skill-source">Source</label>
                            <input className="form-control" id="skill-source" name="source" required maxLength={4096} aria-describedby="skill-source-hint" />
                            <p className="form-text" id="skill-source-hint">Use a local directory or Git repository accessible to the Balda host. The source field clears after submission.</p>
                        </div>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="skill-ref">Ref</label>
                            <input className="form-control" id="skill-ref" name="ref" maxLength={256} aria-describedby="skill-ref-hint" />
                            <p className="form-text" id="skill-ref-hint">Optional Git branch, tag or commit. Leave empty for local sources or the default branch.</p>
                        </div>
                        <div className="mb-3">
                            <label className="form-label" htmlFor="skill-path">Skill path</label>
                            <input className="form-control" id="skill-path" name="path" maxLength={4096} defaultValue="." aria-describedby="skill-path-hint" />
                            <p className="form-text" id="skill-path-hint">The relative directory containing <code>SKILL.md</code>.</p>
                        </div>
                    </>}
                    <div className="action-row">
                        <button type="submit" className="btn btn-primary">{skill ? 'Review update' : 'Review installation'}</button>
                        {!skill && <Link href={list} className="btn btn-outline-secondary">Cancel</Link>}
                    </div>
                </fieldset>
            </form>}
        </div>
    </section>;
}
