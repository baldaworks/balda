const assert = require('node:assert/strict');

module.exports = async function checkMCPAuthorization(page, origin, width) {
    // Keep the production asset bundle and simulate Inertia props and responses
    // only within this browser. No MCP server or identity provider is contacted.
    const shell = await (await page.request.get(origin + '/')).text();
    const payload = /(<script data-page="app" type="application\/json">)([\s\S]*?)(<\/script>)/;
    const seed = JSON.parse(shell.match(payload)[2]);
    const connectionPath = '/mcp/connections/demo';
    const redirect = origin + '/authorize#one-time-test-link';
    const pollPath = '/mcp/oauth/attempts/test/status';
    const expiresAt = new Date(Date.now() + 60000).toISOString();
    const base = { connectionPath, cancelPath: '/mcp/oauth/attempts/test/cancel', expiresAt };
    const props = { errors: {}, authorizationEnabled: true, providerChoices: [], list: '/mcp', csrf: 'test-csrf' };
    let status = 'pending';
    let calls = 0;
    let unsupported = false;
    let attempt;
    await page.route(origin + '/mcp/**', async route => {
        const request = route.request();
        let url = new URL(request.url()).pathname;
        if (url === base.cancelPath) {
            assert.equal(request.method(), 'POST');
            url = connectionPath;
        }
        if (url === '/mcp/oauth/attempts') {
            calls++;
            assert.equal(request.headers()['x-csrf-token'], props.csrf);
            const body = request.postDataJSON();
            if (body.flow === 'browser') {
                if (calls === 1) assert.equal(body.definition.public_id, 'demo');
                else assert.equal(body.connection_id, 'demo');
                return route.fulfill({ json: { ...base, redirect, statusPath: pollPath } });
            }
            assert.equal(body.connection_id, 'demo');
            assert.equal(body.client_id, 'registered');
            if (unsupported) return route.fulfill({ status: 422, json: { message: 'This server does not support device codes.' } });
            return route.fulfill({ json: { ...base, pollPath, statusPath: '/mcp/oauth/device/test',
                device: { user_code: 'TEST-CODE', verification_uri: origin + '/verification' } } });
        }
        if (url === pollPath) {
            assert.equal(request.method(), 'GET');
            if (attempt) {
                attempt = undefined;
                return route.fulfill({ json: { status: 'pending', connectionPath } });
            }
            return route.fulfill({ json: { status, connectionPath } });
        }
        const connection = url === connectionPath ? {
            row: { id: 'demo', public_id: 'demo', transport: 'http', source: 'managed', enabled: true, revision: '1' },
            env: [], headers: [], attempt, authorization_available: true, url: 'https://example.org/mcp',
        } : undefined;
        const json = { ...seed, component: 'MCPConnection', url, props: { ...props, formPath: url, connection } };
        if (request.headers()['x-inertia']) return route.fulfill({ headers: { 'X-Inertia': 'true' }, json });
        const body = shell.replace(payload, (_, start, data, end) => start + JSON.stringify(json) + end);
        await route.fulfill({ contentType: 'text/html', body });
    });

    const button = name => page.getByRole('button', { name, exact: true });
    await page.goto(origin + '/mcp/new');
    await page.getByLabel('Server ID').fill('demo');
    await page.getByLabel('Transport', { exact: true }).selectOption('http');
    await page.getByLabel('Server URL').fill('https://example.org/mcp');
    assert.ok(await button('Create with device code').isDisabled());
    await button('Create and authorize in browser').click();
    const copy = button('Copy authorization link');
    await copy.waitFor();
    assert.equal(page.url(), origin + '/mcp/new');
    assert.ok(await button('Create server').isDisabled());
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
        configurable: true, value: { writeText: async value => { window.lastCopy = value; } },
    }));
    await copy.click();
    await page.getByText('Authorization link copied.').waitFor();
    assert.equal(await page.evaluate(() => window.lastCopy), redirect);
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }));
    await copy.click();
    assert.equal(await page.getByLabel(/Clipboard unavailable/).inputValue(), redirect);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    const persisted = await page.evaluate(() => JSON.stringify([history.state, localStorage, sessionStorage]));
    assert.ok(!persisted.includes('one-time-test-link'));
    await page.context().route(origin + '/authorize', route => route.fulfill({ contentType: 'text/html', body: '<h1>Authorize</h1>' }));
    const opened = page.waitForEvent('popup');
    await page.getByRole('link', { name: 'Open authorization' }).click();
    const other = await opened;
    await other.waitForURL(redirect);
    await other.close();
    status = 'authorized';
    await page.getByText(/Authorization saved/).waitFor();
    assert.equal(calls, 1);

    await page.getByRole('link', { name: 'Open saved connection' }).click();
    await page.waitForURL(origin + connectionPath);
    const device = button('Authorize with device code');
    assert.ok(await device.isDisabled());
    await page.getByText('OAuth client settings', { exact: true }).click();
    await page.getByLabel('Client ID', { exact: true }).fill('registered');
    await page.getByLabel('Client secret', { exact: true }).fill('private-synthetic');
    unsupported = true;
    await device.click();
    await page.getByRole('alert').filter({ hasText: 'does not support device codes' }).waitFor();
    assert.equal(await page.getByLabel('Client secret', { exact: true }).inputValue(), '');
    unsupported = false;
    status = 'pending';
    await device.click();
    assert.equal(await page.getByLabel('Device code', { exact: true }).inputValue(), 'TEST-CODE');
    await button('Cancel authorization').waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    status = 'denied';
    await page.getByText(/Authorization was denied/).waitFor();
    await button('Authorize in browser').waitFor();
    assert.equal(calls, 3);

    // Recovery can show progress without putting the original link in page props.
    // The server can finish processing after the expiry shown by the local clock.
    attempt = { id: 'test', device: false, expires_at: new Date(Date.now() - 1000).toISOString() };
    status = 'authorized';
    await page.goto(origin + connectionPath);
    await button('Cancel authorization').waitFor();
    assert.equal(await copy.count(), 0);
    await page.getByText(/Authorization saved/).waitFor();
    status = 'pending';
    await button('Authorize in browser').click();
    await copy.waitFor();
    await button('Cancel authorization').click();
    await button('Authorize in browser').waitFor();
    assert.equal(await copy.count(), 0);
    assert.equal(calls, 4);
};
