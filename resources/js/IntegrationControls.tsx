import { Form, Link, router, usePage } from '@inertiajs/react';
import { useEffect, useRef } from 'react';

export const root = '/v2/integrations';
export const transports = { telegram: 'Telegram', slackagent: 'Slack Agent', mattermost: 'Mattermost', zulip: 'Zulip' };
export type Transport = keyof typeof transports;
export type Connection = {
    id: string; channel_type: Transport; display_name: string; version: string; enabled: boolean;
    status: 'Connecting' | 'Connected' | 'Disabled' | 'Error'; failure_code: string;
    endpoints: { name: string; url: string }[];
    settings: {
        mode?: string; formatting?: string; plan_updates?: boolean; direct?: boolean; groups?: boolean;
        include_private_channels?: boolean; enable_streaming?: boolean; suggested_prompts?: boolean;
        server_url?: string; bot_user_id?: string; bot_username?: string; commands_enabled?: boolean; bot_email?: string;
    };
};

export function useConnectionStatus(pending: boolean) {
    useEffect(() => {
        if (!pending) return;
        const timer = window.setInterval(() => {
            if (!document.hidden) router.reload({ only: ['item', 'rows', 'total', 'previous', 'next'] });
        }, 2500);
        return () => window.clearInterval(timer);
    }, [pending]);
}

export function Status({ status }: Pick<Connection, 'status'>) {
    const tone = { Connected: 'success', Connecting: 'info', Disabled: 'neutral', Error: 'danger' };
    return <span role="status" className={'status-chip status-chip--' + tone[status]}>{status}</span>;
}

export function IntegrationError() {
    const message = Object.values(usePage().props.errors)[0];
    return message ? <p role="alert" className="alert alert-danger">{message}</p> : null;
}

export function Actions({ item, query, detail = false }: { item: Connection; query: string; detail?: boolean }) {
    const dialog = useRef<HTMLDialogElement>(null);
    const path = root + '/' + item.id;
    const params = new URLSearchParams(query);
    if (detail) params.set('detail', '1');
    const suffix = params.size ? '?' + params : '';
    const revision = { expected_version: item.version };
    function mutation(endpoint: string, label: string, data = {}) {
        return <Form action={path + endpoint + suffix} method="post" transform={() => ({ ...revision, ...data })} options={{ preserveScroll: true }}>
            {({ processing }) => <button className="btn btn-link p-0" disabled={processing}>{label}</button>}
        </Form>;
    }
    return <div className="action-row connection-actions">
        <Link href={path + '/edit' + (query ? '?' + query : '')}>Edit</Link>
        {item.status === 'Error' && mutation('/retry', 'Retry')}
        {mutation('/selection', item.enabled ? 'Disable' : 'Enable', { enabled: !item.enabled })}
        <button type="button" className="btn btn-link text-danger p-0" onClick={() => dialog.current?.showModal()}>Delete</button>
        <dialog ref={dialog} className="connection-dialog" aria-labelledby={'delete-' + item.id}>
            <h2 className="h5" id={'delete-' + item.id}>Delete {item.display_name}?</h2>
            <p>Messages will stop. Existing schedules and aliases will keep their original destination.</p>
            <Form action={path + '/delete' + suffix} method="post" transform={() => ({ ...revision, confirm: true })}
                onFinish={() => dialog.current?.close()} className="action-row justify-content-end">
                {({ processing }) => <>
                    <button type="button" className="btn btn-outline-secondary" onClick={() => dialog.current?.close()}>Cancel</button>
                    <button disabled={processing} className="btn btn-danger">Delete integration</button>
                </>}
            </Form>
        </dialog>
    </div>;
}
