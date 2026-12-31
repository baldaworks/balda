export type JobProvider = { id: string; label: string };

export function unavailableProvider(providers: JobProvider[], id: string) {
    return id !== '' && !providers.some(provider => provider.id === id);
}

export default function JobProviderSelect({ providers, value, unavailable, onChange, error, automatic = 'Automatic' }: {
    providers: JobProvider[]; value: string; unavailable: boolean; onChange: (id: string) => void; error?: string; automatic?: string;
}) {
    const issue = unavailable ? 'Choose an available provider or the default.' : error;
    return <div className="col-12">
        <label className="form-label" htmlFor="job-provider">Provider</label>
        <select className={'form-select' + (issue ? ' is-invalid' : '')} id="job-provider" name="provider_id"
            value={value} onChange={event => onChange(event.target.value)}
            aria-invalid={!!issue} aria-describedby={issue ? 'job-provider-error' : undefined}>
            <option value="">{automatic}</option>
            {unavailable && <option value={value} disabled>{value} (unavailable)</option>}
            {providers.map(provider => <option key={provider.id} value={provider.id}>{provider.label}</option>)}
        </select>
        {issue && <div className="invalid-feedback" id="job-provider-error" role="alert">{issue}</div>}
        {value.length > 20 && <div className="form-text text-break d-lg-none">{value}</div>}
    </div>;
}
