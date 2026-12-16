import { usePage } from '@inertiajs/react';
import { useState } from 'react';
import { transports, type Connection } from './IntegrationControls';

export type Destination = Pick<Connection, 'id' | 'channel_type' | 'display_name'>;

export function channelOf(locator: string) {
    const text = locator.trim();
    const prefix = text.slice(0, text.indexOf(':'));
    return text.includes(':') && Object.prototype.hasOwnProperty.call(transports, prefix) ? prefix : '';
}

export function IntegrationID({ id }: { id?: string }) {
    return id ? <div className="small text-body-secondary text-break">Integration <code>{id}</code></div> : null;
}

export function DestinationSelect({ locator, connections, value, onChange }: {
    locator: string; connections: Destination[]; value: string; onChange: (id: string) => void;
}) {
    const error = usePage().props.errors.integration_id;
    const channel = channelOf(locator);
    if (!channel) return null;
    const options = connections.filter(item => item.channel_type === channel);
    const selected = options.find(item => item.id === value);
    const unavailable = value && !selected;
    return <div className="col-12">
        <label className="form-label" htmlFor="destination-integration">Integration</label>
        <select className="form-select" id="destination-integration" name="integration_id" required
            value={unavailable ? '' : value} onChange={event => onChange(event.target.value)}
            aria-describedby="destination-hint" aria-invalid={!!error || !!unavailable}>
            <option value="">Choose an integration</option>
            {options.map(item => <option key={item.id} value={item.id}>{item.display_name} · {item.id}</option>)}
        </select>
        <div className="form-text text-break" id="destination-hint">
            {error && <div role="alert" className="text-danger">{error}</div>}
            {unavailable && <div role="alert">Integration {value} is unavailable. Choose a new destination.</div>}
            {!options.length && 'No enabled integrations for this transport.'}
            {selected && <span className="d-lg-none">{selected.display_name} · {value}</span>}
        </div>
    </div>;
}

export function AliasDestination({ initial, id, connections, invalid }: {
    initial: string; id: string; connections: Destination[]; invalid: boolean;
}) {
    const [locator, setLocator] = useState(initial);
    const [selected, setSelected] = useState(id);
    return <>
        <div className="col-md-6">
            <label className="form-label" htmlFor="alias-locator">Public locator</label>
            <input id="alias-locator" name="locator_ref" className="form-control" value={locator}
                onChange={event => {
                    if (channelOf(event.target.value) !== channelOf(locator)) setSelected('');
                    setLocator(event.target.value);
                }}
                required maxLength={512} placeholder="telegram:-1003953132277:0"
                aria-describedby={invalid ? 'alias-locator-hint alias-form-error' : 'alias-locator-hint'} />
            <p className="form-text" id="alias-locator-hint">Use <code>&lt;channel_type&gt;:&lt;address_key&gt;</code>. The address can be created later.</p>
        </div>
        <DestinationSelect locator={locator} connections={connections} value={selected} onChange={setSelected} />
    </>;
}
