import AxeBuilder from '@axe-core/playwright';
import type { Locator, Page } from '@playwright/test';
import { expectScreenPasses, settle } from './axe';
import { expectNoHorizontalOverflow } from './helpers';
import { expect, test } from './driver/fixtures';
import type { Driver, SimFault, TestPlayback, TestRoom, TestSpeakerGroup, TestUser } from './driver/types';
import {
  callMock,
  expectSessionView,
  h1,
  headerStop,
  levelSlider,
  masterSlider,
  MORE_SPEAKER_IDS,
  nowPlaying,
  outputOf,
  playButton,
  playSheet,
  ROOM_IDS,
  rowEntry,
  runCleanups,
  SESSION_IDS,
  sessionBar,
  showInBar,
  drag,
  pageScroll,
  placeOf,
  places,
  playerOnPage,
  playerSheet,
  sheetKey,
  sessionPath,
  SPEAKER_IDS,
  startWithBluetooth,
  startConnected,
  starterName,
  speakerTarget,
  startWaiting,
} from './playbackHelpers';
import { holdWritesUntilReleased, installWriteHold } from './queueHelpers';
import {
  actor,
  ATTIC_SPEAKER_IDS,
  groupOf,
  openAs,
  openLiveOnStack,
  placeCard,
  requestCounter,
  roomOf,
  speakerOf,
  stop,
  type SpeakerRef,
} from './roomHelpers';

// Browser tests of the playback screens (CD5: web/design/flows/start-playback.md, playback-sessions.md,
// change-volume.md and stop-playback.md, "Acceptance hooks") on the contract mock and (tests tagged
// @integrated) on the real stack with node-sim speakers, rooms, groups, users and sessions made through
// the driver (docs/integration.md). Not run in a browser, by design:
// - FR-AUDIO-002 "Unsupported comparison", FR-PLAY-004 (capture node), FR-PLAY-005 "Simultaneous
//   starts" and "Overlapping groups": server side; the sheet only shows the refusal it is given.
// - FR-PLAY-007 "File pause", FR-APP-016 "File now-playing view": file sources are C6.
// - The refused stop is the node's explicit refusal (D-159: node-sim `cleanup_fails`, a 500 from the node).
// - The pairing comparison is PROVISIONAL (ADR 0004 Proposed, FR-AUDIO-002 PROPOSED).
// Mock-only (no tag): the waiting countdown (mock clock), a stale incarnation (bumpIncarnation and
// dropStreams), the pairing number expiring (mock clock) and a pairing ended on the server (expirePairing).
// Mock: Anna (`playback`) has Use on every speaker, on every room but the Living room, on every speaker
// group. Stack: each test makes its own speakers, rooms, groups, user and sessions with unique names.

/** The speaker plate's output line: "Volume 40", with " (Master at 50)" while the Master is below 100. */
const volumeLine = (output: number, master: number, note = ''): string =>
  `Volume ${output}${note}${master < 100 ? ` (Master at ${master})` : ''}`;
const INTEGRATED = { tag: '@integrated' };

// A test makes its own nodes (each adopted node needs a pairing code and a heartbeat) and sessions,
// and several share one stack: more than the default 60 s for the larger setups.
test.describe.configure({ timeout: 120_000 });

test.afterEach(runCleanups);

const room = (id: TestRoom): { kind: 'room'; room: TestRoom } => ({ kind: 'room', room: id });
const groupTarget = (group: TestSpeakerGroup): { kind: 'speakerGroup'; group: TestSpeakerGroup } => ({
  kind: 'speakerGroup',
  group,
});

async function kitchenWorld(
  driver: Driver,
): Promise<{ room: TestRoom; speaker: SpeakerRef }> {
  const kitchen = await roomOf(driver, 'kitchen', 'Kitchen');
  const speaker = await speakerOf(driver, SPEAKER_IDS.kitchen, 'Kitchen', { room: kitchen });
  return { room: kitchen, speaker };
}

async function deckWorld(
  driver: Driver,
  faults?: readonly (readonly [string, SimFault])[],
): Promise<{ room: TestRoom; speaker: SpeakerRef }> {
  const patio = await roomOf(driver, 'patio', 'Patio');
  const speaker = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck', { room: patio, faults });
  return { room: patio, speaker };
}

/** Anna's visible Kitchen session (connected) with one member; the user may use the Kitchen room. */
async function kitchenSession(driver: Driver): Promise<{
  room: TestRoom;
  speaker: SpeakerRef;
  user: TestUser;
  session: TestPlayback | undefined;
}> {
  const world = await kitchenWorld(driver);
  const user = await actor(driver, { useRooms: [world.room] });
  const session = await startConnected(driver, room(world.room), [world.speaker]);
  return { ...world, user, session };
}

/** Makes the next stop of a speaker fail (mock control). */
async function failStop(
  page: Page,
  speaker: SpeakerRef,
  kind: 'refused' | 'unconfirmed',
): Promise<void> {
  await callMock(page, 'setStopFailure', speaker.id, kind);
}

test.describe('Start playback: the Play control and the play sheet', () => {
  // Verifies: FR-AUDIO-001 (Single speaker)
  test('Play on a speaker opens the sheet and a start lands on the session view', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const { speaker } = await deckWorld(driver);
    const user = await actor(driver, { useSpeakers: [speaker] });
    await openAs(page, driver, user, '/speakers', 'playback');
    await playButton(page, speaker.name).click();
    await expect(page).toHaveURL(new RegExp(`/speakers/${speaker.id}/play$`));
    const sheet = playSheet(page, `Play on ${speaker.name}`);
    await expect(sheet).toBeVisible();
    // The selected source takes the first focus (SP-5).
    await expect(sheet.getByRole('radio', { checked: true })).toBeFocused();
    // Files are preselected as soon as the user may use a library, which another test on the stack may publish.
    await sheet.locator('label').filter({ hasText: 'Bluetooth' }).first().click();
    await expect(sheet.getByRole('heading', { name: 'What will play' })).toBeVisible();
    await expect(sheet.getByText(`${speaker.name}. Online.`)).toBeVisible();
    await expect(sheet.getByText('After you start, motif waits for your phone to connect.')).toBeVisible();
    await startWithBluetooth(sheet);
    await expectSessionView(page, `Playback on ${speaker.name}`);
    await expect(playerOnPage(page).getByText('Waiting for a phone', { exact: true }).first()).toBeVisible();
    await expect(page.getByText(`${starterName(driver, user)}, since`)).toBeVisible();
  });
});

