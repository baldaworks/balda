import { Form, Link, usePoll } from '@inertiajs/react';
import { useEffect } from 'react';
import Layout from '../Layout';

const deviceMessages = {
    pending: 'Authorization is pending. If you lost the instructions, cancel this attempt and start again.',
    authorized: 'Authorization was saved. Open the connection to check tool availability.',
    denied: 'Authorization was denied. Open the connection to start again.',
    expired: 'This attempt expired. Open the connection to start again.',
    failed: 'Authorization could not complete. Open the connection to start again.',
};

export default function MCPDevice({ status, expiresAt, cancelPath, connectionPath }: {
    status: keyof typeof deviceMessages; expiresAt?: string; cancelPath?: string; connectionPath: string;
}) {
    const { start, stop } = usePoll(3500, { only: ['status'] }, { autoStart: false, background: 'pause', mode: 'rest' });
    useEffect(() => {
        if (status !== 'pending') return;
        start();
        return stop;
    }, [status, start, stop]);

    return <Layout title="Worker authorization status" action={<Link className="btn btn-outline-secondary" href={connectionPath}>Open connection</Link>}>
        <section className="card"><div className="card-body">
            <p role="status">{deviceMessages[status]}</p>
            {status === 'pending' && expiresAt && <p>Expires <time dateTime={expiresAt}>{new Date(expiresAt).toLocaleString()}</time>.</p>}
            {status === 'pending' && cancelPath && <Form method="post" action={cancelPath}>
                {({ processing }) => <button className="btn btn-outline-secondary" type="submit" disabled={processing}>Cancel authorization</button>}
            </Form>}
        </div></section>
    </Layout>;
}
