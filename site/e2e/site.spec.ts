// Browser test of the built site (gate after the build): every page from dist/ with status, head data, skip link,
// footer legal links, no console errors; the steps open in the drawer (previous, next, Escape, focus back), deep links
// open a step, the matrix links to the YAML; phone widths without sideways scrolling; accessibility (WCAG 2.2 AA) in
// light and dark mode with every step opened and with the drawer open; readable without JavaScript, where the steps
// open in place. Other hosts are never loaded: only links are checked.
import { readdirSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

const pagesIn = (dir: string): string[] =>
  readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? pagesIn(join(dir, e.name)) : e.name === 'index.html' ? [dir] : [],
  );
const PAGES = pagesIn('dist')
  .map((dir) => `/${relative('dist', dir).split(sep).join('/')}/`.replace(/^\/\/$/, '/'))
  .sort();
const NOT_FOUND = '/no-such-page/';
const SITE = 'https://fwcheck.larmic.de';

function watchErrors(page: Page, own?: string) {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
  page.on('console', (m) => {
    if (m.type() === 'error' && !(own && m.location().url.endsWith(own))) errors.push(`console: ${m.text()}`);
  });
  return errors;
}

async function violations(page: Page) {
  const result = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    .analyze();
  return result.violations.map(
    (v) => `${v.impact}: ${v.id} – ${v.help} (${v.nodes.map((n) => n.target.join(' ')).join(', ')})`,
  );
}

const openAll = (page: Page) =>
  page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));

test('every page is found', () => {
  expect(PAGES, 'dist/ is missing: run npm run build first').toEqual([
    '/',
    '/install-by-hand/',
    '/reference/',
    '/troubleshooting/',
  ]);
});

for (const path of PAGES)
  test(`page ${path}`, async ({ page }) => {
    const errors = watchErrors(page);
    const res = await page.goto(path);
    expect(res?.status()).toBe(200);
    await expect(page.locator('h1')).toHaveCount(1);
    await expect(page.locator('h1')).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.locator('link[rel="canonical"]')).toHaveAttribute('href', `${SITE}${path}`);
    await expect(page.locator('meta[property="og:url"]')).toHaveAttribute('content', `${SITE}${path}`);
    await expect(page.locator('meta[name="robots"]')).toHaveCount(0);
    await page.keyboard.press('Tab');
    await expect(page.locator(':focus')).toHaveClass(/ws-skip/);
    await expect(page.locator('footer a[href="https://larmic.de/impressum/"]')).toHaveAttribute('hreflang', 'de');
    await expect(page.locator('footer a[href="https://larmic.de/datenschutz/"]')).toHaveAttribute('hreflang', 'de');
    expect(errors).toEqual([]);
  });

test('404: own page, not indexed, without errors', async ({ page }) => {
  const errors = watchErrors(page, NOT_FOUND);
  const res = await page.goto(NOT_FOUND);
  expect(res?.status()).toBe(404);
  await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', 'noindex');
  await expect(page.locator('link[rel="canonical"]')).toHaveCount(0);
  await expect(page.locator('footer a[href="https://larmic.de/impressum/"]')).toHaveCount(1);
  expect(errors).toEqual([]);
});

test.describe('header and footer, as on larmic.de', () => {
  test('the navigation marks the section being read with the gold underline', async ({ page }) => {
    await page.goto('/');
    const nav = page.locator('header .ws-nav');
    await expect(nav.locator('a[aria-current]')).toHaveCount(0);
    await page.locator('#how').evaluate((el) => el.scrollIntoView({ block: 'start', behavior: 'instant' }));
    await expect(nav.locator('a[aria-current="location"]')).toHaveText(['How it works']);
    // Set up and Run a check sit side by side on a wide screen: both are being read
    await page.locator('#check').evaluate((el) => el.scrollIntoView({ block: 'start', behavior: 'instant' }));
    await expect(nav.locator('a[aria-current="location"]')).toHaveText(['Set up', 'Check']);
  });

  test('Reference is a page of its own, marked in the navigation', async ({ page }) => {
    await page.goto('/reference/');
    await expect(page.locator('header .ws-nav a[aria-current="page"]')).toHaveText('Reference');
    await expect(page.locator('#variables')).toBeVisible();
    await expect(page.locator('#status')).toBeVisible();
    await page.goto('/troubleshooting/');
    await expect(page.locator('#troubleshooting details').first()).toBeVisible();
  });

  test('everything else is one row of links at the end of the guide', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('nav.more a')).toHaveText(['Reference', 'Troubleshooting', 'Releases']);
    await expect(page.locator('nav.more a').last()).toHaveAttribute(
      'href',
      'https://github.com/larmic/fwcheck/releases',
    );
  });

  test('header and footer lead back to larmic.de', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('header .ws-privat a[href="https://larmic.de/"]')).toHaveText('larmic.de');
    await expect(page.locator('header .ws-door')).toHaveAttribute('href', 'https://github.com/larmic/fwcheck');
    await expect(page.locator('footer .ws-exit')).toHaveAttribute('href', 'https://larmic.de/');
    await expect(page.locator('footer img.ws-avatar')).toBeVisible();
    await expect(page.locator('footer a.ws-mail')).toHaveAttribute('href', 'mailto:mail@larmic.de');
  });
});

