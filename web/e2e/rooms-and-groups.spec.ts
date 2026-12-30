import type { Locator, Page } from '@playwright/test';
import { wavBytes } from './audioFixtures';
import { settle } from './axe';
import { expect, test } from './driver/fixtures';
import type { Driver, TestUser } from './driver/types';
import { fieldByLabel, LAYOUT_TIMEOUT_MS } from './helpers';
import { callMock } from './live';
import { playSheet, startWithBluetooth } from './playbackHelpers';
import {
  actor,
  ATTIC_SPEAKER_IDS,
  chooseSpeaker,
  expectToast,
  groupOf,
  mainHeading,
  memberRow,
  navigateTo,
  openAs,
  openCreate,
  openDialog,
  openLiveOnStack,
  pickerDialog,
  placeCard,
  ROOM_IDS,
  roomOf,
  speakerOf,
  SPEAKER_IDS,
  uniqueName,
} from './roomHelpers';

// Browser tests of the rooms and speaker groups screens (CD4, web/design/flows/rooms-and-groups.md,
// "Acceptance hooks") on the contract mock and (tests tagged @integrated) on the real stack with
// node-sim speakers made through the driver (docs/integration.md). Not run in a browser, by design:
// - FR-PLAY-003 "Session cannot be ended; Removal races with a start": server side (the screens only
//   show the outcome; E10).
// - FR-PLAY-003 "Removing a member ends the group session": the removal and its warning belong to the
//   speaker screens (SK-21, SK-22, covered in speakers.spec.ts); the members section re-reads
//   after every change (covered by "Move a speaker ..." below).
// - FR-PERM-007 "Removing one source of inherited Use preserves other grants": the effect is server side;
//   only the consequence text of the removal dialog is checked.
// - FR-ROOM-009 / FR-GRP-003 "A separate session continues" beyond the wording: the test confirms it by
//   the group still playing afterwards.
// Mock-only (no tag): injected App API faults the real server gives no way to provoke (internal_error on
// room creation; forbidden on room creation, speaker-group creation and the speaker-screen room change;
// validation_failed on that room change; the refused and stale member changes of a room and a group).

const INTEGRATED = { tag: '@integrated' };

// Every session a test starts on the stack is stopped when the test ends, also when it fails (the
// stack is shared). A session that the test already stopped or deleted answers 404, which is ignored.
const cleanups: Array<() => Promise<unknown>> = [];
test.afterEach(async () => {
  for (const cleanup of cleanups.splice(0).reverse()) {
    await cleanup().catch(() => undefined);
  }
});

const open = (page: Page, driver: Driver, user: TestUser, path: string, scenario: string) =>
  openAs(page, driver, user, path, scenario);

interface PlayingRoom {
  readonly name: string;
  readonly song: string;
}

/** Two rooms that play a file each, made while Home is open. */
async function twoSongs(page: Page, driver: Driver): Promise<readonly [PlayingRoom, PlayingRoom]> {
  if (driver.kind === 'mock') {
    // Patio plays its queue in this scenario; Attic joins with a song of its own.
    const song = 'Paper Lanterns';
    const libraryId = await page.evaluate(async () => {
      const { items } = (await (await fetch('/api/v1/libraries')).json()) as { items: { id: string }[] };
      return items[0]!.id;
    });
    const [itemId] = await callMock<string[]>(page, 'addLibraryEntries', libraryId, null, [
      { name: 'lanterns.wav', type: 'file', supported: true, title: song },
    ]);
    const status = await page.evaluate(
      async (body) =>
        (await fetch('/api/v1/playback/sessions', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        })).status,
      { target: { kind: 'room', id: ROOM_IDS.attic }, source: { kind: 'file', libraryId, itemId } },
    );
    expect(status).toBe(201);
    return [{ name: 'Attic', song }, { name: 'Patio', song: 'Stadium Lights' }];
  }
  const library = await driver.createLibrary({ name: 'Two songs', source: 'server', published: true });
  const made: PlayingRoom[] = [];
  for (const name of ['North', 'South']) {
    const room = await driver.createRoom({ name });
    await speakerOf(driver, SPEAKER_IDS.kitchen, name, { room });
    const file = `${name} song.wav`;
    expect((await driver.uploadLibraryFile(library, undefined, file, wavBytes(44_100 * 20, 0, { channels: 1, sampleRate: 44_100 }))).status).toBe(201);
    const playback = await driver.startFilePlayback({ kind: 'room', room }, { library, path: [file] });
    cleanups.push(() => driver.stopPlayback(playback));
    made.push({ name: room.name, song: `${name} song` });
  }
  return [made[0]!, made[1]!];
}

