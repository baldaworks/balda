import { useState } from 'react';
import type { ProviderType } from './ProviderEditor';

function commandText(args: string[]) {
    return args.map(arg => /^[\w.@/+:-]+$/.test(arg) ? arg : "'" + arg.replaceAll("'", "'\"'\"'") + "'").join(' ');
}

export function AgentLaunch({ driver, initialSSH, initialPath, ssh, registry }: {
    driver: ProviderType; initialSSH: string; initialPath: string;
    ssh: string; registry: string;
}) {
    const resolve = (args?: string[]) => (args || []).map(arg => arg === 'REGISTRY_ID' ? registry || '<registry-id>' : arg);
    const installed = resolve(driver.installed_command);
    const custom = driver.custom_binaries || [];
    const automatic = resolve(driver.automatic_command);
    const [paths, setPaths] = useState<Record<string, string>>({ [initialSSH]: initialPath || custom[0] || '' });
    const binary = paths[ssh] || custom[0] || '';
    const setBinary = (value: string) => setPaths({ ...paths, [ssh]: value });
    const choice = installed.length > 0 && commandText(automatic) !== commandText(installed);
    const args = binary ? [binary, ...installed.slice(1)] : automatic;
    return <div className="col-12" data-launch="">
        <label className="form-label" htmlFor="provider-command">Command</label>
        <output id="provider-command" className="form-control bg-body-tertiary font-monospace text-break">{commandText(args)}</output>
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
            {choice && !binary && <div className="form-text">Requires npx on the selected host. The first run may download the package.</div>}
            {(!choice || binary) && <label className="d-block mt-2">Binary path
                <input className="form-control" value={binary === installed[0] ? '' : binary} placeholder={installed[0]}
                    maxLength={1024} autoComplete="off" spellCheck={false} aria-label="Binary path"
                    onChange={e => setBinary(e.target.value || (choice ? installed[0] : ''))} />
                <span className="form-text">Leave blank to find {installed[0]} on PATH or enter its absolute path on this host.</span>
            </label>}
        </details>}
    </div>;
}
