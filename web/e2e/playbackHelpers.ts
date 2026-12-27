import { expect, type Locator, type Page } from '@playwright/test';
import { callMock } from './live';
import type { Driver, PlaybackTarget, TestNode, TestPlayback, TestUser } from './driver/types';
import { GROUP_IDS, ROOM_IDS, SPEAKER_IDS, type SpeakerRef } from './roomHelpers';

export { callMock, GROUP_IDS, ROOM_IDS, SPEAKER_IDS };

/** The IDs of the C5 playback mock (src/mock/scenarios.ts: MOCK_IDS). */
export const SESSION_IDS = {
  kitchen: '0193a5f2-7c1e-7000-8000-000000000501',
  livingRoom: '0193a5f2-7c1e-7000-8000-000000000502',
  deck: '0193a5f2-7c1e-7000-8000-000000000503',
  garden: '0193a5f2-7c1e-7000-8000-000000000504',
  patio: '0193a5f2-7c1e-7000-8000-000000000505',
} as const;

export const MORE_SPEAKER_IDS = {
  atticLamp: '0193a5f2-7c1e-7000-8000-000000000305',
  atticRadio: '0193a5f2-7c1e-7000-8000-000000000306',
} as const;

/** The play sheet (a modal dialog titled "Play on <name>"). */
export const playSheet = (page: Page, name: string | RegExp = /^Play on /): Locator =>
  page.getByRole('dialog', { name });

/** "Play here" on the card or page of a room or speaker group. */
export const playHereButton = (page: Page, name: string): Locator =>
  page.getByRole('button', { name: `Play here: ${name}`, exact: true });

/** "Play" in the row of a speaker. */
export const playButton = (page: Page, name: string): Locator =>
  page.getByRole('button', { name: `Play on ${name}`, exact: true });

/** The Start button of a sheet: "Start playback", "Starting..." or "Retry". */
const startButton = (sheet: Locator): Locator =>
  sheet.getByRole('button', { name: /^(Start playback|Starting\.\.\.|Retry)$/ });

/**
 * Picks Bluetooth explicitly, then presses Start. Files is the default source when a library is
 * offered (FEAT-084.4, D-219), so a Bluetooth start names its source whatever the world holds.
 */
export async function startWithBluetooth(sheet: Locator): Promise<void> {
  await sheet.locator('label').filter({ hasText: 'Bluetooth' }).first().click();
  await startButton(sheet).click();
}

/** The song and the keys of the playback shown on Playing, of a phone and of files. */
export const playerOnPage = (page: Page): Locator =>
  page.locator('main').locator('[data-region="now-playing"], [data-region="file-now-playing"]');

/** The player bar of the shell. */
export const nowPlaying = (page: Page): Locator => page.getByRole('region', { name: 'Now playing' });

/** The controls of the chosen playback in the player bar. */
export const sessionBar = (page: Page, origin: string): Locator =>
  nowPlaying(page).getByRole('group', { name: `Playback on ${origin}`, exact: true });

/** A playback in the row of everything that plays ("<origin>: <song>, <state>"), from two playbacks up. */
export const rowEntry = (page: Page, origin: string): Locator =>
  nowPlaying(page).getByRole('button', { name: `${origin}: ` });

/** Makes a playback the chosen one of the player bar. */
export async function showInBar(page: Page, origin: string): Promise<void> {
  if (!(await sessionBar(page, origin).isVisible())) {
    await rowEntry(page, origin).click();
  }
  await expect(sessionBar(page, origin)).toBeVisible();
}

/** The ground colour a surface is drawn from (ADR 0139). It fades, so poll it or use `settledGround`. */
export const groundOf = (surface: Locator): Promise<string> =>
  surface.evaluate((element) => getComputedStyle(element).getPropertyValue('--motif-ground'));

/**
 * The ground of a surface once its own fade has ended. `settle` cannot serve here: while a song plays, the
 * progress bar starts a new transition with every position, so the page as a whole never comes to rest.
 */
export async function settledGround(surface: Locator): Promise<string> {
  await expect
    .poll(() => surface.evaluate((element) => element.getAnimations().filter((animation) => animation.playState === 'running').length), {
      message: 'the light of the surface still fades',
    })
    .toBe(0);
  return groundOf(surface);
}

/** The ground of whatever is not lit, the page included: the registered initial value (styles/glass.css). */
export const quietGround = (page: Page): Promise<string> =>
  page.evaluate(() => {
    const probe = document.body.appendChild(document.createElement('i'));
    probe.style.setProperty('--motif-ground', 'initial');
    const ground = getComputedStyle(probe).getPropertyValue('--motif-ground');
    probe.remove();
    return ground;
  });

export const h1 = (page: Page): Locator => page.getByRole('heading', { level: 1 });

/** Waits for the session view of a start (route /playback/:id). */
export async function expectSessionView(page: Page, heading: string): Promise<string> {
  await expect(page).toHaveURL(/\/playback\/[0-9a-f-]{36}$/);
  await expect(h1(page)).toHaveText(heading);
  return new URL(page.url()).pathname.split('/').pop() ?? '';
}

/** The slider of the Master or of one member's level (accessible names of VolumeSlider). */
export const masterSlider = (scope: Page | Locator): Locator => scope.getByRole('slider', { name: /^All speakers/ });
export const levelSlider = (page: Page, speaker: string): Locator =>
  page.getByRole('slider', { name: new RegExp(`^Session volume of ${speaker}`) });

