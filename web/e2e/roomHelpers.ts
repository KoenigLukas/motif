import { expect, type Locator, type Page } from '@playwright/test';
import type {
  Driver,
  GrantResource,
  SimFault,
  TestPlayback,
  TestRoom,
  TestSpeakerGroup,
  TestUser,
} from './driver/types';
import { throughMore } from './appNav';
import { callMock } from './live';
import {
  ANALOG_AND_HDMI,
  expectToast,
  openAs,
  openLiveAs,
  operationCount,
  requestCounter,
  SPEAKER_IDS,
  uniqueName,
  type SpeakerRef,
} from './speakerHelpers';

/** The IDs of the C4 mock rooms, speakers and speaker groups (src/mock/scenarios.ts). */
export const ROOM_IDS = {
  kitchen: '0193a5f2-7c1e-7000-8000-000000000201',
  livingRoom: '0193a5f2-7c1e-7000-8000-000000000202',
  patio: '0193a5f2-7c1e-7000-8000-000000000203',
  study: '0193a5f2-7c1e-7000-8000-000000000204',
  attic: '0193a5f2-7c1e-7000-8000-000000000205',
} as const;

export const GROUP_IDS = {
  evening: '0193a5f2-7c1e-7000-8000-000000000701',
  party: '0193a5f2-7c1e-7000-8000-000000000702',
  weekend: '0193a5f2-7c1e-7000-8000-000000000703',
  garden: '0193a5f2-7c1e-7000-8000-000000000704',
} as const;

export { expectToast, operationCount, SPEAKER_IDS };

export const mainHeading = (page: Page): Locator => page.getByRole('heading', { level: 1 });

/** The card of a room, a speaker group or a speaker without a room on Home, found by its name. */
export const placeCard = (page: Page, name: string): Locator =>
  page.locator('main').getByRole('list', { name: 'Places' }).getByRole('article', { name, exact: true });

/** Opens the dialog of one entry of Create on Home. */
export async function openCreate(page: Page, kind: 'Room' | 'Speaker group'): Promise<Locator> {
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('menuitem', { name: kind, exact: true }).click();
  return openDialog(page, `Create ${kind.toLowerCase()}`);
}

/** The confirm dialog that is open (role alertdialog). */
export const openDialog = (page: Page, name: string | RegExp): Locator => page.getByRole('alertdialog', { name });

/** A member row of the members section ("Speakers (n)" list on a room or speaker group). */
export function memberRow(page: Page, speakerName: string): Locator {
  return page
    .locator('main')
    .getByRole('list')
    .getByRole('listitem')
    .filter({ has: page.getByRole('link', { name: speakerName, exact: true }) });
}

/**
 * Goes to a screen through the main navigation (keeps the mock's state; a reload would reset it).
 * Rooms and speaker groups are one list on Home.
 */
export async function navigateTo(page: Page, linkName: 'Speakers' | 'Home' | 'Rooms' | 'Speaker groups'): Promise<void> {
  if (linkName === 'Speakers') {
    await throughMore(page, (scope) => scope.getByRole('link', { name: 'Speakers', exact: true }).click());
    return;
  }
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Home', exact: true }).click();
}

/** The "Add speakers to ..." picker, a plain modal dialog (role dialog). */
export const pickerDialog = (page: Page, name: string | RegExp): Locator => page.getByRole("dialog", { name });

/** Ticks one speaker in a picker (a click on its row; the native input sits under the styled box). */
export async function chooseSpeaker(dialog: Locator, speakerName: string): Promise<void> {
  await dialog.locator("label").filter({ hasText: speakerName }).first().click();
  await expect(dialog.getByRole("checkbox", { name: new RegExp(speakerName) })).toBeChecked();
}

// ---------------------------------------------------------------------------------------------
// Setup that runs on the mock (seeded scenario) and on the real stack (driver, node-sim).
// ---------------------------------------------------------------------------------------------

/** The IDs of the two C4 Attic speakers of the mock (src/mock/scenarios.ts). */
export const ATTIC_SPEAKER_IDS = {
  lamp: '0193a5f2-7c1e-7000-8000-000000000305',
  radio: '0193a5f2-7c1e-7000-8000-000000000306',
} as const;

/** Mock: the seeded room `key` with the fixed name `name`. Stack: a new room with a run-unique name. */
export async function roomOf(driver: Driver, key: keyof typeof ROOM_IDS, name: string): Promise<TestRoom> {
  return driver.kind === 'mock' ? { id: ROOM_IDS[key], name } : driver.createRoom({ name });
}

/**
 * Mock: the seeded speaker `mockId` (the scenario decides its state). Stack: a new Bluetooth-capable
 * node-sim speaker with a run-unique name, adopted into `room`, online or offline.
 */
