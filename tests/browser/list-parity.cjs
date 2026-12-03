const assert = require('node:assert/strict');
const { chromium } = require('playwright');

const [origin, viewport] = process.argv.slice(2);
const width = Number(viewport);

async function checkLists(page) {
    await page.goto(origin + '/v2/login');
    await page.getByLabel('Username').fill('administrator');
    await page.getByLabel('Password').fill('synthetic password');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await page.waitForURL(origin + '/v2');

    await page.goto(origin + '/v2/schedules');
    await page.getByLabel('Lifecycle').selectOption('all');
    await page.getByLabel('State').selectOption('active');
    await page.getByLabel('Sort by ID').selectOption('desc');
    await page.getByRole('button', { name: 'Apply', exact: true }).click();
    await page.waitForURL(url => url.searchParams.get('state') === 'active');
    const inventory = page.getByRole('region', { name: 'Recurring schedules' });
    await inventory.getByRole('columnheader', { name: 'Report to', exact: true }).waitFor();
    await inventory.getByRole('columnheader', { name: 'Last run (UTC)', exact: true }).waitFor();
    const first = inventory.getByRole('row').filter({ hasText: 'job-11' });
    await first.getByRole('cell', { name: 'daily-alerts', exact: true }).waitFor();
    await first.getByRole('cell', { name: '2026-12-03 08:00:00 UTC', exact: true }).waitFor();
    await inventory.getByRole('row').filter({ hasText: 'job-10' }).getByRole('cell', { name: 'None', exact: true }).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    if (width === 390) {
        await inventory.press('ArrowRight');
        await page.waitForFunction(() => document.querySelector('[aria-labelledby="schedule-inventory-title"]').scrollLeft > 0);
    }

    await page.getByRole('link', { name: 'Next page' }).click();
    await page.waitForURL(url => url.searchParams.get('page') === '2');
    await inventory.getByRole('link', { name: 'job-01', exact: true }).click();
    await page.getByRole('link', { name: 'Disable schedule', exact: true }).click();
    await page.getByRole('button', { name: 'Disable schedule', exact: true }).click();
    await page.getByRole('link', { name: 'Enable schedule', exact: true }).waitFor();
    await page.getByRole('link', { name: 'All schedules', exact: true }).click();
    await page.waitForURL(url => url.pathname === '/v2/schedules' && url.searchParams.get('page') === '1');
    assert.deepEqual(Object.fromEntries(new URL(page.url()).searchParams), {
        lifecycle: 'all', state: 'active', sort: 'desc', page: '1',
    });
    await inventory.getByRole('link', { name: 'job-11', exact: true }).waitFor();

    await page.goto(origin + '/v2/memory');
    await page.getByLabel('Search facts').fill('Sample fact');
    await page.getByLabel('Sort by creation').selectOption('desc');
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await page.waitForURL(url => url.searchParams.get('q') === 'Sample fact');
    await page.getByRole('link', { name: 'Next page' }).click();
    await page.waitForURL(url => url.searchParams.get('page') === '2');
    await page.getByRole('link', { name: 'Edit fact 1', exact: true }).click();
    await page.getByLabel('Confirm deletion').check();
    await page.getByRole('button', { name: 'Delete fact', exact: true }).click();
    await page.waitForURL(url => url.pathname === '/v2/memory' && url.searchParams.get('page') === '1');
    assert.deepEqual(Object.fromEntries(new URL(page.url()).searchParams), {
        q: 'Sample fact', sort: 'desc', page: '1',
    });
    await page.getByText('Sample fact 02', { exact: true }).waitFor();
    assert.equal(await page.getByText('No facts match your search.', { exact: true }).count(), 0);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
}

async function main() {
    const browser = await chromium.launch();
    try {
        const page = await browser.newPage({ viewport: { width, height: 850 } });
        page.setDefaultTimeout(10000);
        const pageErrors = [];
        page.on('pageerror', error => pageErrors.push(error.message));
        await checkLists(page);
        assert.deepEqual(pageErrors, []);
        console.log('Login, both filtered last-page regressions, and schedule columns passed.');
    } finally {
        await browser.close();
    }
}

main().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
