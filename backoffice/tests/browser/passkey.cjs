const assert = require('node:assert/strict');
const { chromium } = require('playwright');

// Run only against the local QA Core. This exercises a real passkey lifecycle.
const origin = process.env.BACKOFFICE_QA_URL;
assert.equal(origin, 'http://localhost:8097');
const password = process.env.BACKOFFICE_QA_PASSWORD;
assert(password);

async function exercise(browser, width) {
    const context = await browser.newContext({ viewport: { width, height: 920 } });
    const page = await context.newPage();
    page.setDefaultTimeout(9000);
    const cdp = await context.newCDPSession(page);
    await cdp.send('WebAuthn.enable');
    const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', { options: {
        protocol: 'ctap2', ctap2Version: 'ctap2_1', transport: 'internal',
        hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true,
    } });
    const errors = [];
    let starts = 0;
    let finishes = 0;
    page.on('pageerror', error => errors.push(error.message));
    page.on('request', request => {
        const path = new URL(request.url()).pathname;
        if (!path.startsWith('/login/passkey/')) return;
        if (request.method() !== 'POST' || /"(username|password|transaction)":/.test(request.postData() || '')) {
            errors.push('Unexpected passkey request payload');
        }
        if (path.endsWith('/start')) starts++;
        if (path.endsWith('/finish')) finishes++;
    });
    const role = (type, name) => page.getByRole(type, { name, exact: true });
    const button = name => role('button', name);
    const title = name => role('heading', name).waitFor();
    const screenshot = async name => {
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
        if (process.env.BACKOFFICE_QA_SHOTS) {
            await page.screenshot({ path: '/tmp/balda-passkey-' + width + '-' + name + '.png' });
        }
    };
    const signOut = async () => {
        await button('Sign out').click();
        await title('Sign in');
    };
    const passwordLogin = async () => {
        await page.getByLabel('Username').fill('administrator');
        await page.getByLabel('Password', { exact: true }).fill(password);
        await button('Sign in').click();
    };
    const settings = page.getByRole('region', { name: 'Two-factor authentication' });
    const authorize = async mode => {
        await role('link', 'Account').click();
        await title('Account');
        await button(mode + ' passkey').click();
        await settings.getByLabel('Current password').fill(password);
        if (mode !== 'Enable') await settings.getByRole('checkbox').check();
        await button(mode === 'Enable' ? 'Register passkey' : mode + ' passkey').click();
        if (mode !== 'Disable') await button('Continue registration').click();
        await settings.getByText(mode === 'Disable' ? 'Passkey disabled' : 'Passkey enabled').waitFor();
        if (mode !== 'Disable') await button('Replace passkey').waitFor();
        await screenshot('account-' + mode);
    };
    const passkey = button('Sign in with passkey');
    try {
        await page.goto(origin + '/login');
        await passkey.waitFor();
        assert.equal((await passkey.boundingBox()).width, (await button('Sign in').boundingBox()).width);
        await screenshot('initial');
        await page.evaluate(() => { PublicKeyCredential.parseRequestOptionsFromJSON = undefined; });
        await passkey.click();
        await page.getByRole('alert').filter({ hasText: 'supported browser' }).waitFor();
        assert.equal(starts, 0);
        await page.reload();
        await passwordLogin();
        await title('Overview');
        await authorize('Enable');
        const { credentials } = await cdp.send('WebAuthn.getCredentials', { authenticatorId });
        assert(credentials.some(key => key.isResidentCredential && key.rpId === 'localhost'));
        await signOut();

        await cdp.send('WebAuthn.setAutomaticPresenceSimulation', { authenticatorId, enabled: false });
        await passkey.focus();
        await page.keyboard.press('Enter');
        await button('Cancel passkey sign-in').click();
        await page.getByRole('alert').filter({ hasText: 'did not finish' }).waitFor();
        assert.equal(finishes, 0);
        assert.equal(starts, 1);
        await screenshot('cancel');
        await cdp.send('WebAuthn.setAutomaticPresenceSimulation', { authenticatorId, enabled: true });
        // A bad assertion must leave an operable login page. The next attempt starts fresh.
        await page.route('**/login/passkey/finish', route => route.continue({
            postData: JSON.stringify({ assertion: '{"id":"invalid"}' }),
        }), { times: 1 });
        await passkey.click();
        await page.getByRole('alert').filter({ hasText: 'failed or expired' }).waitFor();
        await screenshot('retry');
        assert.equal(await page.getByLabel('Username').inputValue(), '');
        assert.equal(await page.getByLabel('Password', { exact: true }).inputValue(), '');
        await passkey.click();
        await title('Overview');
        assert.equal(starts, 3);
        assert.equal(finishes, 2);
        await authorize('Replace');
        await signOut();
        await passkey.click();
        await title('Overview');
        await signOut();
        await passwordLogin();
        await title('Verify your passkey');
        await screenshot('second-factor');
        await button('Continue with passkey').click();
        await title('Overview');
        await authorize('Disable');
        await signOut();
        await passwordLogin();
        await title('Overview');
        assert.deepEqual(errors, []);
        console.log('Passkey and password login verified at ' + width + ' px');
    } catch (error) {
        if (process.env.BACKOFFICE_QA_SHOTS) await page.screenshot({ path: '/tmp/balda-passkey-failure.png' });
        throw error;
    } finally {
        await context.close();
    }
}

(async () => {
    const browser = await chromium.launch({ headless: true });
    try {
        for (const width of [1280, 390]) await exercise(browser, width);
    } finally {
        await browser.close();
    }
})().catch(error => { console.error(error); process.exitCode = 1; });
