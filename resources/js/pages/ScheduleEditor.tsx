import { Link, useForm, usePage } from '@inertiajs/react';
import { type FormEvent } from 'react';
import Layout from '../Layout';
import { channelOf, DestinationSelect, type Destination } from '../Destination';
import type { ScheduleDetail } from './Schedule';

type Props = { connections: Destination[]; schedule?: ScheduleDetail; action: string; cancel: string };

function Editor({ connections, schedule, action, cancel }: Props) {
    const definition = schedule?.definition;
    const { data, setData, post, put, errors, processing } = useForm({
        id: schedule?.id ?? '',
        cron: schedule?.cron ?? '',
        report_to: definition?.report_to ?? '',
        integration_id: definition?.integration_id ?? '',
        content: definition?.content ?? '',
        keep_session: definition?.keep_session ?? false,
        expected_version: definition?.version ?? '',
    });
    const scheduleError = usePage().props.errors.schedule;
    function submit(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (processing) return;
        if (schedule) put(action, { preserveScroll: true });
        else post(action, { preserveScroll: true });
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
                    <button className="btn btn-primary" type="submit" disabled={processing}>
                        {processing ? 'Saving…' : 'Save schedule'}
                    </button>
                    <Link className="btn btn-outline-secondary" href={cancel}>Cancel</Link>
                </div>
            </div>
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
