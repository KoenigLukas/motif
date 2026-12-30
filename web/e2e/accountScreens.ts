import { expect, type Page } from '@playwright/test';
import {
  gotoSignedIn,
  gotoSignedOut,
  openLinkPage,
  shownName,
  shownText,
} from './appNav';
import type { Driver, TestUser } from './driver/types';
import { fieldByLabel, gotoMocked, submitSignIn, uniqueName } from './helpers';

/** Fixed IDs and obviously fake passwords of the C1 mock scenarios (web/src/mock/scenarios.ts). */
export const ACCOUNT_FIXTURES = {
  lenaId: '0193a5f2-7c1e-7000-8000-000000000002',
  bertId: '0193a5f2-7c1e-7000-8000-000000000003',
  annaPassword: 'anna-test-pass-1',
  annaResetCode: 'K7MP-4W9X-2QRN-8VBT',
  newPassword: 'e2e-new-pass-42',
} as const;

/** The password a signed-in user has: the seeded one in the mock scenarios, the driver's on the stack. */
export function currentPasswordOf(driver: Driver, user: TestUser): string {
  return driver.kind === 'mock' ? ACCOUNT_FIXTURES.annaPassword : user.password;
}

/** Fills the /signup form and submits it. */
export async function submitSignup(
  page: Page,
  username: string,
  password: string,
  confirm: string = password,
): Promise<void> {
  await fieldByLabel(page, 'Username').fill(username);
  await fieldByLabel(page, 'Password').fill(password);
  await fieldByLabel(page, 'Confirm password').fill(confirm);
  await page.getByRole('button', { name: 'Create account' }).click();
}

/** Opens an invitation link and completes the form, ending on the one-time reset-code screen. */
async function signUpToResetCode(
  page: Page,
  driver: Driver,
  username = uniqueName('newcomer'),
  password: string = ACCOUNT_FIXTURES.newPassword,
): Promise<{ token: string; link: string; username: string }> {
  const { token, link } = await openLinkPage(page, driver, '/signup');
  await submitSignup(page, username, password);
  await expect(page.getByRole('heading', { level: 1, name: 'Reset code' })).toBeVisible();
  return { token, link, username };
}

interface AccountScreen {
  readonly name: string;
  /** The page's h1; undefined while a modal dialog hides the page. */
  readonly heading?: string;
  /** True when the screen comes from a submit, so a scan right after it also has to be clean. */
  readonly afterSubmit?: boolean;
  /**
   * True for a list that grows with the stack's data (every test adds users and invitations to the
   * shared database), so its axe scans take longer than the default timeout; the stack run gets a
   * fixed budget of six minutes.
   */
  readonly growsWithData?: boolean;
  /** Brings the page to the described state (data through the driver) and waits until it is shown. */
  open(page: Page, driver: Driver): Promise<void>;
  /**
   * Asserts the page is still in the described state. The folded test calls it after every
   * variant, so a screen that drifts out of its state fails loudly.
   */
  marker(page: Page): Promise<void>;
}

async function h1(page: Page, name: string | RegExp): Promise<void> {
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
}

async function openPage(
  page: Page,
  driver: Driver,
  options: { user?: TestUser; path: string; mockScenario?: string; heading: string | RegExp },
): Promise<void> {
  if (options.user) {
    await gotoSignedIn(page, driver, options.user, options.path, options.mockScenario);
  } else {
    await gotoSignedOut(page, driver, options.path);
  }
  await h1(page, options.heading);
}

/** Opens the user detail page of `target`, as `viewer` (mock: the seeded Bert or Lena). */
export async function openUserDetail(
  page: Page,
  driver: Driver,
  viewer: TestUser,
  target: TestUser,
  mock: { id: string; name: string; scenario: string },
): Promise<void> {
  if (driver.kind === 'mock') {
    await gotoSignedIn(page, driver, viewer, `/admin/users/${mock.id}`, mock.scenario);
  } else {
    await gotoSignedIn(page, driver, viewer, '/admin/users');
    await page.getByRole('list', { name: 'Users' }).getByRole('link', { name: new RegExp(`^${shownName(driver, target, mock.name)}( |$)`) }).click();
  }
  await h1(page, shownName(driver, target, mock.name));
}

let screenState: { name: string | RegExp; dialog: string | RegExp } = { name: '', dialog: '' };

