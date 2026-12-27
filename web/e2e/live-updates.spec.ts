import type { Page } from '@playwright/test';
import { gotoSignedOut } from './appNav';
import { expect, test } from './driver/fixtures';
import { E2E_TEXT, gotoMocked, submitSignIn } from './helpers';
import {
  callMock,
  countOperation,
  failureMessages,
  observation,
  openLive,
  streamView,
  waitForOpenStreams,
} from './live';
import { SecretGuard } from './secrets';

/** Integrated tests run in the `integrated` project against the stack too (docs/integration.md). */
const INTEGRATED = { tag: '@integrated' };

const SPEAKER_EVENT = { type: 'resource_changed', resourceType: 'speaker' } as const;

const h1 = (page: Page) => page.getByRole('heading', { level: 1 });

test.describe('Live updates in the shell (C2.8)', () => {
  // Verifies: CON-APP-002 (Online change pushed: LU-1, the stream opens after sign-in, never on /signin)
  // Verifies: FR-PLAY-010 (State follows another user's action: LU-1, LU-2: one stream per tab; the first reads are repeated once on open)
  test('opens one stream after sign-in and none on the sign-in screen (LU-1)', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const view = streamView(page, driver);
    const user = await driver.createUser({ role: 'admin' });
    await gotoSignedOut(page, driver, '/signin');
    await expect(h1(page)).toHaveText('Sign in');
    await expect(failureMessages(page)).toHaveCount(0);
    expect(await view.opens()).toHaveLength(0);

    await submitSignIn(page, user.username, user.password);
    await expect(h1(page)).toHaveText('Home');
    await view.waitForOpen(1);
    const opens = await view.opens();
    expect(opens).toHaveLength(1);
    expect(opens[0]?.lastEventId).toBeNull();
    const log = await view.operations();
    expect(log.indexOf('login')).toBeLessThan(log.indexOf('streamEvents'));
    await expect(failureMessages(page)).toHaveCount(0);

    // A page that loads a live session opens one stream after getMe, not two.
    await view.reset();
    if (driver.kind === 'mock') {
      await gotoMocked(page, '/speakers?mockScenario=live');
    } else {
      await page.goto('/speakers');
    }
    await view.waitForOpen(1);
    const reloaded = await view.operations();
    expect(reloaded.indexOf('getMe')).toBeLessThan(reloaded.indexOf('streamEvents'));
    expect(reloaded.filter((name) => name === 'streamEvents')).toHaveLength(1);
  });

  // Verifies: CON-APP-002 (Online change pushed: LU-4, a drop shows nothing and reconnects with Last-Event-ID)
  // Verifies: FR-PLAY-010 (State follows another user's action: LU-7: a short silent reconnect needs no reload)
  test('reconnects after a drop with Last-Event-ID and shows nothing (LU-4, LU-7)', async ({
    page,
  }) => {
    await openLive(page, '/speakers', 'stream-drop');
    await callMock(page, 'emitEvent', SPEAKER_EVENT);
    await page.waitForTimeout(1_200);
    await callMock(page, 'clearRequestLog');
    await callMock(page, 'dropStreams');
    await expect
      .poll(async () => (await observation(page)).opens.length, { timeout: 4_500 })
      .toBe(2);
    await waitForOpenStreams(page, 1);
    const reopened = (await observation(page)).opens[1];
    expect(reopened?.lastEventId, 'Last-Event-ID is sent').toEqual(expect.stringMatching(/.+/));
    await expect(failureMessages(page)).toHaveCount(0);
    // A short silent reconnect needs no reload (LU-7): the server replays or sends resync.
    expect(await countOperation(page, 'getMe')).toBe(0);
  });

  // Verifies: CON-APP-002 (Stream ends with the session: LU-13, signed_out ends the tab, no reconnect)
  // Verifies: FR-AUTH-016 (End a lost device's session: the device's tab receives signed_out)
  test('signs out this tab when its session is ended elsewhere and never reconnects (LU-13)', async ({
    context,
    driver,
    page,
  }) => {
    const view = streamView(page, driver);

    const guard = new SecretGuard(page, context);
    await openLive(page, '/rooms', 'live');
    const sessionId = (await observation(page)).opens[0]?.sessionId;
    expect(sessionId).toBeTruthy();
    await callMock(page, 'signOutStreams', sessionId);
    await expect(page).toHaveURL(/\/signin/, { timeout: 5_000 });
    await expect(page.getByText(E2E_TEXT.sessionEndedNotice)).toBeVisible();
    const opens = (await view.opens()).length;
    await page.waitForTimeout(2_500);
    expect(await view.opens()).toHaveLength(opens);
    expect(await view.openCount()).toBe(0);
    await guard.check('after signed_out');
    guard.finish();
  });
});