// Anna (`rooms`): Use only on Kitchen (playing); Manage on Patio (Deck), Study (empty) and Attic (Attic
// lamp online, Attic radio offline); the Living room is hidden from her.

test.describe('Rooms list and creation', () => {
  // Verifies: FR-ROOM-004 (Room Use shows all members, including offline ones)
  // Verifies: FR-ROOM-005 (Controls follow administrator status and Manage)
  // Verifies: FR-APP-002 (Standard user navigation)
  // Verifies: FR-PERM-004 (Hidden item looks absent)
  test('a standard user sees only permitted rooms, with no Create room control', async ({
    page,
    driver,
  }) => {
    const kitchen = await roomOf(driver, 'kitchen', 'Kitchen');
    const patio = await roomOf(driver, 'patio', 'Patio');
    const study = await roomOf(driver, 'study', 'Study');
    const attic = await roomOf(driver, 'attic', 'Attic');
    const living = await roomOf(driver, 'livingRoom', 'Living room');
    const kitchenSpeaker = await speakerOf(driver, SPEAKER_IDS.kitchen, 'Kitchen', { room: kitchen });
    const user = await actor(driver, { useRooms: [kitchen], manageRooms: [patio, study, attic] });

    expect(kitchenSpeaker.id).not.toBe('');
    await open(page, driver, user, '/rooms', 'rooms');
    await expect(mainHeading(page)).toHaveText('Home');
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Home' })).toBeVisible();
    for (const room of [kitchen, patio, study, attic]) {
      await expect(placeCard(page, room.name)).toBeVisible();
    }
    await expect(page.getByRole('link', { name: living.name, exact: true })).toHaveCount(0);
    // Only an administrator creates a room.
    const create = page.getByRole('button', { name: 'Create', exact: true });
    if ((await create.count()) > 0) {
      await create.click();
      await expect(page.getByRole('menuitem')).toHaveText(['Speaker group']);
      await page.keyboard.press('Escape');
    }
    await expect(placeCard(page, kitchen.name).getByRole('button', { name: `Stop playback on ${kitchen.name}` })).toBeVisible();
  });

  // Verifies: FR-ROOM-001 (Administrator creates a room)
  // Verifies: FR-APP-002 (Administrator navigation)
  test('an administrator creates a room and lands on it', INTEGRATED, async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await open(page, driver, admin, '/rooms', 'rooms-admin-empty');
    const name = uniqueName('Office');
    const dialog = await openCreate(page, 'Room');
    await fieldByLabel(dialog, 'Name').fill(name);
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expectToast(page, `Room ${name} created.`);
    await expect(mainHeading(page)).toHaveText(name);
    await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]+/);
    await expect(page.getByText('No speakers in this room yet.')).toBeVisible();
  });

  // Verifies: DR-ROOM-001, FR-ROOM-001, FR-ROOM-002 (a room's symbol: suggested from the name, chosen, shown on its card, back to the suggestion; ADR 0118)
  test('a room keeps the suggested symbol, takes a chosen one onto its card and goes back to the suggestion', INTEGRATED, async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await open(page, driver, admin, '/rooms', 'rooms-admin-empty');
    const name = uniqueName('Office ');
    const symbolBesideName = (symbol: string) => placeCard(page, name).locator(`h2 a [data-symbol="${symbol}"]`);
    const saveSymbol = async (choose: (dialog: Locator) => Promise<void>) => {
      await page.getByRole('button', { name: 'Edit details' }).click();
      const dialog = openDialog(page, 'Edit details');
      await choose(dialog);
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expectToast(page, `Details of ${name} saved.`);
      await navigateTo(page, 'Home');
    };

    const create = await openCreate(page, 'Room');
    await fieldByLabel(create, 'Name').fill(name);
    const symbols = create.getByRole('radiogroup', { name: 'Symbol' });
    await expect(symbols.getByRole('radio')).toHaveCount(24);
    await expect(create.getByText('Suggested from the name: Desk.')).toBeVisible();
    await create.getByRole('button', { name: 'Create', exact: true }).click();
    await expectToast(page, `Room ${name} created.`);
    await expect(mainHeading(page)).toHaveText(name);

    await saveSymbol(async (dialog) => {
      await expect(dialog.getByText('Suggested from the name: Desk.')).toBeVisible();
      // React Aria hides the input; the tile is its label.
      await dialog.locator('label').filter({ has: page.getByRole('radio', { name: 'Sun' }) }).click();
      await expect(dialog.getByRole('radio', { name: 'Sun' })).toBeChecked();
      await expect(dialog.getByText('Chosen: Sun.')).toBeVisible();
    });
    await expect(symbolBesideName('sun')).toBeVisible();
    // The picture of the card is the hills of the room, not its symbol (ADR 0144).
    await expect(placeCard(page, name).locator('[data-session-cover] [data-place-hills]')).toBeVisible();
    await expect(placeCard(page, name).locator('[data-session-cover] [data-symbol]')).toHaveCount(0);

    await placeCard(page, name).getByRole('link', { name, exact: true }).click();
    await expect(mainHeading(page)).toHaveText(name);
    await saveSymbol(async (dialog) => {
      await expect(dialog.getByRole('radio', { name: 'Sun' })).toBeChecked();
      await dialog.getByRole('button', { name: 'Use the suggestion' }).click();
      await expect(dialog.getByText('Suggested from the name: Desk.')).toBeVisible();
    });
    await expect(symbolBesideName('desk')).toBeVisible();
  });

  // Verifies: FR-PLAY-010, FR-AUDIO-017, FR-PLAY-007 (two rooms play their own song; a card controls only its own)
  // Verifies: FR-APP-016, NFR-APP-002 (the hills of a place move only while it sounds, never under reduced motion)
  test('two rooms play different songs and each card controls only its own', INTEGRATED, async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await openLiveOnStack(page, driver, admin, '/rooms', 'queue');
    await expect(mainHeading(page)).toHaveText('Home');
    const [one, two] = await twoSongs(page, driver);
    const [first, second] = [placeCard(page, one.name), placeCard(page, two.name)];
    await expect(first).toContainText(one.song);
    await expect(second).toContainText(two.song);
    await expect(first).not.toContainText(two.song);
    const hills = (card: Locator) => card.locator('[data-place-hills]');
    const running = (card: Locator) => () =>
      hills(card).evaluate((svg) => svg.getAnimations({ subtree: true }).filter(({ playState }) => playState === 'running').length);
    await expect(hills(first)).toHaveAttribute('data-active');
    await expect.poll(running(first)).toBeGreaterThan(0);

    await first.getByRole('button', { name: `Pause playback on ${one.name}` }).click();
    await expect(first.getByRole('button', { name: `Resume playback on ${one.name}` })).toBeVisible();
    await expect(second.getByRole('button', { name: `Pause playback on ${two.name}` })).toBeVisible();
    await expect(hills(first)).not.toHaveAttribute('data-active');
    await expect.poll(running(first)).toBe(0);
    await expect(hills(second)).toHaveAttribute('data-active');
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await expect.poll(running(second)).toBe(0);
    await page.emulateMedia({ reducedMotion: 'no-preference' });

    await first.getByRole('button', { name: `Stop playback on ${one.name}` }).click();
    await expect(first.getByRole('button', { name: `Play here: ${one.name}` })).toBeVisible();
    await expect(first.getByRole('link', { name: one.name, exact: true })).toBeFocused();
    await expect(second).toContainText(two.song);
    await expect(second.getByRole('button', { name: `Pause playback on ${two.name}` })).toBeVisible();
  });

  // Verifies: FR-APP-016, FR-PLAY-010 (the side pane shows the chosen playback; the cover opens its own)
  test('the chosen playback stands beside the cards on a wide window only', async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await page.setViewportSize({ width: 1440, height: 900 });
    await open(page, driver, admin, '/rooms', 'queue');
    const pane = page.getByRole('complementary', { name: /^Song and queue of/ });
    await page.getByRole('group', { name: 'Everything that plays' }).getByRole('button', { name: /^Patio/ }).click();
    await expect(pane).toHaveAccessibleName('Song and queue of Patio');
    await expect(placeCard(page, 'Patio')).toHaveAttribute('data-chosen');
    await expect(placeCard(page, 'Kitchen')).not.toHaveAttribute('data-chosen');
    await page.setViewportSize({ width: 1180, height: 900 });
    await expect(pane).toHaveCount(0);
    await placeCard(page, 'Kitchen').getByRole('link', { name: 'Open playback on Kitchen' }).click();
    await expect(page).toHaveURL(/\/playback\/[0-9a-f-]+$/);
  });

  // Verifies: FR-APP-002 (equal card heights per row, whatever plays; nothing of a title is cut)
  test('cards in one row share one height and end in one line', async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await open(page, driver, admin, '/rooms', 'rooms-admin');
    const cards = page.locator('[data-place-card]');
    for (const width of [1000, 1600]) {
      await page.setViewportSize({ width, height: 900 });
      await expect(cards.first()).toBeVisible();
      await settle(page);
      const boxes = await cards.evaluateAll((els) => els.map((el) => {
        const box = el.getBoundingClientRect();
        const foot = el.querySelector('button[aria-label^="Play"], [class*="_foot_"] > [class*="_volume_"]')?.getBoundingClientRect();
        const clipped = Array.from(el.querySelectorAll('p, h2 span')).some((text) => text.scrollWidth > text.clientWidth + 1 && getComputedStyle(text).overflow !== 'visible');
        return { top: Math.round(box.top), height: box.height, middle: foot ? foot.top + foot.height / 2 : null, clipped };
      }));
      const rows = new Map<number, typeof boxes>();
      for (const box of boxes) rows.set(box.top, [...(rows.get(box.top) ?? []), box]);
      expect([...rows.values()].some((row) => row.length > 1)).toBe(true);
      for (const row of rows.values()) {
        for (const box of row) {
          expect(box.clipped).toBe(false);
          expect(Math.abs(box.height - row[0]!.height)).toBeLessThan(1);
        }
        const middles = row.flatMap(({ middle }) => (middle === null ? [] : [middle]));
        if (middles.length > 1) expect(Math.max(...middles) - Math.min(...middles)).toBeLessThanOrEqual(2);
      }
    }
  });
});

