import { expect, type Locator, type Page } from '@playwright/test';
import { gotoSignedIn } from './appNav';
import { pngBytes, wavBytes } from './audioFixtures';
import type { Driver, TestLibrary, TestPlayback, TestRoom, TestUser } from './driver/types';
import { callMock, streamView } from './live';
import { cleanups, startConnected } from './playbackHelpers';
import { actor, requestCounter, roomOf, speakerOf, SPEAKER_IDS } from './roomHelpers';

/** The Patio file session of the C6.2 queue scenarios (src/mock/scenarios.ts: MOCK_IDS.patioFileSession). */
const PATIO_SESSION = '0193a5f2-7c1e-7000-8000-000000000505';
const KITCHEN_SESSION = '0193a5f2-7c1e-7000-8000-000000000501';

/** The mock scenario of the queue tests; the stack builds the same shape through the driver. */
type QueueScenario = 'queue';

/** What a test asserts and drives for one file session, on the mock (the scenario) and on the stack (built through the driver). */
interface QueueWorld {
  readonly scenario: QueueScenario;
  readonly user: TestUser;
  /** The origin the controls name: the mock's `Patio`, or the run-unique room name. */
  readonly patio: string;
  /** The file names. Mock: the scenario's. Stack: the files of the scratch album (the queue is 01, 02, 03, 04, 05, 01). */
  readonly played: string;
  readonly skipped: string;
  readonly current: string;
  readonly tunisia: string;
  readonly blue: string;
  readonly soWhat: string;
  /** The session page. */
  readonly path: string;
  /** The Kitchen Bluetooth session page (worlds made with `kitchen`). */
  readonly kitchenPath: string;
  /** The notice text of a skipped file by what failed it. */
  readonly damagedNotice: (file: string) => string;
  /** The library of the queue and the folders down to its last files. */
  readonly libraryPath: readonly string[];
  /** Stack only. */
  readonly playback?: TestPlayback;
  readonly kitchen?: TestPlayback;
  readonly library?: TestLibrary;
}

/** The mock's names: positions 0 and 1 played (1 skipped), 2 current, 3 to 5 up next. */
const MOCK_NAMES = {
  played: 'Highway Song.mp3',
  skipped: 'Night Drive.ogg',
  current: 'Stadium Lights.m4a',
  tunisia: 'A Night in Tunisia.flac',
  blue: 'Blue in Green (live).flac',
  soWhat: 'So What (live).flac',
};

const STACK_NAMES = {
  played: '01-first.wav',
  skipped: '02-second.wav',
  current: '03-third.wav',
  tunisia: '04-fourth.wav',
  blue: '05-bonus.wav',
  soWhat: '01-first.wav',
};

/**
 * Mock: the names of the scenario. Stack: a published scratch library, a room with a node-sim
 * speaker, a user with Use on the room (and on a Kitchen room with a Bluetooth session when
 * `kitchen`), and a file session made through the driver. The `queue` session starts at
 * 01-first.wav and appends 02, 03, 04, Extras/05-bonus and 01 again; 02 is removed and Next moves to
 * 03, which skips 02 (`unreadable`): played 01, skipped 02, current 03 of 6, up next 04, 05, 01.
 */