test.describe('the journeys', () => {
  test('three journeys in two columns with fourteen steps in order, all closed at first', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('#setup .step')).toHaveCount(5);
    await expect(page.locator('#check .step')).toHaveCount(7);
    await expect(page.locator('#keep .step')).toHaveCount(2);
    await expect(page.locator('.step .title')).toHaveText([
      'Give the checker a trunk port',
      'Install fwcheck',
      'Connect it to UniFi',
      'Connect to the internet',
      'Connect to Home Assistant',
      'Read the firewall',
      'Draft what you want',
      'Review it, add a why',
      'Check the file',
      'See the tests',
      'One namespace per VLAN',
      'Send real packets',
      'Run it every hour',
      'Get a message when a test fails',
    ]);
    const [setup, check, keep] = await Promise.all(
      ['#setup', '#check', '#keep'].map((id) => page.locator(id).boundingBox()),
    );
    expect(setup!.y).toBe(check!.y);
    expect(setup!.x + setup!.width).toBeLessThan(check!.x);
    // Keep checking sits below Set up once, next to Run a check
    expect(keep!.x).toBe(setup!.x);
    expect(keep!.y).toBeGreaterThan(setup!.y + setup!.height);
    expect(keep!.y).toBeLessThan(check!.y + check!.height);
    await expect(page.locator('#setup .opt')).toHaveText(['optional', 'optional']);
    // the order is in the page, not only in the layout: parts and steps are numbered
    await expect(page.locator('.journey .part')).toHaveText(['Part 1', 'Part 2', 'Part 3']);
    await expect(page.locator('.step .num')).toHaveText(Array.from({ length: 14 }, (_, i) => String(i + 1)));
    await expect(page.locator('.step details.card[open]')).toHaveCount(0);
    await expect(page.locator('#drawer')).not.toHaveAttribute('open', '');
  });

  test('a step opens in the drawer; Escape closes it and focus goes back to the step', async ({ page }) => {
    await page.goto('/');
    const summary = page.locator('#step-plan details.card > summary');
    await summary.focus();
    await page.keyboard.press('Enter');
    const drawer = page.locator('#drawer');
    await expect(drawer).toHaveAttribute('open', '');
    await expect(drawer.locator('h2')).toHaveText('See the tests');
    await expect(drawer.locator('.board-kind')).toHaveText(['Before', 'After']);
    await expect(page.locator('#step-plan details.card')).not.toHaveAttribute('open', '');
    await page.keyboard.press('Escape');
    await expect(drawer).not.toHaveAttribute('open', '');
    await expect(summary).toBeFocused();
    // the step has its content back
    await expect(page.locator('#step-plan .board-kind')).toHaveCount(2);
  });

  test('previous and next walk through every step', async ({ page }) => {
    await page.goto('/');
    await page.locator('#step-ha details.card > summary').click();
    const drawer = page.locator('#drawer');
    await expect(drawer.locator('h2')).toHaveText('Connect to Home Assistant');
    await page.locator('#drawer-next').click();
    await expect(drawer.locator('h2')).toHaveText('Read the firewall');
    await expect(page.locator('#drawer-prev')).toHaveText('← Connect to Home Assistant');
    for (let i = 0; i < 5; i++) await page.locator('#drawer-prev').click();
    await expect(drawer.locator('h2')).toHaveText('Give the checker a trunk port');
    await expect(page.locator('#drawer-prev')).toBeDisabled();
    await page.locator('#drawer-close').click();
    await expect(drawer).not.toHaveAttribute('open', '');
  });

  test('a link to a step opens it in the drawer', async ({ page }) => {
    await page.goto('/');
    await page.locator('.hero-board a[href="#step-run"]').click();
    await expect(page.locator('#drawer h2')).toHaveText('Send real packets');
    await expect(page.locator('#drawer .zm-cell.run-fail')).toBeVisible();
    await page.goto('/#step-draft');
    await expect(page.locator('#drawer h2')).toHaveText('Draft what you want');
  });

  test('a matrix cell links to its YAML lines and lights them up', async ({ page }) => {
    await page.goto('/#step-draft');
    const cell = page.locator('#draft-iot-internal');
    await expect(cell.locator('a')).toHaveText(['48', '49']);
    await cell.hover();
    await expect(page.locator('#draft-L49')).toHaveClass(/is-hot/);
    await expect(page.locator('#draft-L49')).toContainText('to: nas');
    await page.locator('#draft-L41').hover();
    await expect(page.locator('#draft-internal-hotspot')).toHaveClass(/is-hot/);
  });

  test('the run matrix marks exactly one failed cell, and the output says why', async ({ page }) => {
    await page.goto('/#step-run');
    await expect(page.locator('#drawer .zm-cell.run-fail')).toHaveCount(1);
    await expect(page.locator('#drawer .zm-cell.run-fail')).toContainText('FAIL');
    await expect(page.locator('#drawer .m-fail').first()).toContainText('expected block, got connected');
  });
});

