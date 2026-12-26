import type { Locator, Page, TestInfo } from '@playwright/test';
import { gotoSignedIn, gotoSignedOut, openLinkPage } from '../appNav';
import { expect } from '../driver/fixtures';
import { expectNoHorizontalOverflow } from '../helpers';
import { openCover } from '../libraryHelpers';
import { pageScroll, placeOf, places, playHereButton, playerOnPage, playerSheet, playSheet, sessionBar, sheetKey, showInBar } from '../playbackHelpers';
import { queueRows } from '../queueHelpers';
import { navigateTo } from '../roomHelpers';
import { openNewSpeakerSheet, pendingNode, PENDING_NODE_IDS, userWith } from '../speakerHelpers';
import { albums, groups, rooms, studioSpeakers, test, tracks } from './scene';
import { capture, schemes, sizes, touchScroller, viewportHit } from './screens';

const main = (page: Page) => page.getByRole('main');
const roomCard = (page: Page, name: string) => main(page).getByRole('article', { name, exact: true });
const namedLink = (page: Page, name: string) => main(page).getByRole('link', { name, exact: true });
/** A speaker's link: its name, and "Offline" after it while it is. */
const speakerLink = (page: Page, name: string) => main(page).getByRole('link', { name: new RegExp(`^${name}\\b`) });
const heading = (page: Page, name: string | RegExp) => main(page).getByRole('heading', { level: 1, name, exact: true });
const sidePane = (page: Page) => main(page).getByRole('complementary', { name: /^Song and queue of/ });
const dock = (page: Page) => page.getByRole('region', { name: 'Now playing', exact: true });

function near(actual: number, target: number, tolerance: number, label: string): void {
  expect.soft(Math.abs(actual - target), label).toBeLessThanOrEqual(tolerance);
}

/** Home at its three layouts: one column with the bars on a phone, else a grid; the side pane only beside a wide one. */
async function homeLayout(page: Page, phone: boolean): Promise<void> {
  const { width, height } = page.viewportSize()!;
  const cards = await main(page).getByRole('list', { name: 'Places' }).getByRole('article').evaluateAll((all) =>
    all.map((card) => {
      const box = card.getBoundingClientRect();
      return { name: card.getAttribute('aria-label'), x: Math.round(box.x), y: Math.round(box.y), width: Math.round(box.width), height: Math.round(box.height) };
    }));
  expect.soft(cards.map(({ name }) => name).slice(0, 2), 'What plays comes first, the newest in front').toEqual(['Living room', 'Kitchen']);
  expect.soft([...cards].map(({ name }) => name).sort(), 'Rooms and speaker groups are one list').toEqual([...rooms, ...groups].sort());
  const columns = new Set(cards.map(({ x }) => x)).size;
  expect.soft(columns, 'Columns of cards').toBe(phone ? 1 : width === 900 ? 1 : 2);
  for (const card of cards) {
    const right = card.x + card.width;
    for (const other of cards) {
      if (other === card) continue;
      const apart = right <= other.x || other.x + other.width <= card.x || card.y + card.height <= other.y || other.y + other.height <= card.y;
      expect.soft(apart, `${card.name} and ${other.name} do not overlap`).toBe(true);
      if (other.y === card.y) near(card.height, other.height, 1, `${card.name} is as high as ${other.name} beside it`);
    }
  }
  await expect.soft(sidePane(page)).toHaveCount(width >= 1181 ? 1 : 0);
  if (!phone) return;
  const nav = page.getByRole('navigation', { name: 'Main' });
  const [player, tabs] = await Promise.all([dock(page).boundingBox(), nav.boundingBox()]);
  near(tabs!.height, 64, 12, 'Phone tab row height');
  expect.soft(player!.y + player!.height, 'The player bar stands above the tab row').toBeLessThanOrEqual(tabs!.y);
  expect.soft(player!.y, 'The bars leave two thirds of the phone to the page').toBeGreaterThanOrEqual(height * 2 / 3);
  for (const name of [/^Home/, /^Playing/, /^Library/]) {
    expect.soft(await viewportHit(nav.getByRole('link', { name })), `${name} tab is unobscured`).toBe(true);
  }
  expect.soft(await viewportHit(nav.getByRole('button', { name: /^More/ })), 'More is unobscured').toBe(true);
}

async function keyboardReach(page: Page, last: Locator): Promise<void> {
  await main(page).focus();
  for (let presses = 0; presses < 90; presses += 1) {
    await page.keyboard.press('Tab');
    if (await last.evaluate((element) => element === document.activeElement || element.contains(document.activeElement))) break;
  }
  await expect.soft(last, 'Tab reaches the final item').toBeFocused({ timeout: 1_500 });
  await expect.poll(() => viewportHit(last), { message: 'The focused item clears the shell and dock' }).toBe(true);
}