test.describe('Volume in a session', () => {
  // Verifies: FR-AUDIO-010 (Master preserves relative balance)
  // Verifies: FR-AUDIO-010 (Per-speaker adjustment uses the current master)
  // Verifies: NFR-APP-002 (Keyboard only)
  test('Master and a speaker level move with the keyboard and the output comes from the server', async ({
    page,
    driver,
  }) => {
    const { speaker, user, session } = await kitchenSession(driver);
    await openAs(page, driver, user, sessionPath(session, SESSION_IDS.kitchen), 'playback');
    const master = masterSlider(page);
    const level = levelSlider(page, speaker.name);
    await expect(master).toBeVisible();
    const masterBefore = Number(await master.inputValue());
    const levelBefore = Number(await level.inputValue());
    // The levels are what the session starts with (the mock: 55 and 80; the stack: its own); a step is 10.
    await expect(page.getByText(volumeLine(outputOf(levelBefore, masterBefore), masterBefore))).toBeVisible();
    const masterSteps = countSteps(page, driver);
    await master.focus();
    await page.keyboard.press('PageDown');
    const masterAfter = masterBefore - 10;
    await expect(master).toHaveValue(String(masterAfter));
    await expect(page.getByText(volumeLine(outputOf(levelBefore, masterAfter), masterAfter))).toBeVisible();
    await expect(master).toBeFocused();
    await level.focus();
    await page.keyboard.press('PageDown');
    const levelAfter = levelBefore - 10;
    await expect(level).toHaveValue(String(levelAfter));
    await expect(page.getByText(volumeLine(outputOf(levelAfter, masterAfter), masterAfter))).toBeVisible();
    expect(await masterSteps.master()).toBe(1);
    expect(await masterSteps.level()).toBe(1);
  });
});

/** Counts the volume requests of a page: the mock's log, or the browser's own requests on the stack. */
function countSteps(
  page: Page,
  driver: Driver,
): { master: () => Promise<number>; level: () => Promise<number> } {
  // Counting starts now: the browser's requests are only seen from the moment the listener is added.
  return {
    master: requestCounter(page, driver, 'setMasterVolume', 'PUT', /\/master-volume$/),
    level: requestCounter(page, driver, 'setSpeakerSessionVolume', 'PUT', /\/session-volume$/),
  };
}

test.describe('Stop playback', () => {
  // Verifies: FR-PLAY-002 (Shared authorized stop)
  test('Stop in the session view ends it with the result and no confirmation', INTEGRATED, async ({ page, driver }) => {
    const { room: kitchen, speaker, user, session } = await kitchenSession(driver);
    await openAs(page, driver, user, sessionPath(session, SESSION_IDS.kitchen), 'playback');
    await headerStop(page, kitchen.name).click();
    const panel = page.getByRole('status').filter({ hasText: `Playback on ${kitchen.name} stopped.` });
    await expect(panel).toBeVisible();
    await expect(panel.getByText(`${speaker.name} stopped.`, { exact: true })).toBeVisible();
    await expect(page.getByText('Playback was stopped.')).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Play again' })).toBeVisible();
    await expect(nowPlaying(page)).toHaveCount(0);
    await panel.getByRole('button', { name: 'Dismiss' }).click();
    await expect(panel).toHaveCount(0);
    await expect(h1(page)).toBeFocused();
  });

  // Verifies: FR-PLAY-002 (Unreachable output)
  // Verifies: FR-PLAY-007 (Backend idle is not confirmed silence)
  test('an unconfirmed stop is shown as not confirmed, never as silent', async ({ page, driver }) => {
    const { room: kitchen, speaker, user, session } = await kitchenSession(driver);
    await openAs(page, driver, user, sessionPath(session, SESSION_IDS.kitchen), 'playback');
    await failStop(page, speaker, 'unconfirmed');
    await headerStop(page, kitchen.name).click();
    await expect(page.getByText(`${speaker.name}: stop not confirmed.`)).toBeVisible();
    await expect(
      page.getByText(
        new RegExp(
          `${speaker.name} didn't confirm that it stopped\\. It should go quiet by itself within about 35 seconds, but motif can't confirm that\\.`,
        ),
      ),
    ).toBeVisible();
    await expect(page.getByText(/^Playback on .+ stopped\.$/)).toBeVisible();
  });
});

/** The Deck: a waiting session of the user (so the pairing card is theirs), or the mock's seeded one. */
async function deckSession(driver: Driver): Promise<{
  room: TestRoom;
  speaker: SpeakerRef;
  user: TestUser;
  session: TestPlayback | undefined;
}> {
  const world = await deckWorld(driver);
  const user = await actor(driver, { useSpeakers: [world.speaker], useRooms: [world.room] });
  const session = await startWaiting(driver, speakerTarget(world.speaker), user);
  return { ...world, user, session };
}

/** Makes the node ask for a pairing comparison (mock control). */
async function requestPairing(page: Page): Promise<void> {
  await callMock(page, 'requestBluetoothPairing', SESSION_IDS.deck, '482913');
}

