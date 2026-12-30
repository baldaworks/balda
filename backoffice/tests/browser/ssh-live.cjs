const assert = require('node:assert/strict');
const { generateKeyPairSync, randomBytes } = require('node:crypto');
const { chromium } = require('playwright');

const { spawn } = require('node:child_process');
const { createInterface } = require('node:readline');

const origin = process.env.BACKOFFICE_QA_URL;
assert.equal(origin, 'http://localhost:8097');
const password = process.env.BACKOFFICE_QA_PASSWORD;
assert(password);

async function exercise(browser, width) {
    const page = await browser.newPage({ viewport: { width, height: 900 } });
    page.setDefaultTimeout(9000);
    const field = name => page.getByLabel(name, { exact: true });
    const button = name => page.getByRole('button', { name, exact: true });
    const tag = 'ssh-' + width + '-' + randomBytes(4).toString('hex');
    const pair = generateKeyPairSync('ed25519');
    const key = pair.privateKey.export({ format: 'pem', type: 'pkcs8' });
    let leaked = false;
    const failures = [];
    page.on('pageerror', e => failures.push(e.name));
    page.on('response', async res => {
        if (['document', 'xhr', 'fetch'].includes(res.request().resourceType())) {
            const body = await res.text().catch(() => '');
            if (body.includes(key.split('\n')[1])) leaked = true;
        }
    });
    async function verify(label) {
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), label);
        assert(!leaked);
        assert(!JSON.stringify(await page.context().cookies()).includes(key.split("\n")[1]));
        assert(!await page.evaluate(value => JSON.stringify(history.state).includes(value), key.split("\n")[1]));
        assert.deepEqual(failures, []);
        if (process.env.BACKOFFICE_QA_SHOTS === '1') {
            await page.screenshot({ path: '/tmp/balda-ssh-' + width + '-' + label + '.png', fullPage: true });
        }
    }
    const host = spawn('go', ['run', './tests/browser/sshhost'], { stdio: ['pipe','pipe','inherit'] });
    try {
        host.stdin.write(pair.publicKey.export({ format:'der', type:'spki' }).toString('base64') + '\n');
        const lines = createInterface({input: host.stdout})[Symbol.asyncIterator]();
        const {port, fingerprint} = JSON.parse((await lines.next()).value);
        await page.goto(origin + '/login');
        await field('Username').fill('administrator');
        await field('Password').fill(password);
        await button('Sign in').click();
        await page.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
        await page.goto(origin + '/ssh-connections');
        await page.getByRole('link', { name: 'Add connection' }).click();
        await field('Name').fill(tag);
        await field('SSH user').fill('fixture');
        await field('Host').fill('127.0.0.1');
        await field('Port').fill('1');
        await field('SHA256 host key fingerprint').fill('SHA256:' + randomBytes(32).toString('base64').slice(0,43));
        await verify('create');
        await field('Private key').fill('invalid');
        await button('Save connection').click();
        await page.getByText('Check this value and try again.').first().waitFor();
        await page.waitForFunction(() => document.querySelector('#ssh-key').value === '');
        await field('Private key').fill(key);
        await button('Save connection').press('Enter');
        await field('Replacement private key').waitFor();
        const detail = page.url();
        await verify('detail');
        await button('Check saved login').click();
        await page.getByRole('alert').filter({ hasText: /unavailable|timed out/i }).waitFor();
        await field('Name').fill(tag + '-edit');
        await button('Save connection').click();
        await page.getByRole('heading', { name: tag + '-edit', exact: true }).waitFor();
        await page.reload();
        assert.equal(await field('Replacement private key').inputValue(), '');
        await button('Delete connection').click();
        await page.getByRole('dialog').waitFor();
        await page.keyboard.press('Escape');
        await page.getByRole('dialog').waitFor({ state: 'detached' });
        await button('Delete connection').click();
        await page.getByRole('dialog').getByRole('button', { name: 'Delete connection' }).click();
        await page.waitForURL(origin + '/ssh-connections');
        await page.goBack();
        assert(!leaked);
        await page.goto(origin + '/ssh-connections?new=1');
        await field('Name').fill(tag);
        await field('SSH user').fill('fixture');
        await field('Host').fill('127.0.0.1');
        await field('Port').fill(String(port));
        await field('SHA256 host key fingerprint').fill(fingerprint);
        await field('Private key').fill(key);
        await button('Save connection').click();
        await field('Replacement private key').waitFor();
        assert.notEqual(page.url(), detail);
        await button('Check saved login').click();
        await page.getByText('SSH login succeeded.', {exact:true}).waitFor();
        const saved = page.url();
        const id = new URL(saved).pathname.split('/').pop();
        for (const driver of ['OpenCode','Codex']) {
            const provider = tag + '-' + driver.toLowerCase();
            await page.goto(origin + '/providers?new=1');
            await page.getByRole('button', { name: /ACP agent/ }).click();
            await page.getByRole('button', {name: new RegExp('^' + driver)}).click();
            await field('Provider ID').fill(provider);
            await page.locator(`input[name=ssh_connection_id][value="${id}"]`).check();
            assert.equal(await field('Model').count(), 0);
            await verify(driver);
            await button('Use defaults').click();
            await button('Save provider').press('Enter');
            await page.waitForURL(url => url.pathname === '/providers/' + provider);
            await page.reload();
            assert.equal(await page.locator('input[name=ssh_connection_id]:checked').inputValue(), id);
        }
        await page.goto(saved);
        await page.getByText(new RegExp(tag + '-codex.*' + tag + '-opencode')).waitFor();
        assert(await button('Delete connection').isDisabled());
        await page.goto(origin + '/ssh-connections?q=' + tag);
        await page.getByRole('link', {name: tag,exact:true}).waitFor();
        await verify('inventory');
        if (width === 1280) {
            for (let i = 0; i < 10; i++) {
                await page.goto(origin + '/ssh-connections?new=1');
                await field('Name').fill(tag + '-extra-' + i);
                await field('SSH user').fill('fixture');
                await field('Host').fill('127.0.0.1');
                await field('Port').fill('1');
                await field('SHA256 host key fingerprint').fill('SHA256:' + randomBytes(32).toString('base64').slice(0,43));
                await field('Private key').fill(key);
                await button('Save connection').click();
                await field('Replacement private key').waitFor();
            }
            await page.goto(origin + '/ssh-connections');
            await field('Search connections').fill(tag);
            await button('Apply').click();
            await page.waitForURL(url => url.searchParams.get('q') === tag);
            await page.getByRole('link',{name:'Sort by name'}).click();
            await page.waitForURL(url => url.searchParams.get('sort') === 'desc');
            await page.getByRole('link',{name:'Next page'}).click();
            await page.waitForURL(url => url.searchParams.get('page') === '2');
            assert.equal(new URL(page.url()).searchParams.get('q'),tag);
            await page.getByRole('link',{name:tag,exact:true}).click();
            await page.getByRole('link',{name:'All connections'}).click();
            await page.waitForURL(url => url.searchParams.get('page') === '2');
        }
        await page.context().clearCookies();
        await page.goto(origin + '/login');
        await field('Username').fill('operator');
        await field('Password').fill(password);
        await button('Sign in').click();
        await page.getByRole('heading', { name: 'Overview', exact: true }).waitFor();
        assert.equal(await page.locator('a[href="/ssh-connections"]').count(), 0);
        assert.equal((await page.goto(origin + '/ssh-connections')).status(), 403);
        console.log('SSH CRUD and provider reuse passed at', width);
    } catch (err) {
        console.error(new URL(page.url()).pathname, await page.locator('[role=alert], .invalid-feedback, h1').allTextContents());
        throw err;
    } finally { host.stdin.end(); await page.close(); }
}

(async () => {
    const browser = await chromium.launch();
    try { for (const width of [1280,390]) await exercise(browser,width); }
    finally { await browser.close(); }
})().catch(e => { console.error(e.name, e.message.slice(0,400)); process.exitCode = 1; });
