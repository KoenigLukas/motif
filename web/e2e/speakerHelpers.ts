import { expect, type Locator, type Page } from '@playwright/test';
import { admin as deAdmin } from '../src/i18n/catalogs/de/admin';
import { admin as enAdmin } from '../src/i18n/catalogs/en/admin';
import { gotoSignedIn } from './appNav';
import type { Driver, NodeOutput, SimFault, TestNode, TestRoom, TestUser } from './driver/types';
import { appLanguage, gotoMocked } from './helpers';
import { callMock, openLive } from './live';

/** The IDs of the C3 mock speakers and pending nodes (src/mock/scenarios.ts). */
export const SPEAKER_IDS = {
  kitchen: '0193a5f2-7c1e-7000-8000-000000000301',
  livingRoomLeft: '0193a5f2-7c1e-7000-8000-000000000302',
  livingRoomRight: '0193a5f2-7c1e-7000-8000-000000000303',
  deck: '0193a5f2-7c1e-7000-8000-000000000304',
} as const;

export const PENDING_NODE_IDS = {
  kitchen: '0193a5f2-7c1e-7000-8000-000000000401',
  patio: '0193a5f2-7c1e-7000-8000-000000000402',
  hallway: '0193a5f2-7c1e-7000-8000-000000000403',
  garage: '0193a5f2-7c1e-7000-8000-000000000404',
} as const;

/** One row of the speaker list, found by the speaker's exact name. */
export function speakerRow(page: Page, name: string): Locator {
  return page
    .locator('main')
    .getByRole('list', { name: 'Speakers' })
    .getByRole('link', { name, exact: true })
    // A room's pane head can carry the same name as its speaker.
    .and(page.locator('[href^="/speakers/"]'))
    .locator('xpath=ancestor::li[1]');
}

export const speakerHeading = (page: Page): Locator => page.getByRole('heading', { level: 1 });

/** Counts the requests the mock saw for one operation. */
export async function operationCount(page: Page, operationId: string): Promise<number> {
  const log = await callMock<{ operationId: string }[]>(page, 'getRequestLog');
  return log.filter((entry) => entry.operationId === operationId).length;
}

/** Waits for a toast with this text (toasts are polite status regions). */
export async function expectToast(page: Page, text: string | RegExp): Promise<void> {
  await expect(page.getByText(text).first()).toBeVisible();
}

// ---------------------------------------------------------------------------------------------
// Setup that runs on the mock (seeded scenario) and on the real stack (driver, node-sim).
// ---------------------------------------------------------------------------------------------

/** A speaker as a test sees it: a seeded mock speaker, or an adopted node-sim node on the stack. */
export interface SpeakerRef {
  readonly id: string;
  readonly name: string;
  readonly node?: TestNode;
}

let counter = 0;

/**
 * A run-unique name that keeps `base` readable. The counter is per worker, so parallel workers that
 * name their first speaker in the same millisecond got the same name and one adoption failed with
 * 409 name_taken; a random part keeps the workers apart.
 */
export function uniqueName(base: string): string {
  counter += 1;
  return `${base} ${Date.now().toString(36)}${Math.random().toString(36).slice(2, 5)}${counter}`;
}

export const ANALOG_AND_HDMI: readonly NodeOutput[] = [
  { id: 'analog', name: 'Analog (headphone jack)' },
  { id: 'hdmi', name: 'HDMI' },
];

/**
 * Mock: the seeded speaker `mock.key` with its fixed name (the scenario decides its state).
 * Stack: a new node with a run-unique name, adopted by the first administrator, online or offline.
 */
export async function provisionSpeaker(
  driver: Driver,
  options: {
    mock: { key: keyof typeof SPEAKER_IDS; name: string };
    online?: boolean;
    room?: TestRoom;
    outputs?: readonly NodeOutput[];
    /** Log lines the node submits before adoption. */
    logs?: readonly string[];
    /** Faults set before adoption, as [operationId, fault]. */
    faults?: readonly (readonly [string, SimFault])[];
  },
): Promise<SpeakerRef> {
  if (driver.kind === 'mock') {
    return { id: SPEAKER_IDS[options.mock.key], name: options.mock.name };
  }
  const admin = await driver.createUser({ role: 'admin' });
  const node = await driver.createNode({ outputs: options.outputs ?? ANALOG_AND_HDMI });
  for (const [operationId, fault] of options.faults ?? []) {
    await driver.setFault(node, operationId, fault);
  }
  for (const line of options.logs ?? []) {
    await driver.submitLog(node, line);
  }
  const speaker = await driver.adoptNode(admin, node, {
    name: uniqueName(options.mock.name),
    room: options.room,
  });
  await driver.waitOnline(speaker);
  if (options.online === false) {
    await driver.goOffline(node);
    await driver.waitOffline(speaker);
  }
  return { id: speaker.id, name: speaker.name, node };
}

