import { router } from '@inertiajs/react';
import { useState, type ReactNode } from 'react';
import { Confirm } from './Modal';

type Props = {
    action: string;
    data: Record<string, string>;
    label: string;
    children: ReactNode;
    disabled?: boolean;
    danger?: boolean;
    confirmLabel?: string;
};

export default function ConfirmAction({ action, data, label, children, disabled, danger, confirmLabel = label }: Props) {
    const [open, setOpen] = useState(false);
    const [busy, setBusy] = useState(false);
    function submit() {
        if (busy || disabled) return;
        setBusy(true);
        router.post(action, data, {
            onFinish: () => {
                setBusy(false);
                setOpen(false);
            },
        });
    }

    return <>
        <button type="button" className={danger ? 'btn btn-outline-danger' : 'btn btn-outline-primary'}
            aria-haspopup="dialog" disabled={disabled || busy} onClick={() => setOpen(true)}>
            {label}
        </button>
        {open && <Confirm title={label + '?'} confirmLabel={confirmLabel} danger={danger}
            busy={busy} onClose={() => setOpen(false)} onConfirm={submit}>
            <p className="text-break mb-0">{children}</p>
        </Confirm>}
    </>;
}
