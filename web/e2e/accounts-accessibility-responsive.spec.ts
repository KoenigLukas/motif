
import { gotoSignedOut } from './appNav';
import { expect, test } from './driver/fixtures';

// NFR-APP-002, A1 to A5, A15: keyboard-only use of the sign-in form.
// Verifies: FR-APP-010
test('signs in with the keyboard alone', async ({ page, driver }) => {
  const user = await driver.createUser();
  await gotoSignedOut(page, driver, '/signin');
  await expect(page.getByLabel(/^Username/)).toBeVisible(); // The page is a file of its own (ADR 0184).
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: 'Skip to main content' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByLabel(/^Username/)).toBeFocused();
  await page.keyboard.type(user.username);
  await page.keyboard.press('Tab');
  await expect(page.getByLabel(/^Password\s*\(required\)$/)).toBeFocused();
  await page.keyboard.type('wrong');
  await page.keyboard.press('Enter');

  // A failed sign-in keeps the username, clears the password and focuses the password field.
  await expect(page.getByRole('main').getByRole('alert')).toContainText(
    'The username or password is not correct.',
  );
  await expect(page.getByLabel(/^Password\s*\(required\)$/)).toBeFocused();
  await expect(page.getByLabel(/^Username/)).toHaveValue(user.username);
  await expect(page.getByLabel(/^Password\s*\(required\)$/)).toHaveValue('');

  await page.keyboard.type(user.password);
  await page.keyboard.press('Tab'); // Show password
  await page.keyboard.press('Tab'); // Sign in
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
});