/** Every C1 page and key state, for the accessibility, responsive and secret-hygiene suites. */
export const ACCOUNT_SCREENS: readonly AccountScreen[] = [
  {
    name: 'sign-in',
    heading: 'Sign in',
    marker: (page) => h1(page, 'Sign in'),
    open: (page, driver) => openPage(page, driver, { path: '/signin', heading: 'Sign in' }),
  },
  {
    name: 'sign-in, throttled',
    heading: 'Sign in',
    open: async (page, driver) => {
      if (driver.kind === 'mock') {
        // The pause is real time in the mock (30 s); fix the page date before it loads so the
        // folded test, which runs longer than that, always sees the throttled state.
        await page.clock.install({ time: new Date('2030-01-01T10:00:00Z') });
        // Fixed Date keeps the mock's wait from running down; timers keep running so axe works.
        await page.clock.setFixedTime(new Date('2030-01-01T10:00:01Z'));
        await gotoMocked(page, '/signin?mockScenario=throttled');
        await h1(page, 'Sign in');
        await submitSignIn(page, 'anna', ACCOUNT_FIXTURES.annaPassword);
      } else {
        // Five real failures of the user's own account trigger the real throttle.
        const user = await driver.createUser();
        await openPage(page, driver, { path: '/signin', heading: 'Sign in' });
        const alert = page.getByRole('main').getByRole('alert');
        for (let attempt = 0; attempt < 6; attempt += 1) {
          await submitSignIn(page, user.username, 'not-the-password-1');
          await expect(alert).toBeVisible();
          if (/Too many failed attempts/.test(await alert.innerText())) {
            break;
          }
        }
      }
      await expect(page.getByRole('main').getByRole('alert')).toContainText('Too many failed attempts');
    },
    marker: async (page) => {
      await h1(page, 'Sign in');
      await expect(page.getByRole('main').getByRole('alert')).toContainText(
        'Too many failed attempts',
      );
      await expect(page.getByRole('button', { name: 'Sign in' })).toBeDisabled();
    },
  },
  {
    name: 'sign-in, invalid credentials',
    heading: 'Sign in',
    open: async (page, driver) => {
      const user = await driver.createUser();
      await openPage(page, driver, { path: '/signin', heading: 'Sign in' });
      await submitSignIn(page, user.username, 'wrong');
      await expect(page.getByRole('main').getByRole('alert')).toContainText(
        'The username or password is not correct.',
      );
    },
    marker: async (page) => {
      await h1(page, 'Sign in');
      await expect(page.getByRole('main').getByRole('alert')).toContainText(
        'The username or password is not correct.',
      );
    },
  },
  {
    name: 'signup form',
    heading: 'Welcome to motif',
    marker: (page) => h1(page, 'Welcome to motif'),
    open: async (page, driver) => {
      await openLinkPage(page, driver, '/signup');
    },
  },
  {
    name: 'signup, invalid link',
    heading: 'Invitation link unavailable',
    marker: (page) => h1(page, 'Invitation link unavailable'),
    open: (page, driver) =>
      openPage(page, driver, { path: '/signup', heading: 'Invitation link unavailable' }),
  },
  {
    name: 'recover with a reset code',
    heading: 'New password',
    marker: (page) => h1(page, 'New password'),
    open: (page, driver) => openPage(page, driver, { path: '/recover', heading: 'New password' }),
  },
  {
    name: 'recover with a link, form',
    heading: 'New password',
    marker: (page) => h1(page, 'New password'),
    open: async (page, driver) => {
      await openLinkPage(page, driver, '/recover/link', await driver.createUser());
    },
  },
  {
    name: 'recover with a link, invalid link',
    heading: 'Recovery link unavailable',
    marker: (page) => h1(page, 'Recovery link unavailable'),
    open: (page, driver) =>
      openPage(page, driver, { path: '/recover/link', heading: 'Recovery link unavailable' }),
  },
  {
    name: 'reset code',
    heading: 'Reset code',
    marker: (page) => h1(page, 'Reset code'),
    afterSubmit: true,
    open: async (page, driver) => {
      await signUpToResetCode(page, driver);
    },
  },
  {
    name: 'profile, standard user',
    heading: 'Profile',
    marker: (page) => h1(page, 'Profile'),
    open: async (page, driver) => {
      await openPage(page, driver, {
        user: await driver.createUser(),
        path: '/profile',
        mockScenario: 'profile-rights',
        heading: 'Profile',
      });
      // The mock has two remembered phones, so the pass covers their rows.
      if (driver.kind === 'mock') {
        await expect(page.getByRole('list', { name: 'Phones' }).getByRole('listitem')).toHaveCount(2);
      }
    },
  },
  {
    name: 'profile, administrator',
    heading: 'Profile',
    marker: (page) => h1(page, 'Profile'),
    open: async (page, driver) =>
      openPage(page, driver, {
        user: await driver.createUser({ role: 'admin' }),
        path: '/profile',
        heading: 'Profile',
      }),
  },
  {
    name: 'sign-in sessions',
    heading: 'Profile',
    open: async (page, driver) => {
      const user = await driver.createUser();
      if (driver.kind === 'stack') {
        // Four more sessions plus the browser's make five.
        await driver.openSessions(user, 4);
      }
      await openPage(page, driver, {
        user,
        path: '/profile/sessions',
        mockScenario: 'many-sessions',
        heading: 'Profile',
      });
      await expect(page.getByRole('list', { name: 'Signed in on' }).getByRole('listitem')).toHaveCount(5);
      await expect(page.getByRole('heading', { level: 2, name: 'Signed in on' })).toBeFocused();
    },
    marker: async (page) => {
      await h1(page, 'Profile');
      await expect(page.getByRole('list', { name: 'Signed in on' }).getByRole('listitem')).toHaveCount(5);
    },
  },
  {
    name: 'password dialog open',
    open: async (page, driver) => {
      await openPage(page, driver, {
        user: await driver.createUser(),
        path: '/profile',
        mockScenario: 'profile-rights',
        heading: 'Profile',
      });
      await page.getByRole('button', { name: 'Change password' }).click();
      await expect(page.getByRole('dialog', { name: 'Change password' })).toBeVisible();
    },
    marker: async (page) => {
      await expect(page.getByRole('dialog', { name: 'Change password' })).toBeVisible();
    },
  },
  {
    name: 'delete account dialog open',
    open: async (page, driver) => {
      await openPage(page, driver, {
        user: await driver.createUser(),
        path: '/profile',
        mockScenario: 'profile-rights',
        heading: 'Profile',
      });
      // The sections above the button load one by one and push it down; a click in that moment is lost.
      await expect(page.locator('main [aria-busy="true"]')).toHaveCount(0);
      if (driver.kind === 'mock') {
        await expect(page.getByRole('region', { name: 'Connected programs' })).toBeVisible();
      }
      await page.getByRole('button', { name: 'Delete my account' }).click();
      await expect(page.getByRole('alertdialog', { name: 'Delete your account?' })).toBeVisible();
    },
    marker: async (page) => {
      await expect(page.getByRole('alertdialog', { name: 'Delete your account?' })).toBeVisible();
    },
  },
  {
    name: 'users',
    heading: 'Administration',
    growsWithData: true,
    open: async (page, driver) => {
      await openPage(page, driver, {
        user: await driver.createUser({ role: 'admin' }),
        path: '/admin/users',
        heading: 'Administration',
      });
      await expect(page.getByRole('list', { name: 'Users' })).toBeVisible();
    },
    marker: async (page) => {
      await h1(page, 'Administration');
      await expect(page.getByRole('list', { name: 'Users' })).toBeVisible();
    },
  },
  {
    // Mock only data: 25 more users with 40-character names (the stack grows its own list).
    name: 'users, long list',
    heading: 'Administration',
    // On the stack this is the same growing list as "users".
    growsWithData: true,
    open: async (page, driver) => {
      await openPage(page, driver, {
        user: await driver.createUser({ role: 'admin' }),
        path: '/admin/users',
        mockScenario: 'many-users',
        heading: 'Administration',
      });
      await expect(page.getByRole('list', { name: 'Users' })).toBeVisible();
    },
    marker: async (page) => {
      await h1(page, 'Administration');
      await expect(page.getByRole('list', { name: 'Users' })).toBeVisible();
    },
  },
  {
    name: 'user detail, standard user',
    growsWithData: true,
    heading: 'Bert',
    marker: (page) => h1(page, screenState.name),
    open: async (page, driver) => {
      const viewer = await driver.createUser({ role: 'admin' });
      const target = await driver.createUser();
      screenState = { name: shownName(driver, target, 'Bert'), dialog: '' };
      await openUserDetail(page, driver, viewer, target, {
        id: ACCOUNT_FIXTURES.bertId,
        name: 'Bert',
        scenario: 'admin-user-rights',
      });
    },
  },
  {
    name: 'user detail, own account',
    heading: 'Lena',
    marker: (page) => h1(page, screenState.name),
    open: async (page, driver) => {
      const viewer = await driver.createUser({ role: 'admin' });
      screenState = { name: shownName(driver, viewer, 'Lena'), dialog: '' };
      await openUserDetail(page, driver, viewer, viewer, {
        id: ACCOUNT_FIXTURES.lenaId,
        name: 'Lena',
        scenario: 'admin',
      });
    },
  },
  {
    name: 'invitations',
    heading: 'Administration',
    growsWithData: true,
    open: async (page, driver) => {
      const viewer = await driver.createUser({ role: 'admin' });
      if (driver.kind === 'stack') {
        await driver.createInvitation(viewer);
      }
      await openPage(page, driver, {
        user: viewer,
        path: '/admin/invitations',
        mockScenario: 'invitations',
        heading: 'Administration',
      });
      await expect(page.getByRole('list', { name: 'Invitations' })).toBeVisible();
    },
    marker: async (page) => {
      await h1(page, 'Administration');
      await expect(page.getByRole('list', { name: 'Invitations' })).toBeVisible();
    },
  },
  {
    name: 'confirm dialog open',
    growsWithData: true,
    open: async (page, driver) => {
      const viewer = await driver.createUser({ role: 'admin' });
      const target = await driver.createUser();
      screenState = {
        name: shownName(driver, target, 'Bert'),
        dialog: shownText(driver, target, 'Bert', (name) => `Delete account ${name}?`),
      };
      await openUserDetail(page, driver, viewer, target, {
        id: ACCOUNT_FIXTURES.bertId,
        name: 'Bert',
        scenario: 'admin-user-rights',
      });
      await page.getByRole('button', { name: shownText(driver, target, 'Bert', (name) => `Delete ${name}`) }).click();
      await expect(page.getByRole('alertdialog', { name: screenState.dialog })).toBeVisible();
    },
    marker: async (page) => {
      await expect(page.getByRole('alertdialog', { name: screenState.dialog })).toBeVisible();
    },
  },
];
