import { Link, useForm, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import type { ScheduleDetail } from './Schedule';

type Props = {
    schedule: ScheduleDetail;
    kind: 'selection' | 'runs';
    requestKey: string;
    action: string;
    cancel: string;
};

function ScheduleConfirmation({ schedule, kind, requestKey, action, cancel }: Props) {
    const disabled = schedule.state === 'disabled';
    const run = kind === 'runs';
    const label = run ? 'Run now' : disabled ? 'Enable schedule' : 'Disable schedule';
    const selection = {
        expected_version: schedule.definition?.version ?? '',
        enabled: disabled,
    };
    const form = useForm({
        ...selection,
        confirm: true,
        confirm_disabled: disabled,
        request_key: requestKey,
    });
    const error = usePage().props.errors.schedule;

    return (
        <form onSubmit={event => {
            event.preventDefault();
            if (!form.processing) form.post(action);
        }}>
            <div className="card-body">
                <p><strong>{schedule.id}</strong></p>
                {run && <p>This queues a single execution. The next scheduled time stays the same.</p>}
                {run && disabled && <p className="alert alert-warning">This schedule is disabled. Confirm to run it once.</p>}
                {error && <p className="alert alert-danger mb-0" role="alert">{error}</p>}
            </div>
            <footer className="card-footer action-row justify-content-end">
                <Link className="btn btn-outline-secondary" href={cancel}>Cancel</Link>
                <button className="btn btn-primary" type="submit" disabled={form.processing}>
                    {form.processing ? 'Submitting…' : label}
                </button>
            </footer>
        </form>
    );
}

export default function ScheduleAction(props: Props) {
    const { schedule, kind } = props;
    const label = kind === 'runs' ? 'Run now' : schedule.state === 'disabled' ? 'Enable schedule' : 'Disable schedule';
    return (
        <Layout title={label}>
            <section className="card">
                <ScheduleConfirmation key={[kind, schedule.id, schedule.state, schedule.definition?.version].join(':')} {...props} />
            </section>
        </Layout>
    );
}