interface PendingFixture {
  /** The name the pending row and the sheet show. */
  readonly placeholder: string;
  /** The code the node shows. */
  readonly code: string;
  readonly id: string;
  readonly node?: TestNode;
}

/** Mock: a seeded pending node. Stack: a new node-sim node, listed as pending with a pairing code. */
export async function pendingNode(
  driver: Driver,
  admin: TestUser,
  mock: { placeholder: string; code: string; id: string },
): Promise<PendingFixture> {
  if (driver.kind === 'mock') {
    return mock;
  }
  const node = await driver.createNode();
  const pending = await driver.pendingSpeaker(admin, node);
  return { placeholder: pending.placeholderName, code: await driver.pairingCode(node), id: pending.id, node };
}

/** Opens the sheet for a new speaker from its pending row, in the language the page shows. */
export async function openNewSpeakerSheet(page: Page, placeholder: string): Promise<Locator> {
  const text = (await appLanguage(page)) === 'de' ? deAdmin : enAdmin;
  const named = (message: string) => message.replace('{name}', placeholder);
  await page.getByRole('button', { name: named(text['admin.pending.addLabel']), exact: true }).click();
  const sheet = page.getByRole('dialog', { name: named(text['admin.pending.sheetTitle']), exact: true });
  await expect(sheet).toBeVisible();
  return sheet;
}

/**
 * Mock: Anna (standard) or Lena (administrator), whose rights the scenario seeds.
 * Stack: a new user with the given grants (speakers and rooms through the driver).
 */
export async function userWith(
  driver: Driver,
  options: {
    role?: 'standard' | 'admin';
    useSpeakers?: readonly SpeakerRef[];
    manageSpeakers?: readonly SpeakerRef[];
    useRooms?: readonly TestRoom[];
  } = {},
): Promise<TestUser> {
  const user = await driver.createUser({ role: options.role });
  if (driver.kind === 'mock') {
    return user;
  }
  for (const speaker of options.useSpeakers ?? []) {
    await driver.grant({ subject: { user }, resource: { speakerId: speaker.id }, right: 'use' });
  }
  for (const speaker of options.manageSpeakers ?? []) {
    await driver.grant({ subject: { user }, resource: { speakerId: speaker.id }, right: 'manage' });
  }
  for (const room of options.useRooms ?? []) {
    await driver.grant({ subject: { user }, resource: { room }, right: 'use' });
  }
  return user;
}

/** Opens a path signed in as `user`: the mock scenario, or a real sign-in on the stack. */
export async function openAs(
  page: Page,
  driver: Driver,
  user: TestUser,
  path: string,
  scenario: string,
): Promise<void> {
  if (driver.kind === 'mock') {
    await gotoMocked(page, `${path}?mockScenario=${scenario}`);
    return;
  }
  await gotoSignedIn(page, driver, user, path);
}

/** Like openAs, and waits until the page's event stream is open (so a later change is seen live). */
export async function openLiveAs(
  page: Page,
  driver: Driver,
  user: TestUser,
  path: string,
  scenario: string,
): Promise<void> {
  if (driver.kind === 'mock') {
    await openLive(page, path, scenario);
    return;
  }
  await driver.signIn(page, user);
  const opened = page.waitForResponse((response) => response.url().includes('/api/v1/events'));
  await page.goto(path);
  await opened;
}

/** Timeout for a change the real server needs a moment to notice (mock: immediate). */
export const liveTimeout = (driver: Driver): number => (driver.kind === 'mock' ? 2_000 : 6_000);

/** Counts a request: the mock's request log, or the browser's own requests on the stack. */
export function requestCounter(
  page: Page,
  driver: Driver,
  operationId: string,
  method: string,
  path: RegExp,
): () => Promise<number> {
  if (driver.kind === 'mock') {
    return () => operationCount(page, operationId);
  }
  let count = 0;
  page.on('request', (request) => {
    // Only App API calls: the page navigation itself is a GET of a path that can end the same way.
    const { pathname } = new URL(request.url());
    if (request.method() === method && pathname.startsWith('/api/v1/') && path.test(pathname)) {
      count += 1;
    }
  });
  return () => Promise.resolve(count);
}
