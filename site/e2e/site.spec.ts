// Browser test of the built site (gate after the build): every page from dist/ with status, head data, skip link,
// footer legal links, no console errors; the steps open and close, deep links open a step, the matrix links to the
// YAML; phone widths without sideways scrolling; accessibility (WCAG 2.2 AA) in light and dark mode with every step
// opened; readable without JavaScript. Other hosts are never loaded: only links are checked.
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
  expect(PAGES, 'dist/ is missing: run npm run build first').toEqual(['/']);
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
    for (const [id, label] of [
      ['setup', 'Set up'],
      ['check', 'Check'],
      ['reference', 'Reference'],
    ] as const) {
      await page.locator(`#${id}`).evaluate((el) => el.scrollIntoView({ block: 'start', behavior: 'instant' }));
      await expect(nav.locator('a[aria-current="location"]')).toHaveText(label);
    }
    await page.locator('#status').evaluate((el) => el.scrollIntoView({ block: 'start', behavior: 'instant' }));
    await expect(nav.locator('a[aria-current]')).toHaveCount(0);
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
  test('two journeys with ten steps in order, all closed at first', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('#setup .step')).toHaveCount(3);
    await expect(page.locator('#check .step')).toHaveCount(7);
    await expect(page.locator('.step .title')).toHaveText([
      'Prepare UniFi',
      'One namespace per VLAN',
      'Install fwcheck',
      'Read the firewall',
      'Draft what you want',
      'Review it, add a why',
      'Check the file',
      'See the tests',
      'Send real packets',
      'Run it every hour',
    ]);
    await expect(page.locator('.step details.card[open]')).toHaveCount(0);
  });

  test('a step opens and closes with the keyboard', async ({ page }) => {
    await page.goto('/');
    const summary = page.locator('#step-plan details.card > summary');
    await summary.focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('#step-plan details.card')).toHaveAttribute('open', '');
    await expect(page.locator('#step-plan .board-kind')).toHaveText(['Before', 'After']);
    await page.keyboard.press('Enter');
    await expect(page.locator('#step-plan details.card')).not.toHaveAttribute('open', '');
  });

  test('a link to a step opens it', async ({ page }) => {
    await page.goto('/');
    await page.locator('.hero-board a[href="#step-run"]').click();
    await expect(page.locator('#step-run details.card')).toHaveAttribute('open', '');
    await expect(page.locator('#step-run .zm-cell.run-fail')).toBeVisible();
    await page.goto('/#step-draft');
    await expect(page.locator('#step-draft details.card')).toHaveAttribute('open', '');
  });

  test('"Open all steps" opens and closes a journey', async ({ page }) => {
    await page.goto('/');
    const button = page.locator('#check [data-toggle-all]');
    await expect(button).toHaveText('Open all steps');
    await button.click();
    await expect(page.locator('#check details.card:not([open])')).toHaveCount(0);
    await expect(button).toHaveText('Close all steps');
    await button.click();
    await expect(page.locator('#check details.card[open]')).toHaveCount(0);
  });

  test('a matrix cell links to its YAML lines and lights them up', async ({ page }) => {
    await page.goto('/#step-draft');
    const cell = page.locator('#draft-iot-internal');
    await expect(cell.locator('a')).toHaveText(['44', '45']);
    await cell.hover();
    await expect(page.locator('#draft-L45')).toHaveClass(/is-hot/);
    await expect(page.locator('#draft-L45')).toContainText('to: nas');
    await page.locator('#draft-L38').hover();
    await expect(page.locator('#draft-internal-hotspot')).toHaveClass(/is-hot/);
  });

  test('the run matrix marks exactly one failed cell, and the output says why', async ({ page }) => {
    await page.goto('/#step-run');
    await expect(page.locator('#step-run .zm-cell.run-fail')).toHaveCount(1);
    await expect(page.locator('#step-run .zm-cell.run-fail')).toContainText('FAIL');
    await expect(page.locator('#step-run .m-fail').first()).toContainText('expected block, got connected');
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
    await expect(page.locator('[data-toggle-all]').first()).toBeHidden();
    for (const summary of await page.locator('.step details.card > summary').all()) await summary.click();
    await expect(page.locator('.step details.card:not([open])')).toHaveCount(0);
    await expect(page.locator('#step-checker figure.code').first()).toContainText('ip netns add');
    await expect(page.locator('#step-draft .zm-cell a').first()).toBeVisible();
    await page.locator('#draft-iot-internal a').first().click();
    await expect(page).toHaveURL(/#draft-L44$/);
  });
});

test.describe('phone (390 px)', () => {
  test.use({ viewport: { width: 390, height: 844 } });
  test('a zone matrix inside a step shows its row headers and at least three columns', async ({ page }) => {
    await page.goto('/#step-run');
    const matrix = page.locator('#step-run [data-mode="run"] .zm-scroll');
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
  });