test.describe('the picture at the top', () => {
  test('shows the wide picture on a desktop: three VLANs, one FAIL, described for screen readers', async ({ page }) => {
    await page.goto('/');
    const wide = page.locator('.hero-wide');
    await expect(wide).toBeVisible();
    await expect(page.locator('.hero-compact')).toBeHidden();
    await expect(wide.locator('.tag text')).toHaveText(['VLAN 10', 'VLAN 30', 'VLAN 31']);
    await expect(wide.locator('.rf')).toHaveText(['FAIL']);
    await expect(wide.locator('.tn')).toHaveText(['Guest', 'Home', 'NAS']);
    await expect(wide.locator('title')).toContainText(
      'Smart Home (VLAN 30) to Home should be blocked but gets through',
    );
  });

  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });
    test('shows the compact picture, with text of at least 12 px', async ({ page }) => {
      await page.goto('/');
      const compact = page.locator('.hero-compact');
      await expect(compact).toBeVisible();
      await expect(page.locator('.hero-wide')).toBeHidden();
      // the font size in the viewBox times the scale at which the picture is drawn
      const smallest = await compact.evaluate((svg) => {
        const scale = svg.getBoundingClientRect().width / (svg as SVGSVGElement).viewBox.baseVal.width;
        return Math.min(
          ...[...svg.querySelectorAll('text')].map((t) => parseFloat(getComputedStyle(t).fontSize) * scale),
        );
      });
      expect(smallest).toBeGreaterThanOrEqual(11.5);
    });
  });
});

test.describe('without JavaScript', () => {
  test.use({ javaScriptEnabled: false });
  test('every step opens and its content is there', async ({ page }) => {
    await page.goto('/');
    for (const summary of await page.locator('.step details.card > summary').all()) await summary.click();
    await expect(page.locator('.step details.card:not([open])')).toHaveCount(0);
    await expect(page.locator('#step-checker figure.code').nth(1)).toContainText('Native network: Management (VLAN 1)');
    await expect(page.locator('#step-draft .zm-cell a').first()).toBeVisible();
    await page.locator('#draft-iot-internal a').first().click();
    await expect(page).toHaveURL(/#draft-L48$/);
  });
});

test.describe('phone (390 px)', () => {
  test.use({ viewport: { width: 390, height: 844 } });
  test('a zone matrix inside a step shows its row headers and at least three columns', async ({ page }) => {
    await page.goto('/#step-run');
    const matrix = page.locator('#drawer [data-mode="run"] .zm-scroll');
    await expect(matrix).toBeVisible();
    const visible = await matrix.evaluate((scroll) => {
      const box = scroll.getBoundingClientRect();
      const row = scroll.querySelector('tbody tr')!;
      const header = row.querySelector('th')!.getBoundingClientRect();
      return [...row.querySelectorAll('td.zm-cell')].filter((td) => {
        const r = td.getBoundingClientRect();
        return r.left >= header.right && r.right <= box.right;
      }).length;
    });
    expect(visible).toBeGreaterThanOrEqual(3);
  });
});

for (const width of [360, 375])
  test.describe(`phone (${width} px)`, () => {
    test.use({ viewport: { width, height: 740 } });
    for (const path of [...PAGES, NOT_FOUND])
      test(`no sideways scrolling, also with every step open: ${path}`, async ({ page }) => {
        await page.goto(path);
        const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
        expect(await overflow()).toBeLessThanOrEqual(0);
        await openAll(page);
        expect(await overflow()).toBeLessThanOrEqual(0);
      });
    test(`the drawer is a full-width sheet without sideways scrolling`, async ({ page }) => {
      await page.goto('/#step-run');
      const box = await page.locator('#drawer').boundingBox();
      expect(box!.width).toBeCloseTo(width, 0);
      const inner = await page.locator('#drawer-body').evaluate((b) => b.scrollWidth - b.clientWidth);
      expect(inner).toBeLessThanOrEqual(0);
    });
  });

for (const colorScheme of ['light', 'dark'] as const)
  test.describe(`accessible (${colorScheme})`, () => {
    test.use({ colorScheme, contextOptions: { reducedMotion: 'reduce' } });
    for (const path of [...PAGES, NOT_FOUND])
      test(`${path}, closed and with every step open`, async ({ page }) => {
        await page.goto(path);
        expect(await violations(page)).toEqual([]);
        await openAll(page);
        expect(await violations(page)).toEqual([]);
      });
    for (const step of ['step-trunk', 'step-export', 'step-draft', 'step-run'])
      test(`/ with the drawer open on ${step}`, async ({ page }) => {
        await page.goto(`/#${step}`);
        await expect(page.locator('#drawer')).toHaveAttribute('open', '');
        expect(await violations(page)).toEqual([]);
      });
  });
