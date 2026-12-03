import { Head, Link, usePage } from '@inertiajs/react';
import { useEffect, useRef, useState, type ReactNode } from 'react';

const navigation = [
    { group: 'Overview', label: 'Overview', href: '/v2', icon: 'bi-speedometer2' },
    { group: 'Operations', label: 'Schedules', href: '/v2/schedules', icon: 'bi-calendar3' },
];

export default function Layout({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
    const { url } = usePage();
    const desktop = '(min-width: 992px)';
    const [wide, setWide] = useState(() => window.matchMedia(desktop).matches);
    const [expanded, setExpanded] = useState(wide);
    const button = useRef<HTMLButtonElement>(null);

    useEffect(() => {
        const media = window.matchMedia(desktop);
        function resize() {
            setWide(media.matches);
            setExpanded(media.matches);
        }
        media.addEventListener('change', resize);
        return () => media.removeEventListener('change', resize);
    }, []);
    useEffect(() => {
        document.body.classList.toggle('sidebar-open', expanded && !wide);
        document.body.classList.toggle('sidebar-collapse', !expanded);
        return () => document.body.classList.remove('sidebar-open', 'sidebar-collapse');
    }, [expanded, wide]);
    function dismiss() {
        setExpanded(false);
        button.current?.focus();
    }

    return (
        <>
            <Head title={title + ' · Balda Backoffice'} />
            <a className="skip-link" href="#main-content">
                Skip to main content
            </a>
            <div
                className="app-wrapper"
                onKeyDown={(e) => {
                    if (e.key === 'Escape' && expanded && !wide) dismiss();
                }}
            >
                <header className="app-header navbar navbar-expand">
                    <div className="container-fluid">
                        <button
                            ref={button}
                            type="button"
                            className="nav-link btn btn-link sidebar-toggle"
                            aria-label="Toggle navigation"
                            aria-controls="primary-sidebar"
                            aria-expanded={expanded}
                            onClick={() => setExpanded(!expanded)}
                        >
                            <i aria-hidden="true" className="bi bi-list" />
                        </button>
                        <div className="viewer-actions ms-auto">
                            <Link href="/v2/logout" method="post" as="button" className="btn btn-outline-secondary">Sign out</Link>
                        </div>
                    </div>
                </header>
                <aside id="primary-sidebar" className="app-sidebar shadow" inert={!expanded}>
                    <div className="sidebar-brand">
                        <Link href="/v2" className="brand-link">
                            <img className="brand-logo" src="/v2/theme/baldaworks-logo.png" alt="" />
                            <span className="brand-text">Balda</span>
                        </Link>
                    </div>
                    <div className="sidebar-wrapper">
                        <nav aria-label="Primary navigation">
                            <ul className="nav sidebar-menu flex-column">
                                {navigation.map((item) => {
                                    const active =
                                        item.href === '/v2'
                                            ? url.split('?')[0].replace(/\/$/, '') === '/v2'
                                            : url.split('?')[0].startsWith(item.href);
                                    return (
                                        <li className="nav-section" key={item.href}>
                                            <h2 className="nav-section-title">{item.group}</h2>
                                            <ul className="nav flex-column">
                                                <li className="nav-item">
                                                    <Link
                                                        href={item.href}
                                                        className={'nav-link' + (active ? ' active' : '')}
                                                        aria-current={active ? 'page' : undefined}
                                                        onClick={() => {
                                                            if (!wide) setExpanded(false);
                                                        }}
                                                    >
                                                        <i aria-hidden="true" className={'nav-icon bi ' + item.icon} />
                                                        <p>{item.label}</p>
                                                    </Link>
                                                </li>
                                            </ul>
                                        </li>
                                    );
                                })}
                            </ul>
                        </nav>
                    </div>
                </aside>
                {expanded && !wide && (
                    <button
                        type="button"
                        aria-label="Close navigation"
                        className="sidebar-overlay border-0"
                        onClick={dismiss}
                    />
                )}
                <div className="app-main">
                    <main className="app-content" id="main-content" tabIndex={-1}>
                        <div className="container-fluid">
                            <header className="content-header">
                                <div>
                                    <h1>{title}</h1>
                                </div>
                                {action && <div className="action-row">{action}</div>}
                            </header>
                            {children}
                        </div>
                    </main>
                </div>
                <footer className="app-footer">
                    <span>Balda Backoffice</span>
                    <span className="d-none d-sm-inline">Internal operations</span>
                </footer>
            </div>
        </>
    );
}