test.describe('Pairing comparison', () => {
  // Verifies: FR-AUDIO-002 (Exact-attempt confirmation)
  test('the starter sees the code, confirms it and still has to confirm on the phone', async ({
    page,
    driver,
  }) => {
    const { speaker, user, session } = await deckSession(driver);
    await openAs(page, driver, user, sessionPath(session, SESSION_IDS.deck), 'playback-bluetooth');
    await requestPairing(page);
    const card = page.getByRole('region', { name: 'Pair your phone' });
    await expect(card).toBeVisible();
    await expect(card.getByText('Does your phone show this number?')).toBeVisible();
    await expect(card.getByText('482 913')).toBeVisible();
    await expect(card.getByText('4 8 2 9 1 3')).toBeAttached();
    await expect(card.getByText(/^Valid for \d:\d\d\.$/)).toBeVisible();
    await card.getByRole('button', { name: 'Yes, it matches' }).click();
    await expect(card.getByRole('button', { name: 'Yes, it matches' })).toHaveCount(0);
    await expect(card.getByText('Confirm on your phone too.')).toBeVisible();
    await expect(card.getByText('482 913')).toBeVisible();
    if (driver.kind === 'stack' && speaker.node) {
      // The answer reached the node, which accepted the pairing.
      const node = speaker.node;
      await expect.poll(async () => (await driver.nodeSession(node)).session?.pairing?.result).toBe('accepted');
    }
  });
});

/**
 * Three sessions of one user. Mock: the `playback-several` scenario (Kitchen connected, Deck waiting,
 * Garden starting). Stack: Kitchen and Garden connected, Deck last and waiting; a session in
 * `starting` lasts only as long as the start request, so the stack has none.
 */
async function severalSessions(driver: Driver): Promise<{
  user: TestUser;
  kitchen: TestRoom;
  deck: SpeakerRef;
  garden: TestSpeakerGroup;
  sessions: (TestPlayback | undefined)[];
}> {
  const { room: kitchen, speaker: kitchenSpeaker } = await kitchenWorld(driver);
  const attic = await roomOf(driver, 'attic', 'Attic');
  const lamp = await speakerOf(driver, MORE_SPEAKER_IDS.atticLamp, 'Attic lamp', { room: attic });
  const radio = await speakerOf(driver, MORE_SPEAKER_IDS.atticRadio, 'Attic radio', { room: attic, online: false });
  const garden = await groupOf(driver, 'garden', 'Garden', [lamp, radio]);
  const { room: patio, speaker: deck } = await deckWorld(driver);
  const user = await actor(driver, { useRooms: [kitchen, patio], useSpeakers: [deck], useGroups: [garden] });
  const first = await startConnected(driver, room(kitchen), [kitchenSpeaker]);
  const second = await startConnected(driver, groupTarget(garden), [lamp]);
  const third = await startWaiting(driver, speakerTarget(deck));
  return { user, kitchen, deck, garden, sessions: [first, second, third] };
}

