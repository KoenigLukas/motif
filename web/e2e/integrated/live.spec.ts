
import { gotoSignedIn } from '../appNav';
import { expect, test } from '../driver/fixtures';
import {
  collectEvents,
  openOtherContext,
  readStreamStart,
  seenEvents,
  StackStreamWatch,
} from '../live';

test.describe('Live updates against the real server (I2)', () => {
  // Verifies: CON-APP-002 (a server restart gives a replay on the same run and `resync` after the restart)
  // Verifies: FR-PLAY-010 (the page reloads its views after the restart)
  test('@integrated @stack-control gives replay, then resync after a server restart, with Last-Event-ID', async ({
    browser,
    driver,
    page,
  }, testInfo) => {
    test.skip(driver.kind === 'mock', 'Needs the real stack: the mock has no server to restart.');
    test.setTimeout(240_000);
    const view = new StackStreamWatch(page);
    const admin = await driver.createUser({ role: 'admin' });
    const otherAdmin = await driver.createUser({ role: 'admin' });
    await gotoSignedIn(page, driver, admin, '/speakers');
    await view.waitForOpen(1);
    await collectEvents(page);

    // Two real events with ids: another administrator, in a second context, issues two invitations.
    // The contract only says an event id is a monotonically increasing string, so the cursor for
    // the replay is the id of the first event seen, not a computed predecessor.
    const other = await openOtherContext(browser, testInfo);
    let earlierId: string | null | undefined;
    try {
      const otherPage = await other.newPage();
      await gotoSignedIn(otherPage, driver, otherAdmin, '/admin/invitations');
      const invite = async (): Promise<void> => {
        const response = await otherPage.request.post('/api/v1/invitations', {
          headers: { Origin: new URL(otherPage.url()).origin },
        });
        expect(response.status()).toBe(201);
      };
      await invite();
      await expect.poll(async () => (await seenEvents(page)).length, { timeout: 5_000 }).toBeGreaterThan(0);
      earlierId = (await seenEvents(page)).at(-1)?.id;
      const seenBefore = (await seenEvents(page)).length;
      await invite();
      await expect.poll(async () => (await seenEvents(page)).length, { timeout: 5_000 }).toBeGreaterThan(seenBefore);
    } finally {
      await other.close();
    }
    const events = await seenEvents(page);
    const id = events.at(-1)?.id;
    expect(typeof earlierId === 'string' && earlierId.length > 0, 'the first event has an id').toBe(true);
    expect(typeof id === 'string' && id.length > 0, 'the second event has an id').toBe(true);
    expect(id).not.toBe(earlierId);

    // Same server run: asking for everything after the earlier event replays the later one.
    const replay = await readStreamStart(page, String(earlierId));
    expect(replay).toContain('status 200');
    expect(replay).toMatch(new RegExp(`id: ?${String(id).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(\\s|$)`));
    expect(replay).not.toMatch(/event: ?resync/);

    const operationsBefore = (await view.operations()).length;
    // Signing in and loading the page opened more than one stream; count from here.
    const opensBefore = (await view.opens()).length;
    await driver.stack.restartServer();
    await driver.waitUntilReady();

    // The page reconnects by itself with the last id it holds and reloads what is on screen.
    await expect
      .poll(async () => (await view.opens()).length, { timeout: 90_000 })
      .toBeGreaterThan(opensBefore);
    const reopened = (await view.opens()).at(-1);
    expect(typeof reopened?.lastEventId === 'string' && reopened.lastEventId.length > 0, 'Last-Event-ID is sent').toBe(true);
    await view.waitForOpen(1);
    await expect
      .poll(async () => (await view.operations()).slice(operationsBefore).includes('getMe'))
      .toBe(true);

    // The new server run has no memory of the old ids, so the same request is answered with `resync`.
    const afterRestart = await readStreamStart(page, String(id));
    expect(afterRestart).toContain('status 200');
    expect(afterRestart).toMatch(/event: ?resync/);
  });
});
