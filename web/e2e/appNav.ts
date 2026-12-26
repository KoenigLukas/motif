import { expect, test, type BrowserContext, type Locator, type Page } from '@playwright/test';
import type { Driver, TestUser } from './driver/types';
import { gotoMocked, linkPageHeadings, openMintedLink, setAppOrigin, tokenOf, type LinkRoute } from './helpers';
import { SecretGuard } from './secrets';

const signedIn = new WeakSet<Page>();

/** The origin of the app under test: the mock's dev origin or the stack's public origin. */
export function appOrigin(): string {
  return new URL(String(test.info().project.use.baseURL ?? 'http://localhost:5173')).origin;
}

/** A SecretGuard that checks the origin of the app under test (mock or stack). */
export function newSecretGuard(
  page: Page,
  context: BrowserContext,
  secrets: readonly string[] = [],
): SecretGuard {
  setAppOrigin(appOrigin());
  return new SecretGuard(page, context, secrets);
}

/**
 * Opens an app route signed in as `user`, in the mock and on the stack.
 * Mock: loads the seeded scenario (`mockScenario`, default by the user's role; the mock store lives in the page).
 * Stack: signs in through the driver once per page, then loads the route like a person typing the address.
 */
export async function gotoSignedIn(
  page: Page,
  driver: Driver,
  user: TestUser,
  path: string,
  mockScenario?: string,
): Promise<void> {
  if (driver.kind === 'mock') {
    await gotoMocked(page, `${path}?mockScenario=${mockScenario ?? (user.role === 'admin' ? 'admin' : 'user')}`);
    return;
  }
  if (!signedIn.has(page)) {
    await driver.signIn(page, user);
    signedIn.add(page);
  }
  await page.goto(path);
  await expect(page.locator('main')).toBeVisible();
}

/** Opens an app route with nobody signed in, in the mock and on the stack. */
export async function gotoSignedOut(page: Page, driver: Driver, path: string): Promise<void> {
  if (driver.kind === 'mock') {
    await gotoMocked(page, `${path}${path.includes('?') ? '&' : '?'}mockScenario=signed-out`);
    return;
  }
  await page.goto(path);
  await expect(page.locator('main')).toBeVisible();
}

/**
 * Runs `action` against the navigation; on a phone, where the entry stands behind "More", against
 * the sheet of "More" (D-242).
 */
export async function throughMore(page: Page, action: (scope: Locator) => Promise<void>): Promise<void> {
  const nav = page.getByRole('navigation', { name: 'Main' });
  const more = nav.getByRole('button', { name: /^More/ });
  await expect(nav).toBeVisible();
  if (!(await more.isVisible())) {
    await action(nav);
    return;
  }
  await more.click();
  await action(page.getByRole('dialog', { name: 'More' }));
}

/** Signs out through the navigation's button, then forgets the page's sign-in. */
export async function signOutViaNav(page: Page): Promise<void> {
  await throughMore(page, (scope) => scope.getByRole('button', { name: 'Sign out' }).click());
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();
  signedIn.delete(page);
}

/** Matches a username as the navigation shows it (the mock capitalises display names). */
export function usernamePattern(user: TestUser): RegExp {
  return new RegExp(user.username.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'i');
}

/**
 * The name a screen shows for a user: the mock's seeded display name, or the stack user's username
 * (matched case-insensitively). `template` builds a dialog title or message around the name.
 */
export function shownName(driver: Driver, user: TestUser, mockName: string): string | RegExp {
  return driver.kind === 'mock' ? mockName : usernamePattern(user);
}

export function shownText(
  driver: Driver,
  user: TestUser,
  mockName: string,
  template: (name: string) => string,
): string | RegExp {
  if (driver.kind === 'mock') {
    return template(mockName);
  }
  return new RegExp(`^${template(user.username).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`, 'i');
}

/** The URL a link page has after the app stripped the token from it. */
export function linkPageUrl(driver: Driver, route: LinkRoute): string {
  return driver.kind === 'mock' ? `${appOrigin()}${route}?mockScenario=signed-out` : `${appOrigin()}${route}`;
}

/**
 * Opens a link page the way a person following the link does and returns the link and its token.
 * Mock: mints the link in the page. Stack: the first administrator issues it through the driver
 * (an invitation, or a recovery link for `user`) and the browser opens it.
 */
export async function openLinkPage(
  page: Page,
  driver: Driver,
  route: LinkRoute,
  user?: TestUser,
): Promise<{ link: string; token: string }> {
  if (driver.kind === 'mock') {
    return openMintedLink(page, route);
  }
  const admin = driver.firstAdmin();
  if (route === '/recover/link' && !user) {
    throw new Error('A recovery link needs the user it is for.');
  }
  const link =
    route === '/signup'
      ? await driver.createInvitation(admin)
      : await driver.issueRecoveryLink(admin, user as TestUser);
  await page.goto(link);
  const { form } = (await linkPageHeadings(page))[route];
  await expect(page.getByRole('heading', { level: 1, name: form })).toBeVisible();
  return { link, token: tokenOf(link) };
}
