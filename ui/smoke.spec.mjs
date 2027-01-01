import { test, expect } from '@playwright/test';
import { checkSmokeProfile } from '../.github/scripts/check-evidence.mjs';

const urls = JSON.parse(process.env.ZIBA_SMOKE_URLS || '{}');

test.beforeEach(async ({ page, request, isMobile, browserName }, info) => {
  // Check real browser behavior before each journey. page.evaluate itself can
  // run with JS disabled, so use a parser-inserted script to test page scripts.
  await page.setContent('<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><script>window.__zibaSmokeJavaScript = true</script>');
  const observed = await page.evaluate(() => ({
    javaScriptEnabled: window.__zibaSmokeJavaScript === true,
    hasTouch: navigator.maxTouchPoints > 0,
    colorScheme: matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light',
  }));
  const profile = { browserName, viewport: page.viewportSize(), isMobile, ...observed };
  checkSmokeProfile(info.project.name, profile);
  info.annotations.push({ type: 'ziba-profile', description: JSON.stringify(profile) });
  expect(Object.keys(urls)).toHaveLength(4);
  for (const url of Object.values(urls)) expect((await request.get(`${url}/__reset`)).ok()).toBeTruthy();
  // Even an accidental new external asset cannot contact a publisher/provider.
  await page.route('**/*', route => Object.values(urls).includes(new URL(route.request().url()).origin)
    ? route.continue() : route.abort());
  page.on('pageerror', error => { throw error; });
});

async function checkLayout(page, remScale = 1) {
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.getByRole('main')).toBeVisible();
  const layout = await page.evaluate(() => {
    const root = document.documentElement;
    const link = document.querySelector('link[rel="stylesheet"][href="/static/style.css"]');
    let stylesheetLoaded = false;
    try {
      stylesheetLoaded = Boolean(link?.sheet && !link.sheet.disabled && link.sheet.cssRules.length);
    } catch {
      // A blocked or inaccessible sheet must fail the same explicit assertion.
    }
    return {
      clientWidth: root.clientWidth, scrollWidth: root.scrollWidth,
      stylesheetLoaded,
      bodyPadding: getComputedStyle(document.body).paddingLeft,
      mainMaxWidth: getComputedStyle(document.querySelector('main')).maxWidth,
      wide: document.querySelector('#app').classList.contains('inside'),
    };
  });
  // Mobile innerWidth can expand to include overflow, hiding a broken layout.
  expect(layout.clientWidth).toBe(page.viewportSize().width);
  expect(layout.scrollWidth).toBeLessThanOrEqual(layout.clientWidth);
  expect(layout.stylesheetLoaded).toBeTruthy();
  expect(layout.bodyPadding).toBe(`${16 * remScale}px`);
  expect(layout.mainMaxWidth).toBe(`${(layout.wide ? 992 : 832) * remScale}px`);
}

