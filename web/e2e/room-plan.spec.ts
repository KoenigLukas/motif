import type { Page } from '@playwright/test';
import { expect, test } from './driver/fixtures';
import type { Driver } from './driver/types';
import { fieldByLabel } from './helpers';
import { callMock } from './live';
import { actor, expectToast, openAs, openDialog, requestCounter } from './roomHelpers';
import {
  atticPlan,
  centreOf,
  dragToPlan,
  expectPlanShown,
  parsePosition,
  patioWithoutPlan,
  planFloor,
  planMarker,
  planPath,
  planRow,
  planStatus,
  planToScreen,
  trayChip,
} from './roomPlanHelpers';

// Browser tests of the room plan screen on the contract mock (CD4, web/design/flows/room-plan.md,
// "Acceptance hooks"); its accessibility pass is in rooms-accessibility-responsive.spec.ts.

const open = (page: Page, driver: Driver, user: Parameters<typeof openAs>[2], path: string, scenario = 'room-plan') =>
  openAs(page, driver, user, path, scenario);

// Tall enough for the plan and the tray under it, so a drag from the tray needs no scrolling.
test.use({ viewport: { width: 1280, height: 1000 } });

const POSITION_WRITE = /\/rooms\/[^/]+\/plan\/positions\/[^/]+$/;

/** The status line says a speaker was put near a point; a pixel is more than a centimetre, so it is near. */
async function expectPlacedNear(page: Page, left: number, bottom: number): Promise<void> {
  await expect
    .poll(async () => {
      try {
        const at = parsePosition((await planStatus(page).textContent()) ?? '');
        return Math.hypot(at.left - left, at.bottom - bottom);
      } catch {
        return Infinity;
      }
    })
    .toBeLessThan(0.06);
}

/** The plan again from the server: a reload on the stack; on the mock, which a reload resets, through the room. */
async function reopenPlan(page: Page, driver: Driver, roomName: string): Promise<void> {
  if (driver.kind === 'mock') {
    await page.getByRole('link', { name: `Back to ${roomName}` }).click();
    await page.getByRole('link', { name: 'Room plan', exact: true }).click();
  } else {
    await page.reload();
  }
  await expectPlanShown(page);
}

