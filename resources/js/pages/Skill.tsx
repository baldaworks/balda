import { Form, Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import SkillReview, { SkillCatalogStatus, type SkillMetadata, type SkillRow } from '../SkillReview';

function SkillChange({ skill, state, operation }: { skill: SkillRow; state: string; operation: 'enable' | 'disable' | 'remove' }) {
    const title = { enable: 'Enable skill', disable: 'Disable skill', remove: 'Remove skill' }[operation];
    return <Form action={'/v2' + skill.detail_path + '/selection'} method="post">
        {({ processing }) => <>
            <input name="expected_state" type="hidden" value={state} />
            <input name="operation" type="hidden" value={operation} />
            {operation !== 'enable' && <div className="form-check mb-2">
                <label className="form-check-label">
                    <input type="checkbox" className="form-check-input" name="confirm" value="true" required />
                    {operation === 'disable' ? 'Confirm disabling this skill' : 'Confirm removing this skill'}
                </label>
            </div>}
            <button type="submit" className={'btn ' + (operation === 'remove' ? 'btn-outline-danger' : 'btn-outline-primary')}
                disabled={processing}>{title}</button>
        </>}
    </Form>;
}

export default function Skill({ skill: row, metadata, list, csrf }: {
    skill?: SkillRow; metadata: SkillMetadata; list: string; csrf: string;
}) {
    const { skill, conflict } = usePage().props.errors;
    const blocked = metadata.pending || !!conflict;
    return <Layout title={row ? row.name : 'Install skill'} action={<Link href={list} className="btn btn-outline-secondary">All skills</Link>}>
        {(skill || conflict) && <div role="alert" className="alert alert-danger">
            <p className="mb-0">{conflict || skill}</p>{conflict && <a href={row ? '/v2' + row.detail_path : '/v2/skills/install'}>Reopen current skill</a>}
        </div>}
        <SkillCatalogStatus metadata={metadata} />
        {row && <section className="card mb-4">
            <header className="card-header"><h2 className="card-title">Skill details</h2></header>
            <div className="card-body">
                {row.description && <p className="text-break">{row.description}</p>}
                <dl className="fact-list">
                    <dt>Source</dt><dd>{row.source_label}</dd>
                    <dt>Contribution ID</dt><dd className="text-break"><code>{row.qualified_id}</code></dd>
                    <dt>Ownership</dt><dd>{row.ownership}</dd>
                    <dt>State</dt><dd>{row.pending ? 'Recovery pending' : row.enabled ? 'Enabled' : 'Disabled'}</dd>
                    <dt>Current revision</dt><dd className="text-break"><code>{row.current_revision || '—'}</code></dd>
                    <dt>Desired revision</dt><dd className="text-break"><code>{row.revision || '—'}</code></dd>
                </dl>
                {row.plugin_path && <Link href={'/v2' + row.plugin_path}>Open owning plugin</Link>}
            </div>
        </section>}
        {(!row || (row.managed_id && !blocked)) && <SkillReview
            key={(row?.managed_id ?? 'install') + ':' + metadata.expected_state}
            skill={row} metadata={metadata} csrf={csrf} list={list} blocked={blocked} />}
        {row?.managed_id && !blocked && <section className="card">
            <header className="card-header"><h2 className="card-title">Availability</h2></header>
            <div className="card-body">
                <p>Changes apply to new and reset sessions. Existing sessions retain their selected versions.</p>
                <div className="action-row">
                    <SkillChange skill={row} state={metadata.expected_state} operation={row.enabled ? 'disable' : 'enable'} />
                    <SkillChange skill={row} state={metadata.expected_state} operation="remove" />
                </div>
            </div>
        </section>}
    </Layout>;
}