async function checkSettingsNavigation(page) {
  const root = new URL('/settings',page.url()).href;
  await page.goto(root);
  await checkLayout(page);
  const nav = page.locator('.settings-nav');
  await expect(nav.getByRole('link')).toHaveCount(6);
  const geometry = await nav.evaluate(nav => {
    const bounds = nav.getBoundingClientRect();
    return {
      clientWidth: nav.clientWidth, scrollWidth: nav.scrollWidth,
      left: bounds.left, right: bounds.right, top: bounds.top, bottom: bounds.bottom,
      links: [...nav.querySelectorAll('a')].map(link => ({
        ...link.getBoundingClientRect().toJSON(), label: link.textContent.trim(),
        clientWidth: link.clientWidth, scrollWidth: link.scrollWidth,
        clientHeight: link.clientHeight, scrollHeight: link.scrollHeight,
      })),
    };
  });
  expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.clientWidth);
  for (const link of geometry.links) {
    expect(link.left).toBeGreaterThanOrEqual(Math.max(0, geometry.left));
    expect(link.right).toBeLessThanOrEqual(Math.min(page.viewportSize().width, geometry.right));
    expect(link.top).toBeGreaterThanOrEqual(geometry.top);
    expect(link.bottom).toBeLessThanOrEqual(geometry.bottom);
    expect(link.height).toBeGreaterThanOrEqual(44);
    expect(link.scrollWidth, `${link.label}: horizontal label overflow`).toBeLessThanOrEqual(link.clientWidth);
    expect(link.scrollHeight, `${link.label}: vertical label overflow`).toBeLessThanOrEqual(link.clientHeight);
  }
  const links = nav.getByRole('link');
  const current = page.locator('.settings-nav [aria-current=page]');
  await links.first().click();
  await expect(page).toHaveURL(/\/settings\/interests$/);
  await expect(current).toContainText('Interests');
  await expect(page.getByRole('heading', { name: /^Interests/ })).toBeVisible();
  await page.goto(root);
  await links.nth(2).click();
  await expect(page.getByLabel('Minimum score', { exact: true })).toHaveValue('60');
  await expect(page.getByLabel('Minimum score', { exact: true })).toHaveAttribute('aria-describedby', 'threshold-help');
  await expect(page.locator('#threshold-help')).toContainText('The digest uses total reading priority');
  await expect(page.locator('#threshold-help')).toContainText('next digest');
  await page.goto(root);
  await links.first().focus();
  for (let index = 0; index < 6; index++) {
    await expect(links.nth(index)).toBeFocused();
    expect(await links.nth(index).evaluate(link => getComputedStyle(link).outlineStyle)).toBe('solid');
    if (index < 5) await page.keyboard.press('Tab');
  }
  for (let index = 4; index >= 0; index--) {
    await page.keyboard.press('Shift+Tab');
    await expect(links.nth(index)).toBeFocused();
  }
  await page.keyboard.press('Tab');
  await expect(links.nth(1)).toBeFocused();
  await expect(page).toHaveURL(root);
  await expect(current).toContainText('Interests');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/settings\/sources$/);
  await expect(current).toContainText('Sources');
  await expect(page.getByRole('heading', { name: /^Sources/ })).toBeVisible();
  await expect(page.locator('.entries')).toContainText('Synthetic feed');
  await expect(page.getByLabel('Minimum score', { exact: true })).toHaveCount(0);
}