test.describe('The player bar and Playing', () => {
  // Verifies: FR-PLAY-007 (Hidden origin)
  test('one session shows name, state, a link and Stop; a hidden session is absent', async ({
    page,
    driver,
  }) => {
    const { room: kitchen, user, session } = await kitchenSession(driver);
    // Another user's session in the Living room: not this user's to see.
    const living = await roomOf(driver, 'livingRoom', 'Living room');
    const right = await speakerOf(driver, SPEAKER_IDS.livingRoomRight, 'Living room right', { room: living });
    await startConnected(driver, room(living), [right]);
    await openAs(page, driver, user, '/rooms', 'playback');
    const bar = nowPlaying(page);
    await expect(bar.getByText(kitchen.name, { exact: true })).toBeVisible();
    await expect(bar.getByText('Playing', { exact: true })).toBeVisible();
    await expect(bar.getByText('Bluetooth', { exact: true })).toBeVisible();
    await expect(bar.getByRole('link').first()).toHaveAttribute('href', `/playback/${session?.id ?? SESSION_IDS.kitchen}`);
    await expect(bar.getByRole('button', { name: `Stop playback on ${kitchen.name}` })).toBeVisible();
    await expect(bar.getByText(living.name)).toHaveCount(0);
  });

  // Verifies: FR-PLAY-007 (Song of a phone), FR-APP-016, FR-PLAY-010
  test('the song of a phone shows on the room card, in the bar and on Playing until it disconnects', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const { room: kitchen, speaker, user, session } = await kitchenSession(driver);
    const phone = { sessionId: session?.id ?? SESSION_IDS.kitchen, node: speaker.node };
    await page.setViewportSize({ width: 1280, height: 800 });
    await openLiveOnStack(page, driver, user, '/rooms', 'playback');
    const bar = nowPlaying(page);
    const roomCard = placeCard(page, kitchen.name);
    await expect(bar.getByText('Bluetooth', { exact: true })).toBeVisible();

    await driver.setTrack(page, phone, { title: 'Glass Harbour', artist: 'Mock Duo' });
    await expect(roomCard.getByText('Glass Harbour', { exact: true })).toBeVisible();
    await expect(roomCard.getByText('Mock Duo', { exact: true })).toBeVisible();
    await expect(roomCard.locator('img')).toHaveCount(0);
    await expect(bar.getByText('Glass Harbour', { exact: true })).toBeVisible();
    await expect(bar.getByText('Mock Duo', { exact: true })).toBeVisible();
    await expect(bar.getByText('Bluetooth', { exact: true })).toHaveCount(0);

    // In-app links: a reload would reset the mock.
    await bar.getByRole('link').first().click();
    const player = playerOnPage(page);
    await expect(player.getByText('Glass Harbour', { exact: true })).toBeVisible();
    await expect(player.getByText('Mock Duo', { exact: true })).toBeVisible();
    // Playing is the player itself: the bar is gone there.
    await expect(sessionBar(page, kitchen.name)).toHaveCount(0);
    await driver.setTrack(page, phone, { title: 'Paper Moons' });
    await expect(player.getByText('Paper Moons', { exact: true })).toBeVisible();

    await driver.disconnectSource(page, phone);
    await expect(player.getByText('Phone disconnected', { exact: true })).toBeVisible();
    await expect(page.getByText('Paper Moons')).toHaveCount(0);
  });

  // Verifies: FR-PLAY-002, FR-PLAY-007, FR-PLAY-010, FR-AUDIO-021
  test('two rooms play: the buttons belong to the chosen one, and wait for a choice after its end', async ({ page, driver }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await installWriteHold(page);
    await openAs(page, driver, await actor(driver, {}), '/rooms', 'queue');
    await driver.setTrack(page, { sessionId: SESSION_IDS.kitchen, node: undefined }, { title: 'Glass Harbour' });
    const bar = nowPlaying(page);
    await rowEntry(page, 'Kitchen').click();
    await expect(sessionBar(page, 'Kitchen')).toContainText('Glass Harbour');
    await expect(bar.getByRole('button', { name: / on Patio$/ })).toHaveCount(0);
    await expect(bar.getByRole('slider', { name: 'Volume on Kitchen' })).toBeVisible();

    // A Stop that fails after the switch still reaches the user, with its place.
    await callMock(page, 'setFault', `/playback/sessions/${SESSION_IDS.kitchen}/stop`, { kind: 'network' });
    const release = await holdWritesUntilReleased(page);
    await bar.getByRole('button', { name: 'Stop playback on Kitchen' }).click();
    await rowEntry(page, 'Patio').click();
    await expect(sessionBar(page, 'Kitchen')).toHaveCount(0);
    await release();
    const failure = page.getByRole('alert').filter({ hasText: "We couldn't confirm that playback stopped." });
    await expect(failure).toContainText('Kitchen');
    await callMock(page, 'setFault', `/playback/sessions/${SESSION_IDS.kitchen}/stop`, null);
    // It stands in the bar with its own buttons until it is dismissed.
    await bar.getByRole('button', { name: 'Dismiss' }).click();
    await expect(failure).toHaveCount(0);
    await expect(bar.getByRole('slider', { name: 'Volume on Patio' })).toBeVisible();
    await bar.getByRole('button', { name: 'Pause playback on Patio' }).click();
    await expect(bar.getByRole('button', { name: 'Resume playback on Patio' })).toBeVisible();
    await expect(rowEntry(page, 'Kitchen')).toHaveAccessibleName('Kitchen: Glass Harbour, Playing');

    await bar.getByRole('button', { name: 'Stop playback on Patio' }).click();
    await expect(bar.getByRole('group', { name: 'Choose another playback' })).toBeFocused();
    await expect(bar.getByRole('button')).toHaveCount(1);
    await rowEntry(page, 'Kitchen').click();
    await expect(sessionBar(page, 'Kitchen')).toBeVisible();
  });

  // Verifies: FR-APP-013, NFR-APP-002
  test('pages reach behind the bars and their end scrolls clear of them', async ({ page, driver }) => {
    await openAs(page, driver, await actor(driver, {}), '/rooms', 'queue');
    await expect(rowEntry(page, 'Kitchen')).toBeVisible();
    for (const [width, height] of [[1280, 600], [390, 700]] as const) {
      await page.setViewportSize({ width, height });
      await settle(page);
      const main = page.locator('main');
      const top = async () => (await nowPlaying(page).boundingBox())!.y;
      const box = (await main.boundingBox())!;
      expect(Math.round(box.y + box.height), `main at ${width} px`).toBe(height);
      const last = main.getByRole('button').last();
      const bottom = async () => {
        const at = (await last.boundingBox())!;
        return at.y + at.height;
      };
      // The keyboard brings the last control clear of the bars, and so does the end of the page.
      await last.blur();
      await main.evaluate((element) => element.scrollTo(0, 0));
      expect(await bottom(), `starts below the bar at ${width} px`).toBeGreaterThan(await top());
      await last.focus();
      await expect.poll(async () => (await bottom()) <= (await top()), { message: `focus at ${width} px` }).toBe(true);
      await main.evaluate((element) => element.scrollTo(0, element.scrollHeight));
      await expect.poll(async () => (await bottom()) <= (await top()), { message: `end at ${width} px` }).toBe(true);
    }
  });

  // Verifies: NFR-APP-002 (Narrow viewport)
  test('hostile song names keep the layout and the Stop control at 320 px', async ({ page, driver }) => {
    const { room: kitchen, user, speaker } = await kitchenSession(driver);
    const phone = { sessionId: SESSION_IDS.kitchen, node: speaker.node };
    await page.setViewportSize({ width: 320, height: 700 });
    await openAs(page, driver, user, '/rooms', 'playback');
    const songs = [
      { title: 'W'.repeat(200), artist: 'M'.repeat(200) },
      { title: 'שיר בדיקה '.repeat(20).trim(), artist: 'فرقة الاختبار' },
      { title: '\u{1F3B5}\u{1F469}\u200D\u{1F3A4}'.repeat(40), artist: '\u{1F941}' },
    ];
    const stopIn = (scope: ReturnType<typeof nowPlaying>) =>
      scope.getByRole('button', { name: `Stop playback on ${kitchen.name}` });
    const check = async (label: string, control: ReturnType<typeof stopIn>) => {
      for (const song of songs) {
        await driver.setTrack(page, phone, song);
        await expect(page.locator('main').getByText(song.title).first()).toBeVisible();
        await settle(page);
        await expectNoHorizontalOverflow(page, label);
        const box = await control.boundingBox();
        expect(box, label).not.toBeNull();
        expect(box!.x, label).toBeGreaterThanOrEqual(0);
        expect(box!.x + box!.width, label).toBeLessThanOrEqual(320);
        expect(box!.width, label).toBeGreaterThanOrEqual(44);
      }
    };
    await check('rooms and bar', stopIn(nowPlaying(page)));
    await nowPlaying(page).getByRole('link').first().click();
    await expect(h1(page)).toHaveText(`Playback on ${kitchen.name}`);
    await check('session view', headerStop(page, kitchen.name));
  });
});

