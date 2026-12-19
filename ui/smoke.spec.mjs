import { test, expect } from '@playwright/test';

const urls = JSON.parse(process.env.ZIBA_SMOKE_URLS || '{}');

test.beforeEach(async ({ page, request }) => {
  expect(Object.keys(urls)).toHaveLength(4);
  for (const url of Object.values(urls)) expect((await request.get(`${url}/__reset`)).ok()).toBeTruthy();
  // Even an accidental new external asset cannot contact a publisher/provider.
  await page.route('**/*', route => Object.values(urls).includes(new URL(route.request().url()).origin)
    ? route.continue() : route.abort());
  page.on('pageerror', error => { throw error; });
});

async function checkLayout(page) {
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.getByRole('main')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
}

test('complete the setup journey without collection', async ({ page }, info) => {
  await page.goto(urls.setup);
  await expect(page).toHaveURL(`${urls.setup}/setup/interests`);
  await page.getByRole('link', { name: 'Add interest' }).click();
  await page.getByLabel('Interest name').fill('Browser smoke');
  await page.getByLabel('Priority', { exact: true }).fill('1');
  await page.getByRole('button', { name: 'Save interest' }).click();
  await page.getByRole('link', { name: 'Next: sources' }).click();
  await page.getByRole('link', { name: 'Add source' }).click();
  await page.getByLabel('Name', { exact: true }).fill('Safe test feed');
  await page.getByRole('combobox', { name: 'Type', exact: true }).selectOption('newsletter');
  if (info.project.use.javaScriptEnabled !== false) await expect(page.getByLabel('Username')).toBeVisible();
  await page.getByRole('combobox', { name: 'Type', exact: true }).selectOption('rss');
  await page.getByLabel('Address', { exact: true }).fill('https://example.invalid/feed');
  await page.getByRole('button', { name: 'Save source' }).click();
  await page.getByRole('button', { name: 'Next: schedule' }).click();
  await page.getByLabel('Run every', { exact: true }).fill('0');
  await page.getByLabel('Start the first collection after setup').uncheck();
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('setup.png'), fullPage: true });
  await page.getByRole('button', { name: 'Finish setup' }).click();
  await expect(page.getByRole('heading', { name: 'Nothing new to show yet' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Nothing new to show yet' })).toBeVisible();
});

test('read escaped content and persist read state with keyboard navigation', async ({ page }, info) => {
  await page.goto(urls.populated);
  await checkLayout(page);
  await page.getByRole('link', { name: 'Ziba', exact: true }).focus();
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: 'Last 24 hours', exact: true })).toBeFocused();
  await page.getByRole('link', { name: 'Read in Ziba', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'A safe synthetic article' })).toBeVisible();
  await expect(page.locator('.body')).toContainText('<script>window.__zibaInjected = true</script>');
  expect(await page.evaluate(() => window.__zibaInjected)).toBeUndefined();
  await expect(page.getByRole('link', { name: 'Open original' }).first()).toHaveAttribute('rel', 'noreferrer noopener');
  await page.getByRole('button', { name: 'Mark read' }).first().click();
  await expect(page.getByRole('button', { name: 'Unread' })).toHaveCount(2);
  await page.reload();
  await expect(page.getByRole('button', { name: 'Unread' })).toHaveCount(2);
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('reader.png'), fullPage: true });
});

test('empty digest and configuration remain usable', async ({ page }, info) => {
  await page.goto(urls.empty);
  await expect(page.getByRole('heading', { name: 'Nothing new to show yet' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back to top' })).toHaveCount(0);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.getByRole('link', { name: 'Sources', exact: true }).click();
  await expect(page.getByRole('table')).toContainText('Synthetic feed');
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('sources.png'), fullPage: true });
});

test('missing article and unavailable storage show errors promptly', async ({ page }) => {
  expect((await page.goto(`${urls.populated}/article/999999`)).status()).toBe(404);
  expect((await page.goto(urls.error)).status()).toBe(500);
  await expect(page.locator('body')).toContainText('something went wrong');
});