test.describe('Speakers in rooms', () => {
  // Verifies: FR-ROOM-008 (Move a speaker into a room from the room view)
  // Verifies: FR-ROOM-008 (Both views enforce the same Manage rule)
  // Verifies: NFR-GRP-001 (Concurrent membership changes are both kept)
  test('Add speakers offers only manageable speakers and moves one into the room', async ({
    page,
    driver,
  }) => {
    const study = await roomOf(driver, 'study', 'Study');
    const patio = await roomOf(driver, 'patio', 'Patio');
    const kitchen = await roomOf(driver, 'kitchen', 'Kitchen');
    const living = await roomOf(driver, 'livingRoom', 'Living room');
    const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck', { room: patio });
    const kitchenSpeaker = await speakerOf(driver, SPEAKER_IDS.kitchen, 'Kitchen', { room: kitchen });
    const right = await speakerOf(driver, SPEAKER_IDS.livingRoomRight, 'Living room right', { room: living });
    const user = await actor(driver, {
      manageRooms: [study, patio],
      useRooms: [kitchen],
      manageSpeakers: [deck],
      useSpeakers: [right],
    });
    await open(page, driver, user, `/rooms/${study.id}`, 'rooms');
    await expect(page.getByText('No speakers in this room yet.')).toBeVisible();
    await page.getByRole('button', { name: 'Add speakers' }).click();
    const dialog = pickerDialog(page, `Add speakers to ${study.name}`);
    await expect(dialog.getByRole('checkbox', { name: new RegExp(deck.name) })).toBeVisible();
    // Use only (no Manage), or in a room the user cannot manage: not offered.
    await expect(dialog.getByRole('checkbox', { name: new RegExp(right.name) })).toHaveCount(0);
    await expect(dialog.getByRole('checkbox', { name: new RegExp(kitchenSpeaker.name) })).toHaveCount(0);
    await chooseSpeaker(dialog, deck.name);
    await dialog.getByRole('button', { name: `Add ${deck.name}` }).click();
    await expectToast(page, `${deck.name} moved from ${patio.name} to ${study.name}.`);
    await expect(memberRow(page, deck.name)).toBeVisible();
    await expect(page.getByRole('region', { name: 'Speakers' }).getByRole('listitem')).toHaveCount(1);
  });
});

