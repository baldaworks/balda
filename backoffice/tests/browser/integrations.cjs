const assert = require('node:assert/strict');
const { chromium } = require('playwright');

// This suite expects a disposable Core with synthetic transport adapters.
const origin = process.env.BACKOFFICE_QA_URL;
assert.match(origin || '', /^http:\/\/127\.0\.0\.1:\d+$/);
const base = '/integrations';
const password = process.env.BACKOFFICE_QA_PASSWORD;
assert(password);
const prefix = 'QA ' + Date.now().toString(36);
const browserErrors = [];

async function exercise(browser, width) {
    const context = await browser.newContext({ viewport: { width, height: 920 } });
    const page = await context.newPage();
    page.setDefaultTimeout(6500);
    page.on('pageerror', e => browserErrors.push(e.message));
    const role = (type, name, scope = page) => scope.getByRole(type, { name, exact: true });
    const button = (name, scope) => role('button', name, scope).click();
    const link = name => role('link', name).click();
    const field = name => page.getByLabel(name, { exact: true });
    const title = name => role('heading', name).waitFor();
    const see = (name) => page.getByText(name, { exact: true }).first().waitFor();
    const run = prefix + '-' + width;
    const marker = 'private-' + run;
    const failures = [];
    page.on('response', async response => {
        if (response.status() >= 400) failures.push([response.url(), response.status()]);
        if (response.headers()['x-inertia'] && response.status() === 200) {
            const text = await response.text().catch(() => '');
            if (text.includes(marker)) browserErrors.push('Secret echoed in Inertia props');
        }
    });
    async function snapshot(state) {
        await page.evaluate(() => window.scrollTo(0, 0));
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), 'Overflow at ' + state);
        if (process.env.BACKOFFICE_QA_SHOTS === '1') await page.screenshot({ path: '/tmp/integrations-' + width + '-' + state + '.png', fullPage: true });
    }
    async function begin(kind, name) {
        await link('Add integration');
        await title('Choose a transport');
        await page.getByRole('button', { name: new RegExp('^' + kind) }).click();
        await title(kind + ' settings');
        await field('Name').fill(name);
    }
    async function create(kind, name, suffix) {
        await begin(kind, name);
        if (kind === 'Telegram') await field('Bot token').fill(marker + suffix);
        if (kind === 'Slack Agent') {
            await field('Bot token').fill(marker + suffix);
            await field('Signing secret').fill(marker + 'signing');
        }
        if (kind === 'Mattermost' || kind === 'Zulip') await field('Server URL').fill('https://chat.example.test');
        if (kind === 'Mattermost') {
            await field('Bot user ID').fill('42');
            await field('Bot username').fill('fixture');
            await field('Access token').fill(marker + suffix);
            await field('Slash commands').check();
            await field('Command token').fill(marker + 'command');
        }
        if (kind === 'Zulip') {
            await field('Bot email').fill('bot@example.test');
            await field('API key').fill(marker + suffix);
            await field('Webhook token').fill(marker + 'webhook');
        }
        await button('Save integration');
        await title(name);
        await see('Connected');
        assert.equal(await page.getByRole('button', { name: 'Copy' }).count(), kind === 'Slack Agent' ? 2 : 1);
        if (kind !== 'Telegram') {
            const before = page.url();
            await page.reload();
            await title(name);
            await link('Edit');
            await title(kind + ' settings');
            for (const input of await page.locator('input[type=password]').all()) assert.equal(await input.inputValue(), '');
            if (kind === 'Mattermost') {
                assert(await field('Slash commands').isChecked());
                assert.equal(await field('Bot username').inputValue(), 'fixture');
            }
            if (kind === 'Zulip') assert.equal(await field('Bot email').inputValue(), 'bot@example.test');
            if (kind !== 'Slack Agent') assert(!(await field('Server URL').isEditable()));
            await field('Name').fill(name + ' changed');
            await button('Save integration');
            await title(name + ' changed');
            await see('Connected');
            assert.equal(page.url(), before);
            await button('Disable');
            await see('Disabled');
            await button('Enable');
            await see('Connected');
            await button('Delete');
            await button('Delete integration', page.getByRole('dialog'));
            await title('Integrations');
            return;
        }
        await link('All integrations');
        await title('Integrations');
    }
    try {
        await page.goto(origin + '/login');
        await field('Username').fill('administrator');
        await field('Password').fill(password);
        await button('Sign in');
        await title('Overview');
        if (width < 992) await button('Toggle navigation');
        await link('Integrations');
        await title('Integrations');
        await snapshot('initial');
        assert(await page.locator('.viewer-actions').evaluate(node => node.clientHeight < 52));
        const name = run + ' primary';
        await begin('Telegram', name);
        assert(await field('Direct messages').isChecked());
        assert(await field('Groups').isChecked());
        await field('Groups').uncheck();
        await field('Bot token').fill('wrong');
        await button('Check connection');
        await page.getByRole('alert').filter({ hasText: 'Could not verify the bot' }).waitFor();
        assert.equal(await field('Name').inputValue(), name);
        assert.equal(await field('Bot token').inputValue(), '');
        await snapshot('error');
        await button('Change transport');
        await page.getByRole('button', { name: /^Slack Agent/ }).click();
        await title('Slack Agent settings');
        assert.equal(await page.getByRole('alert').count(), 0, 'Old error followed the new transport');
        assert.equal(await field('Name').inputValue(), '');
        await button('Change transport');
        await page.getByRole('button', { name: /^Telegram/ }).click();
        await title('Telegram settings');
        await field('Name').fill(name);
        await field('Groups').uncheck();
        await field('Provider').selectOption('beta');
        await field('Bot token').fill(marker);
        await button('Check connection');
        await see('Bot identity verified. Save to apply these settings.');
        await snapshot('checked');
        await button('Save integration');
        await title(name);
        await see('Connected');
        await see('beta');
        await title('Link my Telegram account');
        await snapshot('link');
        await button('Generate invitation');
        await field('Invitation code').waitFor();
        await button('Done');
        await field('Replace the pending invitation').waitFor();
        assert(await role('button', 'Generate invitation').isDisabled());
        await field('Replace the pending invitation').check();
        await button('Generate invitation');
        await field('Invitation code').waitFor();
        await button('Done');
        await field('Replace the pending invitation').waitFor();
        await button('Check linking status');
        assert.equal(await page.getByText(/Telegram account linked/).count(), 0);
        const id = new URL(page.url()).pathname.split('/').pop();
        // Concurrent changes must not overwrite the winning update or lose the list's query.
        const filteredURL = origin + base + '?' + new URLSearchParams({ q: name, channel_type: 'telegram', per_page: '25', sort: 'status', direction: 'desc' });
        await page.goto(filteredURL);
        const row = page.getByRole('row').filter({ hasText: name });
        const trigger = role('button', 'Delete', row);
        const dialog = role('dialog', 'Delete ' + name + '?');
        for (const dismissal of ['Escape', 'Cancel', 'Close', 'backdrop']) {
            await trigger.click();
            await dialog.waitFor();
            assert(await role('button', 'Cancel', dialog).evaluate(el => el === document.activeElement));
            assert.equal(await page.locator('.modal-backdrop').count(), 1);
            if (dismissal === 'Escape') await page.keyboard.press('Escape');
            else if (dismissal === 'backdrop') await page.mouse.click(3, 3);
            else await button(dismissal, dialog);
            await dialog.waitFor({ state: 'detached' });
            assert(await trigger.evaluate(el => el === document.activeElement));
            assert.equal(await page.locator('.modal-backdrop, body.modal-open').count(), 0);
        }
        await role('link', 'Edit', row).click();
        await title('Edit integration');
        assert.equal(await field('Provider').inputValue(), 'beta');
        const oldURL = page.url();
        const otherTab = await page.context().newPage();
        try {
            await otherTab.goto(oldURL);
            await otherTab.getByLabel('Name', { exact: true }).fill(name + ' winner');
            await button('Save integration', otherTab);
            await role('heading', name + ' winner', otherTab).waitFor();
        } finally {
            await otherTab.close();
        }
        await field('Name').fill(name + ' stale');
        await button('Save integration');
        await page.getByRole('alert').filter({ hasText: 'This integration changed' }).waitFor();
        assert(await role('button', 'Save integration').isDisabled());
        await link('Reload integration');
        await page.waitForFunction(value => document.querySelector('#display_name')?.value === value, name + ' winner');
        assert.equal(page.url(), oldURL, 'Reload lost filter parameters');
        assert(await role('button', 'Save integration').isEnabled());
        await field('Name').fill(name);
        await button('Save integration');
        await title(name);
        await link('All integrations');
        await title('Integrations');
        assert.equal(await field('Search by name').inputValue(), name);
        await link('Reset');
        await page.waitForURL(origin + base);
        await page.goto(origin + base + '/' + id);
        await title(name);
        // Simulate an existing webhook after the public gateway URL was removed.
        const editURL = origin + base + '/' + id + '/edit';
        await page.route(editURL, async route => {
            const response = await route.fetch();
            const data = await response.json();
            data.props.webhookAvailable = false;
            await route.fulfill({ status: response.status(), headers: { 'X-Inertia': 'true' }, json: data });
        }, { times: 1 });
        await link('Edit');
        await title('Telegram settings');
        assert(await field('Webhook').isChecked());
        assert(await field('Webhook').isDisabled());
        await see('Restore the public HTTPS URL or select Polling before saving.');
        assert(await role('button', 'Check connection').isDisabled());
        assert(await role('button', 'Save integration').isDisabled());
        await field('Polling').check();
        assert(await role('button', 'Save integration').isEnabled());
        await link('Cancel');
        await title('Integrations');
        await page.goto(origin + base + '/' + id);
        await title(name);
        assert((await field('webhook URL').inputValue()).endsWith('/telegram/' + id));
        await link('Edit');
        assert.equal(await field('Bot token').inputValue(), '');
        assert.equal(await field('Groups').isChecked(), false);
        await field('Bot token').fill(marker + '-different');
        await button('Save integration');
        await see('These credentials belong to another bot. Add it as a new integration.');
        assert.equal(await field('Bot token').inputValue(), '');
        await field('Direct messages').uncheck();
        await field('Polling').check();
        await field('Name').fill(name + ' edited');
        await button('Save integration');
        await title(name + ' edited');
        assert.equal(new URL(page.url()).pathname, base + '/' + id);
        await see('Connected');
        await see('polling');
        assert.equal(await page.getByText('Off', { exact: true }).count(), 2);
        await button('Disable');
        await see('Disabled');
        await button('Enable');
        await see('Connected');
        await link('Edit');
        assert.equal(await field('Groups').isChecked(), false);
        assert.equal(await field('Direct messages').isChecked(), false);
        await field('Groups').check();
        await button('Save integration');
        await title(name + ' edited');
        await see('On');
        await link('All integrations');
        await title('Integrations');
        await begin('Telegram', 'Duplicate');
        await field('Bot token').fill(marker);
        await button('Save integration');
        await see('This bot already has an integration.');
        assert.equal(await field('Bot token').inputValue(), '');
        await link('Cancel');
        await title('Integrations');
        {
            await begin('Telegram', 'Retry fixture ' + run);
            await field('Bot token').fill(marker + '-retry');
            await button('Save integration');
            await see('Error');
            await button('Retry');
            await see('Connected');
            await link('All integrations');
        }
        for (const kind of ['Slack Agent', 'Mattermost', 'Zulip']) await create(kind, run + ' ' + kind, '-other');
        for (let i = 0; i < 11; i++) await create('Telegram', run + ' bot ' + String(i).padStart(2, '0'), '-' + i);
        await field('Search by name').fill(run + ' bot');
        await role('combobox','Transport').selectOption('telegram');
        await role('combobox','Status').selectOption('Connected');
        await button('Apply');
        await page.waitForURL(url => url.searchParams.get('q') === run + ' bot');
        await link('Name');
        await page.waitForURL(url => url.searchParams.get('direction') === 'desc');
        assert.equal(await page.locator('tbody tr:first-child td:first-child').innerText(), run + ' bot 10');
        await snapshot('filtered');
        const card = page.locator('.integration-inventory');
        assert(await card.evaluate(node => {
            const style = getComputedStyle(node);
            return parseFloat(style.borderTopLeftRadius) > 0 && style.overflow === 'hidden' && node.scrollWidth <= node.clientWidth;
        }), 'Inventory must fit inside its rounded card');
        const actions = page.locator('.connection-actions').first();
        const edit = role('link', 'Edit', actions);
        await page.locator('.integration-name').first().focus();
        await page.keyboard.press('Tab');
        assert(await edit.evaluate(el => el.matches(':focus-visible')));
        const tooltip = page.getByRole('tooltip');
        await tooltip.getByText('Edit', { exact: true }).waitFor();
        await page.keyboard.press('Shift+Tab');
        await tooltip.waitFor({ state: 'hidden' });
        for (const action of await actions.locator('.connection-button').all()) {
            await action.hover();
            const label = (await action.textContent()).trim();
            await tooltip.getByText(label, { exact: true }).waitFor();
            assert(await tooltip.locator('.tooltip-inner').evaluate(el => {
                const range = document.createRange();
                range.selectNodeContents(el);
                const box = el.getBoundingClientRect();
                return range.getClientRects().length === 1 && box.left >= 0 && box.right <= innerWidth;
            }), label + ' tooltip must fit on one line inside the viewport');
        }
        await page.mouse.move(0, 0);
        await tooltip.waitFor({ state: 'hidden' });
        const buttons = await actions.locator('.connection-button').evaluateAll(items => items.map(item => {
            const { y, width, height } = item.getBoundingClientRect();
            return { y, width, height };
        }));
        assert.equal(buttons.length, 3);
        assert(buttons.every(b => b.y === buttons[0].y && b.width === b.height && b.width >= (width < 820 ? 44 : 36)));
        if (width === 1280) {
            await page.setViewportSize({ width: 1024, height: 920 });
            const heading = await role('heading', 'Integrations').boundingBox();
            const add = await role('link', 'Add integration').boundingBox();
            assert(Math.abs(heading.y - add.y) < 1, 'Add integration must stay beside the title');
            await snapshot('tablet');
            await page.setViewportSize({ width, height: 920 });
        }
        const size = role('combobox', 'Rows per page');
        await size.selectOption('25');
        await page.waitForURL(url => url.searchParams.get('per_page') === '25');
        assert.equal(await page.locator('tbody tr').count(), 11);
        await size.selectOption('10');
        await page.waitForURL(url => url.searchParams.get('per_page') === '10');
        await link('Next page');
        await page.waitForURL(url => url.searchParams.get('page') === '2');
        const last = page.getByRole('row').filter({ hasText: run + ' bot 00' });
        await button('Delete', last);
        await button('Delete integration', page.getByRole('dialog'));
        await page.waitForURL(url => url.searchParams.get('page') === '1');
        assert.equal(await page.locator('.modal, .modal-backdrop, body.modal-open').count(), 0);
        const search = new URL(page.url()).searchParams;
        for (const [key, value] of Object.entries({ q: run + ' bot', status: 'Connected', channel_type: 'telegram', direction: 'desc' })) assert.equal(search.get(key), value);
        assert.equal(await page.locator('tbody tr').count(), 10);
        const slug = run.toLowerCase().replace(' ', '-');
        const aliasURL = origin + '/aliases/' + slug;
        const locator = 'telegram:9001:0';
        const selector = field('Integration');
        await page.goto(origin + '/aliases?new=1');
        await page.locator('#alias-name').fill(slug);
        await page.locator('#alias-locator').fill(locator);
        await selector.waitFor();
        assert.equal(await selector.inputValue(), '');
        await button('Create alias');
        assert(await selector.evaluate(s => !s.validity.valid));
        const other = await selector.locator('option').filter({ hasText: run + ' bot 01' }).getAttribute('value');
        assert(other && other !== id);
        await selector.selectOption(id);
        await snapshot('alias');
        await button('Create alias');
        await page.waitForURL(aliasURL);
        assert.equal(await selector.inputValue(), id);

        await page.goto(origin + '/schedules?new=1');
        await page.locator('#schedule-id').fill(slug);
        await page.locator('#schedule-cron').fill('0 8 * * *');
        const destination = page.locator('#schedule-report-to');
        await destination.fill(locator);
        await selector.selectOption(other);
        await page.locator('#schedule-content').fill('Synthetic report');
        await snapshot('schedule');
        await button('Save schedule');
        await title(slug);
        await see(other);
        await link('Edit schedule');
        assert.equal(await selector.inputValue(), other);
        await destination.fill(slug);
        assert.equal(await selector.count(), 0);
        await button('Save schedule');
        await title(slug);
        await link('Run now');
        await button('Run now');
        await page.waitForURL(url => url.searchParams.has('run_id'));
        const accepted = page.url();
        await see('Selected report locator');
        await see(locator);
        await page.goto(aliasURL);
        await page.locator('#alias-locator').fill('telegram:9002:0');
        await selector.selectOption(other);
        await Promise.all([
            page.waitForResponse(response => response.url() === aliasURL && response.request().method() === 'GET'),
            button('Save destination'),
        ]);
        await page.reload();
        assert.equal(await selector.inputValue(), other);
        await page.goto(accepted);
        await see(locator);
        await page.goto(origin + base + '/' + other);
        await button('Disable');
        await see('Disabled');
        await page.goto(aliasURL);
        await see('Integration ' + other + ' is unavailable. Choose a new destination.');
        assert.equal(await selector.inputValue(), '');
        assert.equal(await selector.locator('option[value="' + other + '"]').count(), 0);
        assert.equal(await selector.locator('option[value="' + id + '"]').count(), 1);
        await snapshot('unavailable');
        await page.goto(origin + base + '/' + other);
        await button('Enable');
        await see('Connected');
        await page.goto(aliasURL);
        assert.equal(await selector.inputValue(), other);
        await page.goto(origin + '/access');
        await link('operator');
        await see('Telegram · ' + name + ' edited');
        await see('Telegram · ' + run + ' bot 01');
        await snapshot('access');
        const owner = '25a60668-00fc-4411-903a-871953bc6635';
        const historical = '/chat-sessions/33c9805d-c079-4f04-a52b-77f0ce015d47';
        await page.goto(origin + '/chat-sessions?channel=telegram');
        await see(owner);
        await snapshot('archive');
        await page.locator('a[href^="' + historical + '"]').click();
        await title('Session chat');
        await see(owner);
        await link('Back to Chat sessions');
        await page.waitForURL(url => url.pathname === '/chat-sessions' && url.searchParams.get('channel') === 'telegram');
        await page.goto(origin + historical);
        await see(owner);
        await snapshot('transcript');
        assert.deepEqual(failures, []);
        assert.deepEqual(browserErrors, []);
        console.log(width + 'px passed');
    } catch (e) {
        console.error(new URL(page.url()).pathname, failures, browserErrors);
        await snapshot('failure');
        throw e;
    } finally { await context.close(); }
}

(async () => {
    const browser = await chromium.launch({ headless: true });
    try {
        for (const width of [1280, 390]) await exercise(browser, width);
    } finally { await browser.close(); }
})().catch(e => { console.error(e.message); process.exitCode = 1; });
