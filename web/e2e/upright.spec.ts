import { expect, test, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import { gotoMocked } from './helpers';
import { chooseFolderTool } from './libraryHelpers';

// A phone held sideways is asked to turn (D-283). Playwright turns the screen with the window of a phone.

const UPRIGHT = { width: 390, height: 844 };
const SIDEWAYS = { width: 844, height: 390 };
const UPLOADS = '0193a5f2-7c1e-7000-8000-000000000607';

const note = (page: Page) => page.getByRole('dialog', { name: 'Turn your phone upright' });

test.describe('A phone held sideways', () => {
  test.use({ viewport: UPRIGHT, hasTouch: true, isMobile: true });

  // Verifies: FR-APP-001
  test('is asked to turn, and finds the open sheet and its words again when it is upright', async ({ page }) => {
    await gotoMocked(page, `/libraries/${UPLOADS}?mockScenario=libraries-rights`);
    // A menu lies above everything else of the page: the note still covers it.
    await page.getByRole('button', { name: 'Manage this folder', exact: true }).tap();
    await expect(page.getByRole('menu')).toBeVisible();
    await page.setViewportSize(SIDEWAYS);
    await expect(note(page)).toBeVisible();
    expect(await note(page).boundingBox()).toEqual({ x: 0, y: 0, ...SIDEWAYS });
    const corners = [[5, 5], [839, 5], [422, 300], [5, 385], [839, 385]] as const;
    expect(await page.evaluate((points) => points.every(([x, y]) => document.elementFromPoint(x, y)?.closest('dialog')), corners)).toBe(true);
    await page.setViewportSize(UPRIGHT);
    await expect(note(page)).toBeHidden();

    await page.keyboard.press('Escape');
    await chooseFolderTool(page, 'New folder');
    const name = page.getByRole('alertdialog', { name: 'New folder' }).getByLabel(/Name/);
    await name.fill('Live');
    await page.setViewportSize(SIDEWAYS);
    await expect(note(page)).toBeVisible();
    await page.keyboard.type('x');
    await page.setViewportSize(UPRIGHT);
    await expect(note(page)).toBeHidden();
    await expect(name).toHaveValue('Live');
    await expect(name).toBeFocused();
  });

  // Verifies: NFR-APP-002
  test('can go on sideways, for who cannot turn the phone', async ({ page }) => {
    await page.setViewportSize({ width: 568, height: 320 });
    await gotoMocked(page, '/rooms');
    await expect(note(page)).toBeVisible();
    for (const colorScheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme });
      expect((await new AxeBuilder({ page }).include('dialog').analyze()).violations).toEqual([]);
    }
    const anyway = note(page).getByRole('button', { name: 'Use it sideways anyway' });
    await expect(anyway).toBeInViewport({ ratio: 1 });
    await anyway.tap();
    await expect(note(page)).toBeHidden();
    await page.setViewportSize(UPRIGHT);
    await page.setViewportSize(SIDEWAYS);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(note(page)).toBeHidden();
  });

  // Verifies: FR-APP-001
  test('is not asked while it is upright and its keyboard takes most of the window', async ({ page }) => {
    await gotoMocked(page, '/rooms');
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Emulation.setDeviceMetricsOverride', {
      width: 390, height: 330, screenWidth: 390, screenHeight: 844, deviceScaleFactor: 2, mobile: true,
      screenOrientation: { type: 'portraitPrimary', angle: 0 },
    });
    await expect.poll(() => page.evaluate(() => matchMedia('(orientation: landscape)').matches)).toBe(true);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(note(page)).toBeHidden();
  });
});

// Verifies: FR-APP-001
test.describe('Not asked to turn', () => {
  for (const [what, use] of [
    ['a tablet held sideways', { viewport: { width: 1133, height: 744 }, hasTouch: true, isMobile: true }],
    ['a small window of a computer', { viewport: { width: 640, height: 360 } }],
  ] as const) {
    test.describe(what, () => {
      test.use(use);
      // Verifies: FR-APP-001
      test(`${what} shows the page`, async ({ page }) => {
        await gotoMocked(page, '/rooms');
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
        await expect(note(page)).toBeHidden();
      });
    });
  }
});