/** A switch fades the light and glides the deck: the shown playback is the one the h1 names. */
const shows = (page: Page, origin: string) => expect(h1(page)).toHaveText(`Playback on ${origin}`);

test.describe('Playing', () => {
  // Verifies: NFR-APP-002, FR-APP-016, FR-PLAY-010
  test('Back leaves Playing in one step after three switches, and the focus stays on the switcher', INTEGRATED, async ({ page, driver }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { user, kitchen, garden, deck } = await severalSessions(driver);
    await openAs(page, driver, user, '/speakers', 'playback-several');
    await showInBar(page, kitchen.name);
    await sessionBar(page, kitchen.name).getByRole('link').first().click();
    await shows(page, kitchen.name);
    for (const { name } of [garden, deck, garden]) {
      await placeOf(page, name).click();
      await shows(page, name);
      await expect(placeOf(page, name)).toBeFocused();
      await expect(placeOf(page, name)).toHaveAttribute('aria-current', 'true');
    }
    await page.goBack();
    await expect(page).toHaveURL(/\/speakers(\/|\?|$)/);
    // Page and bar show one choice.
    await expect(sessionBar(page, garden.name)).toBeVisible();
  });
});

test.describe('Playing on a phone', () => {
  test.use({ viewport: { width: 390, height: 700 }, hasTouch: true, isMobile: true });
  const PATIO = '/playback/0193a5f2-7c1e-7000-8000-000000000505';

  // Verifies: NFR-APP-002, FR-APP-016
  test('the player is one screen without scrolling, and all of it stays in reach with large text', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'mock scenario');
    await openAs(page, driver, driver.firstAdmin(), '/playback', 'queue');
    await expect(places(page)).toBeVisible();
    await placeOf(page, 'Patio').click();
    await shows(page, 'Patio');
    const main = page.locator('main');
    const controls = [
      placeOf(page, 'Patio'),
      main.locator('[data-card][data-middle]'),
      main.locator('[data-region="file-now-playing"]').getByText('Stadium Lights.m4a', { exact: true }),
      sheetKey(page, 'Speakers'),
      main.getByRole('button', { name: 'Previous file on Patio' }),
      main.getByRole('button', { name: 'Pause playback on Patio' }),
      main.getByRole('button', { name: 'Play next file on Patio' }),
      sheetKey(page, 'Queue'),
      main.locator('[data-region="volume"]'),
      headerStop(page, 'Patio'),
    ];
    for (const size of [{ width: 390, height: 700 }, { width: 360, height: 640 }]) {
      await page.setViewportSize(size);
      await settle(page);
      const nav = (await page.getByRole('navigation', { name: 'Main' }).boundingBox())!;
      const label = `${size.width}x${size.height}`;
      expect(await pageScroll(page), label).toBeLessThanOrEqual(0);
      for (const [index, control] of controls.entries()) {
        await expect(control, `${label}, control ${index}`).toBeInViewport({ ratio: 1 });
        const box = (await control.boundingBox())!;
        expect(box.y + box.height, `${label}, control ${index} above the navigation`).toBeLessThanOrEqual(nav.y);
      }
      expect((await main.locator('[data-card][data-middle]').boundingBox())!.width).toBeGreaterThanOrEqual(112);
      await expectNoHorizontalOverflow(page, label);
    }
    await page.evaluate(() => {
      document.documentElement.style.fontSize = '200%';
    });
    await expect.poll(() => pageScroll(page)).toBeGreaterThan(0);
    await expectNoHorizontalOverflow(page, 'text at 200%');
    for (const [index, control] of controls.entries()) {
      await control.scrollIntoViewIfNeeded();
      await expect(control, `200%, control ${index}`).toBeInViewport({ ratio: 0.99 });
    }
  });

  // Verifies: FR-APP-002, FR-PLAY-010, NFR-APP-002
  test('the player has no back row, is named by its place, and says once that its playback ended', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'mock scenario');
    await openAs(page, driver, driver.firstAdmin(), PATIO, 'queue');
    await shows(page, 'Patio');
    // "Now playing" is the bar, which Playing does not have.
    await expect(nowPlaying(page)).toHaveCount(0);
    await expect(page.locator('main').getByRole('region', { name: 'Playback on Patio' })).toBeVisible();
    await stop(page, driver, { room: { id: ROOM_IDS.patio, name: 'Patio' } });
    await expect(page.locator('[data-ended]')).toBeVisible();
    // The other playback goes on and is not shown by itself.
    await shows(page, 'Patio');
    await expect(placeOf(page, 'Kitchen')).not.toHaveAttribute('aria-current');
    // A notice would come with the next event, so give it the time.
    await page.waitForTimeout(500);
    await expect(page.getByText('Playback on Patio has ended.')).toHaveCount(0);
  });

  // Verifies: NFR-APP-002, FR-APP-016, FR-PLAY-010
  test('swipe, place button and arrow key choose the same places; a scroll the page makes chooses none', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'mock scenario');
    await openAs(page, driver, driver.firstAdmin(), '/playback', 'playback-several');
    await expect(places(page)).toBeVisible();
    const names = await places(page).getByRole('button').evaluateAll((all) => all.map((each) => each.textContent!.split(':')[0]!));
    const [first, second, third] = names as [string, string, string];
    const deck = page.locator('[data-cover-deck]');
    const middle = () =>
      deck.evaluate((strip) => {
        const centre = strip.getBoundingClientRect().left + strip.clientWidth / 2;
        return [...strip.children].findIndex((card) => {
          const box = card.getBoundingClientRect();
          return box.left <= centre && box.right >= centre;
        });
      });
    await placeOf(page, first).click();
    await shows(page, first);
    await expect.poll(middle).toBe(0);

    await drag(page, deck, -230, 0);
    await shows(page, second);
    await expect(placeOf(page, second)).toHaveAttribute('aria-current', 'true');
    // A press far away glides over the covers between without choosing them.
    await placeOf(page, third).click();
    await shows(page, third);
    await placeOf(page, first).click();
    await expect.poll(middle).toBe(0);
    await page.waitForTimeout(250);
    await shows(page, first);
    await page.keyboard.press('ArrowRight');
    await shows(page, second);
    await expect(placeOf(page, second)).toBeFocused();
    await expect.poll(middle).toBe(1);
    // Turned and scrolled by script, no finger: still the same playback.
    await page.setViewportSize({ width: 360, height: 640 });
    await deck.evaluate((strip) => strip.scrollTo({ left: 0, behavior: 'instant' }));
    await page.waitForTimeout(400);
    await shows(page, second);
    await expect(page).toHaveURL(/\/playback(\?|$)/);
  });

  // Verifies: NFR-APP-002
  test('pulling the deck down leaves Playing as Back does, a short pull does not', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'mock scenario');
    await openAs(page, driver, driver.firstAdmin(), '/speakers', 'playback');
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /^Playing/ }).click();
    await shows(page, 'Kitchen');
    const deck = page.locator('[data-cover-deck]');
    await drag(page, deck, 0, 70);
    await shows(page, 'Kitchen');
    await expect.poll(() => page.locator('[data-player]').evaluate((element) => element.style.translate)).toBe('');
    await drag(page, deck, 0, 190);
    await expect(page).toHaveURL(/\/speakers(\?|$)/);
  });

  // Verifies: NFR-APP-002, FR-AUDIO-014, FR-PLAY-007
  test('the sheets close by Escape, grip, pull and a tap beside, give the focus back and keep a running edit', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'mock scenario');
    await installWriteHold(page);
    await openAs(page, driver, driver.firstAdmin(), PATIO, 'queue');
    await shows(page, 'Patio');
    const closed = async (name: 'Speakers' | 'Queue') => {
      await expect(playerSheet(page, name)).toHaveCount(0);
      await expect(sheetKey(page, name)).toBeFocused();
    };
    const open = async (name: 'Speakers' | 'Queue') => {
      await sheetKey(page, name).tap();
      await expect(playerSheet(page, name)).toBeVisible();
      await settle(page);
      return playerSheet(page, name);
    };
    const speakers = await open('Speakers');
    await expect(speakers.getByRole('slider', { name: /^Session volume of Deck/ })).toBeVisible();
    await expect(speakers.getByText(/, since \d/)).toBeVisible();
    const box = (await speakers.boundingBox())!;
    expect(box.height).toBeLessThanOrEqual(700 * 0.76 + 1);
    await page.keyboard.press('Escape');
    await closed('Speakers');
    await (await open('Speakers')).getByRole('button', { name: 'Close' }).tap();
    await closed('Speakers');
    await open('Speakers');
    await page.touchscreen.tap(195, 30);
    await closed('Speakers');

    const queue = await open('Queue');
    const head = queue.locator('[data-sheet-head]');
    await drag(page, head, 0, 40);
    await expect(queue).toBeVisible();
    // Shuffle and Repeat stand at the head of the queue here.
    await expect(queue.getByRole('button', { name: /^Shuffle is off/ })).toBeVisible();
    await expect(queue.getByRole('button', { name: /^Repeat is off/ })).toBeVisible();
    await expect(queue.getByRole('row', { name: /Stadium Lights/ })).toBeInViewport();
    // An edit shows at once and stays while the sheet closes, opens again and closes before its answer.
    const release = await holdWritesUntilReleased(page);
    await queue.getByRole('button', { name: /^Actions for So What/ }).tap();
    await page.getByRole('menuitem', { name: 'Remove' }).tap();
    await expect(page.getByRole('menu')).toHaveCount(0);
    await drag(page, head, 0, 160);
    await closed('Queue');
    await open('Queue');
    await expect(queue.getByRole('row')).toHaveCount(5);
    await page.keyboard.press('Escape');
    await closed('Queue');
    await release();
    await expect(queue).toHaveCount(0);
    await open('Queue');
    await expect(queue.getByRole('row')).toHaveCount(5);
    await expect(queue.getByRole('row', { name: /So What/ })).toHaveCount(0);
  });
});

