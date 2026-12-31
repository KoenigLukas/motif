import type { Locator, Page } from '@playwright/test';
import { gotoSignedIn } from './appNav';
import { wavBytes } from './audioFixtures';
import { expectScreenPasses } from './axe';
import { expect, test } from './driver/fixtures';
import type { Driver, TestFloor, TestRoom, TestUser } from './driver/types';
import { gotoMocked } from './helpers';
import { openOtherContext } from './live';
import { actor, expectToast, play, ROOM_IDS, speakerOf, SPEAKER_IDS } from './roomHelpers';

// The house (/house) with floors (FR-APP-018, ADR 0189), on the mock and (@integrated) on the stack. The picture needs
// WebGL2, which Chromium in the container draws in software. The touch test is mock-only: it drives the fingers
// through the DevTools protocol, and the way of the music is the same as with the mouse.

const INTEGRATED = { tag: '@integrated' };
/** The Attic lamp of the mock's room plan scenarios. */
const LAMP = '0193a5f2-7c1e-7000-8000-000000000305';
const PHONE = { width: 390, height: 844 };

// As in rooms-and-groups.spec.ts: what plays on the stack is stopped, also when the test fails.
const cleanups: Array<() => Promise<unknown>> = [];
test.afterEach(async () => {
  for (const cleanup of cleanups.splice(0).reverse()) await cleanup().catch(() => undefined);
});

interface House {
  readonly user: TestUser;
  readonly ground: TestFloor;
  readonly upstairs: TestFloor;
  /** On the ground floor; a file plays there. */
  readonly from: TestRoom;
  /** Upstairs, and quiet. */
  readonly to: TestRoom;
  readonly song: string;
}

/** A house with music on the ground floor. The user sees both rooms; on the stack nobody else plays there. */
async function houseOf(driver: Driver, role: 'standard' | 'admin' = 'standard'): Promise<House> {
  if (driver.kind === 'mock') {
    // The scenario `floors`: its user is the administrator.
    return {
      user: driver.firstAdmin(),
      ground: { id: '0193a5f2-7c1e-7000-8000-000000000602', name: 'Ground floor' },
      upstairs: { id: '0193a5f2-7c1e-7000-8000-000000000603', name: 'Upstairs' },
      from: { id: ROOM_IDS.patio, name: 'Patio' },
      to: { id: ROOM_IDS.attic, name: 'Attic' },
      song: 'Stadium Lights',
    };
  }
  const ground = await driver.createFloor({ name: 'Ground' });
  const upstairs = await driver.createFloor({ name: 'Upstairs' });
  const from = await driver.createRoom({ name: 'Hall', floor: ground });
  const to = await driver.createRoom({ name: 'Bath', floor: upstairs });
  await speakerOf(driver, SPEAKER_IDS.kitchen, 'Hall', { room: from });
  await speakerOf(driver, SPEAKER_IDS.kitchen, 'Bath', { room: to });
  const library = await driver.createLibrary({ name: 'House', source: 'server', published: true });
  const file = 'Stairway.wav';
  expect((await driver.uploadLibraryFile(library, undefined, file, wavBytes(44_100 * 20, 0, { channels: 1, sampleRate: 44_100 }))).status).toBe(201);
  const playback = await driver.startFilePlayback({ kind: 'room', room: from }, { library, path: [file] });
  cleanups.push(() => driver.stopPlayback(playback));
  // An upload of the tests holds about 20 s; the song once more, and again, lasts for a whole drag.
  for (let more = 0; more < 4; more += 1) {
    expect((await driver.editQueue(playback, { op: 'append', item: { library, path: [file] } })).status).toBe(200);
  }
  const user = role === 'admin' ? await driver.createUser({ role }) : await actor(driver, { useRooms: [from, to] });
  return { user, ground, upstairs, from, to, song: 'Stairway' };
}

async function openHouse(page: Page, driver: Driver, { user, upstairs, to }: House, query = ''): Promise<void> {
  if (driver.kind === 'mock') {
    await gotoMocked(page, `/house?mockScenario=floors${query && `&${query}`}`);
    // The Attic, with its lamp, stands on no floor in the scenario.
    const status = await page.evaluate(
      async ([roomId, floorId]) =>
        (await fetch(`/api/v1/rooms/${roomId}`, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ floorId }) })).status,
      [to.id, upstairs.id] as const,
    );
    expect(status).toBe(200);
  } else {
    await gotoSignedIn(page, driver, user, `/house${query && `?${query}`}`);
  }
  await expect(page.locator('[data-house-picture] canvas'), 'the picture of the house (WebGL2)').toHaveCount(1);
}

const entry = (page: Page, { name }: TestFloor): Locator =>
  page.getByRole('radiogroup', { name: 'Floors' }).getByRole('radio', { name: new RegExp(`^${name}`) });
