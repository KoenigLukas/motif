import { expect, type Locator, type Page } from '@playwright/test';
import { assertMockAllowed } from './driver/guard';
import { account as deAccount } from '../src/i18n/catalogs/de/account';
import { account as enAccount } from '../src/i18n/catalogs/en/account';

/**
 * The origin of the app under test. It is the mock's dev origin until a test calls setAppOrigin
 * (SecretGuard reads it as a live binding, so the guard also works against the stack).
 */
export let DEV_ORIGIN = 'http://localhost:5173';

export function setAppOrigin(origin: string): void {
  DEV_ORIGIN = origin;
}

let nameCounter = 0;

/** A run-unique username of at most 32 characters (letters and digits after the prefix). */
export function uniqueName(prefix: string): string {
  nameCounter += 1;
  return `${prefix}${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}${nameCounter}`;
}
/**
 * How long a layout may take to settle after a resize. A right layout passes at once; the time is for a
 * host that is several times too slow (BUG-171).
 */
export const LAYOUT_TIMEOUT_MS = 20_000;

export const PREVIEW_ORIGIN = 'http://localhost:4173';

export const E2E_TEXT = {
  firstAdminHint: 'First start? Run the setup command on the server host.',
  sessionEndedNotice: 'Your session has ended. Sign in again.',
  forbiddenMessage: 'You do not have permission to do that.',
  forbiddenRecovery: 'Ask an administrator.',
  serverNotReadyHeading: 'Server not ready',
  serverNotReadyBody: 'This page opens by itself.',
} as const;

interface MockFaultSpec {
  readonly kind: 'network' | 'error';
  readonly code?: string;
  readonly message?: string;
  readonly details?: Record<string, unknown>;
  readonly headers?: Record<string, string>;
  readonly once?: boolean;
}

interface MockControlApi {
  setReady(ready: boolean): void;
  setFault(path: string, fault: MockFaultSpec | null): void;
  /** Mock-only: issues a valid single-use signup link (`<origin>/signup#token=<token>`). */
  mintSignupLink(): string;
  /** Mock-only: issues a recovery link for a standard user, or null for an unknown or administrator account. */
  mintRecoveryLink(username: string): string | null;
  /** Mock-only: reads the account's current reset code, or null. */
  getResetCode(username: string): string | null;
}

declare global {
  interface Window {
    __MOTIF_MOCK__?: MockControlApi;
  }
}

/**
 * Waits until MSW mock registration has attached window.__MOTIF_MOCK__
 * and the initial "Loading motif." boot splash has settled.
 */
export async function waitForMockBoot(page: Page): Promise<void> {
  await page.waitForFunction(() => window.__MOTIF_MOCK__ !== undefined);
  await expect(page.locator('#unsupported-browser')).toHaveCount(0);
  await expect(page.locator('main')).toBeVisible();
  await expect(page.getByText('Loading motif.')).toHaveCount(0);
}

/** Opens a mocked route and waits for MSW boot and initial screen settlement. */
export async function gotoMocked(page: Page, pathWithQuery: string): Promise<void> {
  assertMockAllowed('gotoMocked');
  await page.goto(pathWithQuery);
  await waitForMockBoot(page);
}