test.describe('A room and what stands on its page', () => {
  // Verifies: FR-PLAY-001, FR-AUDIO-009, FR-PLAY-008, FR-ROOM-009, NFR-APP-002 (A place from start to end)
  test('a place from start to end: play, level, stop, edit, delete, Home', INTEGRATED, async ({ page, driver }) => {
    const attic = await roomOf(driver, 'attic', 'Attic');
    const lamp = await speakerOf(driver, ATTIC_SPEAKER_IDS.lamp, 'Attic lamp', { room: attic });
    const admin = await actor(driver, { role: 'admin' });
    await openLiveOnStack(page, driver, admin, '/rooms', 'rooms-admin');
    const openRoom = async () => {
      await placeCard(page, attic.name).getByRole('link', { name: attic.name, exact: true }).click();
      await expect(mainHeading(page)).toHaveText(attic.name);
    };
    await openRoom();
    const hero = page.getByRole('region', { name: attic.name, exact: true });
    await hero.getByRole('button', { name: `Play here: ${attic.name}` }).click();
    await startWithBluetooth(playSheet(page, `Play on ${attic.name}`));
    await expect(page).toHaveURL(/\/playback\/[0-9a-f-]{36}$/);

    await navigateTo(page, 'Home');
    await openRoom();
    const level = page.getByRole('region', { name: 'Speakers' }).getByRole('slider', { name: `Session volume of ${lamp.name}` });
    const before = Number(await level.inputValue());
    await level.focus();
    await page.keyboard.press('PageDown');
    await expect(level).toHaveValue(String(before - 10));

    await hero.getByRole('button', { name: `Stop playback on ${attic.name}`, exact: true }).click();
    // What was played last is offered once more.
    await expect(hero.getByRole('button', { name: new RegExp(`^Play .*${attic.name}`) })).toBeVisible();
    await expect(mainHeading(page)).toBeFocused();
    await expect(level).toHaveCount(0);

    await hero.getByRole('button', { name: 'Edit details' }).click();
    await openDialog(page, 'Edit details').getByRole('button', { name: 'Delete room' }).click();
    const confirmation = openDialog(page, `Delete room ${attic.name}?`);
    await expect(openDialog(page, 'Edit details')).toHaveCount(0);
    await confirmation.getByRole('button', { name: 'Delete room' }).click();
    // First of all: a toast is gone after six seconds, which a slow host needs for the rest.
    await expectToast(page, `Room ${attic.name} deleted.`);
    await expect(page).toHaveURL(/\/rooms$/);
    await expect(mainHeading(page)).toHaveText('Home');
    await expect(mainHeading(page)).toBeFocused();
    await expect(placeCard(page, attic.name)).toHaveCount(0);
  });

  // Mock-only: the seeded covers.
  // Verifies: NFR-APP-002, FR-APP-016 (nothing is cut and every control can be hit, from a phone to a wide window)
  test('the head of a room keeps its song whole and its controls apart at every width', async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await open(page, driver, admin, `/rooms/${ROOM_IDS.patio}`, 'queue-covers');
    const hero = page.getByRole('region', { name: 'Patio', exact: true });
    await expect(hero.getByRole('link', { name: 'Morning Light' })).toBeVisible();
    for (const width of [320, 390, 768, 1180, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await expect(async () => {
        const found = await hero.evaluate((element) => {
          const frame = element.getBoundingClientRect();
          const parts = Array.from(element.querySelectorAll('button, [role="slider"], h1, a')).map((part) => {
            const box = part.getBoundingClientRect();
            return { name: part.getAttribute('aria-label') ?? part.textContent, isButton: part.tagName === 'BUTTON', box };
          });
          return {
            outside: parts.filter(({ box }) => box.left < frame.left - 1 || box.right > frame.right + 1).map(({ name }) => name),
            small: parts.filter(({ isButton, box }) => isButton && (box.width < 44 || box.height < 44)).map(({ name }) => name),
            overlaps: parts.flatMap((one, index) =>
              parts.slice(index + 1).filter(({ isButton, box }) =>
                isButton && one.isButton && one.box.left < box.right - 1 && box.left < one.box.right - 1 && one.box.top < box.bottom - 1 && box.top < one.box.bottom - 1,
              ).map((other) => `${one.name} on ${other.name}`),
            ),
            cut: Array.from(element.querySelectorAll('h1 span, a, p')).filter((text) => text.scrollWidth > text.clientWidth + 1 && getComputedStyle(text).overflow !== 'visible').length,
            page: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          };
        });
        expect(found).toEqual({ outside: [], small: [], overlaps: [], cut: 0, page: 0 });
      }, `at ${width} px`).toPass({ timeout: LAYOUT_TIMEOUT_MS });
    }
  });

  // Mock-only: the seeded playing room.
  // Verifies: FR-PLAY-010 (a card's Stop stands with Play, above the volume, D-266)
  test('a playing card keeps Stop beside or under Play and off its volume, from a phone to a wide window', async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await open(page, driver, admin, '/rooms', 'queue-covers');
    const card = placeCard(page, 'Patio');
    const stop = card.getByRole('button', { name: 'Stop playback on Patio' });
    const play = card.getByRole('button', { name: /^(Pause|Resume) playback on Patio/ });
    for (const width of [320, 390, 768, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await expect(async () => {
        const boxes = await Promise.all(
          [card, stop, play, card.locator('[class*="_volume_"]').first()].map((part) => part.boundingBox()),
        );
        const [frame, stopBox, playBox, volumeBox] = [boxes[0]!, boxes[1]!, boxes[2]!, boxes[3]!];
        const isLeft = stopBox.x + stopBox.width + 4 <= playBox.x;
        const isUnder = playBox.y + playBox.height + 4 <= stopBox.y;
        expect(width === 320 ? isUnder : isLeft).toBe(true);
        expect(stopBox.y + stopBox.height).toBeLessThanOrEqual(volumeBox.y);
        expect(playBox.x + playBox.width).toBeLessThanOrEqual(frame.x + frame.width);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
      }, `at ${width} px`).toPass({ timeout: LAYOUT_TIMEOUT_MS });
    }
  });

  // Mock-only: the seeded plan of the Attic.
  // Verifies: FR-ROOM-010 (the plan is seen on the room's page and opens from there)
  test('the floor plan stands beside the speakers and opens', async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    await page.setViewportSize({ width: 1440, height: 900 });
    await open(page, driver, admin, `/rooms/${ROOM_IDS.attic}`, 'room-plan');
    const plan = page.getByRole('region', { name: 'Room plan' });
    await expect(plan.getByRole('link', { name: 'Room plan', exact: true })).toHaveAccessibleDescription(/^Plan of Attic/);
    const speakers = page.getByRole('region', { name: 'Speakers' });
    const [left, right] = [await speakers.boundingBox(), await plan.boundingBox()];
    expect(Math.abs(left!.y - right!.y)).toBeLessThanOrEqual(2);
    expect(right!.x).toBeGreaterThan(left!.x + left!.width);
    await plan.getByRole('link', { name: 'Room plan', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/rooms/${ROOM_IDS.attic}/plan$`));
  });
});

test.describe('Speaker groups list and creation', () => {
  // Verifies: FR-GRP-001 (Administrator creates a group)
  // Verifies: FR-GRP-001 (Only an administrator can create an empty group)
  test('an administrator creates a speaker group without members', async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    // The old address of the list leads Home.
    await open(page, driver, admin, '/speaker-groups', 'speaker-groups-admin');
    await expect(page).toHaveURL(/\/rooms(\?|$)/);
    const name = uniqueName('Kitchen mix');
    const dialog = await openCreate(page, 'Speaker group');
    await fieldByLabel(dialog, 'Name').fill(name);
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expectToast(page, `Speaker group ${name} created.`);
    await expect(mainHeading(page)).toHaveText(name);
    await expect(page.getByText('No speakers in this speaker group yet.')).toBeVisible();
  });

  // Verifies: FR-APP-002, FR-GRP-005 (a speaker group is a card on Home beside the rooms; its name opens its members)
  test('a speaker group stands on Home and its name opens its speakers', async ({ page, driver }) => {
    const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck');
    const party = await groupOf(driver, 'party', 'Party', [deck]);
    const admin = await actor(driver, { role: 'admin' });
    await open(page, driver, admin, '/rooms', 'speaker-groups-admin');
    await page.getByRole('searchbox', { name: 'Search' }).fill(party.name);
    await expect(page.locator('[data-place-card]')).toHaveCount(1);
    await placeCard(page, party.name).getByRole('link', { name: party.name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/speaker-groups/${party.id}$`));
    await expect(memberRow(page, deck.name)).toBeVisible();
    await page.getByRole('link', { name: 'Back to Home' }).click();
    await expect(placeCard(page, party.name)).toBeVisible();
  });
});