const plate = (page: Page, { id }: TestRoom): Locator => page.locator(`[data-house-picture] [data-place="${id}"]`);
const row = (page: Page, floor: string, room: TestRoom): Locator =>
  page.getByRole('list', { name: floor, exact: true }).getByRole('button', { name: new RegExp(`^${room.name}`) });

/**
 * A file plays in `playing`; on the same floor `quiet` is free and `busy` plays something else; `apart` stands on
 * another floor. The page is signed in and on the house, at `playing`.
 */
async function floorToFill(page: Page, driver: Driver) {
  if (driver.kind === 'mock') {
    const rooms = {
      playing: { id: ROOM_IDS.patio, name: 'Patio' },
      quiet: { id: ROOM_IDS.kitchen, name: 'Kitchen' },
      busy: { id: ROOM_IDS.livingRoom, name: 'Living room' },
      apart: { id: ROOM_IDS.attic, name: 'Attic' },
    };
    await gotoMocked(page, '/house?mockScenario=floors');
    // Floors of its own, so that nothing but these four rooms decides.
    const [floor, other] = await page.evaluate(
      async ([together, apart]) => {
        const send = async (method: string, path: string, body: unknown) => {
          const answer = await fetch(`/api/v1${path}`, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
          if (!answer.ok) throw new Error(`${method} ${path}: ${answer.status}`);
          return (await answer.json()) as { id: string; name: string };
        };
        const floors = [await send('POST', '/floors', { name: 'Shared' }), await send('POST', '/floors', { name: 'Apart' })] as const;
        for (const id of together!) await send('PATCH', `/rooms/${id}`, { floorId: floors[0].id });
        await send('PATCH', `/rooms/${apart!}`, { floorId: floors[1].id });
        return floors;
      },
      [[rooms.playing.id, rooms.quiet.id, rooms.busy.id], rooms.apart.id] as const,
    );
    await play(page, driver, { room: rooms.busy });
    await row(page, floor.name, rooms.playing).click();
    return { ...rooms, floor, other, song: 'Stadium Lights' };
  }
  const floor = await driver.createFloor({ name: 'Ground' });
  const other = await driver.createFloor({ name: 'Upstairs' });
  const room = async (name: string, on: TestFloor) => {
    const made = await driver.createRoom({ name, floor: on });
    await speakerOf(driver, SPEAKER_IDS.kitchen, name, { room: made });
    return made;
  };
  const playing = await room('Hall', floor);
  const quiet = await room('Bath', floor);
  const busy = await room('Den', floor);
  const apart = await room('Loft', other);
  const library = await driver.createLibrary({ name: 'House', source: 'server', published: true });
  for (const [file, into] of [['Stairway.wav', playing], ['Cellar.wav', busy]] as const) {
    expect((await driver.uploadLibraryFile(library, undefined, file, wavBytes(44_100 * 20, 0, { channels: 1, sampleRate: 44_100 }))).status).toBe(201);
    const playback = await driver.startFilePlayback({ kind: 'room', room: into }, { library, path: [file] });
    cleanups.push(() => driver.stopPlayback(playback));
    // As in houseOf: the song lasts for the whole test.
    for (let more = 0; more < 4; more += 1) {
      expect((await driver.editQueue(playback, { op: 'append', item: { library, path: [file] } })).status).toBe(200);
    }
  }
  const user = await actor(driver, { useRooms: [playing, quiet, busy, apart] });
  await gotoSignedIn(page, driver, user, `/house?room=${playing.id}`);
  return { playing, quiet, busy, apart, floor, other, song: 'Stairway' };
}

/** Two quiet rooms on one floor, which nobody has arranged, and an administrator. */
async function roomsToMove(driver: Driver): Promise<{ readonly user: TestUser; readonly ground: TestFloor; readonly moved: TestRoom; readonly other: TestRoom }> {
  if (driver.kind === 'mock') {
    const ground = { id: '0193a5f2-7c1e-7000-8000-000000000602', name: 'Ground floor' };
    return { user: driver.firstAdmin(), ground, moved: { id: ROOM_IDS.livingRoom, name: 'Living room' }, other: { id: ROOM_IDS.kitchen, name: 'Kitchen' } };
  }
  const ground = await driver.createFloor({ name: 'Ground' });
  // One floor alone has no switch.
  await driver.createFloor({ name: 'Upstairs' });
  const moved = await driver.createRoom({ name: 'Den', floor: ground });
  const other = await driver.createRoom({ name: 'Hall', floor: ground });
  return { user: await driver.createUser({ role: 'admin' }), ground, moved, other };
}

/** The place of a room as the App API gives it to the user of this page. */
const placeIn = (page: Page, { id }: TestRoom): Promise<{ readonly x: number; readonly z: number } | null> =>
  page.evaluate(async (roomId) => {
    const answer = await fetch(`/api/v1/rooms/${roomId}`);
    if (!answer.ok) throw new Error(`getRoom: ${answer.status}`);
    return ((await answer.json()) as { place: { x: number; z: number } | null }).place;
  }, id);

/** The size of a room's plan in centimetres, as the App API gives it to the user of this page; null: it has none. */
const sizeIn = (page: Page, { id }: TestRoom): Promise<{ readonly width: number; readonly height: number } | null> =>
  page.evaluate(async (roomId) => {
    const answer = await fetch(`/api/v1/rooms/${roomId}/plan`);
    if (answer.status === 404) return null;
    if (!answer.ok) throw new Error(`getRoomPlan: ${answer.status}`);
    const { width, height } = (await answer.json()) as { width: number; height: number };
    return { width, height };
  }, id);

/** Where a speaker stands on the plan of a room, in centimetres; null: nowhere. */
const positionIn = (page: Page, { id }: TestRoom, speakerId: string): Promise<{ readonly x: number; readonly y: number } | null> =>
  page.evaluate(async ([roomId, speaker]) => {
    const answer = await fetch(`/api/v1/rooms/${roomId}/plan`);
    if (answer.status === 404) return null;
    if (!answer.ok) throw new Error(`getRoomPlan: ${answer.status}`);
    const found = ((await answer.json()) as { positions: { speakerId: string; x: number; y: number }[] }).positions.find((each) => each.speakerId === speaker);
    return found ? { x: found.x, y: found.y } : null;
  }, [id, speakerId] as const);

/** The middle of something in the picture once the house stands still. */
async function middleOf(thing: Locator): Promise<{ x: number; y: number }> {
  let last = '';
  let middle = { x: 0, y: 0 };
  await expect
    .poll(async () => {
      const box = await thing.boundingBox();
      const now = JSON.stringify(box);
      const isStill = box !== null && now === last;
      last = now;
      if (box) middle = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
      return isStill;
    }, { message: 'the house stands still', intervals: [150] })
    .toBe(true);
  return middle;
}

test.describe('The floors of the house', () => {
  // Verifies: FR-APP-018, FR-PLAY-013 (Carrying music to another floor)
  test('a cover held over another floor goes there and plays in the room it is dropped on (smoke)', INTEGRATED, async ({ page, driver }) => {
    const house = await houseOf(driver);
    const { ground, upstairs, from, to, song } = house;
    await openHouse(page, driver, house);
    await expect(entry(page, ground)).toBeChecked();
    await expect(entry(page, ground)).toHaveAccessibleName(`${ground.name}, music plays here`);

    const start = await middleOf(plate(page, from).locator('[data-carries]'));
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await page.mouse.move(start.x + 30, start.y + 10, { steps: 4 });
    const over = await middleOf(page.locator(`[data-level="${upstairs.id}"]`));
    await page.mouse.move(over.x, over.y, { steps: 6 });
    await expect(entry(page, upstairs)).toBeChecked();
    await expect(page).toHaveURL(new RegExp(`floor=${upstairs.id}`));
    const drop = await middleOf(plate(page, to).locator('b'));
    await page.mouse.move(drop.x, drop.y, { steps: 6 });
    await expect(plate(page, to)).toHaveAttribute('data-target', 'true');
    await page.mouse.up();

    await expectToast(page, `The music plays in ${to.name} now.`);
    await expect(row(page, upstairs.name, to)).toContainText(song);
    await expect(row(page, ground.name, from)).not.toContainText(song);
    await expect(entry(page, upstairs)).toHaveAccessibleName(`${upstairs.name}, music plays here`);
  });

  // Verifies: FR-APP-018 (the address opens a room on its floor, and Back comes to it again)
  test('the address of a room opens its floor, also on the way back from its page', INTEGRATED, async ({ page, driver }) => {
    const house = await houseOf(driver);
    const { ground, upstairs, from, to } = house;
    await openHouse(page, driver, house, `room=${from.id}`);
    await expect(page.getByRole('heading', { level: 2, name: from.name })).toBeVisible();
    await expect(entry(page, ground)).toBeChecked();
    await page.getByRole('link', { name: `Open ${from.name}` }).click();
    await expect(page.getByRole('heading', { level: 1, name: from.name })).toBeVisible();
    await page.goBack();
    await expect(page.getByRole('heading', { level: 2, name: from.name })).toBeVisible();
    await expect(entry(page, ground)).toBeChecked();
    // Another floor closes the room.
    await page.locator(`[data-level="${upstairs.id}"]`).click();
    await expect(page.getByRole('heading', { level: 2, name: from.name })).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`floor=${upstairs.id}`));

    // The mock has a basement under the ground floor, as large as the others.
    const lowest = driver.kind === 'mock' ? { id: '0193a5f2-7c1e-7000-8000-000000000601', name: 'Basement' } : ground;
    // The lowest gray floor is the lowest thing in the picture; the pointer shows that it can be tapped.
    await middleOf(plate(page, to).locator('b'));
    const picture = page.locator('[data-house-picture]');
    const box = (await picture.boundingBox())!;
    const x = box.x + box.width / 2;
    let y = box.y + box.height;
    await expect
      .poll(async () => {
        y -= 12;
        await page.mouse.move(x, y);
        return picture.evaluate((element) => element.style.cursor);
      }, { message: 'something to tap below', intervals: [20] })
      .toBe('pointer');
    await page.mouse.click(x, y - 6);
    await expect(entry(page, lowest)).toBeChecked();
    await expect(page).toHaveURL(new RegExp(`floor=${lowest.id}`));
  });

  // Verifies: FR-ROOM-011 (the floors are ordered by dragging, as they stand in the house)
  // Only on the mock: an order names every floor of the house, and on the stack other tests add and delete some meanwhile.
  test('a floor dragged under another stands there in the house', async ({ page, driver }) => {
    const house = await houseOf(driver, 'admin');
    const { ground, upstairs } = house;
    await openHouse(page, driver, house);
    await page.getByRole('button', { name: 'Edit house' }).click();
    await page.getByRole('button', { name: 'Floors', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Floors' });
    const grip = await middleOf(dialog.getByRole('button', { name: `Drag ${upstairs.name}` }));
    const goal = (await dialog.getByRole('row', { name: ground.name }).boundingBox())!;
    await page.mouse.move(grip.x, grip.y);
    await page.mouse.down();
    await page.mouse.move(grip.x + 20, grip.y + 20, { steps: 4 });
    // The lower part of the row: below it. The list takes a moment to follow the pointer.
    for (const x of [30, 34, 38]) {
      await page.mouse.move(goal.x + x, goal.y + goal.height - 5, { steps: 4 });
      await page.waitForTimeout(100);
    }
    await page.mouse.up();
    const names = async (rows: Locator) => (await rows.allInnerTexts()).map((text) => text.trim()).filter((text) => text === ground.name || text === upstairs.name);
    await expect.poll(() => names(dialog.getByRole('row'))).toEqual([ground.name, upstairs.name]);
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect.poll(() => names(page.getByRole('radiogroup', { name: 'Floors' }).locator('label'))).toEqual([ground.name, upstairs.name]);
  });

  // Verifies: FR-ROOM-001, FR-ROOM-012 (a room is deleted where the house is edited, its speakers staying without a room)
  test('a room deleted while the house is edited is gone from it', INTEGRATED, async ({ page, driver }) => {
    const { user, ground, moved, other } = await roomsToMove(driver);
    if (driver.kind === 'mock') await gotoMocked(page, '/house?mockScenario=floors');
    else await gotoSignedIn(page, driver, user, `/house?floor=${ground.id}`);
    await page.getByRole('button', { name: 'Edit house' }).click();
    const rooms = page.getByRole('list', { name: 'Rooms on this floor' });
    await rooms.getByRole('button', { name: moved.name }).click();
    await page.getByRole('button', { name: 'Delete room' }).click();
    const question = page.getByRole('alertdialog', { name: `Delete room ${moved.name}?` });
    await question.getByRole('button', { name: /^(Delete|Stop)/ }).click();
    await expect(question).toHaveCount(0);
    await expect(rooms.getByRole('button', { name: moved.name })).toHaveCount(0);
    await expect(rooms.getByRole('button', { name: other.name })).toBeVisible();
    await expect(page.getByRole('heading', { level: 1, name: ground.name })).toBeFocused();
  });

  // Verifies: FR-ROOM-011 (Deleting a floor keeps its rooms)
  test('a deleted floor leaves its rooms in the house', INTEGRATED, async ({ page, driver }) => {
    const house = await houseOf(driver, 'admin');
    const { upstairs, to } = house;
    await openHouse(page, driver, house);
    await expect(row(page, upstairs.name, to)).toBeVisible();
    await page.getByRole('button', { name: 'Edit house' }).click();
    await page.getByRole('button', { name: 'Floors', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Floors' });
    await dialog.getByRole('button', { name: `Delete ${upstairs.name}` }).click();
    await page.getByRole('alertdialog', { name: `Delete floor ${upstairs.name}?` }).getByRole('button', { name: 'Delete floor' }).click();
    await expect(dialog.getByText(upstairs.name, { exact: true })).toHaveCount(0);
    // The question gives the focus back a moment after it is gone; a key pressed before that reaches nothing.
    await expect(dialog.getByLabel('New floor')).toBeFocused();
    // The pointer rests on the button of the next floor now; Escape would close its tooltip first.
    await page.mouse.move(0, 0);
    await expect(page.getByRole('tooltip')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(row(page, 'Without a floor', to)).toBeVisible();
    await expect(entry(page, upstairs)).toHaveCount(0);
  });

  // Verifies: FR-ROOM-012, FR-ROOM-010, FR-APP-018 (Everyone sees the arranged room and its size)
  test('a room an administrator drags and widens stands there for a second user (smoke)', INTEGRATED, async ({ page, driver, browser }, testInfo) => {
    const { user, ground, moved, other } = await roomsToMove(driver);
    if (driver.kind === 'mock') await gotoMocked(page, '/house?mockScenario=floors');
    else await gotoSignedIn(page, driver, user, `/house?floor=${ground.id}`);
    await expect(page.locator('[data-house-picture] canvas'), 'the picture of the house (WebGL2)').toHaveCount(1);
    await expect(entry(page, ground)).toBeChecked();
    await page.getByRole('button', { name: 'Edit house' }).click();
    await expect(page.getByRole('heading', { level: 1, name: ground.name })).toBeVisible();

    // On the wall with its name, to the right of every other room.
    const start = await middleOf(plate(page, moved).locator('b'));
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await page.mouse.move(start.x + 60, start.y + 10, { steps: 4 });
    await page.mouse.move(start.x + 330, start.y + 10, { steps: 8 });
    await page.mouse.up();
    await expect.poll(async () => (await placeIn(page, moved)) !== null, { message: 'the drop is saved' }).toBe(true);
    const place = (await placeIn(page, moved))!;
    // The first drop also keeps the others where they stood.
    const beside = await placeIn(page, other);
    expect(beside).not.toBeNull();
    expect(place.x - beside!.x).toBeGreaterThan(300);

    // Its right wall, taken further out: the wall across stays, and the size stands at the room.
    // Opened again, the mode frames the floor as it is now.
    await page.getByRole('button', { name: 'Done' }).click();
    await page.getByRole('button', { name: 'Edit house' }).click();
    await page.getByRole('list', { name: 'Rooms on this floor' }).getByRole('button', { name: moved.name }).click();
    // On the stack the house holds the rooms of other tests too, so this one is small at first.
    for (let press = 0; press < 3; press += 1) await page.getByRole('button', { name: 'Closer' }).click();
    const wall = await middleOf(page.locator('[data-house-picture] [data-handle="4"]'));
    await page.mouse.move(wall.x, wall.y);
    await page.mouse.down();
    await page.mouse.move(wall.x + 80, wall.y, { steps: 8 });
    // How far 80 px are depends on how much of the house is in the picture.
    await expect(page.locator('[data-house-measure]')).toHaveText(/^\d+(\.\d)? × 3\.4 m$/);
    await page.mouse.up();
    await expect.poll(async () => (await sizeIn(page, moved))?.width ?? 0, { message: 'the size is saved' }).toBeGreaterThan(420);
    const size = (await sizeIn(page, moved))!;
    expect(size.height).toBe(340);
    const wider = (await placeIn(page, moved))!;
    expect(wider.x - size.width / 2).toBeCloseTo(place.x - 210, -0.5);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'House' })).toBeVisible();
    if (driver.kind === 'mock') return;

    const second = await openOtherContext(browser, testInfo);
    cleanups.push(() => second.close());
    const theirs = await second.newPage();
    await gotoSignedIn(theirs, driver, await actor(driver, { useRooms: [moved, other] }), `/house?floor=${ground.id}`);
    await expect(plate(theirs, moved)).toBeAttached();
    expect(await placeIn(theirs, moved)).toEqual(wider);
    expect(await sizeIn(theirs, moved)).toEqual(size);
    await expect(theirs.getByRole('button', { name: 'Edit house' })).toHaveCount(0);
  });

  // Verifies: FR-ROOM-010, FR-SPKR-009 (a speaker dragged in its room stands there, also after a reload; the first drop makes the plan)
  test('a speaker dragged in its room stands there after a reload (smoke)', INTEGRATED, async ({ page, driver }) => {
    let room = { id: ROOM_IDS.attic, name: 'Attic' } as TestRoom;
    if (driver.kind === 'stack') room = await driver.createRoom({ name: 'Den' });
    // On the mock the Attic lamp of the scenario.
    const speaker = await speakerOf(driver, LAMP, driver.kind === 'mock' ? 'Attic lamp' : 'Lamp', { room });
    const path = `/house?room=${room.id}`;
    if (driver.kind === 'mock') await gotoMocked(page, `${path}&mockScenario=room-plan`);
    // Placing needs Manage on the speaker as well as on the room; on the mock the user of the scenario has both.
    else await gotoSignedIn(page, driver, await actor(driver, { manageRooms: [room], manageSpeakers: [speaker] }), path);
    await page.getByRole('button', { name: 'Move speakers' }).click();
    // The room of the stack is new: it has no plan.
    if (driver.kind === 'stack') expect(await sizeIn(page, room)).toBeNull();

    const grip = page.locator(`[data-house-picture] [data-speaker-grip="${speaker.id}"]`);
    const from = await middleOf(grip);
    const before = await positionIn(page, room, speaker.id);
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x + 60, from.y - 40, { steps: 8 });
    await page.mouse.up();
    await expect.poll(async () => await positionIn(page, room, speaker.id), { message: 'the drop is saved' }).not.toEqual(before);
    const placed = (await positionIn(page, room, speaker.id))!;
    expect(await sizeIn(page, room)).not.toBeNull();
    // To the right and away from the eye, which looks from the front.
    if (before) {
      expect(placed.x).toBeGreaterThan(before.x);
      expect(placed.y).toBeGreaterThan(before.y);
    }
    // The mock forgets with a reload.
    if (driver.kind === 'mock') return;
    await page.reload();
    await page.getByRole('button', { name: 'Move speakers' }).click();
    await page.getByRole('button', { name: speaker.name, exact: true }).click();
    const metres = (cm: number) => String(cm / 100);
    await expect(page.getByText(`${speaker.name}: ${metres(placed.x)} m from the left, ${metres(placed.y)} m from the front.`, { exact: true })).toBeVisible();
    expect(await positionIn(page, room, speaker.id)).toEqual(placed);
  });

  // Verifies: FR-ROOM-008, FR-SPKR-009 (a speaker of another room joins from the card of a room and is dragged to its place at once)
  test('a speaker added from the card of a room is put in its place', INTEGRATED, async ({ page, driver }) => {
    const isMock = driver.kind === 'mock';
    const room = isMock ? { id: ROOM_IDS.attic, name: 'Attic' } : await driver.createRoom({ name: 'Den' });
    const from = isMock ? { id: ROOM_IDS.patio, name: 'Patio' } : await driver.createRoom({ name: 'Hall' });
    const speaker = await speakerOf(driver, SPEAKER_IDS.deck, isMock ? 'Deck' : 'Lamp', { room: from });
    const path = `/house?room=${room.id}`;
    if (isMock) await gotoMocked(page, `${path}&mockScenario=room-plan`);
    else await gotoSignedIn(page, driver, await actor(driver, { manageRooms: [room, from], manageSpeakers: [speaker] }), path);
    await page.getByRole('button', { name: 'Add speakers' }).click();
    const picker = page.getByRole('dialog');
    await picker.getByText(speaker.name, { exact: true }).click();
    await expect(picker.getByText(`Now in room ${from.name}. Adding moves it to ${room.name}.`)).toBeVisible();
    await picker.getByRole('button', { name: `Add ${speaker.name}` }).click();
    await expect(page.getByRole('button', { name: speaker.name, exact: true, pressed: true })).toBeFocused();
    expect(await positionIn(page, room, speaker.id)).toBeNull();

    const at = await middleOf(page.locator(`[data-house-picture] [data-speaker-grip="${speaker.id}"]`));
    await page.mouse.move(at.x, at.y);
    await page.mouse.down();
    await page.mouse.move(at.x + 40, at.y - 60, { steps: 8 });
    await page.mouse.up();
    await expect.poll(async () => await positionIn(page, room, speaker.id), { message: 'the drop is saved' }).not.toBeNull();
  });

  // Verifies: FR-APP-018 (the picture begins behind the heading: a drag there turns the house and marks no words)
  test('a drag beside the heading marks no text', async ({ page }) => {
    await gotoMocked(page, '/house?mockScenario=floors');
    const heading = (await page.getByRole('heading', { level: 1, name: 'House' }).boundingBox())!;
    await expect(page.locator('[data-house-picture]')).toBeVisible();
    await page.mouse.move(heading.x + 400, heading.y + heading.height / 2);
    await page.mouse.down();
    await page.mouse.move(heading.x + 20, heading.y - 40, { steps: 6 });
    await page.mouse.up();
    expect(await page.evaluate(() => getSelection()?.toString() ?? '')).toBe('');
    await page.getByRole('link', { name: 'Home' }).first().click();
    await expect(page).toHaveURL(/\/rooms/);
  });

  // Verifies: FR-ROOM-010 (a manager creates a plan with a comma as decimal mark, and removes it after being asked)
  test('a plan is created with numbers and deleted while speakers are moved', async ({ page }) => {
    const patio = { id: ROOM_IDS.patio, name: 'Patio' };
    await gotoMocked(page, `/house?room=${patio.id}&mockScenario=room-plan-none`);
    await page.getByRole('button', { name: 'Move speakers' }).click();
    await page.getByRole('button', { name: 'Exact size' }).click();
    const create = page.getByRole('alertdialog', { name: 'Create plan for Patio' });
    await create.getByRole('textbox', { name: 'Width in metres' }).fill('4,5');
    await create.getByRole('textbox', { name: 'Depth in metres' }).fill('3');
    await create.getByRole('button', { name: 'Save' }).click();
    await expect.poll(async () => await sizeIn(page, patio)).toEqual({ width: 450, height: 300 });

    await page.getByRole('button', { name: 'Exact size' }).click();
    await page.getByRole('alertdialog', { name: 'Change size of the plan' }).getByRole('button', { name: 'Delete plan' }).click();
    await page.getByRole('alertdialog', { name: 'Delete the plan of Patio?' }).getByRole('button', { name: 'Delete plan' }).click();
    await expectToast(page, 'Plan of Patio deleted.');
    expect(await sizeIn(page, patio)).toBeNull();
    await expect(page.getByRole('button', { name: 'Exact size' })).toBeFocused();
  });

  // Verifies: FR-SPKR-009 (Escape ends a drag while the button is still down)
  test('Escape in a drag of a speaker writes nothing, and neither moving on nor the release changes that', async ({ page }) => {
    const attic = { id: ROOM_IDS.attic, name: 'Attic' };
    await gotoMocked(page, `/house?room=${attic.id}&mockScenario=room-plan`);
    await page.getByRole('button', { name: 'Move speakers' }).click();
    const grip = page.locator(`[data-house-picture] [data-speaker-grip="${LAMP}"]`);
    const from = await middleOf(grip);
    const before = await positionIn(page, attic, LAMP);
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x + 80, from.y - 40, { steps: 6 });
    await page.keyboard.press('Escape');
    await expect(page.getByRole('status').filter({ hasText: 'Attic lamp stays where it was.' })).toHaveCount(1);
    await page.mouse.move(from.x - 80, from.y, { steps: 6 });
    await page.mouse.up();
    // The mode goes on; the next drag is the first that is saved.
    expect(await positionIn(page, attic, LAMP)).toEqual(before);
    const again = await middleOf(grip);
    expect(Math.abs(again.x - from.x)).toBeLessThan(2);
    await page.mouse.move(again.x, again.y);
    await page.mouse.down();
    await page.mouse.move(again.x + 60, again.y, { steps: 6 });
    await page.mouse.up();
    await expect.poll(async () => await positionIn(page, attic, LAMP)).not.toEqual(before);
  });

  // Verifies: NFR-APP-002, FR-SPKR-009 (axe, overflow, target size; the names of speakers keep clear of their rings)
  test('moving speakers passes the accessibility and layout checks', async ({ page }) => {
    test.setTimeout(120_000);
    await gotoMocked(page, `/house?room=${ROOM_IDS.attic}&mockScenario=room-plan`);
    await page.getByRole('button', { name: 'Move speakers' }).click();
    await page.getByRole('list', { name: 'Speakers to move in Attic' }).getByRole('button', { name: 'Attic lamp' }).click();
    await page.setViewportSize({ width: 1280, height: 800 });
    const grips = page.locator('[data-house-picture] [data-speaker-grip]');
    await middleOf(grips.first());
    const rings = await Promise.all((await grips.all()).map(async (each) => (await each.boundingBox())!));
    const names = await page.locator('[data-house-picture] [data-kind="speaker"]:not([data-hidden]) > b').all();
    expect(names.length).toBeGreaterThan(0);
    for (const name of names) {
      const box = (await name.boundingBox())!;
      for (const ring of rings) {
        const isApart = box.x >= ring.x + ring.width || ring.x >= box.x + box.width || box.y >= ring.y + ring.height || ring.y >= box.y + box.height;
        expect(isApart, `${await name.textContent()} touches a ring`).toBe(true);
      }
    }
    await expectScreenPasses(page, 'speakers being moved', () => expect(page.getByRole('button', { name: 'Exact size' })).toBeVisible());
    await page.getByRole('button', { name: 'Exact size' }).click();
    await expectScreenPasses(page, 'size of a plan', () => expect(page.getByRole('alertdialog', { name: 'Change size of the plan' })).toBeVisible());
  });

  // Verifies: FR-ROOM-001, FR-ROOM-012 (a rectangle drawn on free floor becomes a room of that size on this floor)
  test('a rectangle drawn on free floor becomes a room', async ({ page, driver }) => {
    const { ground } = await roomsToMove(driver);
    await gotoMocked(page, '/house?mockScenario=floors');
    await expect(page.locator('[data-house-picture] canvas'), 'the picture of the house (WebGL2)').toHaveCount(1);
    await page.getByRole('button', { name: 'Edit house' }).click();
    await page.getByRole('button', { name: 'New room' }).click();
    const floor = (await page.locator('[data-house-picture]').boundingBox())!;
    // Low in the picture, under every room of the floor.
    const [x, y] = [floor.x + floor.width * 0.45, floor.y + floor.height * 0.78];
    await page.waitForTimeout(800);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 150, y + 90, { steps: 8 });
    const measured = await page.locator('[data-house-measure]').innerText();
    await page.mouse.up();
    const dialog = page.getByRole('alertdialog', { name: 'Create room' });
    await dialog.getByRole('textbox', { name: 'Name' }).fill('Study two');
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog).toHaveCount(0);
    const made = page.getByRole('list', { name: 'Rooms on this floor' }).getByRole('button', { name: 'Study two' });
    await expect(made).toHaveAttribute('aria-pressed', 'true');
    const id = (await made.getAttribute('data-edit-room'))!;
    await expect.poll(async () => (await sizeIn(page, { id, name: 'Study two' })) !== null).toBe(true);
    const size = (await sizeIn(page, { id, name: 'Study two' }))!;
    expect(measured).toBe(`${size.width / 100} × ${size.height / 100} m`);
    await expect(page.getByRole('heading', { level: 1, name: ground.name })).toBeVisible();
  });

  // Verifies: NFR-APP-002, FR-APP-018 (axe, overflow and target size)
  test('the house with floors passes the accessibility and layout checks', async ({ page, driver }) => {
    test.setTimeout(120_000);
    const house = await houseOf(driver);
    await openHouse(page, driver, house);
    await expectScreenPasses(page, 'house with floors', () => expect(entry(page, house.ground)).toBeChecked());
    await page.getByRole('button', { name: 'Edit house' }).click();
    await page.getByRole('list', { name: 'Rooms on this floor' }).getByRole('button', { name: house.from.name }).click();
    await expectScreenPasses(page, 'house while it is edited', () => expect(page.getByRole('button', { name: 'Exact size' })).toBeVisible());
  });
});