test.describe('Creating, resizing and deleting the plan', () => {
  // Verifies: FR-ROOM-010 (A saved plan is visible to room users)
  test('a manager creates a plan from the empty state, with a comma as decimal mark', async ({
    page,
    driver,
  }) => {
    const { room, user } = await patioWithoutPlan(driver);
    const saved = requestCounter(page, driver, 'putRoomPlan', 'PUT', /\/rooms\/[^/]+\/plan$/);
    await open(page, driver, user, planPath(room.id), 'room-plan-none');
    await expect(page.getByText(`${room.name} has no room plan yet.`)).toBeVisible();
    await expect(page.getByText('Create a plan to show where its speakers are.')).toBeVisible();
    await expect(page.locator('main [aria-label^="Plan of "]')).toHaveCount(0);
    await page.getByRole('button', { name: 'Create plan' }).click();
    const dialog = openDialog(page, `Create plan for ${room.name}`);
    await expect(dialog).toBeVisible();
    // Delete plan only belongs to a plan that exists.
    await expect(dialog.getByRole('button', { name: 'Delete plan' })).toHaveCount(0);

    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog.getByText('Enter the width.')).toBeVisible();
    await expect(dialog.getByText('Enter the depth.')).toBeVisible();
    await fieldByLabel(dialog, 'Width in metres').fill('101');
    await fieldByLabel(dialog, 'Depth in metres').fill('abc');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog.getByText('Use a size from 0.01 m to 100 m.')).toBeVisible();
    await expect(dialog.getByText('Enter a number of metres, for example 4.5.')).toBeVisible();
    expect(await saved()).toBe(0);

    await fieldByLabel(dialog, 'Width in metres').fill('4,5');
    await fieldByLabel(dialog, 'Depth in metres').fill('3');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expectToast(page, `Plan of ${room.name} created.`);
    await expect(planFloor(page)).toHaveAccessibleName(
      `Plan of ${room.name}, 4.5 m wide and 3 m deep. 0 of 1 speaker placed.`,
    );
    await expect(page.getByRole('button', { name: 'Change size' })).toBeVisible();
    await expect(page.getByRole('list', { name: 'Not placed' })).toBeVisible();
  });

  // Verifies: FR-ROOM-010 (A plan is removed by its manager)
  test('Delete plan stands in the size dialog and asks before it removes the plan', async ({ page, driver }) => {
    const { room, user } = await atticPlan(driver);
    const removed = requestCounter(page, driver, 'deleteRoomPlan', 'DELETE', /\/rooms\/[^/]+\/plan$/);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);
    await page.getByRole('button', { name: 'Change size' }).click();
    await openDialog(page, 'Change size of the plan').getByRole('button', { name: 'Delete plan' }).click();
    const confirm = openDialog(page, `Delete the plan of ${room.name}?`);
    await expect(confirm).toBeVisible();
    await confirm.getByRole('button', { name: 'Cancel' }).click();
    expect(await removed()).toBe(0);
    await expect(page.getByRole('button', { name: 'Change size' })).toBeFocused();

    await page.getByRole('button', { name: 'Change size' }).click();
    await openDialog(page, 'Change size of the plan').getByRole('button', { name: 'Delete plan' }).click();
    await openDialog(page, `Delete the plan of ${room.name}?`).getByRole('button', { name: 'Delete plan' }).click();
    await expectToast(page, `Plan of ${room.name} deleted.`);
    await expect(page.getByRole('button', { name: 'Create plan' })).toBeFocused();
    expect(await removed()).toBe(1);
  });
});

