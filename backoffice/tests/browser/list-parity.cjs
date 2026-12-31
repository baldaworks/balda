const assert = require('node:assert/strict');
const { chromium } = require('playwright');

const [origin, viewport, auth] = process.argv.slice(2);
const width = Number(viewport);

async function checkFilters(page, path) {
    await page.goto(origin + path);
    const form = page.locator('form[action="' + path + '"]');
    await form.getByRole('button').waitFor();
    const controls = await form.locator('input[type=search], select, button, a').evaluateAll(elements =>
        elements.map(element => element.getBoundingClientRect().toJSON()));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    for (const control of controls) assert.ok(control.left >= 0 && control.right <= width, path);
    if (width >= 1200) {
        for (const control of controls) assert.ok(Math.abs(control.bottom - controls[0].bottom) <= 1, path);
    } else {
        assert.ok(controls[0].width >= width * 0.75, path);
    }
    return form;
}

async function checkServiceAccount(page) {
    // Only send the synthetic credential on this app's protected pages.
    await page.route(url => url.origin === origin && (url.pathname === '/' || /^\/schedules(?:\/|$)/.test(url.pathname)), route =>
        route.continue({ headers: { ...route.request().headers(), authorization: 'Bearer balda_sa_synthetic' } }));
    await page.goto(origin + '/');
    await page.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
    assert.equal(await page.getByRole('link', { name: 'Account', exact: true }).count(), 0);
    assert.equal(await page.getByRole('button', { name: 'Sign out', exact: true }).count(), 0);
    // Exercise a real Inertia write and its redirect under bearer auth.
    await page.goto(origin + '/schedules?lifecycle=all&state=active&sort=desc');
    await disableLastSchedule(page, page.getByRole('region', { name: 'Recurring schedules' }));
}

async function checkSimple(page) {
    const code = page.locator('#code');
    const password = page.locator('#password');
    const start = page.getByRole('button', { name: 'Get started' });
    const token = 'x'.repeat(43);
    const link = origin + '/setup#token=' + token;
    let claims = 0;
    page.on('request', request => {
        if (request.method() === 'POST' && request.url() === origin + '/setup') claims++;
        assert.ok(!request.url().includes(token) && !request.headers().referer?.includes(token));
    });
    await page.goto(origin + '/');
    await code.waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
        configurable: true, value: { writeText: async value => { window.lastCopy = value; } },
    }));
    await page.getByRole('button', { name: 'Copy command' }).click();
    assert.equal(await page.evaluate(() => window.lastCopy), 'docker compose exec core /usr/local/bin/balda setup-code');
    await page.goto(link);
    await start.waitFor();
    await code.waitFor({ state: 'detached' });
    assert.equal(page.url(), origin + '/setup');
    const first = await password.inputValue();
    assert.match(first, /^[\w-]{32}$/);
    await page.getByRole('button', { name: 'Copy password' }).click();
    assert.ok(await page.evaluate(value => window.lastCopy === value, first));
    await page.getByRole('button', { name: 'Show password' }).click();
    assert.equal(await password.getAttribute('type'), 'text');
    await page.getByRole('button', { name: 'Generate new password' }).click();
    assert.notEqual(await password.inputValue(), first);
    assert.equal(await password.getAttribute('type'), 'password');
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }));
    await page.getByRole('button', { name: 'Copy password' }).click();
    await page.getByText(/Clipboard unavailable/).waitFor();
    await page.reload();
    await code.waitFor();
    await page.goBack();
    await page.goForward();
    assert.ok(!page.url().includes(token));
    await code.waitFor();
    await page.goto(link);
    await code.waitFor({ state: 'detached' });
    for (const value of ['a'.repeat(11), 'я'.repeat(36) + 'a']) {
        await password.fill(value);
        await start.click();
        await page.getByRole('alert').filter({ hasText: '12–72' }).waitFor();
    }
    assert.equal(claims, 0);
    await password.fill(width === 390 ? 'a'.repeat(12) : 'я'.repeat(36));
    // Keep the first submission in flight until both clicks have landed.
    let release;
    const pending = new Promise(resolve => { release = resolve; });
    await page.route(origin + '/setup', async route => {
        await pending;
        await route.continue();
    }, { times: 1 });
    try {
        await start.dblclick();
    } finally {
        release();
    }
    await page.getByRole('alert').filter({ hasText: 'expired' }).waitFor();
    await code.waitFor();
    await page.waitForFunction(() => document.activeElement?.id === 'code');
    assert.equal(claims, 1);
    assert.equal(await code.inputValue(), '');
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await page.getByRole('button', { name: 'Generate new password' }).click();
    await page.evaluate(() => {
        crypto.getRandomValues = () => {
            delete crypto.getRandomValues;
            throw Error('unavailable');
        };
    });
    await page.getByRole('button', { name: 'Generate new password' }).click();
    await page.getByText(/Could not generate/).waitFor();
    await code.fill('fresh-code');
    await password.fill('synthetic password');
    await start.click();
    await page.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
    assert.equal(claims, 2);
    const persisted = await page.evaluate(() => JSON.stringify([history.state, localStorage, sessionStorage]));
    for (const value of [token, first, 'fresh-code', 'synthetic password']) assert.ok(!persisted.includes(value));
    await page.goto(origin + '/integrations/new');
    await page.getByRole('button', { name: /Telegram/ }).click();
    assert.equal(await page.getByRole('radio', { name: 'Polling' }).isChecked(), true);
    assert.equal(await page.getByRole('radio', { name: 'Webhook' }).count(), 0);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await page.getByRole('button', { name: 'Change transport' }).click();
    assert.equal(await page.getByRole('button', { name: /Zulip|Slack/ }).count(), 0);
    await page.getByRole('button', { name: /Mattermost/ }).click();
    assert.equal(await page.getByLabel('Slash commands').count(), 0);
    await page.goto(link);
    await page.getByLabel('Username').waitFor();
    assert.equal(page.url(), origin + '/login');
}

