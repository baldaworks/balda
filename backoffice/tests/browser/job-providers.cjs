const assert = require('node:assert/strict');

module.exports = async function jobProviders(page, origin, width) {
    const field = name => page.getByLabel(name, { exact: true });
    const button = name => page.getByRole('button', { name, exact: true });
    const link = name => page.getByRole('link', { name, exact: true });
    const provider = field('Provider');
    const summary = page.locator('dt').filter({ hasText: /^Provider$/ }).locator('+ dd');
    const schedules = '/schedules';
    const webhooks = '/settings/webhooks';
    const scheduleList = origin + schedules + '?lifecycle=all&sort=desc&state=active';
    const webhookList = origin + webhooks + '?lifecycle=all&q=orders&sort=desc';
    const save = button('Save schedule');
    const dialog = page.getByRole('dialog', { name: 'Start a new session?' });

    async function capture(state) {
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, state);
        if (process.env.BACKOFFICE_QA_SHOTS === '1') {
            await page.screenshot({ path: '/tmp/balda-job-' + width + '-' + state + '.png', fullPage: state !== 'schedule-confirm' });
        }
    }

    async function checkOptions() {
        assert.equal(await provider.inputValue(), '');
        assert.deepEqual(await provider.locator('option').allTextContents(), ['Automatic', 'Alpha', 'Beta']);
    }

    async function checkDetail(value) {
        await summary.filter({ hasText: new RegExp('^' + value + '$') }).waitFor();
        if (new URL(page.url()).pathname.startsWith(webhooks)) {
            assert.equal(await provider.inputValue(), value === 'Automatic' ? '' : value);
        }
    }

    await page.goto(scheduleList);
    await link('Add schedule').click();
    await checkOptions();
    await field('Schedule ID').fill('daily');
    await field('Cron (UTC)').fill('0 9 * * *');
    await field('Content').fill('Summarize today’s orders.');
    await field('Report to (optional)').fill('alerts');
    await field('Keep session across runs').check();
    await provider.selectOption('alpha');
    await capture('schedule-new');
    await save.click();
    await checkDetail('alpha');
    await link('Edit schedule').click();
    assert.equal(await provider.inputValue(), 'alpha');
    await field('Cron (UTC)').fill('invalid');
    await save.click();
    await page.getByRole('alert').filter({ hasText: /Check the schedule ID/ }).waitFor();
    assert.equal(await provider.inputValue(), 'alpha');
    assert.equal(await field('Cron (UTC)').inputValue(), 'invalid');
    await link('Cancel').click();
    await checkDetail('alpha');
    await link('Edit schedule').click();
    assert.equal(await field('Cron (UTC)').inputValue(), '0 9 * * *');
    await provider.selectOption('beta');
    const writes = [];
    const track = request => {
        if (request.method() !== 'GET' && new URL(request.url()).pathname === '/schedules/daily') {
            writes.push(request.postDataJSON());
        }
    };
    page.on('request', track);
    for (const cancel of ['Escape', 'Cancel']) {
        await save.click();
        const close = dialog.getByRole('button', { name: 'Cancel' });
        await close.and(page.locator(':focus')).waitFor();
        if (cancel === 'Escape') await page.keyboard.press('Escape');
        else await close.click();
        await dialog.waitFor({ state: 'detached' });
        await save.and(page.locator(':focus')).waitFor();
        assert.equal(await provider.inputValue(), 'beta');
        assert.equal(writes.length, 0);
    }
    // The prior retained session still needs confirmation if Keep session is unchecked now.
    await field('Keep session across runs').uncheck();
    await save.click();
    await dialog.getByText(/clean session.*history is kept/).waitFor();
    await capture('schedule-confirm');
    const confirm = dialog.getByRole('button', { name: 'Save changes' });
    if (width === 1280) {
        // Hold the response while checking that another activation cannot queue a second write.
        let release;
        const pending = new Promise(resolve => { release = resolve; });
        await page.route(url => url.pathname === '/schedules/daily', async route => {
            await pending;
            await route.continue();
        }, { times: 1 });
        try {
            await confirm.click();
            await confirm.and(page.locator(':disabled')).waitFor();
            assert.ok(await dialog.getByRole('button', { name: 'Cancel' }).isDisabled());
            await confirm.evaluate(el => el.click());
        } finally {
            release();
        }
    } else {
        await confirm.evaluate(el => { el.click(); el.click(); });
    }
    await checkDetail('beta');
    assert.equal(writes.length, 1);
    assert.equal(writes[0].confirm_session_reset, true);
    assert.equal(writes[0].provider_id, 'beta');
    await page.reload();
    await checkDetail('beta');
    await link('Edit schedule').click();
    assert.equal(await provider.inputValue(), 'beta');
    await provider.selectOption('');
    await save.click();
    await checkDetail('Automatic');
    assert.equal(writes.length, 2);
    assert.equal(writes[1].provider_id, '');
    assert.ok(!writes[1].confirm_session_reset);
    page.off('request', track);
    await link('All schedules').click();
    await page.waitForURL(scheduleList);

    await page.goto(webhookList);
    await link('Add webhook').click();
    await checkOptions();
    await field('Route name').fill('orders');
    await field('Prompt template').fill('Process order {{.RawBody}}');
    await field('Report to').fill('alerts');
    await provider.selectOption('alpha');
    await capture('webhook-new');
    const created = page.waitForResponse(response =>
        response.request().method() === 'POST' && new URL(response.url()).pathname === webhooks);
    await button('Create webhook').click();
    assert.equal((await created).status(), 201);
    await link('Open webhook').click();
    await checkDetail('alpha');
    await capture('webhook-edit');
    await provider.selectOption('beta');
    await field('Prompt template').fill('{{');
    await button('Save webhook').click();
    await page.getByRole('alert').filter({ hasText: /Review the route name/ }).waitFor();
    assert.equal(await provider.inputValue(), 'beta');
    assert.equal(await field('Prompt template').inputValue(), '{{');
    await field('Prompt template').fill('Process order {{.RawBody}}');
    await button('Save webhook').click();
    await checkDetail('beta');
    await page.reload();
    await checkDetail('beta');
    await provider.selectOption('');
    await button('Save webhook').click();
    await checkDetail('Automatic');
    await link('All webhooks').click();
    await page.waitForURL(webhookList);
    await link('orders').click();
    await checkDetail('Automatic');

    // Both widths exercised the forms and their distinct confirmation paths.
    // Offline, stale and configuration-owned responses need one pass.
    if (width !== 1280) return;
    for (const [path, edit, submit, changed] of [
        [schedules, '?edit=1', save, /The schedule changed/],
        [webhooks, '', button('Save webhook'), /this route changed/],
    ]) {
        await page.goto(origin + path + '/unavailable' + edit);
        await page.getByRole('alert').filter({ hasText: /Choose an available provider/ }).waitFor();
        assert.equal(await provider.inputValue(), 'offline');
        assert.ok(await provider.locator('option:checked').isDisabled());
        assert.ok(await submit.isDisabled());
        await provider.selectOption('');
        assert.ok(await submit.isEnabled());
        await page.goto(origin + path + '/stale' + edit);
        await provider.selectOption('beta');
        await submit.click();
        await page.getByRole('alert').filter({ hasText: changed }).waitFor();
        await page.goto(origin + path + '/deployed');
        await page.getByText(/config · Read-only/).waitFor();
        assert.equal(await provider.count(), 0);
        assert.equal(await submit.count(), 0);
        assert.equal(await link('Edit schedule').count(), 0);
    }
};