function escapeRegExp(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * Finds a form field by its label. Required fields are named "Label (required)", and the
 * password toggles ("Show password") must not match, so the name is anchored at both ends.
 */
export function fieldByLabel(scope: Page | Locator, label: string): Locator {
  return scope.getByLabel(new RegExp(`^${escapeRegExp(label)}(\\s*\\(required\\))?$`));
}

/** Fills and submits the /signin form via accessible labels. */
export async function submitSignIn(page: Page, username: string, password: string): Promise<void> {
  await fieldByLabel(page, 'Username').fill(username);
  await fieldByLabel(page, 'Password').fill(password);
  await page.getByRole('button', { name: 'Sign in' }).click();
}

/**
 * Asserts zero horizontal page overflow at the active viewport (R1, A22). Polled: a tooltip that is open while the
 * window shrinks stands at its old place until it is positioned anew, within 100 ms. Overflow that stays fails.
 */
export async function expectNoHorizontalOverflow(page: Page, contextLabel: string): Promise<void> {
  await expect
    .poll(
      () =>
        page.evaluate(() => {
          const { scrollWidth, clientWidth } = document.documentElement;
          return Math.max(0, scrollWidth - Math.min(clientWidth, window.innerWidth));
        }),
      { message: `Horizontal overflow in px at ${contextLabel}`, timeout: LAYOUT_TIMEOUT_MS },
    )
    .toBe(0);
}

export type LinkRoute = '/signup' | '/recover/link';

type AccountText = Record<keyof typeof enAccount, string>;

const linkPageHeadingsOf = (text: AccountText) => ({
  '/signup': { form: text['account.signUp.title'], invalid: text['account.invalidLink.invitationTitle'] },
  '/recover/link': { form: text['account.recoverLink.title'], invalid: text['account.invalidLink.recoveryTitle'] },
});

/** The h1 texts of the link pages in English, the language of the specs. */
export const LINK_PAGE_HEADINGS = linkPageHeadingsOf(enAccount);

/** The language the loaded page shows (`<html lang>`, read once a page heading says the app is drawn). */
export async function appLanguage(page: Page): Promise<'en' | 'de'> {
  await expect(page.getByRole('heading', { level: 1 }).first()).toBeVisible();
  return (await page.locator('html').getAttribute('lang')) === 'de' ? 'de' : 'en';
}

/** The h1 texts of the link pages in the language the loaded page shows. */
export async function linkPageHeadings(page: Page): Promise<typeof LINK_PAGE_HEADINGS> {
  return (await appLanguage(page)) === 'de' ? linkPageHeadingsOf(deAccount) : LINK_PAGE_HEADINGS;
}

/** Reads the one-time token out of a minted link (`<origin>/signup#token=<token>`). */
export function tokenOf(link: string): string {
  const token = new URLSearchParams(new URL(link).hash.slice(1)).get('token');
  if (!token) {
    throw new Error('The minted link has no token.');
  }
  return token;
}

/**
 * Opens a link page the way a person following the link does, as far as the mock allows.
 * The mock store lives in the page and starts empty on every load, so a link minted in one
 * load cannot be opened by a fresh load. The page loads without a token, the link is minted,
 * and the fragment is applied to the address of the same document; the app reads and strips
 * it as it does for a real arrival. Returns the minted link and its token.
 */
export async function openMintedLink(
  page: Page,
  route: LinkRoute,
  options: { scenario?: string; username?: string } = {},
): Promise<{ link: string; token: string }> {
  const scenario = options.scenario ?? 'signed-out';
  await gotoMocked(page, `${route}?mockScenario=${scenario}`);
  const headings = (await linkPageHeadings(page))[route];
  await expect(page.getByRole('heading', { level: 1, name: headings.invalid })).toBeVisible();
  const link = await page.evaluate(
    ({ kind, username }) => {
      const mock = window.__MOTIF_MOCK__;
      return kind === '/signup' ? mock?.mintSignupLink() : mock?.mintRecoveryLink(username);
    },
    { kind: route, username: options.username ?? 'Anna' },
  );
  if (!link) {
    throw new Error(`The mock minted no link for ${route}.`);
  }
  const token = tokenOf(link);
  await page.evaluate((hash) => {
    location.hash = hash;
  }, `#token=${token}`);
  await expect(page.getByRole('heading', { level: 1, name: headings.form })).toBeVisible();
  return { link, token };
}

/**
 * The shape of a reset code, such as K7MP-4W9X-2QRN-8VBT. The contract fixes only length and
 * entropy ("for example grouped base32"); the server's codes can contain 0 and 1.
 */
export const RESET_CODE_PATTERN = /^[A-Z0-9]{4}(-[A-Z0-9]{4}){3}$/;

/** Reads the reset code or one-time link shown by a OneTimeSecret component. */
export async function readOneTimeSecret(page: Page): Promise<string> {
  const value = page.getByTestId('one-time-secret-value');
  await expect(value).toBeVisible();
  return (await value.innerText()).trim();
}
