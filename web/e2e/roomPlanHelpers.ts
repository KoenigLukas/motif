import { expect, type Locator, type Page } from '@playwright/test';
import type { Driver, TestRoom, TestUser } from './driver/types';
import { actor, openAs, openDialog, ROOM_IDS, roomOf, SPEAKER_IDS, speakerOf, type SpeakerRef } from './roomHelpers';

export { ROOM_IDS };

/** The plan routes and speakers of the C4.12 `room-plan` scenarios (src/mock/scenarios.ts). */
export const planPath = (roomId: string): string => `/rooms/${roomId}/plan`;
const PLAN_SPEAKER_IDS = {
  kitchen: '0193a5f2-7c1e-7000-8000-000000000301',
  atticLamp: '0193a5f2-7c1e-7000-8000-000000000305',
  atticRadio: '0193a5f2-7c1e-7000-8000-000000000306',
} as const;

/** The plan drawing: the floor with its markers, named "Plan of <room>, ...". */
export const planFloor = (page: Page): Locator => page.locator('main [aria-label^="Plan of "]').first();

/** The polite status line of the plan screen. */
export const planStatus = (page: Page): Locator => page.locator('main p[role="status"]');

/** The marker of a speaker on the floor, a button named by where it stands. */
export const planMarker = (page: Page, speakerName: string): Locator =>
  planFloor(page).getByRole('button', { name: new RegExp(`^${speakerName}, `) });

/** The chip of an unplaced speaker in the tray under the plan. */
export const trayChip = (page: Page, speakerName: string): Locator =>
  page.getByRole('list', { name: 'Not placed' }).getByRole('button', { name: new RegExp(`^${speakerName}, `) });

/** The size of the seeded plans: 6 m x 4 m (src/mock/scenarios.ts). */
export const PLAN_SIZE = { width: 600, height: 400 } as const;

/**
 * A plan point in centimetres (origin bottom-left, `y` upwards, D-206) as viewport pixels, through the
 * floor's own box: it is drawn to scale, so the plan's width is the box's width.
 */
export async function planToScreen(
  page: Page,
  x: number,
  y: number,
  size: { width: number; height: number } = PLAN_SIZE,
): Promise<{ x: number; y: number }> {
  await planFloor(page).scrollIntoViewIfNeeded();
  const box = await planFloor(page).boundingBox();
  if (!box) {
    throw new Error('The plan is not on screen.');
  }
  return { x: box.x + (x / size.width) * box.width, y: box.y + (1 - y / size.height) * box.height };
}