test.describe('Moving speakers on the plan', () => {
  // Verifies: FR-SPKR-009 (Speaker placement persists on a room plan)
  test('a drag saves on release, the plan shows it after re-opening, and Undo restores the last position', async ({
    page,
    driver,
  }) => {
    const { room, lamp, user } = await atticPlan(driver);
    const placed = requestCounter(page, driver, 'setRoomSpeakerPosition', 'PUT', POSITION_WRITE);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);

    // 1 m above the bottom edge (D-206: the origin is the bottom-left corner, y upwards).
    await dragToPlan(page, planMarker(page, lamp.name), 150, 100);
    await expect(planStatus(page)).toContainText(`${lamp.name} placed, `);
    const saved = parsePosition((await planStatus(page).textContent()) ?? '');
    expect(Math.abs(saved.left - 1.5)).toBeLessThanOrEqual(0.02);
    expect(Math.abs(saved.bottom - 1)).toBeLessThanOrEqual(0.02);
    expect(await placed()).toBe(1);
    await expect(planRow(page, lamp.name)).toContainText('1.5 m from the left, 1 m from the bottom');

    await page.getByRole('button', { name: 'Undo' }).click();
    await expect(planStatus(page)).toContainText(`${lamp.name} is back at 3 m from the left, 2 m from the bottom`);
    await expect(planMarker(page, lamp.name)).toHaveAccessibleName(/^Attic lamp, 3 m from the left, 2 m from the bottom/);
    expect(await placed()).toBe(2);

    await dragToPlan(page, planMarker(page, lamp.name), 450, 300);
    await expect(planStatus(page)).toContainText(`${lamp.name} placed, 4.5 m from the left, 3 m from the bottom.`);
    await reopenPlan(page, driver, room.name);
    await expect(planMarker(page, lamp.name)).toHaveAccessibleName(
      /^Attic lamp, 4.5 m from the left, 3 m from the bottom/,
    );
  });

  // Verifies: FR-SPKR-009 (A speaker is placed from the tray)
  test('a speaker comes out of the tray by a drag, and Undo clears a first placing', async ({ page, driver }) => {
    const { room, radio, user } = await atticPlan(driver);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);
    await expect(planFloor(page)).toHaveAccessibleName(/1 of 2 speakers placed\.$/);

    await dragToPlan(page, trayChip(page, radio.name), 100, 300);
    await expect(planStatus(page)).toContainText(`${radio.name} placed, 1 m from the left, 3 m from the bottom.`);
    await expect(planFloor(page)).toHaveAccessibleName(/2 of 2 speakers placed\.$/);
    await expect(page.getByRole('list', { name: 'Not placed' })).toHaveCount(0);

    await page.getByRole('button', { name: 'Undo' }).click();
    await expect(planStatus(page)).toContainText(`${radio.name} is not on the plan.`);
    await expect(trayChip(page, radio.name)).toBeVisible();
    await expect(planFloor(page)).toHaveAccessibleName(/1 of 2 speakers placed\.$/);
  });

  // Verifies: FR-SPKR-009 (RP-14: Escape ends a drag while the button is still down)
  test('Escape in a drag puts the marker back, and neither moving on nor the release changes that', async ({
    page,
    driver,
  }) => {
    const { room, lamp, user } = await atticPlan(driver);
    const placed = requestCounter(page, driver, 'setRoomSpeakerPosition', 'PUT', POSITION_WRITE);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);
    const marker = planMarker(page, lamp.name);
    const away = await planToScreen(page, 150, 100);
    const on = await planToScreen(page, 500, 300);
    const from = await centreOf(marker);
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(away.x, away.y, { steps: 6 });
    await expect(marker).toHaveAttribute('data-state', 'held');
    await page.keyboard.press('Escape');
    await expect(planStatus(page)).toContainText(`${lamp.name} stays where it was.`);
    await page.mouse.move(on.x, on.y, { steps: 6 });
    await expect(marker).toHaveAccessibleName(/^Attic lamp, 3 m from the left, 2 m from the bottom$/);
    await page.mouse.up();
    await expect(marker).toHaveAttribute('aria-pressed', 'false');
    expect(await placed()).toBe(0);

    // The next press is a new one.
    await marker.click();
    await expect(marker).toHaveAttribute('aria-pressed', 'true');
  });

  // Verifies: NFR-APP-002 (Keyboard only)
  test('keys, a tap on the plan and the exact position move a speaker without dragging', async ({ page, driver }) => {
    const { room, lamp, radio, user } = await atticPlan(driver);
    const placed = requestCounter(page, driver, 'setRoomSpeakerPosition', 'PUT', POSITION_WRITE);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);

    // Keys: select with Enter, steps wait for Enter, Escape goes back.
    const marker = planMarker(page, lamp.name);
    await marker.focus();
    await page.keyboard.press('Enter');
    await expect(marker).toHaveAttribute('aria-pressed', 'true');
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('Shift+ArrowUp');
    await expect(marker).toHaveAccessibleName(/^Attic lamp, 3\.1 m from the left, 3 m from the bottom, Not saved/);
    expect(await placed()).toBe(0);
    await page.keyboard.press('Escape');
    await expect(marker).toHaveAccessibleName(/^Attic lamp, 3 m from the left, 2 m from the bottom$/);
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('Enter');
    await expect(planStatus(page)).toContainText(`${lamp.name} placed, 2.9 m from the left, 2 m from the bottom.`);
    expect(await placed()).toBe(1);

    // A tap on the plan puts the selected speaker there.
    const target = await planToScreen(page, 450, 300);
    await page.mouse.click(target.x, target.y);
    await expectPlacedNear(page, 4.5, 3);

    // The exact position, from the row menu.
    await page.getByRole('button', { name: `More actions for ${radio.name}` }).click();
    await page.getByRole('menuitem', { name: 'Exact position' }).click();
    const dialog = openDialog(page, `Position of ${radio.name}`);
    await fieldByLabel(dialog, 'From the left, in metres').fill('1,5');
    await fieldByLabel(dialog, 'From the bottom, in metres').fill('0.5');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toBeHidden();
    await expect(planRow(page, radio.name)).toContainText('1.5 m from the left, 0.5 m from the bottom');
    await expect(page.getByRole('button', { name: `More actions for ${radio.name}` })).toBeFocused();

    // Clear, from the same menu.
    await page.getByRole('button', { name: `More actions for ${radio.name}` }).click();
    await page.getByRole('menuitem', { name: 'Clear position' }).click();
    await expect(planRow(page, radio.name)).toContainText('Not placed');
    await expect(trayChip(page, radio.name)).toBeVisible();
  });
});

