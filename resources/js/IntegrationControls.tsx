import { Form, Link, router, usePage } from '@inertiajs/react';
import Tooltip from 'bootstrap/js/dist/tooltip';
import { useEffect, useRef } from 'react';

export const root = '/v2/integrations';
export const transports = { telegram: 'Telegram', slackagent: 'Slack Agent', mattermost: 'Mattermost', zulip: 'Zulip' };
export const transportIcons = { telegram: 'telegram', slackagent: 'slack', mattermost: 'chat-dots', zulip: 'chat-square-text' };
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

function attachTooltip(button: HTMLElement | null) {
    if (!button) return;
    const tooltip = new Tooltip(button, {
        container: document.body,
        title: () => button.textContent ?? '',
        animation: false,
    });
    const hide = () => tooltip.hide();
    button.addEventListener('click', hide);
    return () => {
        button.removeEventListener('click', hide);
        tooltip.dispose();
    };
}

export function Actions({ item, query, detail = false }: { item: Connection; query: string; detail?: boolean }) {
    const tooltip = detail ? undefined : attachTooltip;
    const dialog = useRef<HTMLDialogElement>(null);
    const path = root + '/' + item.id;
    const params = new URLSearchParams(query);
    if (detail) params.set('detail', '1');
    const suffix = params.size ? '?' + params : '';
    const revision = { expected_version: item.version };
    function action(label: string, icon: string) {
        return <>
            <i className={'bi bi-' + icon} aria-hidden="true" />
            <span className={detail ? '' : 'visually-hidden'}>{label}</span>
        </>;
    }
    function mutation(endpoint: string, label: string, icon: string, data = {}) {
        return <Form action={path + endpoint + suffix} method="post" transform={() => ({ ...revision, ...data })} options={{ preserveScroll: true }}>
            {({ processing }) => <button ref={tooltip} className="btn connection-button" disabled={processing}>{action(label, icon)}</button>}
        </Form>;
    }
    return <div className={'action-row connection-actions' + (detail ? ' connection-detail' : '')}>
        <Link ref={tooltip} className="btn connection-button" href={path + '/edit' + (query ? '?' + query : '')}>{action('Edit', 'pencil')}</Link>
        {item.status === 'Error' && mutation('/retry', 'Retry', 'arrow-clockwise')}
        {mutation('/selection', item.enabled ? 'Disable' : 'Enable', item.enabled ? 'pause-fill' : 'play-fill', { enabled: !item.enabled })}
        <button ref={tooltip} type="button" className="btn connection-button connection-delete" onClick={() => dialog.current?.showModal()}>{action('Delete', 'trash3')}</button>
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
