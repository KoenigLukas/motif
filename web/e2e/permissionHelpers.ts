import { expect, test, type Locator, type Page } from '@playwright/test';
import type { Driver, TestGroup, TestRoom, TestSpeakerGroup, TestUser } from './driver/types';
import { groupOf, roomOf, SPEAKER_IDS, speakerOf, type SpeakerRef } from './roomHelpers';

/** The IDs of the C4.11 user-group mock scenarios (src/mock/scenarios.ts). */
const USER_IDS = {
  anna: '0193a5f2-7c1e-7000-8000-000000000001',
  lena: '0193a5f2-7c1e-7000-8000-000000000002',
  bert: '0193a5f2-7c1e-7000-8000-000000000003',
} as const;

export const USER_GROUP_IDS = {
  default: '0193a5f2-7c1e-7000-8000-000000000101',
  kids: '0193a5f2-7c1e-7000-8000-000000000102',
  guests: '0193a5f2-7c1e-7000-8000-000000000103',
} as const;

type AccessKindTitle = 'Speakers' | 'Rooms' | 'Speaker groups';

/** One section ("Speakers (1 of 5)", "Rooms (..)", ..) of the access editor, found as a region by its heading. */
export function accessSection(page: Page, kind: AccessKindTitle): Locator {
  return page.getByRole('region', { name: new RegExp(`^${kind} \\(\\d+ of \\d+\\)$`) });
}

/** The "Members (n)" section of a user group screen. */
export const membersSection = (page: Page): Locator => page.getByRole('region', { name: /^Members \(\d+\)$/ });

/** Ticks or unticks one checkbox of an access section; the box is named "Can play Deck" or "Can manage Deck". */
export async function setAccess(
  section: Locator,
  right: 'play' | 'manage',
  item: string,
  checked: boolean,
): Promise<void> {
  const box = section.getByRole('checkbox', { name: `${right === 'play' ? 'Can play' : 'Can manage'} ${item}`, exact: true });
  // The native input is visually hidden under the styled box; the click goes to its wrapping label.
  if ((await box.isChecked()) !== checked) {
    await box.locator('xpath=ancestor::label').click();
  }
  if (checked) {
    await expect(box).toBeChecked();
  } else {
    await expect(box).not.toBeChecked();
  }
}

// ---------------------------------------------------------------------------------------------
// Setup that runs on the mock (seeded scenario) and on the real stack (driver).
// ---------------------------------------------------------------------------------------------

/** A user as the screens show them: the mock's seeded name, or the run-unique username on the stack. */
export interface Person {
  readonly user: TestUser;
  readonly name: string;
  readonly mockId: string;
}

const MOCK_NAMES = { anna: 'Anna', lena: 'Lena', bert: 'Bert' } as const;

/** Mock: the seeded Anna, Lena or Bert. Stack: a new user (Lena is an administrator). */
export async function personOf(driver: Driver, key: keyof typeof USER_IDS): Promise<Person> {
  if (driver.kind === 'mock') {
    const user: TestUser = { username: key, password: 'pass', role: key === 'lena' ? 'admin' : 'standard' };
    return { user, name: MOCK_NAMES[key], mockId: USER_IDS[key] };
  }
  const user = await driver.createUser({ role: key === 'lena' ? 'admin' : 'standard' });
  return { user, name: user.username, mockId: USER_IDS[key] };
}

/** Mock: the seeded user group `key`. Stack: a new user group with a run-unique name. */
export async function userGroupOf(
  driver: Driver,
  key: keyof typeof USER_GROUP_IDS,
  name: string,
): Promise<TestGroup> {
  return driver.kind === 'mock' ? { id: USER_GROUP_IDS[key], name } : driver.createUserGroup();
}

/** The ID of a user for an /admin/users/:id address: the seed, or a lookup in the signed-in page's session. */
export async function userIdOf(page: Page, driver: Driver, person: Person): Promise<string> {
  if (driver.kind === 'mock') {
    return person.mockId;
  }
  const response = await page.request.get('/api/v1/users');
  expect(response.status(), 'listUsers').toBe(200);
  const { items } = (await response.json()) as { items: { id: string; username: string }[] };
  const found = items.find((u) => u.username === person.name);
  if (!found) {
    throw new Error(`User ${person.name} is not on the server.`);
  }
  return found.id;
}

/** The text of a "Rooms (1 of 5)" section heading; the stack holds other tests' items, so its total is open. */
export function accessHeading(driver: Driver, kind: AccessKindTitle, shown: number, total: number): string | RegExp {
  return driver.kind === 'mock' ? `${kind} (${shown} of ${total})` : new RegExp(`^${kind} \\(${shown} of \\d+\\)$`);
}

export interface PermWorld {
  readonly kids: TestGroup;
  /** Mock: the Default group, which holds everybody. Stack: a second group, so no shared group is touched. */
  readonly other: TestGroup;
  readonly anna: Person;
  readonly bert: Person;
  readonly kitchen: TestRoom;
  readonly patio: TestRoom;
  readonly study: TestRoom;
  readonly evening: TestSpeakerGroup;
  readonly party: TestSpeakerGroup;
  readonly left: SpeakerRef;
  readonly deck: SpeakerRef;
}

/**
 * The world of the C4.11 `user-groups` scenarios (src/mock/scenarios.ts). Kids (Anna, Bert): Use on
 * Kitchen and Evening, Manage on Party and on Living room left. The other group (Bert): Use on Evening.
 * Anna also holds direct Use on Living room left and direct Manage on Patio; Deck is in Patio.
 * The mock seeds all of it; the stack gets it through the driver, with run-unique names.
 */
export async function permWorld(driver: Driver): Promise<PermWorld> {
  if (driver.kind === 'stack') {
    // Two simulated nodes, two users and their grants take a while on a shared stack.
    test.slow();
  }
  const kids = await userGroupOf(driver, 'kids', 'Kids');
  const other = await userGroupOf(driver, 'default', 'Default');
  const anna = await personOf(driver, 'anna');
  const bert = await personOf(driver, 'bert');
  const kitchen = await roomOf(driver, 'kitchen', 'Kitchen');
  const patio = await roomOf(driver, 'patio', 'Patio');
  const study = await roomOf(driver, 'study', 'Study');
  const [left, deck] = await Promise.all([
    speakerOf(driver, SPEAKER_IDS.livingRoomLeft, 'Living room left'),
    speakerOf(driver, SPEAKER_IDS.deck, 'Deck', { room: patio }),
  ]);
  const evening = await groupOf(driver, 'evening', 'Evening', [deck]);
  const party = await groupOf(driver, 'party', 'Party', [deck]);
  if (driver.kind === 'stack') {
    await driver.addMembers(kids, [anna.user, bert.user]);
    await driver.addMembers(other, [bert.user]);
    const subject = { group: kids };
    await driver.grant({ subject, resource: { room: kitchen }, right: 'use' });
    await driver.grant({ subject, resource: { speakerGroup: evening }, right: 'use' });
    await driver.grant({ subject, resource: { speakerGroup: party }, right: 'manage' });
    await driver.grant({ subject, resource: { speakerId: left.id }, right: 'manage' });
    await driver.grant({ subject: { group: other }, resource: { speakerGroup: evening }, right: 'use' });
    await driver.grant({ subject: { user: anna.user }, resource: { speakerId: left.id }, right: 'use' });
    await driver.grant({ subject: { user: anna.user }, resource: { room: patio }, right: 'manage' });
  }
  return { kids, other, anna, bert, kitchen, patio, study, evening, party, left, deck };
}

