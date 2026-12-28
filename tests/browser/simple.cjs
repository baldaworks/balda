const { chromium } = require('playwright');
const { execFileSync } = require('node:child_process');
const { randomBytes } = require('node:crypto');
const assert = require('node:assert/strict');

const origin = 'http://localhost:8097';
const original = 'simple-qa-' + randomBytes(8).toString('hex');
let project = original;
function docker(...args) {
    return execFileSync('docker', args, { encoding: 'utf8', timeout: 120000, stdio: ['ignore', 'pipe', 'pipe'] }).trim();
}
function compose(...args) {
    return docker('compose', '-p', project, '-f', process.env.SIMPLE_COMPOSE, ...args);
}
function start() {
    compose('up', '-d', '--wait', '--wait-timeout', '90');
    assert.equal(compose('port', 'core', '8097'), '127.0.0.1:8097');
}
async function open(page) {
    for (let i = 0; i < 30; i++) {
        try {
            const res = await page.goto(origin, { timeout: 3000 });
            if (res.ok()) return;
        } catch { /* The HTTP listener is still starting. */ }
        await page.waitForTimeout(500);
    }
    throw new Error('Browser UI did not become ready');
}
async function run() {
    const browser = await chromium.launch();
    try {
        start();
        const page = await browser.newPage({ viewport: { width: 390, height: 844 } });
        const overview = page.getByRole('heading', { name: 'Overview', exact: true });
        const core = compose('ps', '-q', 'core');
        const issue = () => docker('exec', '-t', core, '/usr/local/bin/balda', 'setup-link');
        const link = issue();
        const code = link.split('#token=')[1];
        if (!code || !/^[\w-]{43}$/.test(code) || link !== origin + '/setup#token=' + code) {
            throw new Error('Expected a local setup link');
        }
        // Avoid including a live URL in browser failure diagnostics.
        await page.goto(link).catch(() => { throw new Error('Could not open setup link'); });
        const password = page.locator('#password');
        await password.waitFor();
        if (page.url() !== origin + '/setup') throw new Error('Setup URL was not cleared');
        assert.equal(await page.locator('#code').count(), 0);
        const secret = await password.inputValue();
        if (!/^[\w-]{32}$/.test(secret)) throw new Error('Expected a generated password');
        await page.getByRole('button', { name: 'Get started' }).click();
        await overview.waitFor();
        assert.throws(issue);
        console.log('Administrator created and signed in without a provider');
        compose('down');
        start();
        await page.setViewportSize({ width: 1280, height: 900 });
        await open(page);
        await overview.waitFor();
        assert.equal(await page.locator('a[href="/settings/webhooks"]').count(), 0);
        await page.goto(origin + '/integrations/new');
        await page.getByRole('button', { name: /Telegram/ }).click();
        assert.equal(await page.getByRole('radio', { name: 'Polling' }).isChecked(), true);
        console.log('Restored browser session and polling editor verified');
        // Rehearse recovery with a cold copy. Never modify the original volumes.
        const image = JSON.parse(compose('config', '--format', 'json')).services.backoffice.image;
        compose('down');
        project = original + '-restore';
        compose('create');
        for (const volume of ['identity', 'core', 'backoffice']) {
            docker('run', '--rm', '--network', 'none', '--user', '0', '--entrypoint', 'cp',
                '-v', original + '_' + volume + ':/source:ro', '-v', project + '_' + volume + ':/target',
                image, '-a', '/source/.', '/target/');
        }
        start();
        await open(page);
        await overview.waitFor();
        console.log('A cold copy of all three volumes preserved the session');
        const fresh = await browser.newPage();
        await fresh.goto(origin + '/setup');
        await fresh.waitForURL(origin + '/login');
        await fresh.getByLabel('Username').fill('superuser');
        await fresh.locator('#password').fill(secret);
        await fresh.getByRole('button', { name: 'Sign in', exact: true }).click();
        await fresh.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
        for (const source of [compose('logs'), compose('config'), JSON.stringify(await fresh.evaluate(() => history.state))]) {
            if (source.includes(secret) || source.includes(code)) throw new Error('Setup credential disclosed');
        }
        console.log('Reopening setup redirected to login and a new session succeeded');
    } finally {
        await browser.close();
        if (project !== original) {
            compose('down', '-v');
            project = original;
        }
        compose('down', '-v');
    }
}
run().catch(error => {
    console.error(error.message.split('\n')[0]);
    process.exitCode = 1;
});