test.describe('Speakers in speaker groups', () => {
  // Verifies: FR-GRP-005 (Manager adds a speaker)
  // Verifies: NFR-GRP-001 (Concurrent membership changes are both kept)
  test('a manager adds a speaker and the returned member list is shown', async ({ page, driver }) => {
    const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck');
    const lamp = await speakerOf(driver, ATTIC_SPEAKER_IDS.lamp, 'Attic lamp');
    const radio = await speakerOf(driver, ATTIC_SPEAKER_IDS.radio, 'Attic radio');
    const party = await groupOf(driver, 'party', 'Party', [deck, lamp]);
    const user = await actor(driver, { manageGroups: [party], manageSpeakers: [deck, lamp, radio] });
    await open(page, driver, user, `/speaker-groups/${party.id}`, 'speaker-groups');
    await page.getByRole('button', { name: 'Add speakers' }).click();
    const dialog = pickerDialog(page, `Add speakers to ${party.name}`);
    await expect(dialog.getByRole('checkbox', { name: new RegExp(deck.name) })).toHaveCount(0);
    await chooseSpeaker(dialog, radio.name);
    await dialog.getByRole('button', { name: `Add ${radio.name}` }).click();
    await expectToast(page, `${radio.name} added to ${party.name}.`);
    const members = page.getByRole('region', { name: 'Speakers' }).getByRole('listitem');
    await expect(members.filter({ hasText: radio.name })).toBeVisible();
    await expect(members).toHaveCount(3);
  });
});