async function checkLists(page) {
    await page.goto(origin + '/login');
    const login = page.getByRole('button', { name: 'Sign in', exact: true });
    assert.equal((await login.boundingBox()).width, (await page.getByLabel('Username').boundingBox()).width);
    await page.getByLabel('Username').fill('administrator');
    await page.getByLabel('Password').fill('synthetic password');
    await login.click();
    await page.waitForURL(origin + '/');

    if (width === 390) {
        const toggle = page.getByRole('button', { name: 'Toggle navigation' });
        await toggle.click();
        const drawer = page.getByRole('dialog', { name: 'Navigation' });
        await drawer.getByRole('button', { name: 'Close navigation' }).click();
        await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'Toggle navigation');
        await toggle.click();
        await drawer.waitFor();
        await page.keyboard.press('Escape');
        await drawer.waitFor({ state: 'hidden' });
    }
    const archive = await checkFilters(page, '/chat-sessions');
    const chats = page.getByRole('region', { name: 'Chat sessions table' });
    await chats.getByRole('link', { name: 'Sample' }).waitFor();
    assert.ok(await chats.evaluate(node => node.scrollWidth <= node.clientWidth));
    await archive.getByLabel('Search session metadata').fill('Sample');
    await archive.getByRole('combobox', { name: 'Channel' }).selectOption('telegram');
    await archive.getByRole('button', { name: 'Filter' }).click();
    await page.waitForURL(url => url.searchParams.get('q') === 'Sample' && url.searchParams.get('channel') === 'telegram');
    await archive.getByRole('link', { name: 'Reset' }).click();
    await page.waitForURL(origin + '/chat-sessions');
    assert.equal(await archive.getByLabel('Search session metadata').inputValue(), '');

    const plugins = await checkFilters(page, '/plugins');
    assert.equal(await page.getByRole('navigation', { name: 'Pagination' }).count(), 0);
    const pluginTable = page.getByRole('region', { name: 'Installed plugins' });
    assert.ok(await pluginTable.evaluate(node => node.scrollWidth <= node.clientWidth));
    await plugins.getByLabel('Search plugins').fill('demo');
    await plugins.getByRole('combobox', { name: 'Selection' }).selectOption('enabled');
    await plugins.getByRole('button', { name: 'Apply' }).click();
    await page.waitForURL(url => url.searchParams.get('selection') === 'enabled');
    await page.getByRole('link', { name: 'Sort by name' }).click();
    await page.waitForURL(url => url.searchParams.get('sort') === 'desc');
    assert.deepEqual(Object.fromEntries(new URL(page.url()).searchParams), {
        q: 'demo', selection: 'enabled', sort: 'desc',
    });
    await page.getByRole('link', { name: 'demo', exact: true }).click();
    await page.waitForURL(url => url.pathname === '/plugins/installed/demo' && url.searchParams.get('sort') === 'desc');

    await checkPluginHooks(page);
    await checkScheduleMutation(page);

    await page.goto(origin + '/memory');
    await page.getByLabel('Search facts').fill('Sample fact');
    await page.getByLabel('Sort by creation').selectOption('desc');
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await page.waitForURL(url => url.searchParams.get('q') === 'Sample fact');
    await page.getByRole('link', { name: 'Next page' }).click();
    await page.waitForURL(url => url.searchParams.get('page') === '2');
    await page.getByRole('link', { name: 'Edit fact 1', exact: true }).click();
    const remove = page.getByRole('button', { name: 'Delete fact', exact: true });
    const dialog = page.getByRole('dialog', { name: 'Delete fact?' });
    await remove.click();
    await dialog.getByRole('button', { name: 'Cancel' }).waitFor();
    assert.ok(await dialog.getByRole('button', { name: 'Cancel' }).evaluate(el => el === document.activeElement));
    await page.keyboard.press('Escape');
    await dialog.waitFor({ state: 'detached' });
    // Bootstrap drops the dialog role before React restores focus on unmount.
    await remove.and(page.locator(':focus')).waitFor({ timeout: 2000 });
    await remove.click();
    await dialog.getByRole('button', { name: 'Delete fact' }).click();
    await page.waitForURL(url => url.pathname === '/memory' && url.searchParams.get('page') === '1');
    assert.deepEqual(Object.fromEntries(new URL(page.url()).searchParams), {
        q: 'Sample fact', sort: 'desc', page: '1',
    });
    await page.getByText('Sample fact 02', { exact: true }).waitFor();
    assert.equal(await page.getByText('No facts match your search.', { exact: true }).count(), 0);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
}

