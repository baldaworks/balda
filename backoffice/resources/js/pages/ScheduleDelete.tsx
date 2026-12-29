import { Link, useForm, usePage } from '@inertiajs/react';
import Layout from '../Layout';
import type { ScheduleDetail } from './Schedule';

type Props = { schedule: ScheduleDetail; action: string; cancel: string };

function Confirmation({ schedule, action, cancel }: Props) {
    const form = useForm({
        expected_version: schedule.definition?.version ?? '',
        confirm: true,
    });
    const scheduleError = usePage().props.errors.schedule;
    return (
        <form onSubmit={event => {
            event.preventDefault();
            if (!form.processing) form.delete(action);
        }}>
            <div className="card-body">
                <p>Delete <strong>{schedule.id}</strong>? Run history is retained.</p>
                {scheduleError && <p className="alert alert-danger mb-0" role="alert">{scheduleError}</p>}
            </div>
            <footer className="card-footer action-row justify-content-end">
                <Link className="btn btn-outline-secondary" href={cancel}>Cancel</Link>
                <button className="btn btn-danger" type="submit" disabled={form.processing}>
                    {form.processing ? 'Deleting…' : 'Delete schedule'}
                </button>
            </footer>
        </form>
    );
}

export default function ScheduleDelete(props: Props) {
    return (
        <Layout title="Delete schedule">
            <section className="card">
                <Confirmation key={props.schedule.id + ':' + props.schedule.definition?.version} {...props} />
            </section>
        </Layout>
    );
}