// Mock-only: the queue scenario has a file playback on Patio and a phone on Kitchen, which plays on the
// Kitchen speaker. The adds and take-outs on the real server are in integrated/playback.spec.ts.
test.describe('Places on Playing', () => {
  const row = (scope: Page | Locator, key: string) => scope.locator(`li[data-place="${key}"]`);
  const PATIO_SESSION = '/playback/0193a5f2-7c1e-7000-8000-000000000505';
  const ATTIC = `room:${ROOM_IDS.attic}`;
  const KITCHEN = `room:${ROOM_IDS.kitchen}`;

  // Verifies: FR-PLAY-013, FR-PLAY-005, NFR-APP-002
  test('by keyboard a place is added, one is taken over after asking and one is taken out, and the focus stays', async ({ page, driver }) => {
    test.skip(driver.kind !== 'mock', 'mock scenario');
    await openAs(page, driver, driver.firstAdmin(), PATIO_SESSION, 'queue');
    const main = page.locator('main');
    const press = async (button: Locator) => {
      await button.focus();
      await page.keyboard.press('Enter');
    };

    const attic = row(main, ATTIC);
    await press(attic.getByRole('button', { name: 'Add Attic' }));
    await expect(attic.getByRole('button', { name: 'Take Attic out' })).toBeFocused();
    const opener = attic.getByRole('button', { name: 'Attic', exact: true });
    await expect(row(main, `speaker:${ATTIC_SPEAKER_IDS.lamp}`)).toHaveCount(0);
    await press(opener);
    await expect(opener).toBeFocused();
    await expect(opener).toHaveAttribute('aria-expanded', 'true');
    await expect(row(main, `speaker:${ATTIC_SPEAKER_IDS.lamp}`).getByRole('slider', { name: /Attic lamp/ })).toBeVisible();

    const kitchen = row(main, KITCHEN);
    const take = kitchen.getByRole('button', { name: 'Add Kitchen' });
    await press(take);
    const question = page.getByRole('alertdialog', { name: 'Add Kitchen?' });
    await expect(question).toContainText('Playback on Kitchen ends.');
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(question).toHaveCount(0);
    await expect(take).toBeFocused();
    await expect(kitchen).toContainText('Plays Kitchen');
    await page.keyboard.press('Enter');
    await question.getByRole('button', { name: 'Add Kitchen' }).focus();
    await page.keyboard.press('Enter');
    await expect(kitchen.getByRole('button', { name: 'Take Kitchen out' })).toBeFocused();

    await press(attic.getByRole('button', { name: 'Take Attic out' }));
    await expect(attic.getByRole('button', { name: 'Add Attic' })).toBeFocused();
    await expect(row(main, `speaker:${ATTIC_SPEAKER_IDS.lamp}`).getByRole('slider')).toHaveCount(0);
  });

  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 700 }, hasTouch: true, isMobile: true });

    // Verifies: FR-PLAY-013, NFR-APP-002
    test('the speaker of the phone stays in and says why, and Escape closes only the question', async ({ page, driver }) => {
      test.skip(driver.kind !== 'mock', 'mock scenario');
      await openAs(page, driver, driver.firstAdmin(), sessionPath(undefined, SESSION_IDS.kitchen), 'queue');
      await sheetKey(page, 'Speakers').click();
      const sheet = playerSheet(page, 'Speakers');
      const own = row(sheet, KITCHEN);
      const takeOut = own.getByRole('button', { name: 'Take Kitchen out' });
      await expect(takeOut).toHaveAttribute('aria-disabled', 'true');
      await takeOut.focus();
      await page.keyboard.press('Enter');
      await expect(own).toContainText('The phone plays to this speaker, so it stays in. Stop the playback instead.');
      await expect(takeOut).toBeFocused();

      const add = row(sheet, `room:${ROOM_IDS.patio}`).getByRole('button', { name: 'Add Patio' });
      await add.focus();
      await page.keyboard.press('Enter');
      await expect(page.getByRole('alertdialog', { name: 'Add Patio?' })).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(page.getByRole('alertdialog')).toHaveCount(0);
      await expect(sheet).toBeVisible();
      await expect(add).toBeFocused();
    });
  });
});

