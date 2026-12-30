import { Link } from '@inertiajs/react';
import { useState } from 'react';
import type { ProviderType, SSHOption } from './ProviderEditor';

export function commandText(args: string[]) {
    return args.map(arg => /^[\w.@/+:-]+$/.test(arg) ? arg : "'" + arg.replaceAll("'", "'\"'\"'") + "'").join(' ');
}

export function AgentLaunch({ driver, connections, initialSSH, initialPath, ssh, select, registry }: {
    driver: ProviderType; connections: SSHOption[]; initialSSH: string; initialPath: string;
    ssh: string; select: (id: string) => void; registry: string;
}) {
    const installed = driver.installed_command || [];
    const custom = driver.custom_binaries || [];
    const automatic = (driver.automatic_command || []).map(arg => arg === 'REGISTRY_ID' ? registry || '<registry-id>' : arg);
    const [paths, setPaths] = useState<Record<string, string>>({ [initialSSH]: initialPath || custom[0] || '' });
    const binary = paths[ssh] || '';
    const setBinary = (value: string) => setPaths({ ...paths, [ssh]: value });
    const choice = !ssh && installed.length > 0 && commandText(automatic) !== commandText(installed);
    const hosts = [
        ...(!initialSSH ? [{ id: '', name: 'Local · Balda Core' }] : []),
        ...(driver.supports_ssh ? connections.map(c => ({ id: c.id, name: 'SSH · ' + c.name })) : []),
    ];
    return <div className="col-12" data-launch="">
        <fieldset className="border-0 p-0 mb-0">
            <legend className="form-label fs-6">Run on</legend>
            <div className="list-group">
                {hosts.map(host => {
                    const path = paths[host.id];
                    const args = path ? [path, ...installed.slice(1)] : host.id ? installed : automatic;
                    return <label key={host.id} className="list-group-item list-group-item-action d-flex align-items-center gap-2">
                        <input type="radio" className="form-check-input m-0 flex-shrink-0" name="ssh_connection_id"
                            value={host.id} checked={host.id === ssh} onChange={() => select(host.id)} required />
                        <span className="d-flex flex-grow-1 flex-column flex-sm-row flex-wrap align-items-sm-center justify-content-between gap-1 text-break">
                            <span>{host.name}</span>
                            <code className="text-body text-break" data-command={host.id === ssh ? 'selected' : undefined}>{commandText(args)}</code>
                        </span>
                    </label>;
                })}
            </div>
        </fieldset>
        {driver.supports_ssh && <Link className="form-text" href={connections.length ? '/ssh-connections' : '/ssh-connections?new=1'}>
            {connections.length ? 'Manage SSH connections' : 'Add an SSH connection'}
        </Link>}
        <input type="hidden" name="binary_path" value={binary} />
        {!!custom.length && <label className="d-block mt-2">Binary path
            <select className="form-select" value={binary} onChange={e => setBinary(e.target.value)}>
                {custom.map(path => <option key={path}>{path}</option>)}
            </select>
        </label>}
        {!!installed.length && <details className="mt-2" key={ssh} open={!!binary || undefined}>
            <summary className="text-primary">Launch settings</summary>
            {choice && <label className="form-check mt-2">
                <input type="checkbox" className="form-check-input" checked={!!binary}
                    onChange={e => setBinary(e.target.checked ? installed[0] : '')} />
                Use installed binary
            </label>}
            {(!choice || binary) && <label className="d-block mt-2">Binary path
                <input className="form-control" value={binary === installed[0] ? '' : binary} placeholder={installed[0]}
                    maxLength={1024} autoComplete="off" spellCheck={false} aria-label="Binary path"
                    onChange={e => setBinary(e.target.value || (choice ? installed[0] : ''))} />
                <span className="form-text">Leave blank to find {installed[0]} on PATH or enter its absolute path on this host.</span>
            </label>}
        </details>}
    </div>;
}
