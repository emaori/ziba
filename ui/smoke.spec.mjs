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
      mainWidth: document.querySelector('main').getBoundingClientRect().width,
      mastheadWidth: document.querySelector('.masthead').getBoundingClientRect().width,
    };
  });
  // Mobile innerWidth can expand to include overflow, hiding a broken layout.
  expect(layout.clientWidth).toBe(page.viewportSize().width);
  expect(layout.scrollWidth).toBeLessThanOrEqual(layout.clientWidth);
  expect(layout.stylesheetLoaded).toBeTruthy();
  expect(layout.bodyPadding).toBe(`${16 * remScale}px`);
  const width = Math.min(layout.clientWidth-32*remScale,672+160*remScale);
  expect(layout.mainWidth).toBe(width);
  expect(layout.mastheadWidth).toBe(width);
}

// Measured magazine typography, divider, metadata and reading controls. A
// usable link or a non-overflowing page can still have the wrong style.
async function checkMagazine(page, enhanced, dark) {
  const phone = page.viewportSize().width === 390;
  const read = () => page.evaluate(() => {
    const css = (selector, ...properties) => {
      const style = getComputedStyle(document.querySelector(selector));
      return properties.map(property => style[property]);
    };
    return {
      masthead: css('.masthead', 'display', 'paddingTop', 'borderBottomWidth', 'borderBottomStyle'),
      brand: css('.masthead .wordmark', 'fontFamily', 'fontWeight', 'fontSize', 'letterSpacing', 'lineHeight'),
      accent: css('.masthead .wordmark span', 'color')[0],
      paper: css('body', 'backgroundColor')[0],
      sample: css('.style-picker .menu-trigger span', 'fontSize', 'letterSpacing'),
      progress: css('.issue-strip progress', 'height', 'flexGrow'),
      metadata: css('.story-info', 'fontSize', 'fontFamily'),
      topic: css('.story-info .interests span', 'textTransform', 'fontWeight', 'fontSize'),
      headline: css('.story h2 a', 'fontSize', 'fontFamily', 'fontWeight'),
      borders: css('.story', 'borderRadius', 'borderLeftWidth', 'borderBottomWidth'),
    };
  });
  const arial = 'Arial, Helvetica, sans-serif';
  const original = {
    masthead: ['grid', phone ? '12.8px' : '35.2px', '1px', 'solid'],
    brand: [arial, '900', ...(phone ? ['40.8px', '-2.652px', '35.496px'] : ['64px', '-4.16px', '55.68px'])],
    accent: dark ? 'rgb(255, 152, 105)' : 'rgb(174, 53, 13)',
    paper: dark ? 'rgb(25, 26, 28)' : 'rgb(241, 241, 236)',
    sample: ['21px', '-1.05px'],
    progress: ['4px', '1'],
    metadata: ['13px', arial],
    topic: phone ? ['none', '700', '14px'] : ['uppercase', '700', '13px'],
    headline: [phone ? '22.8px' : '27px', 'Georgia, "Iowan Old Style", "Times New Roman", serif', '400'],
    borders: ['0px', '0px', '1px'],
  };
  await expect(page.locator('.masthead .wordmark')).toHaveText('Ziba.');
  expect(await read(), 'Default magazine').toEqual(original);
  if (!enhanced) return;
  const trigger = page.locator('.style-picker summary');
  const hover = 'color(srgb 0.105882 0.105882 0.101961 / 0.07)';
  if (!phone && !dark) {
    await trigger.hover();
    await expect(trigger).toHaveCSS('background-color',hover);
  }
  await trigger.press('ArrowUp');
  await expect(page.locator('#choices button[value="Pixel M0"]')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(trigger).toBeFocused();
  if (!phone && !dark) await expect(trigger).toHaveCSS('background-color',hover);
  const classic = 'Baskerville, "Baskerville Old Face", "Iowan Old Style", "Times New Roman", serif';
  for (const [style, expected] of [
    ['Studio', { headline: [phone ? '22.8px' : '27px', 'system-ui, sans-serif', '400'],
      paper: dark ? 'rgb(12, 20, 36)' : 'rgb(241, 244, 250)' }],
    ['Classic', { masthead: ['grid', phone ? '12.8px' : '35.2px', '4px', 'double'],
      headline: [phone ? '25.08px' : '29.7px', classic, '700'],
      paper: dark ? 'rgb(29, 25, 23)' : 'rgb(250, 245, 233)' }],
    ['Pixel M0', { headline: [phone ? '20.52px' : '24.3px', arial, '700'], progress: ['8px', '1'],
      paper: dark ? 'rgb(16, 16, 34)' : 'rgb(233, 231, 246)' }],
    ['Ziba', original],
  ]) {
    await page.locator('.style-picker summary').click();
    await expect(page.locator('#choices')).toBeVisible();
    expect(await page.locator('#choices').evaluate(node => node.matches(':modal'))).toBe(phone);
    await page.locator('#choices button[value="'+style+'"]').click();
    expect(await read(), style + ' magazine').toMatchObject(expected);
    await expect(page.locator('.pixel-credit')).toBeVisible({ visible: style === 'Pixel M0' });
  }
}

async function checkSettingsNavigation(page) {
  const root = new URL('/settings',page.url()).href;
  await page.goto(root);
  await checkLayout(page);
  const indexLayout = page.viewportSize().width < 784;
  const nav = page.locator(indexLayout ? '.settings-index nav' : '.settings-side');
  const links = nav.getByRole('link');
  const destinations = [
    ['Interests',indexLayout?'2 interests':'2 topics','Interests 2'],
    ['Sources',indexLayout?'1 enabled · 0 disabled':'1 of 1 enabled','Sources 1'],
    ['Digest',indexLayout?'Minimum reading priority 60/100':'Minimum score 60/100','Digest'],
    ['Schedule',indexLayout?'Automatic collection off':'Off','Schedule'],
    ['Appearance','Ziba · System','Appearance'],
    ['Integrations','Linkwarden off','Integrations'],
  ];
  await expect(links).toHaveCount(destinations.length);
  const geometry = await nav.evaluate(nav => {
    const box = el => ({
      ...el.getBoundingClientRect().toJSON(),
      clientWidth: el.clientWidth, scrollWidth: el.scrollWidth,
      clientHeight: el.clientHeight, scrollHeight: el.scrollHeight,
    });
    const lines = node => {
      const range = document.createRange();
      range.selectNodeContents(node);
      return [...range.getClientRects()].map(rect => rect.toJSON());
    };
    return {
      ...box(nav),
      links: [...nav.querySelectorAll('a')].map(link => {
        const small = link.querySelector('[data-setting-value]');
        const label = link.querySelector('strong');
        return {
          ...box(link), label: label.textContent.trim(), href: link.getAttribute('href'),
          labelLines: lines(label), labelBox: label.nodeType === Node.ELEMENT_NODE ? box(label) : box(link),
          summary: { ...box(small), value: small.innerText.trim(), lines: lines(small) },
        };
      }),
    };
  });
  const inside = (inner,outer,what) => {
    expect(inner.left,what).toBeGreaterThanOrEqual(Math.max(0,outer.left)-0.5);
    expect(inner.right,what).toBeLessThanOrEqual(Math.min(page.viewportSize().width,outer.right)+0.5);
    expect(inner.top,what).toBeGreaterThanOrEqual(outer.top-0.5);
    expect(inner.bottom,what).toBeLessThanOrEqual(outer.bottom+0.5);
  };
  expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.clientWidth);
  for (const [index,link] of geometry.links.entries()) {
    const [label,value] = destinations[index];
    expect(link.label,'Settings label at position ' + (index+1)).toBe(label);
    expect(link.href,label+' destination').toBe('/settings/'+label.toLowerCase());
    expect(link.summary.value,label+' summary value').toBe(value);
    // On the wide rail the link extends its hit area 0.75rem into the
    // left gutter. The text itself stays aligned with the rail.
    inside(link,{...geometry,left:geometry.left-(indexLayout ? 0 : 12)},label+' link bounds');
    expect(link.height).toBeGreaterThanOrEqual(44);
    inside(link.summary,link,label+' summary bounds');
    for (const [name,box] of [['label',link],['summary',link.summary]]) {
      expect(box.scrollWidth,label+' horizontal '+name+' overflow').toBeLessThanOrEqual(box.clientWidth);
      expect(box.scrollHeight,label+' vertical '+name+' overflow').toBeLessThanOrEqual(box.clientHeight);
    }
    expect(link.labelLines.length,label+' visible label').toBeGreaterThan(0);
    for (const line of link.labelLines) inside(line,link.labelBox,label+' label text bounds');
    expect(link.summary.lines.length,label+' visible summary').toBeGreaterThan(0);
    for (const line of link.summary.lines) inside(line,link.summary,label+' summary text bounds');
  }
  // The text may fit its link and still be cropped by a nested wrapper.
  // Inspect each rendered line after scrolling the tested link into view.
  for (const [index,[label]] of destinations.entries()) {
    const clipped = await links.nth(index).evaluate(link => {
      link.scrollIntoView({block:'center',behavior:'instant'});
      const walker = document.createTreeWalker(link,NodeFilter.SHOW_TEXT);
      const failures = [];
      while (walker.nextNode()) {
        const node = walker.currentNode;
        if (!node.textContent.trim()) continue;
        const kind = node.parentElement.closest('[data-setting-value]') ? 'summary' : 'label';
        const text = document.createRange();
        text.selectNodeContents(node);
        const lines = [...text.getClientRects()];
        if (!lines.length) failures.push(kind+' has no rendered lines');
        for (const line of lines) {
          if (line.left < -0.5 || line.right > innerWidth+0.5 || line.top < -0.5 || line.bottom > innerHeight+0.5) {
            failures.push(kind+' outside viewport');
          }
          for (let box = node.parentElement; box; box = box.parentElement) {
            const style = getComputedStyle(box);
            if (style.visibility !== 'visible' || style.opacity === '0') failures.push(kind+' invisible');
            if (style.display === 'inline') continue;
            const bounds = box.getBoundingClientRect();
            const top = bounds.top + box.clientTop, left = bounds.left + box.clientLeft;
            if ((style.overflowY !== 'visible' && (line.top < top-1 || line.bottom > top+box.clientHeight+1)) ||
                (style.overflowX !== 'visible' && (line.left < left-1 || line.right > left+box.clientWidth+1))) {
              failures.push(kind+' clipped by '+box.tagName);
            }
          }
        }
      }
      return failures;
    });
    expect(clipped,label+' '+clipped.join(', ')).toEqual([]);
  }
  await links.first().focus();
  for (let index = 0; index < destinations.length; index++) {
    await expect(links.nth(index)).toBeFocused();
    await expect(links.nth(index)).toBeInViewport({ratio:1});
    expect(await links.nth(index).evaluate(link => getComputedStyle(link).outlineStyle)).toBe('solid');
    if (index < destinations.length-1) await page.keyboard.press('Tab');
  }
  for (let index = destinations.length-2; index >= 0; index--) {
    await page.keyboard.press('Shift+Tab');
    await expect(links.nth(index)).toBeFocused();
  }
  await expect(page).toHaveURL(root);
  await expect(page.locator('.settings-side [aria-current=page]')).toContainText('Interests');
  for (const [index,[label,,heading]] of destinations.entries()) {
    const link = links.nth(index);
    await link.focus();
    await expect(link).toBeFocused();
    const id = await link.getAttribute('id');
    await page.keyboard.press('Enter');
    await expect(page,label+' Enter destination').toHaveURL(root+'/'+label.toLowerCase());
    await expect(page.locator('.settings-side [aria-current=page]')).toContainText(label);
    const title = page.locator('.settings-panel h1').first();
    await expect(title,label+' visible heading').toBeVisible();
    await expect(title).toHaveText(heading);
    await title.scrollIntoViewIfNeeded();
    await expect(title,label+' visible heading').toBeInViewport();
    expect(await title.evaluate(node => node.checkVisibility({opacityProperty:true})),label+' visible heading').toBe(true);
    const controls = {
      Interests: ['#interest-0 .quick select', '#interest-0 a'],
      Sources: ['#source-1 .feed-switch', '#source-1 a'],
      Digest: ['#threshold', '#score-effect'],
      Schedule: ['[name=automatic]', '[data-preview]'],
      Appearance: ['.specimens label:has([value="Ziba"])', '.theme-choices label:has([value="System"])'],
      Integrations: ['.preference-toggle', '[data-connection-info]'],
    };
    for (const selector of controls[label]) {
      const field = page.locator('.settings-panel '+selector);
      await expect(field,label+' visible control '+selector).toBeVisible();
      await field.scrollIntoViewIfNeeded();
      await expect(field,label+' visible control '+selector).toBeInViewport();
      expect(await field.evaluate(node => node.checkVisibility({opacityProperty:true})),label+' visible control '+selector).toBe(true);
    }
    if (label === 'Digest') {
      await expect(page.getByLabel('Minimum score', { exact: true })).toHaveValue('60');
      await expect(page.getByLabel('Minimum score', { exact: true })).toHaveAttribute('aria-describedby', 'score-effect');
      await expect(page.locator('.individual .note')).toContainText('next digest');
      await expect(page.locator('.score-explainer')).toContainText('70%');
    }
    if (label === 'Schedule' && page.viewportSize().width === 1280) {
      // Just below the two-pane threshold, the form still fills the panel.
      await page.setViewportSize({width:783,height:900});
      const toggle = page.locator('[data-preference="schedule"] .preference-toggle');
      expect(await toggle.evaluate(el => el.getBoundingClientRect().width), 'Schedule full panel width').toBe(751);
      await page.setViewportSize({width:1280,height:900});
    }
    if (label === 'Schedule' || label === 'Integrations') {
      const field = page.locator('.preference-toggle input');
      if (!await field.isChecked()) await field.check();
      for (const selector of label === 'Schedule' ? ['#collect-every-amount','#collect-at'] : ['#linkwarden-url','#linkwarden-auth']) {
        await expect(page.locator(selector),label+' visible control '+selector).toBeVisible();
      }
      await field.uncheck();
    }
    if (label === 'Sources') {
      await expect(page.locator('.entries')).toContainText('Synthetic feed');
      await expect(page.getByLabel('Minimum score', { exact: true })).toHaveCount(0);
    }
    const back = page.locator('.settings-panel>.settings-up');
    if (page.viewportSize().width <= 390) {
      await expect(back).toBeVisible();
      await back.press('Enter');
      await expect(page).toHaveURL(root+'#'+id);
      await expect(link).toBeFocused();
      await expect(link).toBeInViewport({ratio:1});
      if (label === 'Integrations' && page.viewportSize().width === 390) {
        // Start with the index at the top even if fragment navigation scrolled.
        await page.evaluate(() => scrollTo({top:0, behavior:'instant'}));
        for (const path of ['/day', '/archive']) {
          await page.keyboard.press('Tab');
          const footer = page.locator('footer nav a[href="'+path+'"]');
          await expectVisibleFocus(page, footer);
          await expect(footer).toHaveCSS('outline-style', 'solid');
        }
      }
    } else {
      await page.goto(root);
    }
  }
  // Keep the Sources capture and the original Tab-to-Sources journey.
  await links.first().focus();
  await page.keyboard.press('Tab');
  await expect(links.nth(1)).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(root+'/sources');
  await expect(page.locator('.entries')).toContainText('Synthetic feed');
}

