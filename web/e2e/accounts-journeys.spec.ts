import type { Page } from '@playwright/test';
import {
  ACCOUNT_FIXTURES,
  currentPasswordOf,
  openUserDetail,
  submitSignup,
} from './accountScreens';
import {
  appOrigin,
  gotoSignedIn,
  gotoSignedOut,
  linkPageUrl,
  newSecretGuard,
  openLinkPage,
} from './appNav';
import { expect, test } from './driver/fixtures';
import { callMock } from './live';
import {
  E2E_TEXT,
  RESET_CODE_PATTERN,
  fieldByLabel,
  gotoMocked,
  readOneTimeSecret,
  submitSignIn,
  uniqueName,
} from './helpers';

const INTEGRATED = { tag: '@integrated' };

const main = (page: Page) => page.getByRole('main');
const heading = (page: Page, name: string | RegExp) => page.getByRole('heading', { level: 1, name });
/** The switch input is visually hidden; a person presses its label, so the test does too. */
const pressAdministratorSwitch = (page: Page) =>
  page.locator('label').filter({ has: page.getByRole('switch', { name: 'Administrator' }) }).click();
const sessionRows = (page: Page) => page.getByRole('list', { name: 'Signed in on' }).getByRole('listitem');
const BERT = { id: ACCOUNT_FIXTURES.bertId, name: 'Bert' } as const;

async function expectPlainSignIn(page: Page): Promise<void> {
  await expect(heading(page, 'Sign in')).toBeVisible();
  const url = new URL(page.url());
  expect(url.pathname).toBe('/signin');
  expect(url.search).toBe('');
  await expect(main(page)).not.toContainText(E2E_TEXT.sessionEndedNotice);
}

test.describe('C1 sign-in', () => {
  // Verifies: FR-AUTH-003
  // Verifies: FR-APP-004
  // Verifies: FR-APP-010
  // Verifies: FR-APP-005
  // Verifies: NFR-SYS-001
  test('signs in and returns to the page the user was heading to', INTEGRATED, async ({
    context,
    page,
    driver,
  }) => {
    const user = await driver.createUser({ role: 'admin' });
    const guard = newSecretGuard(page, context, [user.password]);
    await gotoSignedOut(page, driver, '/rooms');
    await expect(heading(page, 'Sign in')).toBeVisible();
    expect(new URL(page.url()).searchParams.get('next')).toMatch(/^\/rooms/);
    // The hint for a first start waits for a refused sign-in.
    await expect(main(page)).not.toContainText(E2E_TEXT.firstAdminHint);
    await guard.check('sign-in form');

    await submitSignIn(page, user.username, user.password);
    await expect(heading(page, 'Home')).toBeVisible();
    expect(new URL(page.url()).pathname).toBe('/rooms');
    expect(new URL(page.url()).search).not.toContain('next');
    await guard.check('after sign-in');
    guard.finish();
  });
});

test.describe('C1 signup', () => {
  // Verifies: FR-AUTH-011
  // Verifies: FR-AUTH-012
  // Verifies: FR-APP-010
  // Verifies: FR-APP-012
  // Verifies: FR-APP-005
  // Verifies: NFR-SYS-001
  test('signs up with a minted link and shows the reset code once', async ({
    context,
    page,
    driver,
  }) => {
    const guard = newSecretGuard(page, context);
    const username = uniqueName('newcomer');

    const { token, link } = await openLinkPage(page, driver, '/signup');
    guard.add(token, ACCOUNT_FIXTURES.newPassword);
    // The link points at the app's own origin and path (ia.md Q2, signup-and-recovery.md Q3).
    expect(link.startsWith(`${appOrigin()}/signup#token=`)).toBe(true);

    // The token is gone from the address bar and from every history entry.
    expect(page.url()).toBe(linkPageUrl(driver, '/signup'));
    expect(await page.evaluate(() => history.state as unknown)).not.toMatchObject({ usr: { token } });
    await guard.check('signup form');
    await page.goBack();
    expect(page.url()).not.toContain(token);
    await guard.check('history entry before the link');
    await page.goForward();
    expect(page.url()).not.toContain(token);
    await expect(heading(page, 'Welcome to motif')).toBeVisible();

    await submitSignup(page, username, ACCOUNT_FIXTURES.newPassword);
    await expect(heading(page, 'Reset code')).toBeVisible();
    await expect(page).toHaveTitle('Reset code - motif');
    const code = await readOneTimeSecret(page);
    expect(code).toMatch(RESET_CODE_PATTERN);
    guard.add(code);
    await guard.check('reset-code screen');

    // The acknowledgment is optional: "Go to sign in" works without it.
    const checkbox = page.getByRole('checkbox', { name: 'I have written this reset code down' });
    await expect(checkbox).not.toBeChecked();
    const goToSignIn = main(page).getByRole('link', { name: 'Go to sign in' });
    await expect(goToSignIn).toBeVisible();
    await goToSignIn.click();
    await expectPlainSignIn(page);
    await expect(page.locator('body')).not.toContainText(code);
    await guard.check('after leaving the reset code');

    // Back does not bring the code back.
    await page.goBack();
    await expect(page.locator('body')).not.toContainText(code);
    await guard.check('after Back');
    await page.goForward();
    await expect(heading(page, 'Sign in')).toBeVisible();

    // The account exists and signs in; signup itself created no session.
    await submitSignIn(page, username, ACCOUNT_FIXTURES.newPassword);
    await expect(heading(page, 'Home')).toBeVisible();
    await guard.check('after the first sign-in');
    guard.finish();
  });
});