/** The Stop of a session view or detail header (the bar's Stop has the same name, outside main). */
export const headerStop = (page: Page, origin: string): Locator =>
  page.locator('main').getByRole('button', { name: `Stop playback on ${origin}`, exact: true });

// ---------------------------------------------------------------------------------------------
// Setup that runs on the mock (seeded scenario) and on the real stack (driver, node-sim).
// ---------------------------------------------------------------------------------------------

/** Mock: the seeded session `mockId`. Stack: the session `playback` the driver started. */
export const sessionPath = (playback: TestPlayback | undefined, mockId: string): string =>
  `/playback/${playback?.id ?? mockId}`;

/**
 * Stack: starts a Bluetooth session (as the worker administrator, or as `as`) and connects the phone
 * at the capture node (the member with the smallest speaker ID, as the server picks it), so the
 * session outlives the source wait. Mock: nothing; the scenario seeds its sessions.
 */
export async function startConnected(
  driver: Driver,
  target: PlaybackTarget,
  members: readonly SpeakerRef[],
  as?: TestUser,
): Promise<TestPlayback | undefined> {
  if (driver.kind === 'mock') {
    return undefined;
  }
  const playback = await startWaiting(driver, target, as);
  const capture = captureNode(members);
  await driver.connectSource(capture);
  return playback;
}

/** Stack: starts a session and leaves it waiting for a phone (it ends after the source wait, 30 s). */
export async function startWaiting(
  driver: Driver,
  target: PlaybackTarget,
  as?: TestUser,
): Promise<TestPlayback | undefined> {
  if (driver.kind === 'mock') {
    return undefined;
  }
  const playback = as ? await driver.startPlaybackAs(as, target) : await driver.startPlayback(target);
  cleanups.push(() => driver.stopPlayback(playback));
  return playback;
}

/**
 * Work to undo on the shared stack when a test ends, also when it fails: the stop of every session
 * `startWaiting` and `startConnected` start, plus what a spec registers (faults, offline nodes). A
 * spec runs `runCleanups` in a `test.afterEach`. A session the test already stopped answers 404,
 * which is ignored.
 */
export const cleanups: Array<() => Promise<unknown>> = [];

export async function runCleanups(): Promise<void> {
  for (const cleanup of cleanups.splice(0).reverse()) {
    await cleanup().catch(() => undefined);
  }
}

export const speakerTarget = (speaker: SpeakerRef): { kind: 'speaker'; speakerId: string } => ({
  kind: 'speaker',
  speakerId: speaker.id,
});

/** The node the server uses as capture node: the member with the smallest speaker ID. */
export function captureNode(members: readonly SpeakerRef[]): TestNode {
  const first = [...members].sort((a, b) => (a.id < b.id ? -1 : 1))[0];
  if (!first?.node) {
    throw new Error('captureNode needs speakers with a node.');
  }
  return first.node;
}

/** The username the page shows as the starter: Anna on the mock, the test user on the stack. */
export const starterName = (driver: Driver, user: TestUser): string => (driver.kind === 'mock' ? 'Anna' : user.username);

/** The output level the server computes from an individual and a master level (rounded half up). */
export const outputOf = (individual: number, master: number): number => Math.floor((individual * master) / 100 + 0.5);


export const AXE_VARIANTS = [
  ['light', 1280],
  ['dark', 360],
  ['light', 360],
  ['dark', 1280],
] as const;

// ---------------------------------------------------------------------------------------------
// Playing as the phone player (FEAT-162).
// ---------------------------------------------------------------------------------------------

/** The places of everything that plays, on Playing. */
export const places = (page: Page): Locator =>
  page.locator('main').getByRole('group', { name: /^(Everything that plays|Choose another playback)$/ });
export const placeOf = (page: Page, origin: string): Locator => places(page).getByRole('button', { name: `${origin}: ` });

/** A key of the phone player that opens a sheet, and the sheet. */
export const sheetKey = (page: Page, name: 'Speakers' | 'Queue'): Locator =>
  page.locator('main').getByRole('button', { name, exact: true });
export const playerSheet = (page: Page, name: 'Speakers' | 'Queue'): Locator => page.getByRole('dialog', { name, exact: true });

/** One finger drawn from the middle of `on` by (dx, dy), as the browser gets it from a touch screen. */
export async function drag(page: Page, on: Locator, dx: number, dy: number): Promise<void> {
  const box = (await on.boundingBox())!;
  const from = { x: box.x + box.width / 2, y: box.y + Math.min(box.height / 2, 22 + box.height / 4) };
  const cdp = await page.context().newCDPSession(page);
  const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', points: { x: number; y: number }[]) =>
    cdp.send('Input.dispatchTouchEvent', { type, touchPoints: points });
  await touch('touchStart', [from]);
  for (let step = 1; step <= 12; step += 1) {
    await touch('touchMove', [{ x: from.x + (dx * step) / 12, y: from.y + (dy * step) / 12 }]);
    await page.waitForTimeout(16);
  }
  await touch('touchEnd', []);
  await cdp.detach();
}

/** How far the page's own scroll box can scroll, in px. */
export const pageScroll = (page: Page): Promise<number> =>
  page.locator('main').evaluate((main) => main.scrollHeight - main.clientHeight);
