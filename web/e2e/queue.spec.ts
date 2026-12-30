import type { Locator, Page } from '@playwright/test';
import { expect, test } from './driver/fixtures';
import { callMock } from './live';
import { cleanups, groundOf, playerOnPage, quietGround, runCleanups, sessionBar, settledGround } from './playbackHelpers';
import {
  advanceElsewhere,
  appendCoveredFile,
  expectAnnounced,
  failQueuedFile,
  focusRowControl,
  heldWrites,
  holdWritesUntilReleased,
  openQueue,
  openRoute,
  queueRows,
  queueSection,
  transport,
  transportLabels,
  upNextNames,
} from './queueHelpers';
import { placeCard } from './roomHelpers';

// Browser tests of the file session view and the queue (CD6: web/design/flows/queue.md and
// playback-sessions.md, "Acceptance hooks") on the contract mock (scenarios `queue`, `queue-paused`,
// `queue-last-item`, `queue-origin-only`) and, tests tagged @integrated, on the real
// stack: each test makes its own library, node-sim speaker, user and file session through the driver
// (docs/integration.md). The scenario queue: Highway Song.mp3 (played), Night Drive.ogg (skipped),
// Stadium Lights.m4a (current), then A Night in Tunisia.flac, Blue in Green (live).flac and So What
// (live).flac up next, revision 3. The stack's queue has the same shape over the scratch album:
// 01-first.wav (played), 02-second.wav (removed, skipped), 03-third.wav (current), then 04-fourth.wav,
// Extras/05-bonus.wav and 01-first.wav up next (queueHelpers.ts: queueWorld).
// Differences of the stack, each branched on `driver.kind`: the names above; a skipped file reads "it
// could not be read" where the mock's failing file "looks damaged"; the failing file is a queued file
// removed through the stack control and the source reaching it is Next; another user's edit is the
// worker administrator's editQueue; the paused position is asserted by format (the stack's simulated
// source has no real position); the long queue is the 495 supported
// files of the folder `All tracks` (432 on the mock).
// The timed world (`queue-timed`, FEAT-025): the stack starts its folder `Timed` (01-long.flac 205 s,
// 02-short.flac 4 s, 03-short.flac 4 s), whose files the server ends on its own clock; the mock is its
// `queue` with those lengths set on its current and later files and ends a file on `endCurrentFile`.
// The append dialog (QU-11) is in play-sheet.spec.ts.
// Not run in a browser, by design: IR-AUDIO-003 "Stale next cannot skip a later session" and the
// QU-4 retry rules (the browser cannot race a request; covered by FileSession unit tests); the E1 to E16
// error rows (unit tests with refused answers); QU-14 rights loss (unit tests).

/**
 * Opens the library in the play sheet. With one readable library the sheet opens it straight
 * away (BL-4), and on the stack that depends on the other tests' libraries, so both are accepted.
 */
async function openSheetLibrary(sheet: Locator, name: string): Promise<void> {
  const folders = sheet.getByRole('grid', { name: `Folders in ${name}` });
  const entry = sheet.getByRole('button', { name, exact: true });
  await expect(folders.or(entry)).toBeVisible();
  if (!(await folders.isVisible())) {
    await entry.click();
  }
  await expect(folders).toBeVisible();
}

const INTEGRATED = { tag: '@integrated' };

// A test makes its own node, library and sessions, and several share one stack.
test.describe.configure({ timeout: 120_000 });

test.afterEach(runCleanups);