/** A long list of a phone scrolls under a finger to its last entry, clear of the bars, and so does the keyboard. */
async function phoneReach(page: Page, info: TestInfo, state: string, last: Locator): Promise<void> {
  const touch = await touchScroller(page);
  try {
    const start = await touch.position();
    await touch.scroll(160);
    const position = await touch.position();
    const moved = position.main > start.main || position.page > start.page;
    await capture(page, moved ? `${state}-mid` : `${state}-touch-stalled`, info);
    expect.soft(moved, `${state} moved in response to a touch gesture`).toBe(true);
    for (let gesture = 0; gesture < 20 && !(await viewportHit(last)); gesture += 1) await touch.scroll(160);
    expect.soft(await viewportHit(last), `${state} final item can be reached by touch`).toBe(true);
  } finally {
    await touch.dispose();
  }
  await keyboardReach(page, last);
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
}

/** The phone player is one screen: nothing scrolls and its last row stands above the tab row. */
async function phonePlayer(page: Page, info: TestInfo): Promise<void> {
  expect.soft(await pageScroll(page), 'The phone player does not scroll').toBeLessThanOrEqual(0);
  for (const name of ['Speakers', 'Queue'] as const) {
    await sheetKey(page, name).tap();
    await expect(playerSheet(page, name)).toBeVisible();
    await capture(page, `player-${name.toLowerCase()}`, info);
    await playerSheet(page, name).getByRole('button', { name: 'Close' }).tap();
    await expect(playerSheet(page, name)).toHaveCount(0);
  }
}

async function sourceStatus(page: Page, id: string): Promise<string> {
  return page.evaluate(async (id) => {
    const response = await fetch(`/api/v1/playback/sessions/${id}`);
    if (!response.ok) throw new Error(`getPlaybackSession returned ${response.status}`);
    return (await response.json()).sourceStatus as string;
  }, id);
}

async function captureScreen(page: Page, title: string | RegExp, state: string, info: TestInfo): Promise<void> {
  await expect(heading(page, title)).toBeVisible();
  await capture(page, state, info);
  await expectNoHorizontalOverflow(page, state);
}

/** Keep the mock's in-page fixture across direct navigation to secondary routes. */
async function openRoute(page: Page, path: string, mock: boolean): Promise<void> {
  if (mock) {
    await page.evaluate((path) => {
      history.pushState(null, '', path);
      dispatchEvent(new PopStateEvent('popstate'));
    }, path);
  } else {
    await page.goto(path);
  }
}

