const assert = require('node:assert/strict');

module.exports = async function providers(page, origin, width) {
    const catalog = 'https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json';
    await page.route(catalog, route => route.fulfill({
        headers: { 'Access-Control-Allow-Origin': '*' },
        json: { agents: [{ id: 'demo-agent', name: 'Demo' }, { id: '-flag', name: 'Invalid' }] },
    }));
    const byLabel = name => page.getByLabel(name, { exact: true });
    const button = name => page.getByRole('button', { name });
    async function capture(state) {
        if (process.env.BACKOFFICE_QA_SHOTS === '1') {
            await page.screenshot({ path: '/tmp/balda-provider-' + width + '-' + state + '.png', fullPage: true });
        }
    }
    await page.route(catalog, route => route.abort(), { times: 1 });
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
    await button('Make default').click();
    const modal = page.getByRole('dialog');
    await modal.getByText('alpha → team').waitFor();
    await capture('default-confirm');
    await page.keyboard.press('Escape');
    await modal.waitFor({ state: 'hidden' });
    await button('Make default').click();
    await modal.getByRole('button', { name: 'Make default' }).click();
    await page.getByText('Default', { exact: true }).first().waitFor();
    await link('Choose another default').waitFor();
    assert.equal(await button('Disable pool').count(), 0);
    assert.equal(await button('Delete pool').count(), 0);
    await capture('default-pool');
    await link('All pools').click();
    await page.getByText('Default provider: team').waitFor();
    assert.equal(new URL(page.url()).searchParams.get('q'), 'team');
    await capture('default-list');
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
        if (name === 'ACP Registry') {
            await page.getByText(/ACP catalog unavailable/).waitFor();
            await byLabel('Registry ID').fill('team/demo-agent');
            assert.match(await byLabel('Command').innerText(), /run team\/demo-agent$/);
        }
        if (name === 'Google AI Studio') {
            assert.equal(await byLabel('New API key').count(), 0);
            assert.equal(await byLabel('Reasoning effort').count(), 0);
            await byLabel('Provider ID').fill('hosted');
            await byLabel('API key').selectOption('replace');
            await byLabel('New API key').fill('   ');
            await button('Enter model ID manually').click();
            await byLabel('Model').fill('gemini');
            await check.click();
            await page.getByText('Enter a non-empty API key.').waitFor();
            assert.equal(await byLabel('New API key').inputValue(), '');
        }
        assert.equal(await advanced.count(), 0);
        if (name === 'OpenAI') {
            await byLabel('Provider ID').fill('example');
            await byLabel('New API key').fill('synthetic-secret');
            await button('Load models').click();
            await byLabel('Model').selectOption('model-a');
            await byLabel('New API key').fill('replacement');
            assert.equal(await byLabel('Model').inputValue(), '');
            assert.equal(await byLabel('Model').locator('option').count(), 1);
            await byLabel('New API key').fill('synthetic-secret');
            await button('Load models').click();
            await byLabel('Model').selectOption('model-a');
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
    await page.mouse.move(0, 0);
    await capture('presets');
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.equal(await page.getByText(/npx -y/).count(), 0);
    if (width === 1280) {
        for (const [preset, expected] of [
            ['GitHub Copilot', 'copilot --acp --stdio'],
            ['Claude Code', 'npx -y @zed-industries/claude-code-acp@latest'],
            ['Antigravity CLI', 'npx -y @baldaworks/acprun@0.2.1 run antigravity-acp'],
            ['Grok', 'grok agent stdio'],
            ['ACP Registry', 'npx -y @baldaworks/acprun@0.2.1 run acp/demo-agent'],
            ['OpenCode', 'opencode acp'],
        ]) {
            await button(preset).click();
            await byLabel('Run on').selectOption('qa');
            if (preset === 'ACP Registry') {
                const options = page.locator('#provider-registry_id-choices option');
                await options.first().waitFor({ state: 'attached' });
                assert.equal(await options.count(), 1);
                assert.equal(await options.first().getAttribute('label'), 'Demo');
                await byLabel('Registry ID').fill(await options.first().getAttribute('value'));
            }
            assert.equal(await byLabel('Command').innerText(), expected);
            await capture('ssh-' + preset.replaceAll(' ', '-'));
            if (preset === 'ACP Registry') {
                await page.getByText('Launch settings').click();
                await byLabel('Use installed binary').check();
                assert.equal(await byLabel('Command').innerText(), 'acprun run acp/demo-agent');
                await byLabel('Binary path').fill('/opt/bin/acprun');
                assert.equal(await byLabel('Command').innerText(), '/opt/bin/acprun run acp/demo-agent');
                await capture('ssh-registry-installed');
                await byLabel('Use installed binary').uncheck();
                assert.equal(await byLabel('Command').innerText(), expected);
            }
            await button('Change preset').click();
        }
    }
    await button('Codex').click();
    const command = byLabel('Command');
    assert.equal(await command.innerText(), 'npx -y codex-acp@1.11.0');
    await capture('command');
    await page.getByText('Launch settings').click();
    await byLabel('Use installed binary').check();
    assert.equal(await command.innerText(), 'codex-acp');
    await byLabel('Binary path').fill('/opt/bin/codex-acp');
    await capture('launch');
    await byLabel('Run on').selectOption('qa');
    assert.equal(await command.innerText(), 'npx -y codex-acp@1.11.0');
    await capture('ssh-Codex');
    await byLabel('Run on').selectOption('');
    assert.equal(await command.innerText(), '/opt/bin/codex-acp');
    await button('Change preset').click();
    await button('OpenCode').focus();
    await page.keyboard.press('Enter');
    assert.equal(await command.innerText(), 'opencode acp');
    assert.equal(await byLabel('Extra arguments').isVisible(), false);
    assert.equal(await byLabel('New API key').count(), 0);
    await byLabel('Provider ID').fill('local');
    assert.equal(await advanced.count(), 0);
    await capture('basic');
    await button('Use defaults').click();
    await save.waitFor();
    await button('Back').click();
    if (width === 1280) {
        await button('Connect').click();
        await byLabel('Reasoning').waitFor();
        await page.route('**/providers/probes/sample', route => route.fulfill({ status: 410 }), { times: 1 });
        await byLabel('Model').selectOption('local/example');
        await page.getByText(/Connection expired/).waitFor();
        await capture('expired');
        await button('Reconnect').click();
        await byLabel('Reasoning').waitFor();
        await page.route('**/providers/probes/sample', async route => {
            if (route.request().method() !== 'PATCH') return route.continue();
            const upstream = await route.fetch();
            const json = await upstream.json();
            json.conflicts = ['effort'];
            await route.fulfill({ json });
        }, { times: 1 });
        await byLabel('Model').selectOption('local/example');
        await button('Reset Reasoning').waitFor();
        assert.ok(await check.isDisabled());
        await capture('conflict');
        await button('Disconnect').click();
    }
    await button('Connect').click();
    await byLabel('Reasoning').waitFor();
    assert.equal(await byLabel('Reasoning').locator('option[value=persistent]').count(), 1);
    await byLabel('Model').selectOption('local/example');
    await byLabel('Reasoning').locator('option[value=persistent]').waitFor({ state: 'detached' });
    await page.getByText(/More agent settings/).click();
    assert.ok(await byLabel('Future').isDisabled());
    await byLabel('Fast mode').selectOption('false');
    await page.locator('[name=probe_revision][value="3"]').waitFor({ state: 'attached' });
    assert.equal(await byLabel('Fast mode').inputValue(), 'false');
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await capture('loaded');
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

    await save.click();
    await page.locator('input[name=expected_version][value="3"]').first().waitFor({ state: 'attached' });
    await page.reload();
    await advanced.click();
    assert.equal(await byLabel('MCP servers').inputValue(), 'balda');
    assert.equal(await byLabel('Extra arguments').inputValue(), '--verbose');
    await advanced.click();
    await button('Connect').click();
    await byLabel('Model').waitFor();
    assert.equal(await byLabel('Model').inputValue(), 'local/example');
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await byLabel('Model').selectOption('local/other');
    await save.click();
    await page.getByText(/provider inventory changed/i).waitFor();
    await page.getByRole('link', { name: 'Cancel' }).click();
    await page.waitForURL(origin + '/providers?q=local');
    await page.goto(origin + '/providers/live?q=live&sort=desc&page=2');
    await page.getByText('dynamic-model', { exact: true }).waitFor();
    await page.getByText('Fast forward: Supported', { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    assert.equal(await save.count(), 0);
    await page.getByText('Default provider retired is unavailable.').waitFor();
    await button('Make default').click();
    await modal.getByRole('button', { name: 'Make default' }).click();
    await page.getByText(/provider inventory changed/i).waitFor();
    const back = new URL(await link('All providers').getAttribute('href'), origin);
    assert.deepEqual(Object.fromEntries(back.searchParams), { page: '2', q: 'live', sort: 'desc' });
    await capture('default-conflict');
};
