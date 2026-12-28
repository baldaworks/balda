import { Form, Link, usePage } from '@inertiajs/react';
import { useRef, useState } from 'react';
import Layout from '../Layout';
import ConfirmAction from '../ConfirmAction';
import type { Connection } from './SSHConnections';

export default function SSHConnection({ list, connection: row }: { list: string; connection?: Connection }) {
    const path = '/ssh-connections' + (row ? '/' + encodeURIComponent(row.id) : '');
    const query = list.slice('/ssh-connections'.length);
    const { errors } = usePage().props;
    const [checked, setChecked] = useState(false);
    const key = useRef<HTMLTextAreaElement>(null);
    const clear = () => { if (key.current) key.current.value = ''; };
    function field(name: 'name' | 'host' | 'port' | 'user' | 'fingerprint', label: string, hint?: string) {
        return <div className={name === 'fingerprint' ? 'col-12' : 'col-md-6'}>
            <label className="form-label" htmlFor={'ssh-' + name}>{label}</label>
            <input className="form-control" id={'ssh-' + name} name={name} required
                type={name === 'port' ? 'number' : 'text'} min={name === 'port' ? 1 : undefined}
                max={name === 'port' ? 65535 : undefined} defaultValue={row?.[name] ?? (name === 'port' ? 22 : '')}
                aria-invalid={!!errors[name]} aria-describedby={'ssh-help-' + name} />
            <div id={'ssh-help-' + name} className={errors[name] ? 'invalid-feedback d-block' : 'form-text'}>{errors[name] || hint}</div>
        </div>;
    }
    return <Layout title={row ? row.name : 'Add SSH connection'}
        action={<Link href={list} className="btn btn-outline-secondary">All connections</Link>}>
        {errors.ssh && <div className="alert alert-danger" role="alert">{errors.ssh}</div>}
        {row && <section className="card form-card mb-4">
            <header className="card-header"><h2 className="card-title">Saved endpoint</h2></header>
            <div className="card-body">
                <dl className="fact-list text-break">
                    <dt>Login</dt><dd>{row.user}@{row.host} · {row.port}</dd>
                    <dt>Host fingerprint</dt><dd><code>{row.fingerprint}</code></dd>
                    <dt>Private key</dt><dd>{row.has_private_key ? 'Configured' : 'Missing'}</dd>
                    <dt>Providers</dt><dd>{row.provider_ids.join(', ') || (row.in_use ? 'Active session' : 'None')}</dd>
                </dl>
                <p>To change the endpoint, create another connection and reassign its providers.</p>
                {checked && <p role="status" className="alert alert-success">SSH login succeeded.</p>}
                <div className="action-row">
                    <Form method="post" action={path + '/check' + query}
                        onStart={() => setChecked(false)} onSuccess={() => setChecked(true)}>
                        {({ processing }) => <>
                            <input type="hidden" name="expected_version" value={row.version} />
                            <button className="btn btn-outline-primary" disabled={processing}>{processing ? 'Checking…' : 'Check saved login'}</button>
                        </>}
                    </Form>
                    <ConfirmAction danger disabled={row.in_use} action={path + '/delete' + query}
                        data={{ expected_version: row.version, confirm: 'true' }} label="Delete connection">
                        Delete {row.name} and its saved key?
                    </ConfirmAction>
                </div>
                {row.in_use && <p className="form-text">Remove provider references and close active sessions before deleting.</p>}
            </div>
        </section>}
        <Form className="card form-card" method="post" action={path + query} autoComplete="off"
            key={row?.version || 'create'} onFinish={clear} onBefore={() => setChecked(false)}>
            {({ processing }) => <>
                <header className="card-header"><h2 className="card-title">{row ? 'Edit connection' : 'Login details'}</h2></header>
                <fieldset className="card-body" disabled={processing}>
                    {row && <input type="hidden" name="expected_version" value={row.version} />}
                    <div className="row g-3">
                        {field('name', 'Name')}
                        {!row && <>{field('host', 'Host')}{field('user', 'SSH user')}{field('port', 'Port')}
                            {field('fingerprint', 'SHA256 host key fingerprint', 'Confirm the fingerprint independently with the host administrator.')}</>}
                        <div className="col-12">
                            <label className="form-label" htmlFor="ssh-key">{row ? 'Replacement private key' : 'Private key'}</label>
                            <textarea ref={key} name="private_key" className="form-control font-monospace" id="ssh-key" rows={5}
                                required={!row} autoComplete="off" spellCheck={false} aria-invalid={!!errors.private_key} aria-describedby="ssh-key-help" />
                            <div id="ssh-key-help" className={errors.private_key ? 'invalid-feedback d-block' : 'form-text'}>
                                {errors.private_key || (row ? 'Leave blank to keep the saved key.' : 'Use a dedicated SSH key without a passphrase.')}
                            </div>
                        </div>
                    </div>
                </fieldset>
                <footer className="card-footer form-actions mt-0">
                    <button className="btn btn-primary" disabled={processing}>Save connection</button>
                    <Link className="btn btn-outline-secondary" href={list}>Cancel</Link>
                </footer>
            </>}
        </Form>
    </Layout>;
}
