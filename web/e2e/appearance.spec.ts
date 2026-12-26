
import { gotoSignedIn } from './appNav';
import { expect, test } from './driver/fixtures';

// Verifies: NFR-APP-001 (D-165)
test('Language setting switches Profile to German, survives a reload and switches back', async ({ page, driver }) => {
  const user = await driver.createUser();
  await gotoSignedIn(page, driver, user, '/profile', 'profile-rights');
  const html = page.locator('html');
  await expect(html).toHaveAttribute('lang', 'en');

  await page.getByText('Deutsch', { exact: true }).click();
  await expect(html).toHaveAttribute('lang', 'de');
  await expect(page.getByRole('heading', { level: 1, name: 'Profil' })).toBeVisible();
  await expect(page.getByRole('heading', { level: 2, name: 'Passwort' })).toBeVisible();

  await page.reload();
  await expect(html).toHaveAttribute('lang', 'de');
  await expect(page.getByRole('heading', { level: 1, name: 'Profil' })).toBeVisible();
  await expect(page.getByRole('radio', { name: 'Deutsch' })).toBeChecked();

  await page.getByText('English', { exact: true }).click();
  await expect(html).toHaveAttribute('lang', 'en');
  await expect(page.getByRole('heading', { level: 1, name: 'Profile' })).toBeVisible();
});

// Verifies: NFR-APP-002
test('Theme setting keeps System, Light or Dark over a reload, also against the system theme', async ({ page, driver }) => {
  const user = await driver.createUser();
  await page.emulateMedia({ colorScheme: 'dark' });
  await gotoSignedIn(page, driver, user, '/profile', 'profile-rights');
  const html = page.locator('html');
  await expect(page.getByRole('radio', { name: 'System' })).toBeChecked();
  await expect(html).not.toHaveAttribute('data-theme', /.*/);

  // Light is kept although the system is dark, and so is Dark although it equals the system's.
  await page.getByText('Light', { exact: true }).click();
  await expect(html).toHaveAttribute('data-theme', 'light');
  await page.reload();
  await expect(html).toHaveAttribute('data-theme', 'light');
  await expect(page.getByRole('radio', { name: 'Light' })).toBeChecked();

  await page.getByText('Dark', { exact: true }).click();
  await page.reload();
  await expect(html).toHaveAttribute('data-theme', 'dark');
  await expect(page.getByRole('radio', { name: 'Dark' })).toBeChecked();

  await page.getByText('System', { exact: true }).click();
  await expect(html).not.toHaveAttribute('data-theme', /.*/);
  await page.reload();
  await expect(html).not.toHaveAttribute('data-theme', /.*/);
  await expect(page.getByRole('radio', { name: 'System' })).toBeChecked();
});
