import { Head, Link, usePage } from '@inertiajs/react';
import type { ReactNode } from 'react';

export default function Layout({ title, children }: { title: string; children: ReactNode }) {
    const { url } = usePage();
    return (
        <>
            <Head title={title + ' · Balda Backoffice'} />
            <aside>
                <strong>Balda Backoffice</strong>
                <nav aria-label="Main navigation">
                    {[
                        ['/', 'Overview'],
                        ['/schedules', 'Schedules'],
                    ].map(([href, label]) => (
                        <Link
                            key={href}
                            href={href}
                            aria-current={(href === '/' ? url === '/' : url.startsWith(href)) ? 'page' : undefined}
                        >
                            {label}
                        </Link>
                    ))}
                </nav>
            </aside>
            <main>
                <header>
                    <small>Local preview · Sample data</small>
                    <h1>{title}</h1>
                </header>
                {children}
            </main>
        </>
    );
}