test('complete the setup journey without collection', async ({ page }, info) => {
  await page.goto(urls.setup);
  await expect(page).toHaveURL(`${urls.setup}/setup`);
  await page.getByRole('link',{name:'Set up Ziba'}).click();
  await expect(page).toHaveURL(`${urls.setup}/setup/interests`);
  await expect(page.getByRole('button',{name:'Next · Sources'})).toBeDisabled();
  const pick = page.getByRole('button',{name:'AI',exact:true});
  await pick.click();
  await expect(pick).toHaveAttribute('aria-pressed','true');
  await expect(pick).toBeFocused();
  await pick.press('Space');
  await expect(pick).toHaveAttribute('aria-pressed','false');
  await expect(pick).toBeFocused();
  await expect(page.getByRole('button',{name:'Next · Sources'})).toBeDisabled();
  await page.getByRole('link', { name: 'Add your own interest' }).click();
  await page.getByLabel('Interest name').fill('Browser smoke');
  await page.locator('.management-options summary').click();
  await page.getByLabel('Interest priority', { exact: true }).fill('1');
  await page.getByRole('button', { name: 'Save interest' }).click();
  await page.getByRole('link', { name: 'Next · Sources' }).click();
  const feed = page.getByRole('button', {name:'IEEE Spectrum', exact:true});
  await feed.click();
  await expect(feed).toHaveAttribute('aria-pressed', 'true');
  await expect(feed).toBeFocused();
  await feed.press('Enter');
  await expect(feed).toHaveAttribute('aria-pressed', 'false');
  await expect(feed).toBeFocused();
  await expect(page.getByRole('button', {name:'Next · Schedule'})).toBeDisabled();
  await page.getByRole('link', { name: 'Add your own source' }).click();
  await page.getByLabel('Name', { exact: true }).fill('Safe test feed');
  await page.getByRole('radio',{name:'Newsletter mailbox'}).check();
  if (info.project.use.javaScriptEnabled !== false) await expect(page.getByLabel('Username')).toBeVisible();
  await page.getByRole('radio',{name:'RSS feed'}).check();
  await page.getByLabel(/^(Feed address|Feed or mail server address)$/).fill('https://example.invalid/feed');
  await page.getByRole('button', { name: 'Save source' }).click();
  await page.getByRole('button', { name: 'Next · Schedule' }).click();
  await expect(page.getByLabel('Repeat every', { exact: true })).toHaveValue('6');
  await page.getByLabel('Automatic collection').uncheck();
  await page.getByLabel('Collect when I finish setup').uncheck();
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('setup.png'), fullPage: true });
  await page.getByRole('button', { name: 'Finish setup' }).click();
  await expect(page.getByRole('heading', { name: 'Waiting for the first collection' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Waiting for the first collection' })).toBeVisible();
});

async function expectVisibleFocus(page, target) {
  await expect(target).toBeFocused();
  await expect.poll(() => target.evaluate(node => {
    const rect = node.getBoundingClientRect();
    const strip = document.querySelector('.issue-strip')?.getBoundingClientRect().bottom || 0;
    return rect.top >= strip + 6 && rect.bottom <= innerHeight - 6;
  }), 'focus ring within the usable viewport').toBe(true);
}

async function checkNewsletterReturn(page) {
  expect((await page.request.get(urls.populated+'/__reset')).ok()).toBeTruthy();
  await page.goto(urls.populated);
  for (const id of [44,47]) {
    const row = page.locator('#article-'+id);
    const more = row.locator('.extras summary');
    await row.locator('.inline-newsletter').press('Enter');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expectVisibleFocus(page,more);
    const y = (await more.boundingBox()).y;
    const height = (await row.locator('.newsletter').boundingBox()).height;
    expect(height).toBeGreaterThan(id === 44 ? 0 : page.viewportSize().height);
    await more.press('Enter');
    await page.locator('#choices a[href*="/report?"]').press('Enter');
    if (id === 44) {
      await page.getByRole('link',{name:'Cancel',exact:true}).press('Enter');
    } else {
      await page.locator('[name=problem_type]').selectOption('summary');
      await page.getByRole('button',{name:'Submit report',exact:true}).press('Enter');
    }
    // Measure the restored state before another interaction can scroll the page.
    await expectVisibleFocus(page,more);
    await expect(row.locator('.newsletter')).toHaveJSProperty('open',true);
    expect(Math.abs((await row.locator('.newsletter').boundingBox()).height-height)).toBeLessThan(1);
    expect(Math.abs((await more.boundingBox()).y-y)).toBeLessThan(2);
    await expect(page.locator('.newsletter[open]')).toHaveCount(id === 44 ? 1 : 2);
    for (const control of ['[data-newsletter]','.inline-newsletter']) {
      await expect(row.locator(control)).toHaveAttribute('aria-expanded','true');
    }
    await expect(row.locator('.inline-newsletter')).toHaveText('Hide newsletter');
    await expect(page.locator('.extras[open],dialog[open]')).toHaveCount(0);
    await expect(row.getByRole('button',{name:'Mark read',exact:true})).toBeVisible();
    if (id === 44) await expect(row.locator('.article-notice')).toHaveCount(0);
    else await expect(page.locator('#toast[role=status]')).toHaveText('Report submitted.');
  }
}

async function checkNarrowReading(page, scripted) {
  if (scripted) {
    await page.emulateMedia({reducedMotion:'reduce'});
    for (const path of ['/','/interest/Robotics']) {
      expect((await page.request.get(urls.populated+'/__reset')).ok()).toBeTruthy();
      await page.setViewportSize({width:390,height:844});
      await page.goto(urls.populated+path);
      const mark = async id => {
        const row = page.locator('#article-'+id);
        await row.getByRole('button',{name:'Mark read',exact:true}).click();
        await expect(row).toHaveCount(0);
        await expect(page.locator('.read-notice')).toHaveCount(1);
      };
      await mark(43);
      const next = page.locator('#article-44 h2 [data-newsletter]');
      await expectVisibleFocus(page,next);
      await page.setViewportSize({width:320,height:568});
      await expectVisibleFocus(page,next);
      await page.getByRole('button',{name:'Undo',exact:true}).click();
      await expect(page.locator('#article-43 h2 a')).toBeFocused();
      await page.addStyleTag({content:'html {font-size:200% !important}'});
      await mark(43);
      // The compact notice and headline still fit at this scale. A long
      // title forces the alternative Undo focus path on the same display.
      await expectVisibleFocus(page,next);
      await expect(page.locator('.read-notice')).toBeInViewport({ratio:1});
      await page.getByRole('button',{name:'Undo',exact:true}).click();
      await expectVisibleFocus(page,page.locator('#article-43 h2 a'));
      await mark(45);
      await expectVisibleFocus(page,page.getByRole('button',{name:'Undo',exact:true}));
      await page.keyboard.press('Tab');
      await expectVisibleFocus(page,page.getByRole('button',{name:'Dismiss',exact:true}));
      await page.keyboard.press('Shift+Tab');
      await page.keyboard.press('Enter');
      await expectVisibleFocus(page,page.locator('#article-45 h2 a'));
      await mark(43);
      await mark(42);
      await page.getByRole('button',{name:'Dismiss',exact:true}).click();
      await expectVisibleFocus(page,page.locator('#article-44 h2 [data-newsletter]'));
      await mark(45);
      await expectVisibleFocus(page,page.getByRole('button',{name:'Undo',exact:true}));
      await page.setViewportSize({width:430,height:932});
      await expectVisibleFocus(page,page.getByRole('button',{name:'Undo',exact:true}));
      await page.getByRole('button',{name:'Undo',exact:true}).click();
      await expect(page.locator('#article-45 h2 a')).toBeFocused();
    }
  }
  await page.setViewportSize({width:320,height:568});
  for (const date of ['2026-01-01','2026-12-20']) {
    await page.goto(urls.populated+'/day?date='+date);
    expect(await page.locator('input[name=date]').evaluate(e => e.validity.valid)).toBe(true);
    if (scripted) {
      await page.locator('.calendar-form .view-choice').click();
      await page.locator('#choices button').filter({hasText:'Robotics'}).click();
    } else {
      await page.locator('[name=interest]').selectOption({label:'Robotics'});
      await page.getByRole('button',{name:'Show',exact:true}).click();
    }
    await expect(page).toHaveURL(url => url.searchParams.get('date') === date && url.searchParams.get('interest') === 'Robotics');
  }
  if (!scripted) {
    for (const path of ['/archive?offset=10','/day?date=2026-12-20&interest=Robotics']) {
      await page.goto(urls.populated+path);
      const row = page.locator('#article-70');
      for (const action of ['Mark read','Mark unread','Report a problem','Save to Linkwarden']) {
        if (action.startsWith('Mark')) {
          await row.getByRole('button',{name:action,exact:true}).click();
        } else {
          await row.locator('.extras summary').click();
          await row.getByRole('link',{name:action,exact:true}).click();
          await page.getByRole('link',{name:'Cancel',exact:true}).click();
        }
        await expect(page).toHaveURL(urls.populated+path+'#article-70');
        await expect(row).toBeFocused();
        await expect(row.locator('h2')).toBeInViewport();
      }
    }
  }
}

test('read escaped content and persist read state with keyboard navigation', async ({ page }, info) => {
  await page.goto(urls.populated);
  await checkLayout(page);
  await page.locator('.masthead .wordmark').focus();
  await page.keyboard.press('Tab');
  await expect(page.locator('.next-collection')).toBeFocused();
  const first = page.locator('.story').first();
  await expect(first.locator('h2 a')).toHaveAttribute('target','_blank');
  await expect(first.locator('h2 a')).toHaveAttribute('rel','noreferrer noopener');
  await expect(page.getByRole('link',{name:'Read in Ziba'})).toHaveCount(0);
  if (info.project.use.javaScriptEnabled !== false) {
    const second = page.locator('#article-43');
    await second.getByRole('button',{name:'Show full summary'}).click();
    await expect(second.getByRole('button',{name:'Collapse summary'})).toHaveCount(1);
    if (page.viewportSize().width === 390) {
      const more = second.locator('.extras summary');
      await second.locator('.summary-fold').evaluate(node => Promise.all(node.getAnimations().map(a => a.finished)));
      for (let i=0; i<3; i++) await page.keyboard.press('Tab');
      await expectVisibleFocus(page,more);
      const y = await more.evaluate(node => node.getBoundingClientRect().top);
      await more.press('Enter');
      await page.locator('#choices a[href*="/report?"]').click();
      await page.getByRole('link',{name:'Cancel',exact:true}).click();
      await expectVisibleFocus(page,more);
      await expect.poll(async () => Math.abs((await more.boundingBox()).y-y)).toBeLessThan(2);
      await expect(page.locator('.article-notice')).toHaveCount(0);
      await more.press('Enter');
      await page.locator('#choices a[href*="/linkwarden?"]').click();
      await page.locator('#lw-description').fill('Short description');
      await page.getByRole('button',{name:'Save article',exact:true}).click();
      await expectVisibleFocus(page,more);
      await expect(page.locator('#toast[role=status]')).toHaveText('Saved to Linkwarden.');
      await expect(second.locator('.summary-toggle')).toHaveAttribute('aria-expanded','true');
    }
    await second.getByRole('button',{name:'Mark read'}).click();
    await expect(page.locator('.read-notice')).toHaveCount(1);
    await expect(page.locator('#toast').filter({hasText:'Marked read'})).toHaveCount(0);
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
  // The reader's finish action toggles in place. A fresh render includes the
  // persisted read date and the separate inline Mark unread control.
  await expect(page.locator('.finish').getByRole('button', { name: 'Mark unread' })).toHaveCount(1);
  await expect(page.locator('#toast')).toHaveCount(0);
  await page.reload();
  await expect(page.locator('.read-marker')).toContainText('Marked read on');
  await expect(page.getByRole('button', { name: 'Mark unread' })).toHaveCount(2);
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('reader.png'), fullPage: true });
  await page.goto(`${urls.populated}/interest/Robotics`);
  await expect(page.locator('.subtitle')).toHaveText('100 unread · By reading priority');
  await page.goto(urls.populated);
  await expect(page.locator('.remaining')).toContainText('1 of 101 read');
  await expect(page.locator('.card')).toHaveCount(100);
  if (page.viewportSize().width === 390 && info.project.use.javaScriptEnabled !== false) {
    await page.emulateMedia({reducedMotion:'reduce'});
    await checkNewsletterReturn(page);
  }
});

