const { chromium } = require('playwright');
const { execFileSync } = require('node:child_process');
const { randomBytes } = require('node:crypto');
const assert = require('node:assert/strict');

const origin = 'http://localhost:8097';
const advanced = Boolean(process.env.ADVANCED_COMPOSE);
const original = (advanced ? 'advanced-qa-' : 'simple-qa-') + randomBytes(8).toString('hex');
let project = original;
function docker(...args) {
    return execFileSync('docker', args, { encoding: 'utf8', timeout: 120000, stdio: ['ignore', 'pipe', 'pipe'] }).trim();
}
function compose(...args) {
    return docker('compose', '-p', project, '-f', process.env.ADVANCED_COMPOSE || process.env.SIMPLE_COMPOSE, ...args);
}
function start() {
    try {
        compose('up', '-d', '--wait', '--wait-timeout', '90');
    } catch (error) {
        console.error(compose('ps', '-a', '--format', '{{.Service}} {{.State}} {{.Health}}'));
        throw error;
    }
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
        let page = await browser.newPage({ viewport: { width: 390, height: 844 } });
        let overview = page.getByRole('heading', { name: 'Overview', exact: true });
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
        let secret = await password.inputValue();
        if (!/^[\w-]{32}$/.test(secret)) throw new Error('Expected a generated password');
        const submit = p => p.getByRole('button', { name: 'Get started' }).click();
        if (advanced) {
            const other = await browser.newPage();
            await other.goto(link).catch(() => { throw new Error('Could not open second setup page'); });
            const secondPassword = await other.locator('#password').inputValue();
            if (!secondPassword || secondPassword === secret) throw new Error('Expected distinct administrator passwords');
            await Promise.all([submit(page), submit(other)]);
            const secondOverview = other.getByRole('heading', { name: 'Overview', exact: true });
            const secondWon = await Promise.any([overview.waitFor().then(() => false), secondOverview.waitFor().then(() => true)]);
            const loser = secondWon ? page : other;
            if (secondWon) {
                page = other;
                overview = secondOverview;
                secret = secondPassword;
            }
            const sql = (db, query) => compose('exec', '-T', 'postgres', 'psql', '-U', 'postgres', '-d', db, '-Atqc', query);
            assert.equal(sql('balda', 'SELECT count(*) FROM balda_users'), '1');
            assert.equal(sql('backoffice', 'SELECT count(*) > 0 FROM sessions'), 't');
            assert.equal(sql('postgres', "SELECT has_database_privilege('balda','backoffice','connect') OR has_database_privilege('backoffice','balda','connect')"), 'f');
            await loser.close();
            console.log('Concurrent claims produced one administrator with isolated PostgreSQL roles');
        } else {
            await submit(page);
            await overview.waitFor();
        }
        assert.throws(issue);
        await page.goto(origin + '/integrations/new');
        await page.getByRole('link', { name: 'Set up provider' }).click();
        await page.waitForURL(origin + '/providers');
        await page.goto(origin);
        await overview.waitFor();
        console.log('Administrator created and signed in without a provider');
        compose('down');
        start();
        await page.setViewportSize({ width: 1280, height: 900 });
        await open(page);
        await overview.waitFor();
        assert.equal((await page.locator('a[href="/settings/webhooks"]').count()) > 0, advanced);
        if (advanced) {
            assert.equal(compose('port', 'gateway', '8098'), '127.0.0.1:8098');
            const ready = async () => {
                for (let attempt = 0; attempt < 30; attempt++) {
                    const res = await page.request.get('http://127.0.0.1:8098/readyz', { timeout: 2000 }).catch(() => null);
                    if (res?.status() === 204) return;
                    await page.waitForTimeout(500);
                }
                throw new Error('Gateway did not reach Core through JetStream');
            };
            await ready();
            const privateAPI = await page.request.get('http://127.0.0.1:8098/api/core/v1/setup/status');
            assert.equal(privateAPI.status(), 404);
            const services = JSON.parse(compose('config', '--format', 'json')).services;
            assert.deepEqual(Object.keys(services.gateway.networks).sort(), ['broker', 'edge']);
            assert.deepEqual(services.gateway.volumes.map(v => [v.source, v.read_only]), [['gateway_secrets', true]]);
            assert.equal(services.postgres.ports, undefined);
            assert.equal(services.nats.ports, undefined);
            compose('stop', 'gateway');
            await page.reload();
            await overview.waitFor();
            compose('start', 'gateway');
            await ready();
            compose('stop', 'nats');
            const offline = await page.request.get('http://127.0.0.1:8098/readyz');
            assert.equal(offline.status(), 503);
            compose('start', 'nats');
            await ready();
            console.log('Gateway lost readiness and reconnected to the external broker');
        }
        const addProvider = async id => {
            await page.goto(origin + '/providers?new=1');
            await page.getByRole('button', { name: /ACP agent/ }).click();
            await page.getByRole('button', { name: /OpenCode/ }).click();
            await page.getByLabel('Provider ID', { exact: true }).fill(id);
            await page.getByRole('button', { name: 'Use defaults' }).click();
            await page.getByRole('button', { name: 'Save provider' }).click();
            await page.waitForURL(origin + '/providers/' + id);
        };
        const protectedDefault = page.getByRole('link', { name: 'Choose another default' });
        await page.setViewportSize({ width: 390, height: 844 });
        await addProvider('alpha');
        await protectedDefault.waitFor();
        await addProvider('beta');
        await page.goto(origin + '/providers?q=beta&sort=desc');
        await page.getByText('Default provider: alpha').waitFor();
        await page.getByRole('link', { name: 'beta', exact: true }).click();
        await page.getByRole('button', { name: 'Make default' }).click();
        const modal = page.getByRole('dialog');
        await modal.getByRole('button', { name: 'Make default' }).click();
        await protectedDefault.waitFor();
        assert.equal(await page.getByRole('button', { name: /Disable provider|Delete provider/ }).count(), 0);
        assert.equal(new URL(page.url()).searchParams.get('q'), 'beta');
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
        await page.setViewportSize({ width: 1280, height: 900 });
        console.log('First assignment and filtered replacement verified without starting an agent');
        await page.getByRole('link', { name: 'Add integration', exact: true }).click();
        await page.getByRole('button', { name: /Telegram/ }).click();
        await page.getByRole('option', { name: 'Use default (beta)' }).waitFor({ state: 'attached' });
        await page.getByLabel('Provider', { exact: true }).selectOption('alpha');
        if (!advanced) assert.equal(await page.getByRole('radio', { name: 'Polling' }).isChecked(), true);
        else await page.getByRole('radio', { name: 'Polling' }).waitFor();
        console.log('Restored browser session and polling editor verified');
        // Rehearse recovery with a cold copy. Never modify the original volumes.
        const config = JSON.parse(compose('config', '--format', 'json'));
        const image = config.services.backoffice.image;
        compose('down');
        if (advanced) {
            // Simulate loss of PostgreSQL without removing any of the source volumes.
            assert.throws(() => docker('run', '--rm', '--network', 'none', '--user', '0',
                '--entrypoint', '/usr/local/bin/advanced-init', '--tmpfs', '/pgdata',
                '-v', original + '_identity:/identity:ro', image),
                error => error.stderr.includes('Restore the original Advanced PostgreSQL volume'));
        }
        project = original + '-restore';
        compose('create');
        for (const volume of Object.keys(config.volumes)) {
            docker('run', '--rm', '--network', 'none', '--user', '0', '--entrypoint', 'cp',
                '-v', original + '_' + volume + ':/source:ro', '-v', project + '_' + volume + ':/target',
                image, '-a', '/source/.', '/target/');
        }
        start();
        await open(page);
        await overview.waitFor();
        await page.goto(origin + '/providers');
        await page.getByText('Default provider: beta').waitFor();
        console.log('A cold copy of all volumes preserved the session and default provider');
        const fresh = await browser.newPage();
        await fresh.goto(origin + '/setup');
        await fresh.waitForURL(origin + '/login');
        await fresh.getByLabel('Username').fill('superuser');
        await fresh.locator('#password').fill(secret);
        await fresh.getByRole('button', { name: 'Sign in', exact: true }).click();
        await fresh.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
        for (const source of [compose('logs'), compose('config'), JSON.stringify(await fresh.evaluate(() => history.state))]) {
            if (source.includes(secret) || source.includes(code) || /(?:nats|postgres):\/\/\w+:[0-9a-f]{64}@/.test(source)) throw new Error('Setup credential disclosed');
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