async function checkPluginHooks(page) {
    await page.getByText(/No timeout until caller cancellation/).waitFor();
    await page.getByText('adk · allow · lt1s', { exact: false }).waitFor();
    for (const [title, action, result] of [
        ['Review and approve', 'Approve', 'Approved'],
        ['Disable for the next event', 'Disable', 'Disabled'],
        ['Revoke approval', 'Revoke', 'Unapproved'],
    ]) {
        if (action !== 'Approve') {
            await page.getByText(/Package files are unavailable/).waitFor();
            assert.equal(await page.getByText('Review and approve').count(), 0);
        }
        const panel = page.locator('details').filter({ hasText: title });
        await panel.locator('summary').click();
        await panel.getByRole('checkbox').check();
        await panel.getByRole('button', { name: action, exact: true }).click();
        await page.locator('dt').filter({ hasText: new RegExp('^' + result + '$') }).waitFor();
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    }
}

async function checkScheduleMutation(page) {
    await page.goto(origin + '/schedules');
    await page.getByLabel('Lifecycle').selectOption('all');
    await page.getByLabel('State').selectOption('active');
    await page.getByRole('button', { name: 'Apply', exact: true }).click();
    await page.waitForURL(url => url.searchParams.get('state') === 'active');
    await page.getByRole('link', { name: 'Sort by ID' }).click();
    await page.waitForURL(url => url.searchParams.get('sort') === 'desc');
    await page.locator('th[aria-sort="descending"]').waitFor();
    assert.equal(new URL(page.url()).searchParams.get('state'), 'active');
    const inventory = page.getByRole('region', { name: 'Recurring schedules' });
    await inventory.getByRole('columnheader', { name: 'Report to', exact: true }).waitFor();
    await inventory.getByRole('columnheader', { name: 'Last run (UTC)', exact: true }).waitFor();
    const first = inventory.getByRole('row').filter({ hasText: 'job-11' });
    await first.getByRole('cell', { name: 'daily-alerts', exact: true }).waitFor();
    await first.getByRole('cell', { name: '2026-12-03 08:00:00 UTC', exact: true }).waitFor();
    const font = element => {
        const { fontFamily, fontSize, letterSpacing } = getComputedStyle(element);
        return { fontFamily, fontSize, letterSpacing };
    };
    const name = await first.getByRole('rowheader').getByRole('link').evaluate(font);
    assert.deepEqual(name, await first.getByRole('cell', { name: 'Backoffice' }).evaluate(font));
    assert.deepEqual(name, await first.getByRole('cell', { name: 'daily-alerts' }).evaluate(font));
    const cron = await first.locator('.small').evaluate(font);
    assert.ok(parseFloat(cron.fontSize) < parseFloat(name.fontSize));
    const heading = await inventory.getByRole('columnheader', { name: 'Source' }).evaluate(font);
    assert.ok(parseFloat(heading.fontSize) < parseFloat(name.fontSize));
    const longRow = inventory.getByRole('row').filter({ hasText: 'job-10' });
    await longRow.getByRole('cell', { name: 'None', exact: true }).waitFor();
    assert.ok(await longRow.getByRole('link').evaluate(link => link.getClientRects().length > 1));
    assert.ok(await longRow.getByRole('rowheader').evaluate(cell => cell.scrollWidth <= cell.clientWidth));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    if (width === 390) {
        await inventory.press('ArrowRight');
        await page.waitForFunction(() => document.querySelector('[aria-labelledby="schedule-inventory-title"]').scrollLeft > 0);
    }

    await disableLastSchedule(page, inventory);
}