export async function queueWorld(
  driver: Driver,
  scenario: QueueScenario,
  options: { kitchen?: boolean } = {},
): Promise<QueueWorld> {
  if (driver.kind === 'mock') {
    return {
      scenario,
      user: await actor(driver),
      patio: 'Patio',
      ...MOCK_NAMES,
      path: `/playback/${PATIO_SESSION}`,
      kitchenPath: `/playback/${KITCHEN_SESSION}`,
      damagedNotice: (file) => `Skipped ${file}: the file looks damaged.`,
      libraryPath: ['Music', 'Jazz', 'Live'],
    };
  }
  const room = await roomOf(driver, 'patio', 'Patio');
  await speakerOf(driver, SPEAKER_IDS.deck, 'Deck', { room });
  let kitchenRoom: TestRoom | undefined;
  let kitchen: TestPlayback | undefined;
  if (options.kitchen) {
    kitchenRoom = await roomOf(driver, 'kitchen', 'Kitchen');
    const pantry = await speakerOf(driver, SPEAKER_IDS.kitchen, 'Pantry', { room: kitchenRoom });
    kitchen = await startConnected(driver, { kind: 'room', room: kitchenRoom }, [pantry]);
  }
  const user = await actor(driver, { useRooms: kitchenRoom ? [room, kitchenRoom] : [room] });
  const library = await driver.createLibrary({
    name: 'Queue music',
    published: true,
    source: 'scratch',
  });
  const target = { kind: 'room', room } as const;
  const ref = (...path: string[]) => ({ library, path });
  const playback = await driver.startFilePlaybackAs(user, target, ref('01-first.wav'));
  cleanups.push(() => driver.stopPlayback(playback));
  for (const path of [['02-second.wav'], ['03-third.wav'], ['04-fourth.wav'], ['Extras', '05-bonus.wav'], ['01-first.wav']]) {
    const result = await driver.editQueue(playback, { op: 'append', item: ref(...path) });
    expect(result.status, `append ${path.join("/")}: ${result.code ?? ""}`).toBe(200);
  }
  await driver.libraryControls.removeFile(library, '02-second.wav');
  expect(await driver.nextQueueItem(playback), 'Next skips the removed file').toBe(200);
  const queue = await driver.getQueue(playback);
  expect(queue.currentPosition, 'the current position of the made queue').toBe(2);
  return {
    scenario,
    user,
    patio: room.name,
    ...STACK_NAMES,
    path: `/playback/${playback.id}`,
    kitchenPath: `/playback/${kitchen?.id ?? ''}`,
    damagedNotice: (file) => `Skipped ${file}: it could not be read.`,
    libraryPath: [library.name, 'Extras'],
    playback,
    kitchen,
    library,
  };
}

/** The labels of the transport buttons of a session. */
export const transportLabels = (world: QueueWorld): { next: string; pause: string; resume: string } => ({
  next: `Play next song on ${world.patio}`,
  pause: `Pause playback on ${world.patio}`,
  resume: `Resume playback on ${world.patio}`,
});

/** The operations whose page requests a test counts (mock: its request log; stack: the page's POSTs). */
const COUNTED: Record<string, RegExp> = {
  pausePlayback: /\/playback\/sessions\/[^/]+\/pause$/,
  resumePlayback: /\/playback\/sessions\/[^/]+\/resume$/,
  nextQueueItem: /\/playback\/sessions\/[^/]+\/next$/,
  editQueue: /\/playback\/sessions\/[^/]+\/queue$/,
  playQueueItem: /\/playback\/sessions\/[^/]+\/play-item$/,
};

type QueueOperation = keyof typeof COUNTED;

/** A world opened in a page, with the counters of its writes. */
export interface OpenQueue extends QueueWorld {
  /** How many times the page sent the operation (needs to be created before the page opens, which `openQueue` does). */
  count(operation: QueueOperation): Promise<number>;
}

/**
 * Makes the world and opens its session page, signed in as its user, with the write hold installed.
 * `live` waits for the one event stream (a change from outside is lost before that); `path` opens
 * another route of the same world (`/rooms`), then no session heading is awaited.
 */