test('page through article counts and keep reading controls visible after reflow', async ({ page }, info) => {
  await page.goto(urls.populated);
  await checkArticleCounts(page, info);
});

test('keep reading focus and feedback across browsing and narrow reflow', async ({ page }, info) => {
  const scripted = info.project.use.javaScriptEnabled !== false;
  if (scripted) await checkBrowseWrites(page);
  if (page.viewportSize().width === 390) await checkNarrowReading(page, scripted);
});

test('explore reading statistics and independent histories', async ({ page }, info) => {
  await checkStatistics(page, info);
});

test('empty digest and configuration remain usable', async ({ page }, info) => {
  await page.goto(urls.empty);
  await expect(page.getByRole('heading', { name: 'Waiting for the first collection' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back to top' })).toHaveCount(0);
  await page.locator('[data-menu=Menu] summary').click();
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.locator('.settings-side:visible [href="/settings/sources"],.settings-index:visible [href="/settings/sources"]').click();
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
    if (info.project.use.javaScriptEnabled !== false) await checkQuickEdits(page);
  }
});

async function checkQuickEdits(page) {
  await page.setViewportSize({width:320,height:568});
  for (const [section,name] of [['digest','threshold'],['schedule','automatic'],['integrations','enabled']]) {
    await page.goto(urls.populated+'/settings/'+section);
    const field = page.locator('form[data-preference] [name='+name+']');
    const discard = page.getByRole('button',{name:'Discard changes'});
    const label = page.locator('form[data-preference] label').first();
    // Digest has a number control taller than its label. In the switches
    // the whole label, including its text, must be visible before Tab.
    for (const mode of name==='threshold' ? ['keyboard','pointer'] : ['keyboard']) {
      if (name==='threshold') await field.fill('100');
      else await field.click();
      if (mode==='pointer') await discard.click();
      else await discard.press('Enter');
      await expect(label).toBeFocused();
      const bounds = await label.evaluate(label => {
        const rects = [label,label.control].map(node => node.getBoundingClientRect());
        const top = visualViewport.offsetTop;
        return { y:scrollY, clear:rects.every(r => r.top >= top+6 && r.bottom <= top+visualViewport.height-6) };
      });
      expect(bounds.clear,section+' Discard label and field clearance').toBe(true);
      await page.keyboard.press('Tab');
      await expect(field).toBeFocused();
      expect(await page.evaluate(() => scrollY)).toBe(bounds.y);
      if (name==='threshold') await expect(field).toHaveValue('60');
      else expect(await field.evaluate(e => e.checked === e.defaultChecked)).toBe(true);
    }
  }
  await page.goto(urls.populated+'/settings/sources');
  const search = page.locator('.filters input');
  const sheet = page.locator('[data-phone-filter]');
  await search.fill('nothing');
  await sheet.click();
  const show = page.locator('[data-apply-source]');
  await expect(show).toHaveText('No matches');
  await expect(show).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(sheet).toBeFocused();
  const clear = page.getByRole('button',{name:'Clear filters'});
  await expect(clear).toHaveCSS('display','inline-flex');
  await clear.click();
  await expect(search).toBeFocused();
  await search.fill('RSS   synthetic');
  await expect(page.locator('[data-results]')).toHaveText('1 of 1 sources');
  await sheet.click();
  await page.locator('dialog input[value=Enabled]').click();
  await page.locator('dialog input[value=rss]').click();
  await show.click();
  await page.getByRole('button',{name:'Remove Enabled filter'}).click();
  await expect(page.getByRole('button',{name:'Remove RSS filter'})).toBeFocused();
  await sheet.click();
  await page.getByRole('button',{name:'Reset',exact:true}).click();
  await expect(sheet).toBeFocused();
  await expect(page.locator('.source-applied button')).toHaveCount(0);
  await expect(search).toHaveValue('RSS   synthetic');
  const toggle = page.locator('.quick input[type=checkbox]');
  const undo = page.locator('.confirmation [data-revert]');
  await expect(toggle).toHaveAttribute('title','Disable collection');
  await toggle.click();
  await expect(undo).toBeVisible();
  await sheet.click();
  await page.keyboard.press('Escape');
  await expect(undo).toBeVisible();
  await search.fill('synthetic');
  await expect(undo).toHaveCount(0);
  await expect(toggle).toBeVisible();
  await toggle.click();
  await expect(undo).toBeVisible();
  await sheet.click();
  await page.locator('dialog input[value=Enabled]').click();
  await page.locator('dialog input[value=rss]').click();
  await page.locator('dialog button').filter({hasText:'Show 1'}).click();
  await expect(undo).toHaveCount(0);
  await expect(toggle).toHaveAttribute('title','Disable collection');
  for (const action of ['Undo','Dismiss']) {
    await toggle.click();
    await expectVisibleFocus(page,page.locator('.confirmation [data-revert]').first());
    await expect(page.locator('[data-results]')).toHaveText('0 of 1 sources');
    await expect(toggle).not.toBeChecked();
    await expect(toggle).toHaveAttribute('title','Enable collection');
    await expect(page.locator('#source-1')).toHaveAttribute('data-enabled','false');
    await page.getByRole('button',{name:action,exact:true}).click();
    if (action === 'Undo') {
      await expect(toggle).toBeChecked();
      await expect(toggle).toHaveAttribute('title','Disable collection');
      await expect(page.locator('[data-results]')).toHaveText('1 of 1 sources');
    } else await expect(toggle).toBeHidden();
    await expect(search).toHaveValue('synthetic');
    await expect(page.locator('[data-status=Enabled]')).toHaveAttribute('aria-pressed','true');
    await expect(page.locator('.filters select')).toHaveValue('rss');
  }
  for (const mode of ['matching','disabled','rename']) {
    expect((await page.request.get(urls.populated+'/__reset')).ok()).toBeTruthy();
    await page.reload();
    if (mode === 'disabled') {
      await toggle.click();
      await expect(page.locator('.confirmation')).toBeVisible();
    }
    await page.locator('#source-1 a').click();
    if (mode === 'rename') {
      await page.locator('[name=name]').fill('Renamed');
      await page.getByRole('button',{name:'Save source'}).click();
    } else await page.getByRole('link',{name:'Cancel',exact:true}).click();
    await expect(page.locator('#source-1')).toBeInViewport();
    await expect(search).toHaveValue('synthetic');
    await expect(page.locator('[data-status=Enabled]')).toHaveAttribute('aria-pressed','true');
    await expect(page.locator('.filters select')).toHaveValue('rss');
    await expect(page.locator('[data-results]')).toHaveText(mode === 'matching' ? '1 of 1 sources' : '0 of 1 sources');
    if (mode === 'rename') {
      await search.fill('synthe');
      await expect(page.locator('#source-1')).toBeHidden();
    }
  }
  await page.goto(urls.populated+'/settings/interests');
  await page.addStyleTag({content:'html {font-size:200% !important}'});
  const field = page.locator('#interest-0 .quick select');
  await field.selectOption('4');
  await expect(page.locator('.confirmation [data-revert]')).toBeVisible();
  await expectVisibleFocus(page,field);
  await page.evaluate(() => scrollBy(0,500));
  await page.locator('.confirmation [data-revert]').click();
  await expect(field).toHaveValue('1');
  await expectVisibleFocus(page,field);
}

async function checkBrowseWrites(page) {
  await page.goto(urls.populated+'/article/42/linkwarden');
  await expect(page.locator('main')).toBeFocused();
  const tag = page.locator('[data-tag-input]');
  await tag.focus();
  // Put the input just above the lower edge so a new chip would hide it.
  await tag.evaluate(el => scrollBy(0,el.getBoundingClientRect().bottom-innerHeight+1));
  for (const key of ['Enter',',']) {
    await tag.fill(key === 'Enter' ? 'reference' : 'another topic');
    await tag.press(key);
    await expect(tag).toBeFocused();
    expect(await tag.evaluate(el => el.getBoundingClientRect().bottom + 6 <=
      visualViewport.offsetTop+visualViewport.height)).toBe(true);
  }
  await expect(page.locator('.selected-tag')).toHaveCount(2);
  await page.getByRole('button',{name:'Remove reference'}).click();
  await expect(page.locator('.selected-tag')).toHaveCount(1);
  for (const path of ['/archive?offset=10','/day?date=2026-12-20&interest=Robotics']) {
    await page.goto(urls.populated+path);
    const row = page.locator('#article-70');
    const action = row.locator('.mark-link');
    await page.route('**/article/70/archive',route => route.fulfill({status:503}),{times:1});
    await action.click();
    await expect(row.locator('.action-error')).toBeVisible();
    await expect(page.locator('#toast')).toHaveCount(0);
    for (const state of ['read','unread']) {
      await action.click();
      await expect(page.locator('#toast[role=status]')).toHaveText('Marked '+state);
      await expect(action).toBeFocused();
      await expect(action).toHaveText(state==='read'?'Mark unread':'Mark read');
      await expect(page).toHaveURL(urls.populated+path);
    }
  }
}

test('missing article and unavailable storage show errors promptly', async ({ page }, info) => {
  expect((await page.goto(`${urls.populated}/article/999999`)).status()).toBe(404);
  expect((await page.goto(`${urls.error}/stats`)).status()).toBe(500);
  await expect(page.locator('.error-page h1')).toHaveText('500 · Internal server error');
  await expect(page.locator('.error-page .note')).toContainText('The library is temporarily unavailable');
  expect((await page.goto(`${urls.error}/interest/Robotics`)).status()).toBe(500);
  expect((await page.goto(urls.error)).status()).toBe(500);
  await expect(page.locator('.error-page h1')).toHaveText('500 · Internal server error');
  await expect(page.locator('.error-page .note')).toContainText('The library is temporarily unavailable');
  await page.goto(urls.error+'/settings/digest');
  const score = page.locator('[name=threshold]');
  await expect(score).toHaveValue('60');
  await score.fill('80');
  await page.getByRole('button',{name:'Save score'}).click();
  await expect(page.locator('#form-error')).toBeVisible();
  await expect(score).toHaveValue('80');
  const discard = page.getByRole('link',{name:'Discard changes'});
  await expect(discard).toHaveAttribute('href','/settings/digest');
  await discard.click();
  await expect(page).toHaveURL(urls.error+'/settings/digest');
  await expect(page.locator('#form-error')).toHaveCount(0);
  await expect(score).toHaveValue('60');
  await page.goto(urls.populated);
  await checkMagazine(page, info.project.use.javaScriptEnabled !== false, info.project.use.colorScheme === 'dark');
  if (info.project.use.javaScriptEnabled !== false) {
    await checkPartialScripts(page);
  }
});

async function checkPartialScripts(page) {
  // A browser with JavaScript enabled can still lose any individual asset.
  // Change only the blocked script and keep the external-request guard.
  let blocked;
  await page.route('**/static/*.js', route => {
    const path = new URL(route.request().url()).pathname;
    return blocked === '*' || path === '/static/'+blocked+'.js' ? route.abort() : route.fallback();
  });
  const posts = [];
  page.on('request', request => {
    if (request.method() === 'POST') posts.push(new URL(request.url()).pathname);
  });
  const mark = page.locator('#article-70 .mark-link');
  for (blocked of ['appearance','*']) {
    await page.goto(urls.populated+'/archive?offset=10');
    posts.length = 0;
    for (const [action,label] of [['unarchive','Mark unread'],['archive','Mark read']]) {
      await mark.click();
      await expect(mark).toHaveText(label);
      await expect(page.locator('#article-70 form.inline')).toHaveJSProperty('action',urls.populated+'/article/70/'+action);
      await expect(page.locator('.action-error')).toHaveCount(0);
    }
    expect(posts).toEqual(['/article/70/archive','/article/70/unarchive']);
  }
  blocked = 'menus';
  await page.goto(urls.populated+'/day?date=2026-12-20');
  await page.locator('[name=interest]').selectOption({label:'Robotics'});
  await page.locator('.calendar-form button[type=submit]').click();
  await expect(page).toHaveURL(url => url.searchParams.get('interest') === 'Robotics');
  blocked = 'activity';
  await page.goto(urls.populated+'/stats?section=sources');
  await page.locator('select[name=sort]').selectOption('label');
  await page.getByRole('button',{name:'Apply',exact:true}).click();
  await expect(page).toHaveURL(url => url.searchParams.get('sort') === 'label');
  blocked = 'reading';
  await page.goto(urls.populated+'/settings/sources');
  await page.locator('.quick [name=enabled]').click();
  await page.getByRole('button',{name:'Undo',exact:true}).click();
  await expect(page.locator('#toast')).toHaveText('Change undone');
  await expect(page.locator('.quick [name=enabled]')).toBeChecked();
  blocked = 'appearance';
  await page.goto(urls.populated+'/settings/appearance');
  await page.locator('input[value=Classic]').check();
  await page.getByRole('button',{name:'Apply appearance'}).click();
  await expect(page.locator('html')).toHaveAttribute('data-style','Classic');
}

async function checkInterestPanel(page, detail) {
  const panel = page.locator('.settings-panel');
  const content = panel.locator('[data-stat-section="interests"]');
  const title = content.locator('h1');
  const sample = detail ? content.locator('.compare-title').first() : content.locator('a.compare-line strong').first();
  const width = page.viewportSize().width === 1280 ? 609.03125 : page.viewportSize().width-32;
  for (const element of [panel, content]) {
    expect(await element.evaluate(el => el.getBoundingClientRect().width), 'Interests panel width').toBe(width);
  }
  await expect(title).toHaveText(detail ? 'Robotics' : 'Interests');
  for (const field of [title, sample]) {
    await expect(field).toBeVisible();
    const bounds = await field.evaluate(el => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const lines = [...range.getClientRects()];
      const panel = el.closest('.stat-page').getBoundingClientRect();
      return {
        readable: lines.every(line => line.left >= panel.left && line.right <= panel.right),
        lines: lines.length, text: el.innerText.trim(),
      };
    });
    expect(bounds.text).not.toBe('');
    expect(bounds.readable, 'Interests text outside panel').toBeTruthy();
    expect(bounds.lines, 'Interests text lines').toBe(1);
  }
}

async function checkBatchReturn(page) {
  await page.getByRole('button', { name: 'Show 10 more · 81 remaining' }).click();
  await expect(page.locator('.compare-articles details')).toHaveCount(30);
  const item = page.locator('#activity-article-47');
  const reader = item.locator('a[href="/article/47"]');
  await item.locator('summary').click();
  await reader.scrollIntoViewIfNeeded();
  const top = await item.evaluate(el => el.getBoundingClientRect().top);
  await reader.click();
  await expect(page).toHaveURL(/\/article\/47$/);
  const batches = [];
  const record = request => {
    const url = new URL(request.url());
    if (url.pathname === '/stats' && request.resourceType() === 'fetch') batches.push(url.searchParams.get('page'));
  };
  page.on('request', record);
  try {
    await page.goBack();
    await expect(page).toHaveURL(/[?&]page=3(?:&|$)/);
    await expect(item).toHaveAttribute('open', '');
    await expect(reader).toBeFocused();
    await expect.poll(async () => Math.abs((await item.boundingBox()).y-top)).toBeLessThan(2);
    await expect(reader).toBeInViewport();
    expect(batches).toEqual(['2']);
    await expect(page.locator('.compare-articles details')).toHaveCount(20);
  } finally {
    page.off('request', record);
  }
}

async function checkStatistics(page, info) {
  await page.goto(`${urls.populated}/stats`);
  await checkLayout(page);
  await expect(page.locator('.activity-chart li')).toHaveCount(7);
  await expect(page.locator('.stat-totals strong').last()).toHaveText('27 of 28');
  await expect(page.locator('select[name=period]')).toHaveValue('7');
  await page.goto(`${urls.populated}/stats?section=reading&period=30`);
  await checkLayout(page);
  const groups = page.locator('[data-day-group]');
  await expect(groups).toHaveCount(6);
  await expect(page.locator('#reading-days tbody tr:not([hidden])')).toHaveCount(5);
  await expect(groups.last()).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.stat-totals strong').last()).toHaveText('100 of 101');
  await expect(groups.last()).toHaveAccessibleName(/0 marked read, 19 high priority/);
  const dailyHigh = await page.locator('#reading-days tr:not([hidden]) [data-field="High priority"]').allTextContents();
  expect(dailyHigh.reduce((total, value) => total + Number(value), 0)).toBe(19);
  await groups.first().click();
  await expect(groups.first()).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('select[name=days]')).toHaveValue(await groups.first().getAttribute('data-day-group'));
  await page.goto(`${urls.populated}/stats?section=interests&period=30`);
  await checkInterestPanel(page, false);
  await page.locator('a.compare-line').first().click();
  await checkInterestPanel(page, true);
  await page.goto(`${urls.populated}/stats?section=sources&period=30`);
  await page.locator('a.compare-line').first().click();
  await page.locator('button[name=metric][value=published]').click();
  await expect(page.locator('.compare-articles details')).toHaveCount(10);
  await expect(page.locator('.compare-metrics [value=published] strong')).toHaveText('101');
  await page.locator('.compare-articles summary').first().click();
  await expect(page.locator('.compare-articles details[open]')).toHaveCount(1);
  await page.getByRole(info.project.use.javaScriptEnabled === false ? 'link' : 'button',{name:'Show 10 more · 91 remaining'}).click();
  if (info.project.use.javaScriptEnabled === false) {
    await expect(page.locator('.compare-articles details')).toHaveCount(10);
    await expect(page).toHaveURL(/page=2/);
  } else {
    await expect(page.locator('.compare-articles details')).toHaveCount(20);
    await expect(page.locator('.compare-articles summary').nth(10)).toBeFocused();
  }
  await expect(page.locator('[data-compare-more]')).toContainText('81 remaining');
  if (info.project.use.javaScriptEnabled !== false) await checkBatchReturn(page);
  for (const [section, display] of [['health','tables'],['usage','charts']]) {
    await page.goto(`${urls.populated}/stats?section=${section}`);
    await checkLayout(page);
    await expect(page.locator('.report-switch button[name=display][aria-pressed=true]')).toHaveAttribute('value', display);
    await page.locator('.report-switch button[name=display][aria-pressed=false]').click();
    await expect(page.locator('.report-switch button[name=display][aria-pressed=false]')).toHaveAttribute('value', display);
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
  await expect(page.locator('.subtitle')).toHaveText('101 unread · By reading priority');
  await expect(page.locator('.card')).toHaveCount(50);
  await checkLayout(page);
  await page.screenshot({ path: info.outputPath('interest-count-first.png') });
  const more = page.getByRole('link', { name: 'More', exact: true });
  await more.focus();
  await expect(more).toBeFocused();
  expect(await more.evaluate(link => getComputedStyle(link).outlineStyle)).toBe('solid');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/offset=50$/);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · By reading priority');
  await expect(page.locator('.card')).toHaveCount(50);
  await more.click();
  await expect(page).toHaveURL(/offset=100$/);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · By reading priority');
  await expect(page.locator('.card')).toHaveCount(1);
  await expect(more).toHaveCount(0);
  await page.screenshot({ path: info.outputPath('interest-count-last.png'), fullPage: true });
  await page.getByRole('link', { name: 'First page', exact: true }).click();
  await expect(page.locator('.card')).toHaveCount(50);
  await page.goBack();
  await expect(page).toHaveURL(/offset=100$/);
  await page.goto(`${urls.populated}/interest/Robotics?offset=150`);
  await expect(page.locator('.subtitle')).toHaveText('101 unread · By reading priority');
  await expect(page.getByText('No more unread articles on this page.', { exact: false })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back to top' })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'First page', exact: true })).toBeVisible();
  await page.goto(`${urls.empty}/interest/Robotics`);
  await expect(page.locator('.subtitle')).toHaveText('0 unread · By reading priority');
  await expect(page.getByText('Nothing unread for this interest.', { exact: false })).toBeVisible();
  if (page.viewportSize().width === 390) {
    await page.setViewportSize({ width: 320, height: 844 });
    for (const offset of [50, 100]) {
      await page.goto(`${urls.populated}/interest/Robotics?offset=${offset}`);
      await checkLayout(page);
      await page.screenshot({ path: info.outputPath(`interest-count-320-${offset}.png`), fullPage: true });
      await page.evaluate(() => { document.documentElement.style.fontSize = '200%'; });
      await checkLayout(page, 2);
      const status = await page.locator('.next-collection').evaluate(row => {
        const dot = row.querySelector('svg').getBoundingClientRect();
        const text = row.querySelector('[data-collection-status-text]').getBoundingClientRect();
        return {
          width: row.clientWidth, scroll: row.scrollWidth,
          right: row.getBoundingClientRect().right,
          grouped: dot.width === 0 && text.width > 0 && text.height > 0 &&
            text.top >= row.getBoundingClientRect().top && text.bottom <= row.getBoundingClientRect().bottom,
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

test('preserve edits made before scripts initialize or without scripting', async ({ page }, info) => {
  const enhanced = info.project.use.javaScriptEnabled !== false;
  const posts = [];
  page.on('request', request => {
    if (request.method() === 'POST') posts.push(new URL(request.url()).pathname);
  });
  async function edit(path, action) {
    // Hold the first deferred script while the rendered controls are usable.
    // The disabled profile exercises the same actions entirely natively.
    const gate = Promise.withResolvers();
    let held = false;
    if (enhanced) await page.route('**/static/app.js', async route => {
      held = true;
      await gate.promise;
      await route.fallback();
    }, { times: 1 });
    posts.length = 0;
    await page.goto(urls.populated+path, { waitUntil: 'commit' });
    try {
      await action();
      expect(held).toBe(enhanced);
    } finally {
      gate.resolve();
    }
    await page.waitForLoadState();
    expect(await page.evaluate(() => !!window.zibaUI)).toBe(enhanced);
    expect(posts).toEqual([]);
  }

  // These native saves redirect back to the same section. A click can
  // finish at navigation commit, before Chromium can reload the new page.
  async function submitAndReload(button, checkSaved) {
    await Promise.all([page.waitForEvent('load'), button.click()]);
    await checkSaved();
    await page.reload();
  }

  // The keyboard may already be in a native control when enhancement
  // replaces it or reorders its row. Check focus before any further action.
  const origin = page.locator('select[name=origin]');
  await edit('/reports', async () => {
    await page.locator('select[name=status]').focus();
    await page.keyboard.press('Tab');
    await expect(origin).toBeFocused();
    await page.keyboard.press('End');
  });
  await expect(origin).toHaveValue('automatic');
  const active = enhanced ? page.locator('#filter-origin') : origin;
  await expectVisibleFocus(page, active);
  await expect(active).toHaveCSS('outline-style', 'solid');
  await page.keyboard.press('Tab');
  await expect(page.locator(enhanced ? '#filter-source' : 'select[name=source]')).toBeFocused();

  const days = page.locator('[data-day-range]');
  await edit('/stats?section=reading&period=30', async () => {
    await days.press('End');
  });
  await expect(days).toHaveValue('all');
  const range = enhanced ? page.getByRole('button', { name:'Dates in table, All 30 days' }) : days;
  await expectVisibleFocus(page, range);
  await expect(range).toHaveCSS('outline-style', 'solid');

  const showPeriod = page.locator('#stat-period button');
  await edit('/stats?section=reading', async () => {
    await page.locator('[data-stat-period]').focus();
    await page.keyboard.press('Tab');
    await expect(showPeriod).toBeFocused();
  });
  await expectVisibleFocus(page, showPeriod);

  await edit('/settings/interests', async () => {
    await page.locator('#interest-0 .entry-link').focus();
    await page.keyboard.press('Tab');
    await expect(page.locator('#interest-0 select')).toBeFocused();
  });
  await expectVisibleFocus(page, page.locator('#interest-0 select'));
  await expect(page.locator('#interest-0 select')).toHaveCSS('outline-style', 'solid');

  const threshold = page.locator('#threshold');
  const save = page.getByRole('button', { name: 'Save score' });
  await edit('/settings/digest', () => threshold.fill('77'));
  await expect(threshold).toHaveValue('77');
  await expect(save).toBeEnabled();
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await expect(threshold).toHaveValue('60');
  if (enhanced) await expect(save).toBeDisabled();
  await threshold.fill('77');
  await submitAndReload(save, () => expect(threshold).toHaveJSProperty('defaultValue', '77'));
  await expect(threshold).toHaveValue('77');
  expect(posts).toEqual(['/settings/interests/threshold']);

  const amount = page.locator('[name=collect_every_amount]');
  await edit('/settings/schedule', () => amount.fill('0'));
  await expect(amount).toBeVisible();
  await expect(amount).toHaveValue('0');
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await expect(amount).not.toHaveValue('0');

  for (const [section, name] of [['schedule','automatic'], ['integrations','enabled']]) {
    const form = page.locator('form[data-preference]');
    const toggle = form.locator('[name='+name+']');
    await edit('/settings/'+section, () => toggle.click());
    expect(await toggle.evaluate(el => el.checked !== el.defaultChecked)).toBe(true);
    await expect(form.locator('[type=submit]')).toBeEnabled();
    await form.locator('[type=reset]').click();
    expect(await toggle.evaluate(el => el.checked === el.defaultChecked)).toBe(true);
    expect(posts).toEqual([]);
  }

  const source = page.locator('.quick [name=enabled]');
  await edit('/settings/sources', () => source.uncheck());
  await expect(source).not.toBeChecked();
  await submitAndReload(page.locator('.quick button'), () => expect(source).toHaveJSProperty('defaultChecked', false));
  await expect(source).toBeVisible();
  await expect(source).not.toBeChecked();
  expect(posts).toEqual(['/settings/source/1/enabled']);

  const priority = page.locator('#interest-0 select');
  await edit('/settings/interests', () => priority.selectOption('4'));
  await expect(priority).toHaveValue('4');
  await submitAndReload(page.locator('#interest-0 .quick button'), () =>
    expect(priority.locator('option[value="4"]')).toHaveJSProperty('defaultSelected', true));
  await expect(priority).toHaveValue('4');
  expect(posts).toEqual(['/settings/interest/0/priority']);

  await edit('/day?date=2026-12-20', () => page.locator('.calendar-form select').selectOption('Robotics'));
  await page.locator('.calendar-form button[type=submit]').click();
  await expect(page).toHaveURL(url => url.searchParams.get('interest') === 'Robotics' &&
    url.searchParams.get('date') === '2026-12-20');
  await edit('/stats?section=reading', () => page.locator('[data-stat-period]').selectOption('30'));
  await page.locator('#stat-period button').click();
  await expect(page).toHaveURL(url => url.searchParams.get('period') === '30');

  const classic = page.locator('input[value=Classic]');
  await edit('/settings/appearance', () => classic.check());
  await expect(classic).toBeChecked();
  await expect(page.locator('html')).toHaveAttribute('data-style','Ziba');
  await submitAndReload(page.getByRole('button',{name:'Apply appearance'}), () =>
    expect(page.locator('html')).toHaveAttribute('data-style','Classic'));
  await expect(page.locator('html')).toHaveAttribute('data-style','Classic');
  expect(posts).toEqual(['/appearance']);
});
