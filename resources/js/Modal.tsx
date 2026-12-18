import { Modal as BootstrapModal } from 'bootstrap';
import { type ReactNode, useEffectEvent, useId, useLayoutEffect, useRef } from 'react';
import { createPortal } from 'react-dom';

type ModalProps = {
    title: string;
    children: ReactNode;
    footer?: ReactNode;
    busy?: boolean;
    onClose: () => void;
};

// Mount only while open. Bootstrap owns the backdrop, keyboard and focus trap.
export function Modal({ title, children, footer, busy, onClose }: ModalProps) {
    const element = useRef<HTMLDivElement>(null);
    const titleId = useId();
    const beforeHide = useEffectEvent((event: Event) => {
        if (busy) event.preventDefault();
    });
    const afterHide = useEffectEvent(onClose);

    useLayoutEffect(() => {
        const node = element.current!;
        const trigger = document.activeElement;
        const instance = new BootstrapModal(node);
        node.addEventListener('hide.bs.modal', beforeHide);
        node.addEventListener('hidden.bs.modal', afterHide);
        instance.show();
        node.querySelector<HTMLElement>('[data-modal-focus]')?.focus();

        return () => {
            node.removeEventListener('hide.bs.modal', beforeHide);
            node.removeEventListener('hidden.bs.modal', afterHide);
            instance.hide();
            instance.dispose();
            if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus({ preventScroll: true });
        };
    }, []);

    return createPortal(
        <div ref={element} className="modal" tabIndex={-1} aria-labelledby={titleId}>
            <div className="modal-dialog modal-dialog-centered modal-dialog-scrollable">
                <div className="modal-content">
                    <div className="modal-header">
                        <h2 className="modal-title h5 text-break" id={titleId}>{title}</h2>
                        <button type="button" className="btn-close" aria-label="Close" data-bs-dismiss="modal" disabled={busy} />
                    </div>
                    <div className="modal-body">{children}</div>
                    {footer && <div className="modal-footer">{footer}</div>}
                </div>
            </div>
        </div>,
        document.body,
    );
}

type ConfirmProps = Omit<ModalProps, 'footer'> & {
    confirmLabel: string;
    onConfirm: () => void;
    danger?: boolean;
};

export function Confirm({ confirmLabel, onConfirm, danger, ...props }: ConfirmProps) {
    return <Modal {...props} footer={<>
        <button type="button" className="btn btn-outline-secondary" data-bs-dismiss="modal" data-modal-focus="" disabled={props.busy}>Cancel</button>
        <button type="button" className={danger ? 'btn btn-danger' : 'btn btn-primary'} onClick={onConfirm} disabled={props.busy}>
            {confirmLabel}
        </button>
    </>} />;
}