export async function speakerOf(
  driver: Driver,
  mockId: string,
  name: string,
  options: { room?: TestRoom; online?: boolean; faults?: readonly (readonly [string, SimFault])[] } = {},
): Promise<SpeakerRef> {
  if (driver.kind === 'mock') {
    return { id: mockId, name };
  }
  const node = await driver.createNode({ outputs: ANALOG_AND_HDMI, bluetooth: true });
  for (const [operationId, fault] of options.faults ?? []) {
    await driver.setFault(node, operationId, fault);
  }
  const speaker = await driver.adoptNode(driver.firstAdmin(), node, { name: uniqueName(name), room: options.room });
  await driver.waitOnline(speaker);
  if (options.online === false) {
    await driver.goOffline(node);
    await driver.waitOffline(speaker);
  }
  return { id: speaker.id, name: speaker.name, node };
}

/** Mock: the seeded speaker group `key`. Stack: a new speaker group of the given members. */
export async function groupOf(
  driver: Driver,
  key: keyof typeof GROUP_IDS,
  name: string,
  members: readonly SpeakerRef[],
  description?: string,
): Promise<TestSpeakerGroup> {
  return driver.kind === 'mock'
    ? { id: GROUP_IDS[key], name }
    : driver.createSpeakerGroup({ name, description, speakerIds: members.map((m) => m.id) });
}

export interface Rights {
  readonly role?: 'standard' | 'admin';
  readonly useSpeakers?: readonly SpeakerRef[];
  readonly manageSpeakers?: readonly SpeakerRef[];
  readonly useRooms?: readonly TestRoom[];
  readonly manageRooms?: readonly TestRoom[];
  readonly useGroups?: readonly TestSpeakerGroup[];
  readonly manageGroups?: readonly TestSpeakerGroup[];
}

/** Mock: Anna or Lena, whose rights the scenario seeds. Stack: a new user with exactly these direct grants. */
export async function actor(driver: Driver, rights: Rights = {}): Promise<TestUser> {
  const user = await driver.createUser({ role: rights.role });
  if (driver.kind === 'mock') {
    return user;
  }
  const grants: [GrantResource, 'use' | 'manage'][] = [
    ...(rights.useSpeakers ?? []).map((s): [GrantResource, 'use'] => [{ speakerId: s.id }, 'use']),
    ...(rights.manageSpeakers ?? []).map((s): [GrantResource, 'manage'] => [{ speakerId: s.id }, 'manage']),
    ...(rights.useRooms ?? []).map((room): [GrantResource, 'use'] => [{ room }, 'use']),
    ...(rights.manageRooms ?? []).map((room): [GrantResource, 'manage'] => [{ room }, 'manage']),
    ...(rights.useGroups ?? []).map((speakerGroup): [GrantResource, 'use'] => [{ speakerGroup }, 'use']),
    ...(rights.manageGroups ?? []).map((speakerGroup): [GrantResource, 'manage'] => [{ speakerGroup }, 'manage']),
  ];
  for (const [resource, right] of grants) {
    await driver.grant({ subject: { user }, resource, right });
  }
  return user;
}

type PlayTarget = { room: TestRoom } | { group: TestSpeakerGroup };

/** Starts a session on a room or speaker group: the mock control, or startPlayback on the stack. */
export async function play(page: Page, driver: Driver, target: PlayTarget): Promise<TestPlayback | undefined> {
  if (driver.kind === 'mock') {
    await callMock(
      page,
      'room' in target ? 'startRoomPlayback' : 'startSpeakerGroupPlayback',
      'room' in target ? target.room.id : target.group.id,
    );
    return undefined;
  }
  return driver.startPlayback(
    'room' in target ? { kind: 'room', room: target.room } : { kind: 'speakerGroup', group: target.group },
  );
}

/** Stops a session started with play(). */
export async function stop(page: Page, driver: Driver, target: PlayTarget, playback?: TestPlayback): Promise<void> {
  if (driver.kind === 'mock') {
    await callMock(
      page,
      'room' in target ? 'stopRoomPlayback' : 'stopSpeakerGroupPlayback',
      'room' in target ? target.room.id : target.group.id,
    );
    return;
  }
  if (!playback) {
    throw new Error('stop needs the session that play() returned.');
  }
  expect(await driver.stopPlayback(playback), 'stopPlayback').toBe(200);
}

/**
 * openAs for a test that changes things through the driver while the page is open: on the stack it waits
 * until the event stream is open (a change before that is lost); the mock path is openAs.
 */
export async function openLiveOnStack(
  page: Page,
  driver: Driver,
  user: TestUser,
  path: string,
  scenario: string,
): Promise<void> {
  if (driver.kind === 'stack') {
    await openLiveAs(page, driver, user, path, scenario);
    return;
  }
  await openAs(page, driver, user, path, scenario);
}

export { openAs, requestCounter, uniqueName };
export type { SpeakerRef };