test.describe('Play on the whole floor', () => {
  // Verifies: FR-APP-018, FR-PLAY-013 (the quiet and the confirmed busy room of one floor join; the other floor does not)
  test('the music of a room goes to every room of its floor and no further', INTEGRATED, async ({ page, driver }) => {
    const { playing, quiet, busy, apart, floor, other, song } = await floorToFill(page, driver);
    await page.getByRole('button', { name: 'Whole floor: play the music there too' }).click();
    const question = page.getByRole('alertdialog', { name: 'Play on the whole floor?' });
    await expect(question).toContainText(`${busy.name} plays something else.`);
    await question.getByRole('button', { name: 'Take along' }).click();

    await expectToast(page, new RegExp(`^The music plays in ${playing.name}, .+ now\\.$`));
    await expect(page.getByRole('button', { name: 'Whole floor: play the music there too' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Back to the whole house' }).click();
    for (const room of [playing, quiet, busy]) await expect(row(page, floor.name, room)).toContainText(song);
    await expect(row(page, other.name, apart)).toBeVisible();
    await expect(row(page, other.name, apart)).not.toContainText(song);
  });
});

test.describe('The floors of the house on a phone', () => {
  test.use({ hasTouch: true, viewport: PHONE });

  // Verifies: FR-SPKR-009 (a finger drags a speaker on a phone: it moves, and the page stays where it is)
  test('a finger moves a speaker in its room', async ({ page }) => {
    const attic = { id: ROOM_IDS.attic, name: 'Attic' };
    await gotoMocked(page, `/house?room=${attic.id}&mockScenario=room-plan`);
    await page.getByRole('button', { name: 'Move speakers' }).click();
    const devtools = await page.context().newCDPSession(page);
    const finger = (type: 'touchStart' | 'touchMove' | 'touchEnd', at?: { x: number; y: number }) =>
      devtools.send('Input.dispatchTouchEvent', { type, touchPoints: at ? [at] : [] });
    const scrollTop = () => page.evaluate(() => document.querySelector('main')?.scrollTop ?? -1);
    const from = await middleOf(page.locator(`[data-house-picture] [data-speaker-grip="${LAMP}"]`));
    const before = (await positionIn(page, attic, LAMP))!;
    const at = await scrollTop();
    await finger('touchStart', from);
    for (let step = 1; step <= 6; step += 1) await finger('touchMove', { x: from.x + step * 10, y: from.y - step * 6 });
    await finger('touchEnd');
    await expect.poll(async () => await positionIn(page, attic, LAMP), { message: 'the drop is saved' }).not.toEqual(before);
    const placed = (await positionIn(page, attic, LAMP))!;
    expect(placed.x).toBeGreaterThan(before.x);
    expect(placed.y).toBeGreaterThan(before.y);
    expect(await scrollTop()).toBe(at);
  });

  // Verifies: FR-APP-018, FR-PLAY-013 (the plate keeps the finger while its own floor is hidden, and the switch is in reach from an open room)
  test('a finger carries the music of an open room to another floor', async ({ page, driver }) => {
    const house = await houseOf(driver);
    const { upstairs, from, to, song } = house;
    await openHouse(page, driver, house, `room=${from.id}`);
    const box = page.locator(`[data-level="${upstairs.id}"]`);
    await expect(plate(page, from).locator('[data-carries]')).toBeVisible();
    await expect(box).toBeHidden();
    const devtools = await page.context().newCDPSession(page);
    const finger = (type: 'touchStart' | 'touchMove' | 'touchEnd', at?: { x: number; y: number }) =>
      devtools.send('Input.dispatchTouchEvent', { type, touchPoints: at ? [at] : [] });

    const start = await middleOf(plate(page, from).locator('[data-carries]'));
    await finger('touchStart', start);
    await finger('touchMove', { x: start.x + 20, y: start.y + 10 });
    await expect(box).toBeVisible();
    await finger('touchMove', await middleOf(box));
    await expect(entry(page, upstairs)).toBeChecked();
    await finger('touchMove', await middleOf(plate(page, to).locator('b')));
    await expect(plate(page, to)).toHaveAttribute('data-target', 'true');
    await finger('touchEnd');
    await expectToast(page, `The music plays in ${to.name} now.`);
    await expect(row(page, upstairs.name, to)).toContainText(song);
  });
});