export async function openQueue(
  page: Page,
  driver: Driver,
  scenario: QueueScenario = 'queue',
  options: { live?: boolean; kitchen?: boolean; path?: string } = {},
): Promise<OpenQueue> {
  const world = await queueWorld(driver, scenario, { kitchen: options.kitchen });
  await installWriteHold(page);
  const counters = new Map(
    Object.entries(COUNTED).map(([operation, path]) => [operation, requestCounter(page, driver, operation, 'POST', path)]),
  );
  const view = streamView(page, driver);
  await gotoSignedIn(page, driver, world.user, options.path ?? world.path, scenario);
  if (options.live ?? true) {
    await view.waitForOpen(1);
  }
  if (options.path === undefined) {
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Playback on ${world.patio}`);
    await expect(queueSection(page).getByText(/^\d+ songs?, \d+ up next$/)).toBeVisible();
  }
  return {
    ...world,
    count: (operation) => counters.get(operation)!(),
  };
}

/** Opens another route of an opened world (the Kitchen Bluetooth session page). */
export async function openRoute(page: Page, driver: Driver, world: QueueWorld, path: string): Promise<void> {
  await gotoSignedIn(page, driver, world.user, path, world.scenario);
}

/** Moves the session to the next song as the worker administrator: the mock's source reaching it, or Next. */
export async function advanceElsewhere(page: Page, driver: Driver, world: QueueWorld): Promise<void> {
  if (driver.kind === 'mock') {
    await callMock(page, 'advanceQueue', PATIO_SESSION);
    return;
  }
  expect(await driver.nextQueueItem(world.playback!), 'nextQueueItem elsewhere').toBe(200);
}

/** Makes the queued file `name` fail when it comes up: the mock control, or the file removed from the library. */
export async function failQueuedFile(page: Page, driver: Driver, world: QueueWorld, position: number): Promise<void> {
  if (driver.kind === 'mock') {
    await callMock(page, 'failQueueItem', PATIO_SESSION, position, 'corrupt');
    return;
  }
  await driver.libraryControls.removeFile(world.library!, 'Extras/05-bonus.wav');
}

/**
 * Another user appends a file with a coloured cover to the queue. Mock: a file with a drawn picture inside.
 * Stack: 18 s of silence beside a `cover.png`, uploaded to a library of its own that everybody may use.
 */
export async function appendCoveredFile(page: Page, driver: Driver, world: QueueWorld): Promise<void> {
  const name = 'Covered.wav';
  if (driver.kind === 'mock') {
    const libraryId = '0193a5f2-7c1e-7000-8000-000000000601';
    const [itemId] = await callMock<string[]>(page, 'addLibraryEntries', libraryId, null, [
      { type: 'file', name, embeddedCover: true, art: 5 },
    ]);
    await callMock(page, 'editQueueElsewhere', PATIO_SESSION, { op: 'append', libraryId, itemId });
    return;
  }
  const library = await driver.createLibrary({ name: 'Covered music', source: 'server', published: true });
  const audio = wavBytes(44_100 * 18, 0, { channels: 1 });
  for (const [file, bytes] of [['cover.png', pngBytes()], [name, audio]] as const) {
    expect((await driver.uploadLibraryFile(library, undefined, file, bytes)).status, `upload ${file}`).toBe(201);
  }
  const appended = await driver.editQueue(world.playback!, { op: 'append', item: { library, path: [name] } });
  expect(appended.status, `append ${name}: ${appended.code ?? ''}`).toBe(200);
}

declare global {
  interface Window {
    __holdWritesMs?: number;
    __writeGate?: Promise<void>;
    __heldWrites?: number;
    __releaseWriteGate?: () => void;
    __writes?: Array<{ url: string; body: string; status: number }>;
  }
}

/**
 * Installs a wrapper that delays every POST and PUT of the page (editQueue, pause, resume, next, repeat) by the
 * time `holdWrites` sets, so a test can look at the screen while a request is in flight. The mock's
 * own delay applies to reads only. Call before the first navigation.
 */
export async function installWriteHold(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const original = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const method = (init?.method ?? (input instanceof Request ? input.method : 'GET')).toUpperCase();
      const hold = window.__holdWritesMs ?? 0;
      if (method !== 'POST' && method !== 'PUT') {
        return original(input, init);
      }
      if (window.__writeGate) {
        window.__heldWrites = (window.__heldWrites ?? 0) + 1;
        await window.__writeGate;
      }
      if (hold > 0) {
        await new Promise((resolve) => setTimeout(resolve, hold));
      }
      const request = input instanceof Request ? input.clone() : null;
      const body = typeof init?.body === 'string' ? init.body : request ? await request.text() : '';
      const response = await original(input, init);
      (window.__writes ??= []).push({ url: String(request?.url ?? input), body, status: response.status });
      return response;
    };
  });
}

/** Delays the next POSTs and PUTs of the page by `ms` (0 ends it); needs `installWriteHold`. */
export const holdWrites = (page: Page, ms: number): Promise<void> =>
  page.evaluate((value) => {
    window.__holdWritesMs = value;
  }, ms);

/** How many writes `holdWritesUntilReleased` has held so far. */
export const heldWrites = (page: Page): Promise<number> => page.evaluate(() => window.__heldWrites ?? 0);

/**
 * Holds the next POSTs and PUTs of the page until the returned function is called (needs `installWriteHold`).
 * The in-flight state stays on screen for as long as the test needs, however busy the machine is; a timer
 * from `holdWrites` can run out first. Writes made after the release are not held.
 */
export async function holdWritesUntilReleased(page: Page): Promise<() => Promise<void>> {
  await page.evaluate(() => {
    window.__writeGate = new Promise<void>((resolve) => {
      window.__releaseWriteGate = resolve;
    });
  });
  return () =>
    page.evaluate(() => {
      window.__releaseWriteGate?.();
      window.__writeGate = undefined;
    });
}

export const queueSection = (page: Page): Locator => page.locator('main').getByRole('region', { name: 'Queue' });
const queueGrid = (page: Page): Locator => page.getByRole('grid', { name: 'Queue' });
/** Every row of the queue in order; select by position, a file may be queued twice. */
export const queueRows = (page: Page): Locator => queueGrid(page).getByRole('row');
const rowOf = (page: Page, name: string): Locator =>
  queueGrid(page).getByRole('row', { name: new RegExp(`^Up next, ${escape(name)}, position`) });
const handleOf = (page: Page, name: string): Locator =>
  page.getByRole('button', { name: `Drag ${name} to reorder` });
const menuButtonOf = (page: Page, name: string): Locator =>
  page.getByRole('button', { name: `Actions for ${name}`, exact: true });
export const addFilesButton = (page: Page): Locator =>
  page.getByRole('button', { name: 'Add songs to the queue', exact: true });
export const transport = (page: Page, name: string): Locator =>
  page.locator('main').getByRole('button', { name, exact: true });

function escape(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/** The Up next song names, in the order the list shows them. */
export async function upNextNames(page: Page): Promise<string[]> {
  const labels = await queueRows(page)
    .evaluateAll((rows) => rows.map((row) => row.getAttribute('aria-label') ?? ''));
  // Only the rows after the current one are named "Up next". A drop indicator is a row without a
  // name (it shows during a drag): not a file.
  return labels.flatMap((label) => {
    const name = /^Up next, (.*), position \d+ of \d+$/.exec(label)?.[1];
    return name === undefined ? [] : [name];
  });
}

/** A polite announcement (any live region or status text in the page; hidden text counts). */
export async function expectAnnounced(page: Page, text: string): Promise<void> {
  await expect(page.locator('body')).toContainText(text);
}

/**
 * Moves keyboard focus to the drag handle or the menu button of an Up next row the way the list
 * offers it: focus the row, then Tab (queue.md "Keyboard and screen reader": Tab reaches the handle,
 * then the menu button).
 */
export async function focusRowControl(page: Page, name: string, control: 'handle' | 'menu'): Promise<void> {
  await rowOf(page, name).focus();
  await page.keyboard.press('Tab');
  if (control === 'menu') {
    await page.keyboard.press('Tab');
  }
  await expect(control === 'handle' ? handleOf(page, name) : menuButtonOf(page, name)).toBeFocused();
}