// Every width of the design in both schemes, on the page and on both open sheets.
// Verifies: NFR-APP-002, FR-APP-016
test('Playing and its sheets pass axe at 360, 390, 900 and 1440 px', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenario');
  test.setTimeout(300_000);
  await openAs(page, driver, driver.firstAdmin(), '/playback', 'queue');
  await expect(places(page)).toBeVisible();
  await placeOf(page, 'Patio').click();
  await shows(page, 'Patio');
  const scan = async (label: string, scheme: 'light' | 'dark') => {
    await settle(page, scheme);
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
    expect(violations.map(({ id, nodes }) => ({ id, on: nodes.map((node) => [node.target, node.failureSummary]) })), label).toEqual([]);
    await expectNoHorizontalOverflow(page, label);
  };
  for (const scheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    for (const [width, height] of [[1440, 900], [900, 800], [390, 700], [360, 640]] as const) {
      await page.setViewportSize({ width, height });
      await scan(`Playing, ${scheme}, ${width} px`, scheme);
      if (width >= 768) continue;
      for (const name of ['Speakers', 'Queue'] as const) {
        await sheetKey(page, name).click();
        await expect(playerSheet(page, name)).toBeVisible();
        await scan(`${name} sheet, ${scheme}, ${width} px`, scheme);
        await page.keyboard.press('Escape');
        await expect(playerSheet(page, name)).toHaveCount(0);
      }
    }
  }
});