test.describe('C1 recovery', () => {
  // Verifies: FR-AUTH-006
  // Verifies: FR-AUTH-012
  // Verifies: NFR-SEC-003
  // Verifies: NFR-SYS-001
  test('recovers with a reset code and shows a new reset code', async ({
    context,
    page,
  }) => {
    const guard = newSecretGuard(page, context);
    await gotoMocked(page, '/recover?mockScenario=signed-out');
    const resetCode = (await callMock<string | null>(page, 'getResetCode', 'Anna')) ?? '';
    expect(resetCode).toBe(ACCOUNT_FIXTURES.annaResetCode);
    const username = 'anna';
    guard.add(resetCode, ACCOUNT_FIXTURES.newPassword);

    const fill = async (name: string, code: string) => {
      await fieldByLabel(page, 'Username').fill(name);
      await fieldByLabel(page, 'Reset code').fill(code);
      await fieldByLabel(page, 'New password').fill(ACCOUNT_FIXTURES.newPassword);
      await fieldByLabel(page, 'Confirm new password').fill(ACCOUNT_FIXTURES.newPassword);
      await page.getByRole('button', { name: 'Reset password' }).click();
    };

    // A wrong code and an unknown user get the same answer.
    const refusals: string[] = [];
    for (const [name, code] of [
      [username, 'AAAA-BBBB-CCCC-DDDD'],
      [uniqueName('nobody'), resetCode],
    ] as const) {
      await fill(name, code);
      const alert = main(page).getByRole('alert');
      await expect(alert).toContainText('The username or reset code is not correct.');
      refusals.push(await alert.innerText());
      // The reset code and passwords are cleared after every submit.
      await expect(fieldByLabel(page, 'Reset code')).toHaveValue('');
      await expect(fieldByLabel(page, 'New password')).toHaveValue('');
    }
    expect(refusals[0]).toBe(refusals[1]);
    await guard.check('after refusals');

    await fill(username, resetCode);
    await expect(heading(page, 'Reset code')).toBeVisible();
    const newCode = await readOneTimeSecret(page);
    expect(newCode).toMatch(RESET_CODE_PATTERN);
    expect(newCode).not.toBe(resetCode);
    guard.add(newCode);
    await guard.check('new reset code shown');

    await main(page).getByRole('link', { name: 'Go to sign in' }).click();
    await expectPlainSignIn(page);
    await expect(page.locator('body')).not.toContainText(newCode);
    await submitSignIn(page, username, ACCOUNT_FIXTURES.newPassword);
    await expect(heading(page, 'Home')).toBeVisible();
    await guard.check('after signing in with the new password');
    guard.finish();
  });
});