async function disableLastSchedule(page, inventory) {
    await page.getByRole('link', { name: 'Next page' }).click();
    await page.waitForURL(url => url.searchParams.get('page') === '2');
    await inventory.getByRole('link', { name: 'job-01', exact: true }).click();
    await page.getByRole('link', { name: 'Disable schedule', exact: true }).click();
    await page.getByRole('button', { name: 'Disable schedule', exact: true }).click();
    await page.getByRole('link', { name: 'Enable schedule', exact: true }).waitFor();
    await page.getByRole('link', { name: 'All schedules', exact: true }).click();
    await page.waitForURL(url => url.pathname === '/schedules' && url.searchParams.get('page') === '1');
    assert.deepEqual(Object.fromEntries(new URL(page.url()).searchParams), {
        lifecycle: 'all', state: 'active', sort: 'desc', page: '1',
    });
    await inventory.getByRole('link', { name: 'job-11', exact: true }).waitFor();
}

async function main() {
    const browser = await chromium.launch();
    try {
        const page = await browser.newPage({
            viewport: { width, height: 850 },
            reducedMotion: width === 390 ? 'reduce' : 'no-preference',
        });
        page.setDefaultTimeout(10000);
        const pageErrors = [];
        page.on('pageerror', error => pageErrors.push(error.message));
        if (auth === 'simple') {
            await checkSimple(page);
            assert.deepEqual(pageErrors, []);
            return;
        }
        if (auth === 'bearer') {
            await checkServiceAccount(page);
            assert.deepEqual(pageErrors, []);
            console.log('Service account navigation, schedule update and redirect passed.');
            return;
        }
        await checkLists(page);
        await require('./job-providers.cjs')(page, origin, width);
        await require('./providers.cjs')(page, origin, width);
        await require('./mcp-authorization.cjs')(page, origin, width);
        assert.deepEqual(pageErrors, []);
        console.log('Login, navigation, filters, sorting, pagination, detail forms, and confirmations passed.');
    } finally {
        await browser.close();
    }
}

main().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
