
import { expect, test } from '../driver/fixtures';
import { E2E_TEXT } from '../helpers';

const READY_PATH = '/api/v1/health/ready';

test.describe('C0 shell against the real server', () => {
  // Verifies: FR-OPS-008
  // Verifies: FR-APP-003
  test('@integrated @stack-control gates the app behind Server not ready while the database is down and recovers after it starts', async ({
    page,
    driver,
  }) => {
    test.skip(driver.kind === 'mock', 'Needs the real stack: the mock has no database to stop.');
    test.setTimeout(180_000);

    await driver.waitUntilReady();
    await driver.openSignedOut(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();

    try {
      await driver.stack.stopDatabase();
      await expect
        .poll(async () => (await page.request.get(READY_PATH)).status(), { timeout: 30_000 })
        .toBe(503);
      const body = (await (await page.request.get(READY_PATH)).json()) as { ready: boolean };
      expect(body.ready).toBe(false);

      await page.goto('/');
      await expect(
        page.getByRole('heading', { level: 1, name: E2E_TEXT.serverNotReadyHeading }),
      ).toBeVisible();
      await expect(page.locator('main')).toContainText(E2E_TEXT.serverNotReadyBody);
      await expect(page.getByRole('navigation')).toHaveCount(0);
    } finally {
      await driver.stack.startDatabase();
    }

    // The page polls on its own; no Retry click.
    await driver.waitUntilReady();
    await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible({ timeout: 60_000 });
  });
});
