const assert = require('node:assert/strict');
const { chromium } = require('playwright');

// This suite creates records. Run it only with Core's disposable QA host.
const origin = process.env.BACKOFFICE_QA_URL;
const password = process.env.BACKOFFICE_QA_PASSWORD;
assert.equal(origin, 'http://localhost:8097');
assert(password);

async function exercise(browser, width) {
    const context = await browser.newContext({ viewport: { width, height: 900 } });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    const field = name => page.getByLabel(name, { exact: true });
    const button = name => page.getByRole('button', { name, exact: true });
    const provider = field('Provider');
    const detail = value => page.locator('dt').filter({ hasText: /^Provider$/ }).locator('+ dd')
        .filter({ hasText: new RegExp('^' + value + '$') }).waitFor();
    const id = 'local' + width + Date.now().toString(36);
    const save = button('Save schedule');
    const edit = page.getByRole('link', { name: 'Edit schedule', exact: true });
    const dialog = page.getByRole('dialog', { name: 'Start a new session?' });
    async function capture(name) {
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), name);
        if (process.env.BACKOFFICE_QA_SHOTS === '1') {
            await page.screenshot({ path: '/tmp/balda-live-' + width + '-' + name + '.png', fullPage: name !== 'confirm' });
        }
    }
    try {
        await page.goto(origin + '/login');
        await field('Username').fill('administrator');
        await field('Password').fill(password);
        await button('Sign in').click();
        await page.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
        await page.goto(origin + '/schedules?new=1');
        for (const name of ['alpha', 'beta']) {
            assert.equal(await provider.locator('option[value="' + name + '"]').count(), 1, 'Missing QA provider');
        }

        await page.goto(origin + '/providers?new=1');
        await page.getByRole('button', { name: /ACP agent/ }).click();
        await page.getByRole('button', { name: /OpenCode/ }).click();
        await field('Provider ID').fill(id);
        await button('Check configuration').click();
        await button('Save provider').click();
        await page.waitForURL(url => url.pathname === '/providers/' + id);
        await page.reload();
        assert.equal(await field('Provider ID').inputValue(), id);
        await page.locator('summary').filter({ hasText: 'Advanced settings' }).click();
        await field('System instructions').fill('QA instructions');
        await Promise.all([
            page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/providers/' + id),
            button('Save provider').click(),
        ]);
        await page.reload();
        assert.equal(await field('System instructions').inputValue(), 'QA instructions');
        await capture('provider');

        await page.goto(origin + '/schedules?new=1');
        await field('Schedule ID').fill(id);
        await field('Cron (UTC)').fill('0 9 * * *');
        await field('Content').fill('Review local test data');
        await field('Keep session across runs').check();
        assert.equal(await provider.inputValue(), '');
        assert.equal(await provider.locator('option[value="' + id + '"]').count(), 1);
        await provider.selectOption('alpha');
        await save.click();
        await detail('alpha');
        await page.reload();
        await detail('alpha');
        await edit.click();
        await provider.selectOption('beta');
        await save.click();
        await dialog.waitFor();
        await capture('confirm');
        await page.keyboard.press('Escape');
        await dialog.waitFor({ state: 'detached' });
        await page.reload();
        assert.equal(await provider.inputValue(), 'alpha');
        for (const target of ['beta', '']) {
            await provider.selectOption(target);
            await save.click();
            await dialog.getByRole('button', { name: 'Save changes' }).click();
            await detail(target || 'Automatic');
            await page.reload();
            await detail(target || 'Automatic');
            if (target) await edit.click();
        }
        await capture('schedule');

        await page.goto(origin + '/settings/webhooks?new=1');
        await field('Route name').fill(id);
        await field('Prompt template').fill('Review {{.RawBody}}');
        await provider.selectOption('alpha');
        await button('Create webhook').click();
        await page.getByRole('link', { name: 'Open webhook', exact: true }).click();
        await detail('alpha');
        for (const target of ['beta', '']) {
            await provider.selectOption(target);
            await button('Save webhook').click();
            await detail(target || 'Automatic');
            await page.reload();
            await detail(target || 'Automatic');
            assert.equal(await provider.inputValue(), target);
        }
        await capture('webhook');
        assert.deepEqual(errors, []);
        console.log('Provider, retained schedule and webhook passed at', width);
    } finally {
        await context.close();
    }
}

(async () => {
    const browser = await chromium.launch();
    try {
        for (const width of [1280, 390]) await exercise(browser, width);
    } finally {
        await browser.close();
    }
})().catch(error => { console.error(error); process.exitCode = 1; });