for (const { width, height, phone } of sizes) {
  for (const colorScheme of schemes) {
    test.describe(`${width}x${height} ${colorScheme}`, () => {
      test.use({ viewport: { width, height }, hasTouch: phone, isMobile: phone, colorScheme });

      test('capture the matched speaker system', async ({ page, browser, scene, driver }, info) => {
        await expect(heading(page, 'Home')).toBeVisible();
        await expect(page.locator('html')).toHaveCSS('color-scheme', colorScheme);
        for (const [name, id] of [['Living room', scene.living], ['Kitchen', scene.kitchen]] as const) {
          await expect.poll(() => sourceStatus(page, id)).toBe('connected');
          await expect(roomCard(page, name).getByText('Playing', { exact: true })).toBeVisible();
        }
        await showInBar(page, 'Living room');
        await expect(sessionBar(page, 'Living room').getByText(tracks['Living room'], { exact: true })).toBeVisible();
        await captureScreen(page, 'Home', 'rooms-top', info);
        await homeLayout(page, phone);

        await showInBar(page, 'Kitchen');
        await expect(sessionBar(page, 'Kitchen').getByText(tracks.Kitchen, { exact: true })).toBeVisible();
        await capture(page, 'rooms-dock-kitchen', info);
        await dock(page).getByRole('button', { name: 'Pause playback on Kitchen', exact: true }).click();
        await expect.poll(() => sourceStatus(page, scene.kitchen)).toBe('paused');
        expect(await sourceStatus(page, scene.living)).toBe('connected');
        await expect(dock(page).getByRole('button', { name: 'Resume playback on Kitchen', exact: true })).toBeVisible();
        await capture(page, 'rooms-dock-kitchen-paused', info);
        await dock(page).getByRole('button', { name: 'Resume playback on Kitchen', exact: true }).click();
        await expect.poll(() => sourceStatus(page, scene.kitchen)).toBe('connected');
        await showInBar(page, 'Living room');

        const lastCard = main(page).getByRole('list', { name: 'Places' }).getByRole('article').last();
        if (phone) await phoneReach(page, info, 'rooms', lastCard.getByRole('button').or(lastCard.getByRole('link')).last());

        await namedLink(page, 'Studio').click();
        await expect(heading(page, 'Studio')).toBeVisible();
        const memberRows = main(page).getByRole('listitem').filter({ has: page.getByRole('link', { name: /^(Desk monitor|Studio rear|Mixing desk|Drum corner|Vocal booth)\b/ }) });
        await expect(memberRows).toHaveCount(5);
        for (const name of studioSpeakers) {
          // The link of a row names the speaker and, when it is offline, says so after the name.
          const row = memberRows.filter({ has: page.getByRole('link', { name: new RegExp(`^${name}\\b`) }) });
          // A row names its speaker and says Offline only when it is: the online ones say nothing.
          await expect(row.getByText('Offline', { exact: true })).toHaveCount(name === 'Studio rear' ? 1 : 0);
        }
        await captureScreen(page, 'Studio', 'room-detail', info);

        await playHereButton(page, 'Studio').click();
        const sheet = playSheet(page, 'Play on Studio');
        await expect(sheet.getByRole('button', { name: `Open ${albums.Kitchen}`, exact: true })).toBeVisible();
        await capture(page, 'play-sheet', info);
        await expectNoHorizontalOverflow(page, 'play-sheet');
        await page.keyboard.press('Escape');
        await expect(sheet).toHaveCount(0);
        await namedLink(page, 'Desk monitor').click();
        await captureScreen(page, 'Desk monitor', 'speaker-detail', info);

        await navigateTo(page, 'Speakers');
        for (const name of studioSpeakers) await expect(speakerLink(page, name)).toBeVisible();
        // From 1280 px the first speaker opens beside the list and holds the h1 (SK-32).
        const isAlone = page.viewportSize()!.width < 1280;
        await captureScreen(page, isAlone ? 'Speakers' : /./, 'speakers-top', info);
        for (const name of rooms) {
          await expect.soft(main(page).getByRole('heading', { name, exact: true }), `Speaker section for ${name}`)
            .toBeVisible({ timeout: 1_500 });
        }
        if (phone) await phoneReach(page, info, 'speakers', namedLink(page, 'Vocal booth'));

        await navigateTo(page, 'Home');
        await namedLink(page, 'Studio pair').click();
        await expect(speakerLink(page, 'Studio rear')).toBeVisible();
        await captureScreen(page, 'Studio pair', 'group-detail', info);

        const mock = driver.kind === 'mock';
        await openRoute(page, '/playback', mock);
        // On the stack this is a new page load: what is chosen then is not this test's matter.
        await expect(places(page)).toBeVisible();
        await placeOf(page, 'Living room').click();
        await captureScreen(page, 'Playback on Living room', 'playback', info);
        await placeOf(page, 'Kitchen').click();
        await expect(heading(page, 'Playback on Kitchen')).toBeVisible();
        await expect(playerOnPage(page).getByText(tracks.Kitchen, { exact: true })).toBeVisible();
        if (!phone) await expect(queueRows(page).first()).toBeVisible();
        await captureScreen(page, 'Playback on Kitchen', phone ? 'player-phone' : 'queue', info);
        if (phone) await phonePlayer(page, info);

        await openRoute(page, '/libraries', mock);
        await expect(main(page).getByRole('button', { name: `Open ${albums.Kitchen}, playing`, exact: true })
          .or(main(page).getByRole('button', { name: `Open ${albums.Kitchen}`, exact: true }))).toBeVisible();
        await captureScreen(page, /^Library/, 'libraries', info);
        await openCover(main(page).getByRole('grid', { name: /^Folders in/ }), albums.Kitchen);
        await expect(main(page).getByRole('grid', { name: `Songs in ${albums.Kitchen}` }).getByRole('row')).toHaveCount(4);
        await captureScreen(page, albums.Kitchen, 'library-folder', info);
        await openRoute(page, '/profile', mock);
        await captureScreen(page, 'Profile', 'profile', info);
        await openRoute(page, '/admin', mock);
        await captureScreen(page, 'Administration', 'administration', info);
        await openRoute(page, '/admin/libraries', mock);
        await expect(main(page).locator('img[data-place="0"]').first()).toBeVisible({ timeout: 45_000 });
        await captureScreen(page, 'Administration', 'admin-libraries', info);

        const signedOut = await browser.newContext({
          baseURL: info.project.use.baseURL, ignoreHTTPSErrors: !mock, viewport: { width, height },
          locale: 'en-US', colorScheme, isMobile: phone, hasTouch: phone,
        });
        try {
          const signIn = await signedOut.newPage();
          await gotoSignedOut(signIn, driver, '/signin');
          await captureScreen(signIn, 'Sign in', 'sign-in', info);
        } finally {
          await signedOut.close();
        }
      });
    });
  }
}

test.describe('390x700 light German', () => {
  test.use({ viewport: sizes[0], hasTouch: true, isMobile: true, colorScheme: 'light', locale: 'de-DE' });

  // Verifies: NFR-APP-002 (sign-up, recovery and the sheet for a new speaker are pictured in German)
  test('capture sign-up, recovery and the sheet for a new speaker', async ({ page, driver }, info) => {
    await openLinkPage(page, driver, '/signup');
    await expect(page.locator('html')).toHaveAttribute('lang', 'de');
    await capture(page, 'sign-up-de', info);
    await openLinkPage(page, driver, '/recover/link', await driver.createUser());
    await capture(page, 'recover-link-de', info);

    const admin = await userWith(driver, { role: 'admin' });
    const pending = await pendingNode(driver, admin, { placeholder: 'pi-kitchen', code: '7KQ2-M9XD', id: PENDING_NODE_IDS.kitchen });
    await gotoSignedIn(page, driver, admin, '/admin/pending-speakers', 'pending-several');
    await openNewSpeakerSheet(page, pending.placeholder);
    await capture(page, 'new-speaker-sheet-de', info);
  });
});