test.describe('C6.14 file session view (QU-1 to QU-4)', () => {
  // Verifies: FR-APP-016 (File now-playing view), FR-AUDIO-014 (Pending-item editing), D-050
  test('QU-1 QU-2 QU-7 the session view shows the file, the ordered queue and the skipped notice', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const q = await openQueue(page, driver, 'queue', { kitchen: true });
    const main = page.locator('main');
    // FEAT-085: the h1 shows the room, the source line the library, and the stage is lit by what plays.
    await expect(main.getByRole('heading', { level: 1 })).toContainText(q.patio);
    await expect(main.getByText(new RegExp(`^${q.libraryPath[0]}( · .+)?$`)).first()).toBeVisible();
    const stage = main.locator('[data-surface="pane"][data-lit]').first();
    await expect(stage).toBeVisible();
    await expect(playerOnPage(page).getByText(q.current, { exact: true })).toBeVisible();
    await expect(main.getByText('Song 3 of 6')).toBeVisible();
    await expect(main.getByText(`Skipped ${q.skipped}: it could not be read.`)).toBeVisible();
    await expect(queueSection(page).getByText('6 songs, 3 up next')).toBeVisible();
    expect(await upNextNames(page)).toEqual([q.tunisia, q.blue, q.soWhat]);
    // D-207: a row names where its file comes from, the library and its folders.
    await expect(queueSection(page).getByText(q.libraryPath.join(' / '), { exact: true }).first()).toBeVisible();
    // Only Up next rows are editable: the current row has no handle and no menu.
    await expect(queueSection(page).getByRole('button', { name: new RegExp(`${q.current}`) })).toHaveCount(0);
    // One list: the played rows stand in it without controls; a skipped row keeps its own error (D-207).
    const rows = queueRows(page);
    await expect(rows).toHaveCount(6);
    await expect(rows.nth(0).getByRole('button')).toHaveCount(0);
    await expect(rows.nth(1).getByText(/^Skipped: /)).toBeVisible();
    await expect(rows.nth(2)).toHaveAttribute('aria-current', 'true');
    // The room's card on Home carries the light of the stage (ADR 0124).
    const stageGround = await settledGround(stage);
    await openRoute(page, driver, q, '/rooms');
    await expect.poll(() => groundOf(placeCard(page, q.patio))).toBe(stageGround);
    // No source-control expansion on the other session (D-050): the Kitchen Bluetooth view has no queue.
    await openRoute(page, driver, q, q.kitchenPath);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(page.getByRole('heading', { level: 2, name: 'Queue' })).toHaveCount(0);
    // Each playback has its own light.
    await expect(stage).toBeVisible();
    expect(await settledGround(stage)).not.toBe(stageGround);
    // Its player has no key of the other playback; what it offers itself is the phone's (FR-AUDIO-023).
    await expect(page.locator('main').getByRole('button', { name: new RegExp(` on ${q.patio}$`) })).toHaveCount(0);
    // BL-8 (D-207, D-224): after a stop, Play again offers the whole library; it starts without a
    // folder, and the new queue counts its files and names where each comes from.
    await openRoute(page, driver, q, q.path);
    await main.getByRole('button', { name: `Stop playback on ${q.patio}` }).click();
    await main.getByRole('link', { name: 'Play again' }).click();
    const sheet = page.getByRole('dialog', { name: `Play on ${q.patio}` });
    await openSheetLibrary(sheet, q.libraryPath[0]!);
    await sheet.getByRole('button', { name: 'The whole library' }).click();
    const chosen = sheet.getByRole('group', { name: 'Chosen from the library' });
    await expect(chosen).toContainText(q.libraryPath[0]!);
    await expect(chosen).toContainText('The whole library');
    await sheet.getByRole('button', { name: 'Play', exact: true }).click();
    await expect(page).not.toHaveURL(new RegExp(`${q.path}$`));
    await expect(page).toHaveURL(/\/playback\/[0-9a-f-]{36}$/);
    if (driver.kind === 'stack') {
      const started = { id: new URL(page.url()).pathname.split('/').at(-1)!, incarnation: 0 };
      cleanups.push(() => driver.stopPlayback(started));
    }
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Playback on ${q.patio}`);
    await expect(queueSection(page).getByText(/^\d+ songs?, \d+ up next$/)).toBeVisible();
    await expect(queueSection(page).getByText(q.libraryPath[0]!, { exact: false }).first()).toBeVisible();
  });

  // Verifies: FR-AUDIO-017 (Pause/resume), IR-AUDIO-003 (Defined pause response), FR-PLAY-007 (File pause), FR-APP-006
  test('QU-3 QU-4 Pause and Resume show at once, are announced with the answer, focus stays', async ({
    page,
    driver,
  }) => {
    const q = await openQueue(page, driver);
    const t = transportLabels(q);
    // The pause is held until the test releases it, so the in-flight screen cannot run out under load.
    const release = await holdWritesUntilReleased(page);
    const pause = transport(page, t.pause);
    await pause.click();
    const resume = transport(page, t.resume);
    await expect(resume).toBeVisible();
    // The place it paused at comes with the answer.
    await expect(page.locator('main').getByText(/Paused at \d+:\d{2}/)).toHaveCount(0);
    await release();
    await expect(resume).toBeFocused();
    await expect(page.locator('main').getByText(/Paused at \d+:\d{2}\. The speakers stay reserved\./)).toBeVisible();
    await expectAnnounced(page, 'Paused.');
    // The current row and a member read Paused; nothing says silent or stopped.
    await expect(page.getByRole('row', { name: `Now, ${q.current}, song 3 of 6` })).toBeVisible();
    await expect(page.locator('main')).not.toContainText(/silent|nothing is playing/i);
    expect(await q.count('pausePlayback')).toBe(1);
    await resume.click();
    await expect(transport(page, t.pause)).toBeVisible();
    await expect(transport(page, t.pause)).toBeFocused();
    await expectAnnounced(page, 'Playing.');
    expect(await q.count('resumePlayback')).toBe(1);
  });

  // Verifies: FR-AUDIO-017 (Pause/resume), FR-AUDIO-014 (Later item fails)
  test('QU-4 Next plays the next song; a later file that fails is skipped with a notice', async ({
    page,
    driver,
  }) => {
    const q = await openQueue(page, driver);
    await failQueuedFile(page, driver, q, 4);
    await transport(page, transportLabels(q).next).click();
    await expect(playerOnPage(page).getByText(q.tunisia, { exact: true })).toBeVisible();
    await expectAnnounced(page, `Now playing ${q.tunisia}.`);
    await expect(page.locator('main').getByText('Song 4 of 6')).toBeVisible();
    // The source reaches the failing item: it is skipped, the one after plays, the notice names the file.
    await advanceElsewhere(page, driver, q);
    await expect(page.locator('main').getByText(q.damagedNotice(q.blue))).toBeVisible();
    await expect(playerOnPage(page).getByText(q.soWhat, { exact: true })).toBeVisible();
    expect(await q.count('nextQueueItem')).toBe(1);
  });

  // Verifies: FR-APP-016, FR-AUDIO-017, IR-AUDIO-003 (D-231: seek on the progress slider)
  test('FEAT-119 Page Up on the progress slider moves the file a minute on and a fresh read keeps it', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const q = await openQueue(page, driver);
    if (driver.kind === 'mock') {
      // The mock's current file has no length; the stack's 03-third.wav is 600 s long.
      await callMock(page, 'setMediaDuration', q.path.split('/').pop(), 2, 245_000);
    }
    const slider = page.locator('main').getByRole('slider', { name: `Position in ${q.current}` });
    await expect(slider).toBeVisible();
    const elapsed = async () => {
      const match = /^(?:(\d+):)?(\d+):(\d{2}) of /.exec((await slider.getAttribute('aria-valuetext')) ?? '');
      expect(match, 'the value text reads "m:ss of m:ss"').not.toBeNull();
      return Number(match![1] ?? 0) * 3600 + Number(match![2]) * 60 + Number(match![3]);
    };
    const before = await elapsed();
    await slider.focus();
    await page.keyboard.press('PageUp');
    // The page's write log (queueHelpers: installWriteHold) holds the answer of the one seek sent.
    const seeks = () =>
      page.evaluate(() => (window.__writes ?? []).filter((w) => w.url.endsWith('/seek')).map((w) => w.status));
    await expect.poll(seeks, { message: 'one seekPlayback, answered 200' }).toEqual([200]);
    await expect.poll(elapsed).toBeGreaterThanOrEqual(before + 59);
    // A fresh read: the stack reloads; the mock starts over on a reload, so it leaves the page and comes back.
    if (driver.kind === 'mock') {
      await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Home' }).click();
      await expect(slider).toHaveCount(0);
      await page.goBack();
    } else {
      await page.reload();
    }
    await expect(slider).toBeVisible();
    await expect.poll(elapsed).toBeGreaterThanOrEqual(before + 59);
  });
});

test.describe('C6.14 queue edits (QU-8 to QU-10, QU-12)', () => {
  // A tall viewport: the list is in view without scrolling, so the player bar never covers a handle.
  test.use({ viewport: { width: 1280, height: 1500 } });

  // Verifies: FR-AUDIO-014 (Pending-item editing), NFR-APP-002 (Keyboard only)
  test('QU-8 QU-9 the keyboard drag mode: Enter on the handle, arrows, Enter drops', async ({ page, driver }) => {
    const q = await openQueue(page, driver);
    await focusRowControl(page, q.soWhat, 'handle');
    await page.keyboard.press('Enter');
    // The drop targets are the gaps between rows: the first is after the dragged row (a no-op).
    // React Aria moves focus to each gap asynchronously, so a key pressed before that is lost: wait
    // for the focus on each gap (state, not time) before the next key.
    await expect(page.getByLabel(`Insert after ${q.soWhat}`)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await expect(page.getByLabel(`Insert between ${q.blue} and ${q.soWhat}`)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await expect(page.getByLabel(`Insert between ${q.tunisia} and ${q.blue}`)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(() => upNextNames(page)).toEqual([q.tunisia, q.soWhat, q.blue]);
    await expect.poll(() => q.count('editQueue')).toBe(1);
    expect(await q.count('playQueueItem')).toBe(0);
    // A one-step drop reads as a step (the answer's wording names the direction).
    await expectAnnounced(page, `Moved ${q.soWhat} up, to position 2 of 3 up next.`);
  });
});

test.describe('FEAT-153 the queue as a playlist (QU-18)', () => {
  // Verifies: FR-AUDIO-017, FR-APP-016 (Queue as a playlist), FR-AUDIO-021 (the player takes the light of the cover)
  test('FEAT-153 clicking a song plays it and the list continues from there', INTEGRATED, async ({ page, driver }) => {
    const q = await openQueue(page, driver);
    // By position: the stack queues 01-first.wav twice.
    const rows = queueRows(page);
    await rows.nth(3).click();
    await expect(rows.nth(3)).toHaveAttribute('aria-current', 'true');
    await expect(page.locator('main').getByText('Song 4 of 6')).toBeVisible();
    await expectAnnounced(page, `Now playing ${q.tunisia}.`);
    await rows.nth(0).click();
    await expect(rows.nth(0)).toHaveAttribute('aria-current', 'true');
    await expect(page.locator('main').getByText('Song 1 of 6')).toBeVisible();
    expect(await q.count('playQueueItem')).toBe(2);
    // The queue goes on from the chosen song: the skipped file does not open, so the third one is next.
    await transport(page, transportLabels(q).next).click();
    await expect(rows.nth(2)).toHaveAttribute('aria-current', 'true');
    // A song with a cover lights the player, and the page behind it keeps its gray (ADR 0139).
    const stage = page.locator('main').locator('[data-surface="pane"][data-lit]').first();
    const own = await settledGround(stage);
    const quiet = await quietGround(page);
    expect(own, 'a room without a cover has its own colour').not.toBe(quiet);
    await appendCoveredFile(page, driver, q);
    await rows.nth(6).click();
    await expect(rows.nth(6)).toHaveAttribute('aria-current', 'true');
    await expect
      .poll(async () => [own, quiet].includes(await settledGround(stage)), { message: 'the player takes the colour of the cover' })
      .toBe(false);
    expect(await groundOf(page.locator('html')), 'the page stays gray').toBe(quiet);
    await page.locator('main').getByRole('button', { name: `Stop playback on ${q.patio}` }).click();
    await expect(stage, 'nothing is lit after Stop').toHaveCount(0);
  });

  // Verifies: FR-AUDIO-017, FR-APP-016 (a chosen song that cannot be opened)
  test('FEAT-153 a song that cannot be opened leaves the current song playing', INTEGRATED, async ({ page, driver }) => {
    const q = await openQueue(page, driver);
    const rows = queueRows(page);
    await rows.nth(1).click();
    await expect(page.locator('[data-message]').filter({ hasText: "This song can't be played." })).toBeVisible();
    await expect(rows.nth(2)).toHaveAttribute('aria-current', 'true');
    await expect(page.locator('main').getByText('Song 3 of 6')).toBeVisible();
    await expect(transport(page, transportLabels(q).pause)).toBeVisible();
  });
});

// FEAT-114.1: the session view's layout in a low window (mock only: it needs a long queue).
test.describe('FEAT-114.1 session view layout', () => {
  const MUSIC_LIBRARY = '0193a5f2-7c1e-7000-8000-000000000601';
  const sessionIdOf = (path: string) => path.split('/').pop()!;

  /** Opens the Patio session with `extra` more files appended from elsewhere (Up next gets 3 + extra rows). */
  async function openLongQueue(page: Page, driver: Parameters<typeof openQueue>[1], extra: number) {
    const q = await openQueue(page, driver);
    const [folderId] = await callMock<string[]>(page, 'addLibraryEntries', MUSIC_LIBRARY, null, [
      {
        type: 'folder',
        name: 'Extras',
        children: Array.from({ length: extra }, (_, index) => ({
          type: 'file',
          name: `Extra ${String(index + 1).padStart(3, '0')}.mp3`,
          supported: true,
        })),
      },
    ]);
    await callMock(page, 'editQueueElsewhere', sessionIdOf(q.path), {
      op: 'append',
      libraryId: MUSIC_LIBRARY,
      itemId: folderId,
    });
    await expect(queueSection(page).getByText(`${6 + extra} songs, ${3 + extra} up next`)).toBeVisible();
    return q;
  }

  // Verifies: FR-APP-016, FR-PLAY-010, NFR-APP-002
  test('Stop stands behind the keys and the volume under them, in view at 1280 by 800', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 800 });
    const q = await openQueue(page, driver);
    const main = page.locator('main');
    const master = main.getByRole('slider', { name: /^All speakers/ });
    await expect(master).toBeVisible();
    const [stopBox, masterBox, nextBox] = await Promise.all([
      main.getByRole('button', { name: `Stop playback on ${q.patio}` }).boundingBox(),
      master.boundingBox(),
      transport(page, transportLabels(q).next).boundingBox(),
    ]);
    // D-266: in the row of the keys, apart from the volume.
    expect(stopBox!.x).toBeGreaterThanOrEqual(nextBox!.x + nextBox!.width);
    expect(stopBox!.y + stopBox!.height / 2).toBeCloseTo(nextBox!.y + nextBox!.height / 2, 0);
    expect(stopBox!.y + stopBox!.height).toBeLessThanOrEqual(masterBox!.y);
    expect(stopBox!.height).toBeGreaterThanOrEqual(44);
    expect(stopBox!.y + stopBox!.height).toBeLessThanOrEqual(800);
    // Playing is the player itself: there is no bar with the same keys.
    await expect(page.locator('section[aria-label="Now playing"][data-lit]')).toBeHidden();
  });

  // Verifies: FR-APP-016, NFR-APP-002 (BUG-059: the stage's knob stays inside the card at 0:00)
  test('BUG-059 at 0:00 the progress knob stays inside the stage', async ({
    page,
    driver,
  }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 800 });
    const q = await openQueue(page, driver);
    await callMock(page, 'setMediaDuration', sessionIdOf(q.path), 2, 245_000);
    const slider = page.locator('main').getByRole('slider', { name: `Position in ${q.current}` });
    await slider.focus();
    await page.keyboard.press('Home');
    await expect.poll(async () => /^(\d+:\d+)/.exec((await slider.getAttribute('aria-valuetext')) ?? '')?.[1]).toBe('0:00');
    const fit = await slider.locator('[class*="_thumb_"]').evaluate((thumb) => {
      const stage = thumb.closest('[data-surface="pane"]')!;
      const box = stage.getBoundingClientRect();
      const style = getComputedStyle(stage);
      const knob = thumb.getBoundingClientRect();
      return {
        left: knob.left - (box.left + parseFloat(style.paddingLeft)),
        right: box.right - parseFloat(style.paddingRight) - knob.right,
      };
    });
    expect(fit.left).toBeGreaterThanOrEqual(0);
    expect(fit.right).toBeGreaterThanOrEqual(0);
  });

  // Verifies: FR-APP-016 (the line of a playing file animates transforms only, and knob and fill meet at the position)
  test('the progress line moves by transform and is mirrored right to left', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 800 });
    const q = await openQueue(page, driver);
    await callMock(page, 'setMediaDuration', sessionIdOf(q.path), 2, 245_000);
    const slider = page.locator('main').getByRole('slider', { name: `Position in ${q.current}` });
    await expect(slider).toBeVisible();
    await expect
      .poll(() =>
        slider.evaluate((element) => [
          ...new Set(
            element.getAnimations({ subtree: true }).map((animation) => (animation as CSSTransition).transitionProperty),
          ),
        ]),
      )
      .toEqual(['transform']);

    await transport(page, transportLabels(q).pause).click();
    await expect(transport(page, transportLabels(q).resume)).toBeVisible();
    await slider.focus();
    await page.keyboard.press('PageUp');
    await expect.poll(async () => Number(await slider.getAttribute('aria-valuenow'))).toBeGreaterThanOrEqual(60);
    /** Knob centre and end of the fill as shares of the track, less the share the slider names; 0 is exact. */
    const offsets = (dir: 'ltr' | 'rtl') =>
      slider.evaluate((element, rtl) => {
        const box = (name: string) => element.querySelector(`[class*="_${name}_"]`)!.getBoundingClientRect();
        const track = box('track');
        const knob = box('thumb');
        const fill = box('fill');
        const share = (x: number) => (rtl ? track.right - x : x - track.left) / track.width;
        const named = Number(element.getAttribute('aria-valuenow')) / Number(element.getAttribute('aria-valuemax'));
        return Math.max(
          Math.abs(share(knob.left + knob.width / 2) - named),
          Math.abs(share(rtl ? fill.left : fill.right) - named),
        );
      }, dir === 'rtl');
    await expect.poll(() => offsets('ltr')).toBeLessThan(0.01);
    // The parts that reach out of the track add nothing to scroll to.
    expect(await page.locator('main').evaluate((main) => main.scrollWidth - main.clientWidth)).toBeLessThanOrEqual(0);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await expect.poll(() => offsets('rtl')).toBeLessThan(0.01);
  });

  // Verifies: FR-APP-016 (BUG-182: every place shows the time the song has reached, also one drawn long after the last read)
  test('BUG-182 the bar and the card go on with the time of the player page', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'the clock is of the page; the mock sets the length of the song');
    await page.setViewportSize({ width: 1280, height: 800 });
    const q = await openQueue(page, driver);
    await callMock(page, 'setMediaDuration', sessionIdOf(q.path), 2, 245_000);
    const time = (scope: Locator) =>
      scope.getByRole('slider', { name: `Position in ${q.current}` }).getAttribute('aria-valuenow').then(Number);
    const main = page.locator('main');
    await expect.poll(() => time(main), { timeout: 15_000 }).toBeGreaterThanOrEqual(6);
    const bar = sessionBar(page, q.patio);
    for (const place of ['Home', 'Library', 'Home']) {
      await page.getByRole('navigation').getByRole('link', { name: place, exact: true }).first().click();
      await expect(bar).toBeVisible();
      expect(await time(bar), `on ${place}`).toBeGreaterThanOrEqual(6);
    }
    // Paused, it stays where it is, wherever it is drawn again.
    await bar.getByRole('button', { name: /^Pause/ }).click();
    await expect(bar.getByRole('button', { name: /^Resume/ })).toBeVisible();
    const paused = await time(bar);
    await page.waitForTimeout(2_500);
    await page.getByRole('navigation').getByRole('link', { name: 'Library', exact: true }).first().click();
    expect(Math.abs((await time(bar)) - paused)).toBeLessThanOrEqual(1);
  });

  // Verifies: FR-APP-016, NFR-APP-002 (BUG-064: the times stand at both ends of the line with the same air)
  test('BUG-064 the times stand at both ends of the progress line with the same air between', async ({
    page,
    driver,
  }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 800 });
    const q = await openQueue(page, driver);
    await callMock(page, 'setMediaDuration', sessionIdOf(q.path), 2, 245_000);
    const slider = page.locator('main').getByRole('slider', { name: `Position in ${q.current}` });
    await expect(slider).toBeVisible();
    const insets = await slider.evaluate((progress) => {
      const { left, right } = progress.parentElement!.getBoundingClientRect();
      const [elapsed, total] = [...progress.querySelectorAll('[class*="_times_"] > span')].map((part) => part.getBoundingClientRect());
      const track = progress.querySelector('[class*="_track_"]')!.getBoundingClientRect();
      return {
        ends: [elapsed!.left - left, right - total!.right],
        air: [track.left - elapsed!.right, total!.left - track.right],
      };
    });
    for (const ends of [insets.ends, insets.air]) {
      expect(ends[0]).toBeGreaterThanOrEqual(0);
      expect(Math.abs(ends[0]! - ends[1]!)).toBeLessThanOrEqual(1);
    }
  });

  // Verifies: FR-APP-016, FR-PLAY-007 (BUG-065: the current row lines up with the scrolling Up next rows)
  test('BUG-065 beside the player the current row and the Up next rows share their left and right edges', async ({
    page,
    driver,
  }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 800 });
    await openLongQueue(page, driver, 9);
    const rows = queueRows(page);
    const [current, next] = await Promise.all([rows.nth(2).boundingBox(), rows.nth(3).boundingBox()]);
    expect(Math.abs(current!.x - next!.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(current!.x + current!.width - (next!.x + next!.width))).toBeLessThanOrEqual(1);
    // Headless Chromium draws overlay scroll bars; a desktop browser's scroll bar takes room, so the
    // box around the list, the one that scrolls, reserves its gutter.
    const scroller = await queueSection(page).locator('[class*="_scroll_"]').first().evaluate((el) => {
      const style = getComputedStyle(el);
      return `${style.scrollbarGutter} ${style.scrollbarWidth}`;
    });
    expect(scroller).toBe('stable thin');
  });

  // Verifies: FR-APP-016, FR-PLAY-007
  test('P7 a long queue scrolls in its own pane beside the player and leaves the speakers in view at 1440 by 900', async ({
    page,
    driver,
  }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1440, height: 900 });
    await openLongQueue(page, driver, 12);
    const main = page.locator('main');
    const pane = await queueSection(page).boundingBox();
    const speakers = (await main.getByRole('list', { name: 'Speakers' }).boundingBox())!;
    expect(pane!.y + pane!.height).toBeLessThanOrEqual(900);
    expect(pane!.x).toBeGreaterThan(speakers.x + speakers.width);
    // The list of places is longer than the window and begins in view.
    expect(speakers.y).toBeLessThan(900);
    const last = queueRows(page).last();
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport({ ratio: 0.9 });
    expect(await main.evaluate((element) => element.scrollTop)).toBe(0);
  });

  // Verifies: FR-APP-016 (Queue as a playlist)
  test('a row keeps its box when it becomes current, and the current row of a long list stays in view', async ({
    page,
    driver,
  }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    test.slow(); // 20 advances through the mock
    await page.setViewportSize({ width: 1280, height: 800 });
    const q = await openLongQueue(page, driver, 57);
    const list = queueSection(page).locator('[data-virtualized]');
    // Position 3 is the row after the current one; the list starts at its top.
    const chosen = queueSection(page).locator('[role="row"][data-key="3"]');
    const boxInList = async () => {
      const [row, box] = await Promise.all([chosen.boundingBox(), list.boundingBox()]);
      return { x: row!.x - box!.x, y: row!.y - box!.y, width: row!.width, height: row!.height };
    };
    // The rows stand by an estimate until they are measured, so the first box counts once it stays.
    let before = await boxInList();
    await expect
      .poll(async () => {
        const last = before;
        before = await boxInList();
        return JSON.stringify(before) === JSON.stringify(last);
      }, { intervals: [200] })
      .toBe(true);
    await chosen.click();
    await expect(chosen).toHaveAttribute('aria-current', 'true');
    await expect.poll(boxInList).toEqual(before);
    // Far past the rows drawn at first: the list follows the current song by itself, the page stays.
    for (let i = 0; i < 20; i += 1) {
      await callMock(page, 'advanceQueue', sessionIdOf(q.path));
    }
    const current = queueSection(page).locator('[role="row"][aria-current="true"]');
    await expect(current).toHaveAttribute('data-key', '23');
    await expect
      .poll(async () => {
        const [row, box] = await Promise.all([current.boundingBox(), list.boundingBox()]);
        // In view, one row of context before it, although rows not drawn yet are placed by an estimate.
        return row!.y - box!.y >= row!.height && row!.y + row!.height <= box!.y + box!.height;
      })
      .toBe(true);
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
  });

  // Verifies: FR-APP-016 (rows not drawn yet are placed by an estimate, whose error grows with the distance)
  test('a queue of 300 files opens at its current song and leaves the scrolling to the user', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 800 });
    await openLongQueue(page, driver, 294);
    const list = queueSection(page).locator('[data-virtualized]');
    const far = queueSection(page).locator('[role="row"][data-key="253"]');
    await expect
      .poll(async () => {
        await list.evaluate((el) => {
          const scroller = [el, ...el.querySelectorAll('*')].find((entry) => entry.scrollHeight > entry.clientHeight + 100)!;
          scroller.scrollTop = 253 * (scroller.scrollHeight / 300) - 100;
        });
        return far.count();
      })
      .toBe(1);
    await far.click();
    await expect(far).toHaveAttribute('aria-current', 'true');
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Home', exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
    await page.goBack();
    await expect(far).toHaveAttribute('aria-current', 'true');
    // In the list's own box: the card may lie below the fold, and the page does not scroll by itself.
    await expect
      .poll(async () => {
        const [row, box] = await Promise.all([far.boundingBox(), list.boundingBox()]);
        return row!.y >= box!.y && row!.y + row!.height <= box!.y + box!.height;
      })
      .toBe(true);
    // The user scrolls away: the list stays there.
    await list.hover();
    await page.mouse.wheel(0, -4000);
    await expect(far).toHaveCount(0);
    await page.waitForTimeout(300);
    await expect(far).toHaveCount(0);
  });

  // Verifies: FR-PLAY-007, FR-PLAY-011, NFR-APP-002
  test('a member with a status note keeps its name and slider where they were', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1440, height: 900 });
    await openQueue(page, driver);
    const members = page.locator('main').getByRole('list', { name: 'Speakers' });
    const name = members.getByRole('link', { name: 'Patio' });
    const slider = members.getByRole('slider');
    const boxes = () => Promise.all([name.boundingBox(), slider.boundingBox()]);
    const gapOf = ([nameBox, sliderBox]: Awaited<ReturnType<typeof boxes>>) => ({
      x: nameBox!.x,
      gap: sliderBox!.x - nameBox!.x,
    });
    const before = gapOf(await boxes());
    await callMock(page, 'setSpeakerOnline', '0193a5f2-7c1e-7000-8000-000000000304', false);
    await expect(members.getByText(/Deck is reconnecting/)).toBeVisible();
    const after = gapOf(await boxes());
    expect(after.x).toBeCloseTo(before.x, 0);
    expect(after.gap).toBeCloseTo(before.gap, 0);
  });

  // Verifies: FR-PLAY-007, NFR-APP-002 (BUG-069, D-263: a member's new level shows at once, without a word and
  // without moving the row: the track keeps its width and the row its height)
  test('saving a member level moves nothing in its row', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only layout check');
    await page.setViewportSize({ width: 1280, height: 900 });
    await openQueue(page, driver);
    const members = page.locator('main').getByRole('list', { name: 'Speakers' });
    const row = members.getByRole('listitem').filter({ has: page.getByRole('slider') });
    const slider = row.getByRole('slider');
    // The row, its name and the slider's track (the thumb itself moves with the value).
    const track = row.locator('[class*="_track_"]');
    const boxes = () => Promise.all([row.boundingBox(), row.getByRole('link').first().boundingBox(), track.boundingBox()]);
    await slider.scrollIntoViewIfNeeded();
    await slider.focus();
    const before = await boxes();
    const release = await holdWritesUntilReleased(page);
    const level = Number(await slider.inputValue());
    await page.keyboard.press('PageUp');
    await expect.poll(() => heldWrites(page)).toBe(1);
    await expect(slider).toHaveValue(String(level + 10));
    await expect(row.getByText(/Setting to|Saving/)).toHaveCount(0);
    const saving = await boxes();
    await release();
    for (const [i, box] of saving.entries()) {
      for (const key of ['x', 'y', 'width', 'height'] as const) {
        expect(box![key], `box ${i} ${key}`).toBeCloseTo(before[i]![key], 0);
      }
    }
  });

  // Verifies: FR-APP-016, FR-AUDIO-017 (D-231: dragging the progress bar seeks once on release)
  test('FEAT-119 dragging the progress slider seeks once on release', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'a mock-only check of the shared slider look');
    const q = await openQueue(page, driver);
    await callMock(page, 'setMediaDuration', sessionIdOf(q.path), 2, 245_000);
    const slider = page.locator('main').getByRole('slider', { name: `Position in ${q.current}` });
    await expect(slider).toBeVisible();
    const track = (await slider.locator('[class*="_hit_"]').boundingBox())!;
    const y = track.y + track.height / 2;
    await page.mouse.move(track.x + 4, y);
    await page.mouse.down();
    await page.mouse.move(track.x + track.width / 2, y, { steps: 4 });
    await page.mouse.up();
    const seeks = () =>
      page.evaluate(() => (window.__writes ?? []).filter((w) => w.url.endsWith('/seek')).map((w) => w.status));
    await expect.poll(seeks).toEqual([200]);
    await expect
      .poll(async () => /^(\d+):/.exec((await slider.getAttribute('aria-valuetext')) ?? '')?.[1])
      .toBe('2');
  });
});