test('complete the setup journey without collection', async ({ page }, info) => {
  await page.goto(urls.setup);
  await expect(page).toHaveURL(`${urls.setup}/setup`);
  await page.getByRole('link',{name:'Set up Ziba'}).click();
  await expect(page).toHaveURL(`${urls.setup}/setup/interests`);
  await expect(page.getByRole('button',{name:'Next: sources'})).toBeDisabled();
  const pick = page.getByRole('button',{name:'AI',exact:true});
  await pick.click();
  await expect(pick).toHaveAttribute('aria-pressed','true');
  await expect(pick).toBeFocused();
  await pick.press('Space');
  await expect(pick).toHaveAttribute('aria-pressed','false');
  await expect(pick).toBeFocused();
  await expect(page.getByRole('button',{name:'Next: sources'})).toBeDisabled();
  await page.getByRole('link', { name: 'Add your own interest' }).click();
  await page.getByLabel('Interest name').fill('Browser smoke');
  await page.getByLabel('Priority', { exact: true }).fill('1');
  await page.getByRole('button', { name: 'Save interest' }).click();
  await page.getByRole('link', { name: 'Next: sources' }).click();
  const feed = page.getByRole('button', {name:'IEEE Spectrum', exact:true});
  await feed.click();
  await expect(feed).toHaveAttribute('aria-pressed', 'true');
  await expect(feed).toBeFocused();
  await feed.press('Enter');
  await expect(feed).toHaveAttribute('aria-pressed', 'false');
  await expect(feed).toBeFocused();
  await expect(page.getByRole('button', {name:'Next: schedule'})).toBeDisabled();
  await page.getByRole('link', { name: 'Add your own source' }).click();
  await page.getByLabel('Name', { exact: true }).fill('Safe test feed');
  await page.getByRole('combobox', { name: 'Type', exact: true }).selectOption('newsletter');
  if (info.project.use.javaScriptEnabled !== false) await expect(page.getByLabel('Username')).toBeVisible();
  await page.getByRole('combobox', { name: 'Type', exact: true }).selectOption('rss');
  await page.getByLabel('Address', { exact: true }).fill('https://example.invalid/feed');
  await page.getByRole('button', { name: 'Save source' }).click();
  await page.getByRole('button', { name: 'Next: schedule' }).click();
  await expect(page.getByLabel('Run every', { exact: true })).toHaveValue('6');
  await page.getByLabel('Automatic collection').uncheck();
  await page.getByLabel('Collect when I finish setup').uncheck();
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('setup.png'), fullPage: true });
  await page.getByRole('button', { name: 'Finish setup' }).click();
  await expect(page.getByRole('heading', { name: 'Waiting for the first collection' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Waiting for the first collection' })).toBeVisible();
});

test('read escaped content and persist read state with keyboard navigation', async ({ page }, info) => {
  await page.goto(urls.populated);
  await checkLayout(page);
  await page.locator('.masthead .wordmark').focus();
  await page.keyboard.press('Tab');
  await expect(page.locator('.next-collection')).toBeFocused();
  await checkArticleCounts(page, info);
  await page.goto(urls.populated);
  const first = page.locator('.story').first();
  await expect(first.locator('h2 a')).toHaveAttribute('target','_blank');
  await expect(first.locator('h2 a')).toHaveAttribute('rel','noreferrer noopener');
  await expect(page.getByRole('link',{name:'Read in Ziba'})).toHaveCount(0);
  if (info.project.use.javaScriptEnabled !== false) {
    const second = page.locator('#article-43');
    await second.getByRole('button',{name:'Show full summary'}).click();
    await expect(second.getByRole('button',{name:'Collapse summary'})).toHaveCount(1);
    await second.getByRole('button',{name:'Mark read'}).click();
    await expect(page.locator('.read-notice')).toHaveCount(1);
    await expect(page.locator('.remaining')).toContainText('1 of 101 read');
    await page.getByRole('button',{name:'Undo',exact:true}).click();
    await expect(second.getByRole('button',{name:'Collapse summary'})).toBeVisible();
    await expect(page.locator('.remaining')).toContainText('0 of 101 read');
    await second.getByRole('button',{name:'Collapse summary'}).click();
  }
  await page.goto(`${urls.populated}/article/42`);
  await expect(page.getByRole('heading', { name: 'A safe synthetic article' })).toBeVisible();
  await expect(page.locator('.body')).toContainText('<script>window.__zibaInjected = true</script>');
  expect(await page.evaluate(() => window.__zibaInjected)).toBeUndefined();
  await expect(page.getByRole('link', { name: 'Open original' }).first()).toHaveAttribute('rel', 'noreferrer noopener');
  await page.getByRole('button', { name: 'Mark read' }).first().click();
  await expect(page.getByRole('button', { name: 'Mark unread' })).toHaveCount(2);
  await page.reload();
  await expect(page.getByRole('button', { name: 'Mark unread' })).toHaveCount(2);
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('reader.png'), fullPage: true });
  await page.goto(`${urls.populated}/interest/Robotics`);
  await expect(page.locator('.subtitle')).toHaveText('100 unread · by reading priority');
  await page.goto(urls.populated);
  await expect(page.locator('.remaining')).toContainText('1 of 101 read');
  await expect(page.locator('.card')).toHaveCount(100);
});