// A phone: a thumb that starts on the plan scrolls the page; only a marker takes the touch. Taps and keys remain (WCAG 2.5.7).
test.describe('Touch on a phone', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 560 } });

  // Verifies: FR-SPKR-009 (Speaker placement persists on a room plan)
  test('a thumb scrolls the page over the plan, and a speaker is moved by dragging its own marker', async ({
    page,
    driver,
  }) => {
    const { room, lamp, user } = await atticPlan(driver);
    const placed = requestCounter(page, driver, 'setRoomSpeakerPosition', 'PUT', POSITION_WRITE);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);
    const cdp = await page.context().newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', at?: { x: number; y: number }) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints: at ? [{ x: at.x, y: at.y }] : [] });
    // The page scrolls inside the shell's main element, behind the bars.
    const scrollTop = () => page.evaluate(() => document.querySelector('main')?.scrollTop ?? -1);

    // A drag that starts on the marker moves it, and the page stays where it is.
    const to = await planToScreen(page, 150, 100);
    const from = await centreOf(planMarker(page, lamp.name));
    const before = await scrollTop();
    await touch('touchStart', from);
    for (let step = 1; step <= 8; step += 1) {
      await touch('touchMove', { x: from.x + ((to.x - from.x) * step) / 8, y: from.y + ((to.y - from.y) * step) / 8 });
    }
    await touch('touchEnd');
    await expect(planStatus(page)).toContainText(`${lamp.name} placed, `);
    const saved = parsePosition((await planStatus(page).textContent()) ?? '');
    expect(Math.abs(saved.left - 1.5)).toBeLessThanOrEqual(0.05);
    expect(Math.abs(saved.bottom - 1)).toBeLessThanOrEqual(0.05);
    expect(await placed()).toBe(1);
    expect(await scrollTop()).toBe(before);

    // A tap selects it, and a tap on the plan puts it there. Chromium gives no click for a tap within about
    // 200 ms of a touch drag, on any page, so the finger rests first as a hand does.
    await page.waitForTimeout(400);
    const marker = await centreOf(planMarker(page, lamp.name));
    await page.touchscreen.tap(marker.x, marker.y);
    await expect(planMarker(page, lamp.name)).toHaveAttribute('aria-pressed', 'true');
    const tap = await planToScreen(page, 450, 300);
    await page.touchscreen.tap(tap.x, tap.y);
    await expectPlacedNear(page, 4.5, 3);

    // A swipe that starts on the empty floor scrolls the page and places nothing. It comes last: the page rolls on
    // when the finger has let go, on a busy host also into whatever follows.
    const writes = await placed();
    const floor = await planToScreen(page, 60, 60);
    expect(await scrollTop()).toBe(0);
    await touch('touchStart', floor);
    for (let step = 1; step <= 10; step += 1) {
      await touch('touchMove', { x: floor.x, y: floor.y - step * 15 });
    }
    await touch('touchEnd');
    await expect.poll(scrollTop).toBeGreaterThan(40);
    expect(await placed()).toBe(writes);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (RP-14, RP-20: one finger drags; its drag outlives the chip it began on)
  test('a second finger changes nothing in a drag, also when the dragged chip goes from the tray', async ({
    page,
    driver,
  }) => {
    const { room, lamp, radio, user } = await atticPlan(driver);
    const placed = requestCounter(page, driver, 'setRoomSpeakerPosition', 'PUT', POSITION_WRITE);
    await open(page, driver, user, planPath(room.id));
    await expectPlanShown(page);
    const cdp = await page.context().newCDPSession(page);
    type Finger = { id: number; x: number; y: number };
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', touchPoints: Finger[]) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints });
    await trayChip(page, radio.name).evaluate((element) => element.scrollIntoView({ block: 'end' }));
    const chip = await centreOf(trayChip(page, radio.name));
    const box = (await planFloor(page).boundingBox())!;
    const at = (x: number, y: number) => ({ x: box.x + (x / 600) * box.width, y: box.y + (1 - y / 400) * box.height });
    const lampAt = await centreOf(planMarker(page, lamp.name));

    await touch('touchStart', [{ id: 0, ...chip }]);
    await touch('touchMove', [{ id: 0, x: chip.x, y: chip.y - 20 }]);
    await touch('touchMove', [{ id: 0, ...at(100, 300) }]);
    await expect(planMarker(page, radio.name)).toHaveAttribute('data-state', 'held');
    // The other finger takes the lamp and moves off with it.
    await touch('touchStart', [{ id: 0, ...at(100, 300) }, { id: 1, ...lampAt }]);
    await touch('touchMove', [{ id: 0, ...at(100, 300) }, { id: 1, ...at(500, 100) }]);
    await expect(planMarker(page, lamp.name)).toHaveAccessibleName(/^Attic lamp, 3 m from the left, 2 m from the bottom$/);

    await callMock(page, 'setSpeakerPositionExternally', radio.id, { x: 500, y: 50 });
    await expect(page.getByText(`Someone else moved ${radio.name}.`)).toBeVisible();
    await expect(trayChip(page, radio.name)).toHaveCount(0);
    await touch('touchMove', [{ id: 0, ...at(200, 100) }, { id: 1, ...at(500, 100) }]);
    // Both fingers go up: the protocol lifts all at once.
    await touch('touchEnd', []);
    await expectPlacedNear(page, 2, 1);
    await expect(planStatus(page)).toContainText(radio.name);
    expect(await placed()).toBe(1);
    await expect(planMarker(page, lamp.name)).toHaveAttribute('aria-pressed', 'false');
  });
});