test.describe('C1 profile', () => {
  // Verifies: FR-AUTH-007
  // Verifies: FR-AUTH-016
  // Verifies: FR-APP-011
  // Verifies: NFR-SYS-001
  test('changes the password and signs out the other devices', async ({
    context,
    page,
    driver,
  }) => {
    const user = await driver.createUser();
    const password = currentPasswordOf(driver, user);
    const guard = newSecretGuard(page, context, [password, ACCOUNT_FIXTURES.newPassword]);
    await gotoSignedIn(page, driver, user, '/profile', 'two-sessions');
    await expect(sessionRows(page)).toHaveCount(2);

    const dialog = page.getByRole('dialog', { name: 'Change password' });
    const change = async (current: string) => {
      await fieldByLabel(page, 'Current password').fill(current);
      await fieldByLabel(page, 'New password').fill(ACCOUNT_FIXTURES.newPassword);
      await fieldByLabel(page, 'Confirm new password').fill(ACCOUNT_FIXTURES.newPassword);
      await dialog.getByRole('button', { name: 'Change password' }).click();
    };

    await page.getByRole('button', { name: 'Change password' }).click();
    await expect(dialog).toBeVisible();
    await change('not-my-password-1');
    await expect(dialog).toContainText('The current password is not correct.');
    await expect(fieldByLabel(page, 'Current password')).toHaveValue('');
    await guard.check('after a wrong current password');

    await change(password);
    await expect(page.getByText('Password changed. Other devices have been signed out.')).toBeVisible();
    await expect(dialog).toBeHidden();
    await guard.check('after the change');

    await expect(sessionRows(page)).toHaveCount(1);
    guard.finish();
  });

  // Verifies: FR-AUDIO-024
  test('lists the remembered phones and removes one', async ({ page, driver }) => {
    const user = await driver.createUser();
    await gotoSignedIn(page, driver, user, '/profile', 'profile-rights');
    const phones = page.getByRole('list', { name: 'Phones' }).getByRole('listitem');
    await expect(phones).toHaveCount(2);

    await page.getByRole('button', { name: "Remove Anna's iPhone from Kitchen" }).click();
    const dialog = page.getByRole('alertdialog');
    await expect(dialog).toContainText('Forget This Device');
    await dialog.getByRole('button', { name: 'Remove' }).click();

    await expect(page.getByText('Phone removed.')).toBeVisible();
    await expect(phones).toHaveCount(1);
  });

  // Verifies: FR-AUTH-017, FR-APP-005
  test('removes a connected program', async ({ page, driver }) => {
    const user = await driver.createUser();
    await gotoSignedIn(page, driver, user, '/profile', 'profile-rights');
    const programs = page.getByRole('list', { name: 'Connected programs' });
    await expect(programs.getByRole('listitem')).toContainText('Home Assistant');

    await page.getByRole('button', { name: 'Remove Home Assistant' }).click();
    const dialog = page.getByRole('alertdialog');
    await expect(dialog).toContainText('Music that plays goes on.');
    await dialog.getByRole('button', { name: 'Remove' }).click();

    await expect(page.getByText('Program removed.')).toBeVisible();
    await expect(programs).toHaveCount(0);
  });
});

test.describe('C1 administration', () => {
  // Verifies: FR-PERM-011
  // Verifies: FR-PERM-012
  // Verifies: NFR-APP-002 (Keyboard only: the focus after the first invitation)
  test('promotes and demotes another user', async ({ page, driver }) => {
    const admin = await driver.createUser({ role: 'admin' });
    const target = await driver.createUser();

    await openUserDetail(page, driver, admin, target, { ...BERT, scenario: 'two-admins' });
    const status = page.getByRole('switch', { name: 'Administrator' });
    await expect(status).toBeChecked();
    // An administrator gets no recovery link (administrator_recovery).
    await expect(page.getByRole('button', { name: 'Create a link' })).toHaveCount(0);

    await pressAdministratorSwitch(page);
    await expect(status).not.toBeChecked();
    await expect(page.getByRole('button', { name: 'Create a link' })).toBeVisible();

    await pressAdministratorSwitch(page);
    await expect(status).toBeChecked();
    await expect(page.getByRole('button', { name: 'Create a link' })).toHaveCount(0);

    // The first invitation comes from the empty state, whose button is gone when its link is shown: Done leaves
    // the focus on the page's own Invite (A4), never on the body.
    await main(page).getByRole('link', { name: 'Back to Users' }).click();
    await page.getByRole('navigation', { name: 'Administration areas' }).getByRole('link', { name: 'Invitations' }).click();
    const invite = main(page).getByRole('button', { name: 'Invite', exact: true });
    await expect(invite).toHaveCount(2);
    await invite.last().click();
    await page.getByRole('button', { name: 'Create link' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(invite).toHaveCount(1);
    await expect(invite).toBeFocused();
  });
});