test('empty digest and configuration remain usable', async ({ page }, info) => {
  await checkStatistics(page, info);
  await page.goto(urls.empty);
  await expect(page.getByRole('heading', { name: 'Waiting for the first collection' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back to top' })).toHaveCount(0);
  await page.locator('[data-menu=Menu] summary').click();
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.locator('.settings-nav [href="/settings/sources"]').click();
  await expect(page.locator('.entries')).toContainText('Synthetic feed');
  await expect(page.locator('.entries')).toContainText('example.invalid');
  await expect(page.getByRole('link', { name: 'Edit Synthetic feed', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Add source' })).toBeVisible();
  await checkSettingsNavigation(page);
  await page.screenshot({ path: info.outputPath('sources.png'), fullPage: true });
  // Exercise wrapping below the standard phone profile without repeating all journeys.
  if (page.viewportSize().width === 390) {
    await page.setViewportSize({ width: 320, height: 844 });
    await checkSettingsNavigation(page);
    await page.screenshot({ path: info.outputPath('sources-320.png'), fullPage: true });
  }
});

test('missing article and unavailable storage show errors promptly', async ({ page }) => {
  expect((await page.goto(`${urls.populated}/article/999999`)).status()).toBe(404);
  expect((await page.goto(`${urls.error}/stats`)).status()).toBe(500);
  await expect(page.locator('body')).toContainText('something went wrong');
  expect((await page.goto(`${urls.error}/interest/Robotics`)).status()).toBe(500);
  expect((await page.goto(urls.error)).status()).toBe(500);
  await expect(page.locator('body')).toContainText('something went wrong');
});

async function checkStatistics(page, info) {
  await page.goto(`${urls.populated}/stats`);
  await checkLayout(page);
  await expect(page.locator('.activity-chart li')).toHaveCount(7);
  await expect(page.locator('.stat-pair strong').last()).toHaveText('27 of 28');
  await expect(page.locator('select[name=period]')).toHaveValue('7');
  await page.goto(`${urls.populated}/stats?section=reading&period=30`);
  await checkLayout(page);
  const groups = page.locator('[data-day-group]');
  await expect(groups).toHaveCount(6);
  await expect(page.locator('#reading-days tbody tr')).toHaveCount(5);
  await expect(groups.last()).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('.stat-pair strong').last()).toHaveText('100 of 101');
  await expect(groups.last()).toHaveAccessibleName(/0 marked read, 19 high priority/);
  const dailyHigh = await page.locator('#reading-days [data-field="High priority"]').allTextContents();
  expect(dailyHigh.reduce((total, value) => total + Number(value), 0)).toBe(19);
  await groups.first().click();
  await expect(groups.first()).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('select[name=days]')).toHaveValue(await groups.first().getAttribute('data-day-group'));
  await page.goto(`${urls.populated}/stats?section=sources&period=30`);
  await page.locator('.compare-row').first().click();
  await page.locator('button[name=metric][value=published]').click();
  await expect(page.locator('.compare-articles details')).toHaveCount(10);
  await expect(page.locator('.compare-metrics [value=published] strong')).toHaveText('101');
  await page.locator('.compare-articles summary').first().click();
  await expect(page.locator('.compare-articles details[open]')).toHaveCount(1);
  await page.getByRole('link',{name:/Next 10/}).click();
  await expect(page.locator('.compare-articles details')).toHaveCount(10);
  await expect(page.locator('.pager')).toContainText('11–20 of 101');
  for (const [section, display] of [['health','tables'],['usage','charts']]) {
    await page.goto(`${urls.populated}/stats?section=${section}`);
    await checkLayout(page);
    await expect(page.locator('.stat-switch button[name=display][aria-pressed=true]')).toHaveAttribute('value', display);
    await page.locator('.stat-switch button[name=display][aria-pressed=false]').click();
    await expect(page.locator('.stat-switch button[name=display][aria-pressed=false]')).toHaveAttribute('value', display);
  }
  await page.goto(`${urls.empty}/stats?collected_page=1&analyzed_page=1`);
  await checkLayout(page);
  await expect(page.getByText('Nothing collected yet.', { exact: true })).toHaveCount(2);
  await expect(page.getByText('Nothing analyzed by a model yet.', { exact: true })).toHaveCount(2);
  await expect(page.locator('.statistics-pagination')).toHaveCount(0);
  await page.goto(`${urls.populated}/stats?collected_page=1&analyzed_page=1`);
  await checkLayout(page);
  const collection = page.getByRole('region', { name: 'By day collected, and by source within it', exact: true });
  const analysis = page.getByRole('region', { name: 'By day analyzed', exact: true });
  const collectionNav = page.getByRole('navigation', { name: 'Collection day history' });
  const analysisNav = page.getByRole('navigation', { name: 'Analysis day history' });
  await expect(collection.locator('.day-total')).toHaveCount(5);
  await expect(collection.getByRole('link', { name: 'Articles published on 20 December 2026', exact: true })).toHaveText('20 Dec 2026');
  await expect(analysis.locator('tbody tr').first().locator('td').first()).toHaveText('19 Dec 2026');
  await expect(collection.locator('.day-source')).toHaveCount(0);
  await expect(analysis.locator('tbody tr')).toHaveCount(5);
  await expect(collectionNav).toContainText('Days 1–5 of 30');
  await expect(analysisNav).toContainText('Days 1–5 of 30');
  await expect(collectionNav.getByRole('link', { name: 'Newer' })).toHaveCount(0);
  await page.screenshot({ path: info.outputPath('stats.png'), fullPage: true });
  const overview = await page.locator('.figures').allTextContents();
  const interestTokens = page.getByRole('table', { name: 'Tokens by interest', exact: true });
  const interestRows = await interestTokens.locator('tbody').allTextContents();
  const sources = collection.getByRole('link', { name: 'Show sources for 20 December 2026', exact: true });
  await sources.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/sources=2026-12-20#sources-2026-12-20$/);
  const hide = collection.getByRole('link', { name: 'Hide sources for 20 December 2026', exact: true });
  await expect(hide).toBeFocused();
  await expect(hide).toHaveAttribute('aria-expanded', 'true');
  await expect(collection.locator('.day-source')).toHaveCount(20);
  await expect(collection.locator('.day-source').last()).toContainText('Synthetic source 20 on 2026-12-20');
  await hide.click();
  await expect(collection.locator('.day-source')).toHaveCount(0);
  await expect(sources).toBeFocused();
  await page.goBack();
  await expect(collection.locator('.day-source')).toHaveCount(20);
  await analysisNav.getByRole('link', { name: 'Older' }).click();
  await expect(analysisNav).toContainText('Days 6–10 of 30');
  await expect(collectionNav).toContainText('Days 1–5 of 30');
  await expect(collection.locator('.day-source')).toHaveCount(20);
  await analysisNav.getByRole('link', { name: 'Newer' }).click();
  await expect(analysisNav).toContainText('Days 1–5 of 30');
  await expect(collectionNav).toContainText('Days 1–5 of 30');
  await expect(collection.locator('.day-source')).toHaveCount(20);
  await analysisNav.getByRole('link', { name: 'Older' }).click();
  const older = collectionNav.getByRole('link', { name: 'Older' });
  await older.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#collection-days$/);
  await expect(page.locator('#collection-days')).toBeFocused();
  await expect(collectionNav).toContainText('Days 6–10 of 30');
  await expect(analysisNav).toContainText('Days 6–10 of 30');
  await expect(collection.locator('.day-source')).toHaveCount(0);
  expect(await page.locator('.figures').allTextContents()).toEqual(overview);
  expect(await interestTokens.locator('tbody').allTextContents()).toEqual(interestRows);
  await collectionNav.getByRole('link', { name: 'Newer' }).click();
  await expect(collectionNav).toContainText('Days 1–5 of 30');
  await expect(analysisNav).toContainText('Days 6–10 of 30');
  await expect(collection.locator('.day-source')).toHaveCount(0);
  await older.click();
  await expect(collectionNav).toContainText('Days 6–10 of 30');
  for (let index = 2; index < 6; index++) await older.click();
  await expect(collectionNav).toContainText('Days 26–30 of 30');
  await expect(older).toHaveCount(0);
  await expect(collection.locator('.day-total')).toHaveCount(5);
  const date = collection.getByRole('link', { name: 'Articles published on 31 October 2026', exact: true });
  await expect(date).toHaveAttribute('href', '/day?date=2026-10-31');
  await expect(date).toHaveText('31 Oct 2026');
  await collection.getByRole('link', { name: 'Show sources for 31 October 2026', exact: true }).click();
  await expect(collection.locator('.day-source')).toHaveCount(20);
  await expect(collection.locator('.day-source').last()).toContainText('Synthetic source 20 on 2026-10-31');
  expect(await interestTokens.locator('tbody').allTextContents()).toEqual(interestRows);
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('stats-last-expanded.png'), fullPage: true });
  if (page.viewportSize().width === 390) {
    await page.setViewportSize({ width: 320, height: 844 });
    await checkLayout(page);
    await page.screenshot({ path: info.outputPath('stats-320.png'), fullPage: true });
    await page.setViewportSize({ width: 390, height: 844 });
  }
  // 200% text zoom exercises enlarged labels without depending on browser UI.
  await page.evaluate(() => { document.documentElement.style.fontSize = '200%'; });
  await checkLayout(page, 2);
  for (const nav of [collectionNav, analysisNav]) {
    for (const link of await nav.getByRole('link').all()) {
      const bounds = await link.boundingBox();
      expect(bounds.height).toBeGreaterThanOrEqual(44);
      expect(bounds.x).toBeGreaterThanOrEqual(0);
      expect(bounds.x + bounds.width).toBeLessThanOrEqual(page.viewportSize().width);
    }
  }
  await page.screenshot({ path: info.outputPath('stats-zoom.png'), fullPage: true });
}

async function checkArticleCounts(page, info) {
  await expect(page.locator('.remaining')).toContainText('0 of 101 read');
  await expect(page.locator('.card')).toHaveCount(101);
  await page.screenshot({ path: info.outputPath('digest-count-101.png') });
  await page.goto(`${urls.populated}/interest/Robotics`);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · by reading priority');
  await expect(page.locator('.card')).toHaveCount(50);
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('interest-count-first.png') });
  const more = page.getByRole('link', { name: 'More →', exact: true });
  await more.focus();
  await expect(more).toBeFocused();
  expect(await more.evaluate(link => getComputedStyle(link).outlineStyle)).toBe('solid');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/offset=50$/);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · by reading priority');
  await expect(page.locator('.card')).toHaveCount(50);
  await more.click();
  await expect(page).toHaveURL(/offset=100$/);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · by reading priority');
  await expect(page.locator('.card')).toHaveCount(1);
  await expect(more).toHaveCount(0);
  await page.screenshot({ path: info.outputPath('interest-count-last.png'), fullPage: true });
  await page.getByRole('link', { name: '← First page', exact: true }).click();
  await expect(page.locator('.card')).toHaveCount(50);
  await page.goBack();
  await expect(page).toHaveURL(/offset=100$/);
  await page.goto(`${urls.populated}/interest/Robotics?offset=150`);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · by reading priority');
  await expect(page.getByText('No more articles on this page.', { exact: false })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back to top' })).toHaveCount(0);
  await expect(page.getByRole('link', { name: '← First page', exact: true })).toBeVisible();
  await page.goto(`${urls.empty}/interest/Robotics`);
  await expect(page.locator('.subtitle')).toHaveText('0 unread · by reading priority');
  await expect(page.getByText('Nothing unread here.', { exact: false })).toBeVisible();
  if (page.viewportSize().width === 390) {
    await page.setViewportSize({ width: 320, height: 844 });
    for (const offset of [50, 100]) {
      await page.goto(`${urls.populated}/interest/Robotics?offset=${offset}`);
      await checkLayout(page);
      await page.screenshot({ path: info.outputPath(`interest-count-320-${offset}.png`), fullPage: true });
      await page.evaluate(() => { document.documentElement.style.fontSize = '200%'; });
      await checkLayout(page, 2);
      const status = await page.locator('.collection-status').evaluate(row => {
        const dot = row.querySelector('.collection-dot').getBoundingClientRect();
        const text = row.querySelector('[data-collection-status-text]').getBoundingClientRect();
        return {
          width: row.clientWidth, scroll: row.scrollWidth,
          right: row.querySelector('a').getBoundingClientRect().right,
          grouped: dot.top < text.bottom && text.top < dot.bottom,
        };
      });
      expect(status.grouped).toBeTruthy();
      expect(status.scroll).toBeLessThanOrEqual(status.width);
      expect(status.right).toBeLessThanOrEqual(page.viewportSize().width);
      await page.screenshot({ path: info.outputPath(`interest-count-320-enlarged-${offset}.png`), fullPage: true });
    }
    await page.setViewportSize({ width: 390, height: 844 });
  }
}