test.describe('A speaker on the plan', () => {
  // Verifies: FR-SPKR-009 (Speaker placement persists on a room plan)
  test('creates a plan, places a speaker, and shows it in the same place after a reload', { tag: '@integrated' }, async ({
    page,
    driver,
  }) => {
    const { room, deck } = await patioWithoutPlan(driver);
    // Placing a speaker needs Manage on the speaker as well as on the room.
    const user = await actor(driver, { manageRooms: [room], manageSpeakers: [deck] });
    await open(page, driver, user, planPath(room.id), 'room-plan-none');
    await page.getByRole('button', { name: 'Create plan' }).click();
    const dialog = openDialog(page, `Create plan for ${room.name}`);
    await fieldByLabel(dialog, 'Width in metres').fill('6');
    await fieldByLabel(dialog, 'Depth in metres').fill('4');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expectToast(page, `Plan of ${room.name} created.`);

    await dragToPlan(page, trayChip(page, deck.name), 300, 100);
    await expect(planStatus(page)).toContainText(`${deck.name} placed, 3 m from the left, 1 m from the bottom.`);
    await reopenPlan(page, driver, room.name);
    await expect(planMarker(page, deck.name)).toHaveAccessibleName(
      new RegExp(`^${deck.name}, 3 m from the left, 1 m from the bottom`),
    );
    await expect(planFloor(page)).toHaveAccessibleName(
      `Plan of ${room.name}, 6 m wide and 4 m deep. 1 of 1 speaker placed.`,
    );
  });
});
