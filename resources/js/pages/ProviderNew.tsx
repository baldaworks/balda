import { useState } from 'react';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import ProviderEditor, { type ProviderType } from '../ProviderEditor';

export default function ProviderNew({ types, version }: { types: ProviderType[]; version: string }) {
    const [selected, setSelected] = useState('');
    const driver = types.find(type => type.type === selected);
    return (
        <Layout title="Add provider" action={<Link href="/providers" className="btn btn-outline-secondary">All providers</Link>}>
            <section className="card form-card">
                <div className={driver ? 'card-body border-bottom' : 'card-body'}>
                    <label className="form-label" htmlFor="provider-type">Provider type</label>
                    <select id="provider-type" className="form-select" value={selected} onChange={e => setSelected(e.target.value)}>
                        <option value="">Select a provider type</option>
                        {types.map(type => <option key={type.type} value={type.type}>{type.type}</option>)}
                    </select>
                </div>
                {driver && <ProviderEditor driver={driver} version={version} key={driver.type} />}
            </section>
        </Layout>
    );
}
