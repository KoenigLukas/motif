import type { Page } from '@playwright/test';
import { gotoSignedOut, newSecretGuard, openLinkPage } from './appNav';
import { expect, test } from './driver/fixtures';
import { withoutPlayerChoice } from './secrets';
import {
  LINK_PAGE_HEADINGS,
  PREVIEW_ORIGIN,
  gotoMocked,
  submitSignIn,
  waitForMockBoot,
} from './helpers';

async function expectNoStoredCredentials(page: Page, password: string): Promise<void> {
  const state = await page.evaluate(() => ({
    cookies: document.cookie,
    local: { ...localStorage },
    session: { ...sessionStorage },
    history: history.state,
    url: location.href,
  }));
  expect(state.cookies).toBe('');
  expect(state.local).toEqual({});
  expect(withoutPlayerChoice(state.session)).toEqual({});
  expect(JSON.stringify(state)).not.toContain(password);
  expect(JSON.stringify(state.history)).not.toMatch(/password|authorization|accessToken|refreshToken/i);
}

// NFR-SYS-001, FR-APP-004, S2: exercise real navigation through the development mock.
test('keeps sign-in, navigation and sign-out local and leaves no credentials in browser state', { tag: '@integrated' }, async ({
  context, page, driver, baseURL,
}) => {
  const appOrigin = new URL(baseURL ?? '').origin;
  const externalRequests: string[] = [];
  const consoleMessages: string[] = [];
  page.on('console', (message) => consoleMessages.push(message.text()));
  context.on('request', (request) => {
    const url = new URL(request.url());
    if (['http:', 'https:', 'ws:', 'wss:'].includes(url.protocol) && url.origin !== appOrigin) {
      externalRequests.push(url.href);
    }
  });
  page.on('websocket', (socket) => {
    const url = new URL(socket.url());
    if (url.origin !== appOrigin.replace(/^http/, 'ws')) {
      externalRequests.push(url.href);
    }
  });

  const user = await driver.createUser();
  // The mock accepts any password; a distinctive one keeps the "not in state or console" checks meaningful.
  const password = driver.kind === 'mock' ? 'c0-browser-test-password' : user.password;
  await gotoSignedOut(page, driver, '/rooms');
  await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible();
  await expectNoStoredCredentials(page, password);

  await submitSignIn(page, user.username, password);
  await expect(page.getByRole('heading', { name: 'Home', level: 1 })).toBeVisible();
  await expectNoStoredCredentials(page, password);

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Profile' }).click();
  await expect(page.getByRole('heading', { name: 'Profile', level: 1 })).toBeVisible();
  await expectNoStoredCredentials(page, password);

  await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'Sign out' }).click();
  await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible();
  await expectNoStoredCredentials(page, password);
  expect(externalRequests).toEqual([]);
  expect(consoleMessages.join('\n')).not.toContain(password);
});

// CON-APP-003: a development scenario cannot intercept the release's real API request.
test('loads the release bundle without exposing the mock or registering a worker', { tag: ['@integrated', '@bundle'] }, async ({ page, driver }) => {
  const mockRequests: string[] = [];
  page.on('request', (request) => {
    if (/mockServiceWorker|\/mock\//i.test(request.url())) mockRequests.push(request.url());
  });
  // Mock project: the release preview with a faked 503. Stack: the real server answers (no route, no mock query).
  if (driver.kind === 'mock') {
    await page.route(`${PREVIEW_ORIGIN}/api/v1/health/ready`, (route) => route.fulfill({
      status: 503,
      json: { ready: false, database: 'unreachable' },
    }));
  }
  const readiness = page.waitForResponse((response) => response.url().endsWith('/api/v1/health/ready'));
  await page.goto(driver.kind === 'mock' ? `${PREVIEW_ORIGIN}/?mockScenario=admin` : '/');
  if (driver.kind === 'mock') {
    expect((await readiness).status()).toBe(503);
    await expect(page.getByRole('heading', { name: 'Server not ready', level: 1 })).toBeVisible();
  } else {
    expect((await readiness).status()).toBe(200);
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible();
  }
  expect(await page.evaluate(() => '__MOTIF_MOCK__' in window)).toBe(false);
  expect(await page.evaluate(async () => (await navigator.serviceWorker.getRegistrations()).length))
    .toBe(0);
  expect(mockRequests).toEqual([]);
});

// Verifies: FR-APP-010
// Verifies: FR-APP-012
// Verifies: NFR-SYS-001
// S2: the account-link routes stay on their route; the fragment is read, then removed from the
// address, so it never reaches the address bar, history entries, ?next= or storage.
test('leaves account-link tokens out of the address and browser state', { tag: '@integrated' }, async ({
  context,
  page,
  driver,
}) => {
  const guard = newSecretGuard(page, context);
  const token = 'c0-test-fragment';
  guard.add(token);
  for (const route of ['/signup', '/recover/link'] as const) {
    if (driver.kind === 'mock') {
      await gotoMocked(page, `${route}?mockScenario=signed-out#token=${token}`);
    } else {
      await page.goto(`${route}#token=${token}`);
      await expect(page.locator('main')).toBeVisible();
    }
    // The short token cannot be a link: the page names the problem and offers no form.
    await expect(
      page.getByRole('heading', { level: 1, name: LINK_PAGE_HEADINGS[route].invalid }),
    ).toBeVisible();
    const url = new URL(page.url());
    expect(url.pathname).toBe(route);
    expect(url.hash).toBe('');
    expect(page.url()).not.toContain(token);
    expect(url.searchParams.has('next')).toBe(false);
    await expectNoStoredCredentials(page, token);
    await guard.check(`short token on ${route}`);
  }

  // A valid minted token renders the form, is gone from the address and history, and a
  // reload (which loses the in-memory token) shows the invalid-link page. On the stack the link
  // is created through the driver and opened like a person following it.
  const recoveringUser = await driver.createUser();
  for (const route of ['/signup', '/recover/link'] as const) {
    const { token: minted } = await openLinkPage(page, driver, route, recoveringUser);
    guard.add(minted);
    const stripped = new URL(page.url());
    expect(stripped.pathname).toBe(route);
    expect(stripped.hash).toBe('');
    await expect(page.getByRole('heading', { level: 1, name: LINK_PAGE_HEADINGS[route].invalid }))
      .toHaveCount(0);
    await expectNoStoredCredentials(page, minted);
    await guard.check(`minted token on ${route}`);

    await page.reload();
    if (driver.kind === 'mock') {
      await waitForMockBoot(page);
    }
    await expect(
      page.getByRole('heading', { level: 1, name: LINK_PAGE_HEADINGS[route].invalid }),
    ).toBeVisible();
    expect(page.url()).not.toContain(minted);
    await guard.check(`reload on ${route}`);
  }
  guard.finish();
});

// Verifies: NFR-SEC-008
// The setup page is rendered by the server, not the app, so only the real stack has it.
test('serves the setup page and the certificate of motif', { tag: '@integrated' }, async ({ request, driver }) => {
  test.skip(driver.kind !== 'stack', 'the server serves /trust, the mock does not');
  const page = await request.get('/trust');
  expect(page.status()).toBe(200);
  expect(await page.text()).toContain('/trust/motif.crt');
  const certificate = await request.get('/trust/motif.crt');
  expect(certificate.status()).toBe(200);
  expect(certificate.headers()['content-type']).toBe('application/x-x509-ca-cert');
});
