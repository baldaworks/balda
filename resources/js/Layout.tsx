import { Head, Link, usePage } from '@inertiajs/react';
import { useEffect, useRef, useState, type ReactNode } from 'react';

type Viewer = {
    username: string;
    navigation: {
        label: string;
        id: string;
        items: { label: string; href: string; icon: string }[];
    }[];
};

export default function Layout({ title, description, action, children }: {
    title: string; description?: string; action?: ReactNode; children: ReactNode;
}) {
    const { url, props: { viewer, serviceAccount } } = usePage<{ viewer?: Viewer; serviceAccount?: boolean }>();
    const currentPath = url.split('?')[0].replace(/\/$/, '') || '/';
    const matches = (href: string) => currentPath === href || (href !== '/' && currentPath.startsWith(href + '/'));
    const section = viewer?.navigation.find(group => group.items.some(item => matches(item.href)));
    const desktop = '(min-width: 992px)';
    const [wide, setWide] = useState(() => window.matchMedia(desktop).matches);
    const [expanded, setExpanded] = useState(wide);
    const button = useRef<HTMLButtonElement>(null);
    const sidebar = useRef<HTMLElement>(null);
    const brand = useRef<HTMLAnchorElement>(null);
    const drawerOpen = expanded && !wide;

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
    useEffect(() => {
        if (drawerOpen) brand.current?.focus();
    }, [drawerOpen]);

    function dismiss() {
        setExpanded(false);
        window.requestAnimationFrame(() => button.current?.focus());
    }

    return (
        <>
            <Head title={title + ' · Balda Backoffice'} />
            <a className="skip-link" href="#main-content" inert={drawerOpen}>
                Skip to main content
            </a>
            <div
                className="app-wrapper"
                onKeyDown={(e) => {
                    if (!drawerOpen) return;
                    if (e.key === 'Escape') dismiss();
                    if (e.key !== 'Tab') return;
                    const controls = sidebar.current?.querySelectorAll<HTMLElement>('a[href], button');
                    if (!controls?.length) return;
                    const first = controls[0];
                    const last = controls[controls.length - 1];
                    if (e.shiftKey && e.target === first) {
                        e.preventDefault();
                        last.focus();
                    } else if (!e.shiftKey && e.target === last) {
                        e.preventDefault();
                        first.focus();
                    }
                }}
            >
                <header className="app-header navbar navbar-expand" inert={drawerOpen}>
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
                            {viewer && <>
                                <span className="viewer" title={viewer.username}>
                                    <i aria-hidden="true" className="bi bi-person-circle me-1" />
                                    <strong>{viewer.username}</strong>
                                </span>
                                {!serviceAccount && <>
                                    <Link href="/account" className="btn btn-outline-secondary">
                                        <i aria-hidden="true" className="bi bi-person me-1" />Account
                                    </Link>
                                    <Link href="/logout" method="post" as="button" className="btn btn-outline-secondary">
                                        <i aria-hidden="true" className="bi bi-box-arrow-right me-1" />Sign out
                                    </Link>
                                </>}
                            </>}
                        </div>
                    </div>
                </header>
                <aside id="primary-sidebar" ref={sidebar} className="app-sidebar shadow" inert={!expanded}
                    role={drawerOpen ? 'dialog' : undefined} aria-modal={drawerOpen || undefined} aria-label="Navigation">
                    <div className="sidebar-brand">
                        <Link href="/" ref={brand} className="brand-link" onClick={() => { if (drawerOpen) dismiss(); }}>
                            <img className="brand-logo" src="/theme/baldaworks-logo.png" alt="" />
                            <span className="brand-text">Balda</span>
                        </Link>
                        {drawerOpen && <button type="button" className="btn btn-link text-white me-2"
                            aria-label="Close navigation" onClick={dismiss}>
                            <i aria-hidden="true" className="bi bi-x-lg" />
                        </button>}
                    </div>
                    <div className="sidebar-wrapper">
                        <nav aria-label="Primary navigation">
                            <ul className="nav sidebar-menu flex-column">
                                {viewer?.navigation.map(group => (
                                    <li key={group.id} className="nav-section">
                                        <h2 className="nav-section-title">{group.label}</h2>
                                        <ul className="nav flex-column">
                                            {group.items.map(item => {
                                                const active = matches(item.href);
                                                return (
                                                    <li className="nav-item" key={item.href}>
                                                        <Link href={item.href}
                                                            className={'nav-link' + (active ? ' active' : '')}
                                                            aria-current={active ? 'page' : undefined}
                                                            onClick={() => { if (!wide) dismiss(); }}>
                                                            <i aria-hidden="true" className={'nav-icon bi ' + item.icon} />
                                                            <p>{item.label}</p>
                                                        </Link>
                                                    </li>
                                                );
                                            })}
                                        </ul>
                                    </li>
                                ))}
                            </ul>
                        </nav>
                    </div>
                </aside>
                {drawerOpen && (
                    <button
                        type="button"
                        aria-hidden="true"
                        tabIndex={-1}
                        className="sidebar-overlay border-0"
                        onClick={dismiss}
                    />
                )}
                <div className="app-main" inert={drawerOpen}>
                    <main className="app-content" id="main-content" tabIndex={-1}>
                        <div className="container-fluid">
                            <header className="content-header">
                                <div>
                                    {section && <p className="section-kicker">{section.label}</p>}
                                    <h1>{title}</h1>
                                    {description && <p>{description}</p>}
                                </div>
                                {action && <div className="action-row">{action}</div>}
                            </header>
                            {children}
                        </div>
                    </main>
                </div>
                <footer className="app-footer" inert={drawerOpen}>
                    <span>Balda Backoffice</span>
                    <span className="d-none d-sm-inline">Internal operations</span>
                </footer>
            </div>
        </>
    );
}