// Mock-only: the song, its cover and the phone's own pause come from the mock's phone. On the stack
// integrated/bluetooth-phone.spec.ts covers the same through the App API.
// Verifies: FR-AUDIO-023 (cover and controls of a phone), FR-APP-016
test('a phone shows its cover in the bar and obeys pause, resume and next', async ({ page, driver }) => {
  const { user } = await kitchenSession(driver);
  await openAs(page, driver, user, '/rooms', 'playback-cover');
  const bar = nowPlaying(page);
  const cover = bar.locator('img');
  await expect(bar.getByText('Glass Harbour')).toBeVisible();
  // Decoded by the browser, so the content security policy and the media type let it through.
  await expect.poll(() => cover.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
  const first = await cover.getAttribute('src');
  // The card of its room wears the same cover.
  await expect(placeCard(page, 'Kitchen').locator('img')).toHaveAttribute('src', first!);
  // The bar shows the wish at once (ADR 0145), so wait for the phone too: it obeys only after the answer, and a
  // resume still on its way would undo the pause made on the phone below.
  const phoneIs = (status: string) =>
    expect
      .poll(async () => (await callMock<{ playbackSessions: { id: string; sourceStatus: string }[] }>(page, 'getState')).playbackSessions.find(({ id }) => id === SESSION_IDS.kitchen)?.sourceStatus)
      .toBe(status);
  await bar.getByRole('button', { name: /^Pause / }).click();
  await phoneIs('paused');
  await bar.getByRole('button', { name: /^Resume / }).click();
  await expect(bar.getByRole('button', { name: /^Pause / })).toBeVisible();
  await phoneIs('connected');
  await callMock(page, 'setBluetoothPlayback', SESSION_IDS.kitchen, 'paused');
  await expect(bar.getByRole('button', { name: /^Resume / })).toBeVisible();
  await bar.getByRole('button', { name: /^Next / }).click();
  await expect(bar.getByText('Glass Harbour')).toHaveCount(0);
  await expect.poll(async () => (await cover.count()) === 1 && (await cover.getAttribute('src')) !== first).toBe(true);
  await expectScreenPasses(page, 'bar, a phone with cover and controls');
});

// Mock-only, as above.
// Verifies: FR-AUDIO-023, FR-APP-016, FR-APP-006 (the player of a phone, and a phone that does not react)
test('the player of a phone shows the cover, obeys its keys and says when the phone does not react', async ({ page, driver }) => {
  const { user } = await kitchenSession(driver);
  await openAs(page, driver, user, sessionPath(undefined, SESSION_IDS.kitchen), 'playback-cover');
  const player = playerOnPage(page);
  const cover = page.locator('[data-player] img').first();
  const key = (name: string) => player.getByRole('button', { name: `${name} on Kitchen`, exact: true });
  await expect(player.getByText('Glass Harbour', { exact: true })).toBeVisible();
  await expect.poll(() => cover.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
  const first = await cover.getAttribute('src');
  await key('Pause playback').click();
  await expect(key('Resume playback')).toBeVisible();
  // The level of its speaker goes on being offered, and the row does not claim to play.
  await expect(page.locator('main').getByRole('list', { name: 'Speakers' })).toContainText('Paused');
  await key('Resume playback').click();
  await expect(key('Pause playback')).toBeVisible();
  // A phone has songs, not files.
  await key('Next song').click();
  await expect(player.getByText('Glass Harbour', { exact: true })).toHaveCount(0);
  await expect.poll(async () => (await cover.count()) === 1 && (await cover.getAttribute('src')) !== first).toBe(true);

  await callMock(page, 'setBluetoothPhone', SESSION_IDS.kitchen, { mode: 'silent', timeoutMs: 200 });
  await key('Pause playback').click();
  await expect(player.getByText('The phone did not react in time.')).toBeVisible();
  await expect(key('Pause playback'), 'the state is still the phone\'s').toBeVisible();
});

// One merged pass over the play sheet, the session view and the bar; one page load per state (ADR 0094).
// Verifies: NFR-APP-002 (Narrow viewport)
test('the play sheet, session view and bar pass axe, overflow and targets', async ({ page, driver }) => {
  test.setTimeout(600_000);
  const desktop = () => page.setViewportSize({ width: 1280, height: 800 });

  // The play sheet with skipped members.
  const attic = await roomOf(driver, 'attic', 'Attic');
  const lamp = await speakerOf(driver, MORE_SPEAKER_IDS.atticLamp, 'Attic lamp', { room: attic });
  const radio = await speakerOf(driver, MORE_SPEAKER_IDS.atticRadio, 'Attic radio', { room: attic, online: false });
  const garden = await groupOf(driver, 'garden', 'Garden', [lamp, radio]);
  const gardenUser = await actor(driver, { useGroups: [garden] });
  await desktop();
  await openAs(page, driver, gardenUser, `/speaker-groups/${garden.id}/play`, 'playback');
  await expect(playSheet(page, `Play on ${garden.name}`).getByText(/Offline, will be skipped/)).toBeVisible();
  await expectScreenPasses(page, 'play sheet');

  // The play sheet with a refused start.
  const { room: kitchen, speaker } = await kitchenWorld(driver);
  const left = await speakerOf(driver, SPEAKER_IDS.livingRoomLeft, 'Living room left', { online: false });
  const weekend = await groupOf(driver, 'weekend', 'Weekend', [speaker, left]);
  await startConnected(driver, room(kitchen), [speaker]);
  const weekendUser = await actor(driver, { useRooms: [kitchen], useGroups: [weekend] });
  await desktop();
  await openAs(page, driver, weekendUser, `/speaker-groups/${weekend.id}/play`, 'playback');
  const sheet = playSheet(page, `Play on ${weekend.name}`);
  await startWithBluetooth(sheet);
  await expect(sheet.getByRole('link', { name: 'Open that playback' })).toBeVisible();
  await expectScreenPasses(page, 'play sheet, busy');

  // The session view of a connected room with volume, then the ended view.
  const connected = await kitchenSession(driver);
  await desktop();
  await openAs(page, driver, connected.user, sessionPath(connected.session, SESSION_IDS.kitchen), 'playback');
  await expect(masterSlider(page)).toBeVisible();
  await expectScreenPasses(page, 'session view, connected');
  await stop(page, driver, { room: connected.room }, connected.session);
  await expect(page.getByRole('link', { name: 'Play again' })).toBeVisible();
  await expectScreenPasses(page, 'session view, ended');

  // The session view waiting for a phone with the pairing card.
  const deck = await deckSession(driver);
  await desktop();
  await openAs(page, driver, deck.user, sessionPath(deck.session, SESSION_IDS.deck), 'playback-bluetooth');
  await requestPairing(page);
  await expect(page.getByRole('region', { name: 'Pair your phone' })).toBeVisible();
  await expectScreenPasses(page, 'session view, waiting with pairing');

  // Playing and the bar with several sessions.
  const several = await severalSessions(driver);
  await desktop();
  await openAs(page, driver, several.user, '/playback', 'playback-several');
  await expect(page.locator('main').getByRole('group', { name: 'Everything that plays' }).getByRole('button')).toHaveCount(3);
  await expectScreenPasses(page, 'Playing, several playbacks');
  await desktop();
  await openAs(page, driver, several.user, '/rooms', 'playback-several');
  await expect(nowPlaying(page).getByRole('group', { name: 'Everything that plays' }).getByRole('button')).toHaveCount(3);
  await expectScreenPasses(page, 'bar, several sessions');
});
