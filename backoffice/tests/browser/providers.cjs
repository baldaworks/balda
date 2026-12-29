const assert = require('node:assert/strict');

module.exports = async function providers(page, origin, width) {
    const byLabel = name => page.getByLabel(name, { exact: true });
    const button = name => page.getByRole('button', { name });
    async function capture(state) {
        if (process.env.BACKOFFICE_QA_SHOTS === '1') {
            await page.screenshot({ path: '/tmp/balda-provider-' + width + '-' + state + '.png', fullPage: true });
        }
    }
    const save = button('Save provider');
    const advanced = page.locator('summary').filter({ hasText: 'Advanced settings' });
    const link = name => page.getByRole('link', { name, exact: true });
    await page.goto(origin + '/providers');
    await link('Pools').click();
    await byLabel('Search pools').fill('team');
    await button('Apply').click();
    await page.waitForURL(url => url.searchParams.get('q') === 'team' && url.searchParams.get('tab') === 'pools');
    await link('Add pool').click();
    await byLabel('Pool ID').fill('team');
    const picker = byLabel('Available providers');
    assert.equal(await picker.locator('option').count(), 3);
    for (const id of ['alpha', 'beta']) {
        await picker.selectOption(id);
        await button('Add member').click();
    }
    assert.ok(await picker.isDisabled());
    await button('Remove beta').click();
    await picker.selectOption('beta');
    await button('Add member').click();
    await button('Move beta up').click();
    await capture('pool');
    await button('Save pool').click();
    await page.getByRole('heading', { name: 'Edit pool' }).waitFor();
    assert.equal(await page.locator('[name=pool_members]').inputValue(), 'beta\nalpha');
    await link('All pools').click();
    await link('Add pool').waitFor();
    await page.goto(origin + '/providers?new=1&q=local');
    await button('ACP agent').waitFor();
    const check = button('Check configuration');
    assert.equal(await byLabel('Provider ID').count(), 0);
    assert.equal(await button('Provider pool').count(), 0);
    await capture('types');
    // Driver rules need one pass. Exercise OpenCode at both widths.
    const driverCases = width === 1280 ? [
        ['OpenAI', ['Model', 'New API key']],
        ['DeepSeek', ['Model', 'New API key']],
        ['Google AI Studio', ['Model']],
        ['ACP Registry', ['Registry ID']],
    ] : [];
    for (const [name, fields] of driverCases) {
        await button(name === 'ACP Registry' ? 'ACP agent' : 'Cloud API').click();
        await button(name).click();
        for (const field of fields) assert.ok(await byLabel(field).evaluate(input => input.required));
        if (name === 'Google AI Studio') {
            assert.equal(await byLabel('New API key').count(), 0);
            assert.equal(await byLabel('Reasoning effort').count(), 0);
            await byLabel('Provider ID').fill('hosted');
            await byLabel('Model').fill('gemini');
            await byLabel('API key').selectOption('replace');
            await byLabel('New API key').fill('   ');
            await check.click();
            await page.getByText('Enter a non-empty API key.').waitFor();
            assert.equal(await byLabel('New API key').inputValue(), '');
        }
        if (name === 'OpenAI' || name === 'DeepSeek') {
            await advanced.click();
            assert.deepEqual(await byLabel('Reasoning effort').locator('option').evaluateAll(
                options => options.map(option => option.value)), ['', 'none']);
            assert.equal(await page.locator('#provider-timeout-error').count(), 0);
            await byLabel('Reasoning effort').selectOption('none');
            await advanced.click();
        }
        if (name === 'OpenAI') {
            await byLabel('Provider ID').fill('example');
            await byLabel('Model').fill('model-a');
            await byLabel('New API key').fill('synthetic-secret');
            await advanced.click();
            await byLabel('Timeout').fill('invalid');
            await advanced.click();
            await check.click();
            await page.getByText('Enter a positive duration such as 30s.').waitFor();
            assert.equal(await byLabel('New API key').inputValue(), '');
            assert.equal(await byLabel('Model').inputValue(), 'model-a');
            assert.ok(await byLabel('Timeout').isVisible());
            assert.ok(!(await page.content()).includes('synthetic-secret'));
            await byLabel('Timeout').fill('30s');
            await byLabel('New API key').fill('synthetic-secret');
            await check.click();
            await save.waitFor();
            assert.ok(!(await page.locator('body').innerText()).includes('synthetic-secret'));
            await button('Back').click();
            assert.equal(await byLabel('New API key').inputValue(), 'synthetic-secret');
        }
        await button('Change preset').click();
        await button('Back').click();
    }
    await button('ACP agent').click();
    await capture('presets');
    await button('OpenCode').focus();
    await page.keyboard.press('Enter');
    assert.equal(await byLabel('Extra arguments').isVisible(), false);
    assert.equal(await byLabel('New API key').count(), 0);
    await byLabel('Provider ID').fill('local');
    await capture('basic');
    await check.click();
    await save.waitFor();
    await capture('check');
    await button('Back').click();
    assert.equal(await byLabel('Provider ID').inputValue(), 'local');
    await check.click();
    await save.click();
    await page.waitForURL(origin + '/providers/local?q=local');
    await page.reload();
    assert.equal(await byLabel('Provider ID').inputValue(), 'local');
    assert.ok(await byLabel('Provider ID').evaluate(el => el.readOnly));
    await advanced.click();
    await byLabel('Extra arguments').fill('--verbose');
    await byLabel('MCP servers').fill('balda');
    await byLabel('Environment variables').selectOption('replace');
    await byLabel('New environment').fill('invalid-environment-secret');
    await advanced.click();
    await save.click();
    await page.locator('#provider-environment-error').waitFor();
    assert.equal(await byLabel('New environment').inputValue(), '');
    await capture('invalid');
    assert.ok(!(await page.content()).includes('invalid-environment-secret'));
    await byLabel('Environment variables').selectOption('keep');
    await advanced.click();
    await byLabel('Model (optional)').fill('custom-model');
    await save.click();
    await page.locator('input[name=expected_version][value="3"]').first().waitFor({ state: 'attached' });
    await page.reload();
    await advanced.click();
    assert.equal(await byLabel('MCP servers').inputValue(), 'balda');
    assert.equal(await byLabel('Extra arguments').inputValue(), '--verbose');
    assert.equal(await byLabel('Model (optional)').inputValue(), 'custom-model');
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await byLabel('Model (optional)').fill('conflict');
    await save.click();
    await page.getByText(/provider inventory changed/i).waitFor();
    await page.getByRole('link', { name: 'Cancel' }).click();
    await page.waitForURL(origin + '/providers?q=local');
    await page.goto(origin + '/providers/live');
    await page.getByText('dynamic-model', { exact: true }).waitFor();
    await page.getByText('Fast forward: Supported', { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    assert.equal(await save.count(), 0);
};
