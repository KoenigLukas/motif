import type { Page } from '@playwright/test';
import { ACCOUNT_SCREENS } from './accountScreens';
import { gotoSignedIn } from './appNav';
import { expectScreenPasses } from './axe';
import { expect, test } from './driver/fixtures';
import type { Driver } from './driver/types';
import { gotoMocked } from './helpers';

interface Screen {
  readonly name: string;
  open(page: Page, driver: Driver): Promise<void>;
  marker(page: Page): Promise<void>;
}

function heading(name: string): (page: Page) => Promise<void> {
  return (page) => expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
}

// The shell screens, then every account page and key state (accountScreens.ts, which has sign-in).
const SCREENS: readonly Screen[] = [
  {
    name: 'administration (shell)',
    open: async (page, driver) =>
      gotoSignedIn(page, driver, await driver.createUser({ role: 'admin' }), '/admin'),
    marker: heading('Administration'),
  },
  {
    name: 'server not ready',
    open: (page) => gotoMocked(page, '/?mockScenario=not-ready'),
    marker: heading('Server not ready'),
  },
  ...ACCOUNT_SCREENS,
];

// One page load per screen; every scheme and size is checked on that same page (ADR 0038).
// Verifies: NFR-APP-002
// Verifies: FR-APP-012
test('shell and account screens pass axe, overflow and targets', async ({ page, driver }) => {
  test.setTimeout(600_000);
  for (const screen of SCREENS) {
    await page.setViewportSize({ width: 1280, height: 800 });
    await screen.open(page, driver);
    await screen.marker(page);
    await expectScreenPasses(page, screen.name, () => screen.marker(page));
  }
});
