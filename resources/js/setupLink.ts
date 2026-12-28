// Run before Inertia reads the initial URL. Never put the code in page props.
export function readSetupLink() {
    const { pathname, hash } = location;
    if (pathname !== '/setup' && pathname !== '/login') return '';
    if (!hash.startsWith('#token=') && pathname !== '/setup') return '';
    if (!hash) return '';
    try {
        history.replaceState(history.state, '', pathname + location.search);
    } catch {
        location.replace(pathname);
        return '';
    }
    return pathname === '/setup' ? /^#token=([A-Za-z0-9_-]{43})$/.exec(hash)?.[1] ?? '' : '';
}

export let initialCode = readSetupLink();
window.addEventListener('pagehide', forgetSetupLink, { once: true });
export function forgetSetupLink() {
    initialCode = '';
}