/** The middle of an element in viewport pixels. */
export async function centreOf(target: Locator): Promise<{ x: number; y: number }> {
  const box = await target.boundingBox();
  if (!box) {
    throw new Error('The element is not on screen.');
  }
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

/** A mouse drag from the middle of `from` to a plan point, in steps like a hand. */
export async function dragToPlan(page: Page, from: Locator, x: number, y: number): Promise<void> {
  // Mouse events wait for nothing: a dialog that is still fading out would take the press.
  await from.click({ trial: true });
  // The plan is scrolled into view first, so both points are measured after the page has stopped moving.
  const end = await planToScreen(page, x, y);
  const start = await centreOf(from);
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await page.mouse.move(end.x, end.y, { steps: 8 });
  await page.mouse.up();
}

/** Metres in a "1.2 m from the left, 2.5 m from the bottom" sentence. */
export function parsePosition(text: string): { left: number; bottom: number } {
  const match = /([\d.]+) m from the left, ([\d.]+) m from the bottom/.exec(text);
  if (!match) {
    throw new Error(`No position in "${text}".`);
  }
  return { left: Number(match[1]), bottom: Number(match[2]) };
}

/** The row of one speaker in the plan's speaker list. */
export function planRow(page: Page, speakerName: string): Locator {
  return page.locator('main li').filter({ has: page.getByRole('link', { name: new RegExp(`^${speakerName}`) }) });
}

/**
 * The seeded `room-plan` Attic of the mock (plan 6 m x 4 m, Attic lamp at 3 m / 2 m, Attic radio
 * offline and not placed); Manage on the room. The room-plan tests run on the mock only.
 */
export async function atticPlan(
  driver: Driver,
): Promise<{ room: TestRoom; lamp: SpeakerRef; radio: SpeakerRef; user: TestUser }> {
  const room = await roomOf(driver, 'attic', 'Attic');
  const [lamp, radio] = await Promise.all([
    speakerOf(driver, PLAN_SPEAKER_IDS.atticLamp, 'Attic lamp', { room }),
    speakerOf(driver, PLAN_SPEAKER_IDS.atticRadio, 'Attic radio', { room, online: false }),
  ]);
  // Placing a speaker needs Manage on the speaker as well as on the room.
  const user = await actor(driver, { manageRooms: [room], manageSpeakers: [lamp, radio] });
  return { room, lamp, radio, user };
}

/** Mock: the seeded Patio of `room-plan-none` (no plan, one speaker). Stack: the same through the driver. */
export async function patioWithoutPlan(driver: Driver): Promise<{ room: TestRoom; deck: SpeakerRef; user: TestUser }> {
  const room = await roomOf(driver, 'patio', 'Patio');
  const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck', { room });
  const user = await actor(driver, { manageRooms: [room] });
  return { room, deck, user };
}

/** A speaker name as the drawing labels it: shortened with an ellipsis after 16 characters (RP-3). */
export function drawnName(name: string): string {
  const chars = Array.from(name);
  return chars.length > 16 ? `${chars.slice(0, 16).join('')}…` : name;
}

/** Waits until the plan screen shows its drawing. */
export async function expectPlanShown(page: Page): Promise<void> {
  await expect(page.getByRole('heading', { level: 1, name: 'Room plan' })).toBeVisible();
  await expect(planFloor(page)).toBeVisible();
}

/** The states of the plan screen for the merged accessibility pass (rooms-accessibility-responsive.spec.ts). */
export const ROOM_PLAN_SCREENS = [
  {
    name: 'view',
    scenario: 'room-plan',
    ready: async (page: Page, driver: Driver) => {
      const world = await atticPlan(driver);
      await openAs(page, driver, world.user, planPath(world.room.id), 'room-plan');
      await expectPlanShown(page);
      await expect(planRow(page, world.lamp.name)).toBeVisible();
    },
  },
  {
    name: 'no plan',
    scenario: 'room-plan-none',
    ready: async (page: Page, driver: Driver) => {
      const world = await patioWithoutPlan(driver);
      await openAs(page, driver, world.user, planPath(world.room.id), 'room-plan-none');
      await expect(page.getByRole('button', { name: 'Create plan' })).toBeVisible();
    },
  },
  {
    name: 'size dialog',
    scenario: 'room-plan',
    ready: async (page: Page, driver: Driver) => {
      const world = await atticPlan(driver);
      await openAs(page, driver, world.user, planPath(world.room.id), 'room-plan');
      await expectPlanShown(page);
      await page.getByRole('button', { name: 'Change size' }).click();
      await expect(openDialog(page, 'Change size of the plan')).toBeVisible();
    },
  },
  {
    name: 'marker selected',
    scenario: 'room-plan',
    ready: async (page: Page, driver: Driver) => {
      const world = await atticPlan(driver);
      await openAs(page, driver, world.user, planPath(world.room.id), 'room-plan');
      await expectPlanShown(page);
      await planMarker(page, world.lamp.name).click();
      await expect(planMarker(page, world.lamp.name)).toHaveAttribute('aria-pressed', 'true');
    },
  },
  {
    name: 'exact position dialog',
    scenario: 'room-plan',
    ready: async (page: Page, driver: Driver) => {
      const world = await atticPlan(driver);
      await openAs(page, driver, world.user, planPath(world.room.id), 'room-plan');
      await expectPlanShown(page);
      await page.getByRole('button', { name: `More actions for ${world.radio.name}` }).click();
      await page.getByRole('menuitem', { name: 'Exact position' }).click();
      await expect(openDialog(page, `Position of ${world.radio.name}`)).toBeVisible();
    },
  },
] as const;
