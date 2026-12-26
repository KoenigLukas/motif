
import { expect, test } from '../driver/fixtures';

test.describe('C1 accounts against the real server', () => {
  // Verifies: FR-AUTH-003
  test('@integrated sets the session cookies HttpOnly, Secure and SameSite and exposes no credential to scripts', async ({
    page,
    context,
    driver,
  }) => {
    test.skip(driver.kind === 'mock', 'Needs the real server: the mock sets no cookies.');
    const user = await driver.createUser();
    await driver.signIn(page, user);

    const cookies = (await context.cookies()).filter((cookie) => cookie.path === '/');
    // Both session cookies (access and refresh) are set.
    expect(cookies.length, 'session cookies').toBeGreaterThanOrEqual(2);
    for (const cookie of cookies) {
      expect(cookie.httpOnly, `${cookie.name} HttpOnly`).toBe(true);
      expect(cookie.secure, `${cookie.name} Secure`).toBe(true);
      expect(cookie.sameSite, `${cookie.name} SameSite`).toBe('Strict');
    }

    // No credential is readable from script.
    expect(await page.evaluate(() => document.cookie)).toBe('');
    expect(await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))).not.toContain(
      user.password,
    );
  });
});
