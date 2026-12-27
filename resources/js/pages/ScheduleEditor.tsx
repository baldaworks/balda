import { Link, useForm, usePage } from '@inertiajs/react';
import { type FormEvent, useRef, useState } from 'react';
import Layout from '../Layout';
import { channelOf, DestinationSelect, type Destination } from '../Destination';
import JobProviderSelect, { type JobProvider, unavailableProvider } from '../JobProviderSelect';
import { Confirm } from '../Modal';
import type { ScheduleDetail } from './Schedule';

type Props = { connections: Destination[]; providers: JobProvider[]; schedule?: ScheduleDetail; action: string; cancel: string };

function Editor({ connections, providers, schedule, action, cancel }: Props) {
    const definition = schedule?.definition;
    const originalProvider = definition?.provider_id ?? '';
    const [confirming, setConfirming] = useState(false);
    const pending = useRef(false);
    const { data, setData, post, put, transform, errors, clearErrors, processing } = useForm({
        id: schedule?.id ?? '',
        cron: schedule?.cron ?? '',
        provider_id: originalProvider,
        report_to: definition?.report_to ?? '',
        integration_id: definition?.integration_id ?? '',
        content: definition?.content ?? '',
        keep_session: definition?.keep_session ?? false,
        expected_version: definition?.version ?? '',
    });
    const scheduleError = usePage().props.errors.schedule;
    const unavailable = unavailableProvider(providers, data.provider_id);
    const changesSession = definition?.keep_session && originalProvider !== data.provider_id;

    function save() {
        if (pending.current || unavailable) return;
        if (changesSession && !confirming) {
            setConfirming(true);
            return;
        }
        pending.current = true;
        const options = {
            preserveScroll: true,
            onFinish: () => {
                pending.current = false;
                setConfirming(false);
            },
        };
        if (schedule) {
            transform(fields => changesSession ? { ...fields, confirm_session_reset: true } : fields);
            put(action, options);
        } else {
            post(action, options);
        }
    }

    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (!confirming) save();
    }

    return (
        <form onSubmit={submit} aria-describedby={scheduleError ? 'schedule-error' : undefined}>
            <div className="card-body">
                <div className="row g-3">
                    {scheduleError && <div className="col-12">
                        <p className="alert alert-danger mb-0" id="schedule-error" role="alert">{scheduleError}</p>
                    </div>}
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="schedule-id">Schedule ID</label>
                        <input className="form-control" id="schedule-id" name="id" value={data.id}
                            readOnly={!!schedule} required maxLength={64} pattern="[a-z0-9][a-z0-9_\x2d]{0,63}"
                            aria-invalid={!!errors.id} aria-describedby={errors.id ? 'schedule-id-error' : undefined}
                            onChange={e => setData('id', e.target.value)} />
                        {errors.id && <p className="text-danger mb-0 mt-1" id="schedule-id-error" role="alert">{errors.id}</p>}
                    </div>
                    <div className="col-md-6">
                        <label className="form-label" htmlFor="schedule-cron">Cron (UTC)</label>
                        <input className="form-control" id="schedule-cron" name="cron" value={data.cron}
                            required maxLength={128} placeholder="0 9 * * *" aria-invalid={!!errors.cron}
                            aria-describedby="schedule-cron-hint" onChange={e => setData('cron', e.target.value)} />
                        <div className="form-text" id="schedule-cron-hint">{errors.cron || 'Five fields, in UTC.'}</div>
                    </div>
                    <div className="col-12">
                        <label className="form-label" htmlFor="schedule-report-to">Report to (optional)</label>
                        <input className="form-control" id="schedule-report-to" name="report_to" value={data.report_to}
                            maxLength={512} aria-invalid={!!errors.report_to} aria-describedby="schedule-report-to-hint"
                            onChange={e => setData({ ...data, report_to: e.target.value,
                                integration_id: channelOf(e.target.value) === channelOf(data.report_to) ? data.integration_id : '' })} />
                        <div className="form-text" id="schedule-report-to-hint">{errors.report_to || 'Public locator or managed alias.'}</div>
                    </div>
                    <DestinationSelect connections={connections} locator={data.report_to} value={data.integration_id}
                        onChange={id => setData('integration_id', id)} />
                    <JobProviderSelect providers={providers} value={data.provider_id} unavailable={unavailable} error={errors.provider_id}
                        onChange={id => {
                            clearErrors('provider_id');
                            setData('provider_id', id);
                        }} />
                    <div className="col-12">
                        <div className="form-check">
                            <input className="form-check-input" id="schedule-keep-session" name="keep_session"
                                type="checkbox" checked={data.keep_session} onChange={e => setData('keep_session', e.target.checked)} />
                            <label className="form-check-label" htmlFor="schedule-keep-session">Keep session across runs</label>
                        </div>
                    </div>
                    <div className="col-12">
                        <label className="form-label" htmlFor="schedule-content">Content</label>
                        <textarea className="form-control" id="schedule-content" name="content" rows={5}
                            required maxLength={16384} value={data.content} aria-invalid={!!errors.content}
                            aria-describedby={errors.content ? 'schedule-content-error' : undefined}
                            onChange={e => setData('content', e.target.value)} />
                        {errors.content && <p className="text-danger mb-0 mt-1" id="schedule-content-error" role="alert">{errors.content}</p>}
                    </div>
                </div>
                <div className="form-actions">
                    <button className="btn btn-primary" type="submit" disabled={processing || unavailable}
                        aria-haspopup={changesSession ? 'dialog' : undefined}>
                        {processing ? 'Saving…' : 'Save schedule'}
                    </button>
                    <Link className="btn btn-outline-secondary" href={cancel}>Cancel</Link>
                </div>
            </div>
            {confirming && <Confirm title="Start a new session?" confirmLabel="Save changes" busy={processing}
                onClose={() => setConfirming(false)} onConfirm={save}>
                <p className="mb-0">The current run will finish with the previous provider. The next run will start with a clean session. Run history is kept.</p>
            </Confirm>}
        </form>
    );
}

export default function ScheduleEditor(props: Props) {
    const { schedule } = props;
    const title = schedule ? 'Edit schedule' : 'Add schedule';
    return (
        <Layout title={title}>
            <section className="card">
                <header className="card-header">
                    <h2 className="card-title">{schedule ? 'Schedule definition' : 'New schedule'}</h2>
                </header>
                <Editor key={schedule ? schedule.id + ':' + schedule.definition?.version : 'new'} {...props} />
            </section>
        </Layout>
    );
}
