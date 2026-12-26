import type { Locator, Page } from '@playwright/test';
import { expectScreenPasses } from './axe';
import { expect, test } from './driver/fixtures';
import type { Driver, TestUser } from './driver/types';
import { callMock } from './live';
import {
  accessHeading,
  accessSection as shownSection,
  membersSection,
  permWorld,
  personOf,
  setAccess,
  userGroupOf,
  userIdOf,
  USER_GROUP_IDS,
  type PermWorld,
  type Person,
} from './permissionHelpers';
import {
  actor,
  expectToast,
  mainHeading,
  openAs,
  openLiveOnStack,
  requestCounter,
  roomOf,
  ROOM_IDS,
} from './roomHelpers';

// Browser tests of the user group and permission screens (CD4, web/design/flows/permissions.md,
// "Acceptance hooks") on the contract mock and (tests tagged @integrated) on the real stack (docs/integration.md);
// every test creates its own users, groups, rooms, speakers and grants through the driver.
// Not run in a browser, by design:
// - FR-PERM-012 "Last administrator keeps the right" / "Granting a second administrator": the switch
//   belongs to profile-and-admin-accounts (PA-14); only its effect (GE-9) is checked here.
// - FR-PERM-007 "Removing one source of inherited Use preserves other grants": the effect is server
//   side; only the consequence text of the confirmations is checked.
// - FR-PERM-001 "Self-escalation is impossible" beyond the screens: the server answers 403; the screens
//   have no control for it (NA-1).
// - NFR-PERM-001 and FR-PERM-010 "A standard user can read only their own permissions": server side.
//
// The mock's state lives in the page, so every mock test moves between screens with in-app links. On the
// stack the lists hold the groups, rooms and users of other tests: a test looks at its own items, never at
// the whole list or at counts. The stack's "other" group stands in for the mock's Default group, so that
// no test grants rights to the shared default group.

const INTEGRATED = { tag: '@integrated' };
const ADMIN = 'user-groups-admin';
const UNKNOWN_ID = '0193a5f2-7c1e-7000-8000-0000000009ff';

/** One kind of the access editor, after a press on its segment: only the chosen kind is shown. */
async function accessSection(page: Page, kind: 'Speakers' | 'Rooms' | 'Speaker groups'): Promise<Locator> {
  await page.locator('label').filter({ has: page.getByRole('radio', { name: new RegExp(`^${kind}\\s*(,|$)`) }) }).click();
  const section = shownSection(page, kind);
  await expect(section).toBeVisible();
  return section;
}

const open = (page: Page, driver: Driver, user: TestUser, path: string, scenario = ADMIN) =>
  openAs(page, driver, user, path, scenario);

/** Opens the Kids group of the world and waits for its access editor (and, on the stack and when `live`, the event stream). */
async function openKids(page: Page, driver: Driver, admin: TestUser, world: PermWorld, live = false): Promise<void> {
  if (live) {
    await openLiveOnStack(page, driver, admin, `/admin/user-groups/${world.kids.id}`, ADMIN);
  } else {
    await open(page, driver, admin, `/admin/user-groups/${world.kids.id}`);
  }
  await expect(mainHeading(page)).toHaveText(world.kids.name);
  await expect(
    (await accessSection(page, 'Rooms')).getByRole('checkbox', { name: `Can play ${world.kitchen.name}`, exact: true }),
  ).toBeVisible();
}

/** Opens a user's screen and waits for the editor and the effective rights. */
async function openUser(
  page: Page,
  driver: Driver,
  admin: TestUser,
  person: Person,
  scenario = ADMIN,
): Promise<void> {
  const id = await userIdOf(page, driver, person);
  await open(page, driver, admin, `/admin/users/${id}`, scenario);
  await expect(page.getByRole('heading', { level: 2, name: 'May use' })).toBeVisible();
  await expect(page.getByRole('heading', { level: 2, name: 'Account' })).toBeVisible();
}

test.describe('Standard users and the administration screens', () => {
  // Verifies: FR-PERM-001 (Self-escalation is impossible)
  // Verifies: FR-PERM-008 (User-group information requires administrator status)
  // Verifies: FR-APP-003 (Standard user lacks Manage)
  // Verifies: FR-PERM-004 (Hidden item looks absent)
  test('a standard user gets Page not found for every administration address, without a request', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const kids = await userGroupOf(driver, 'kids', 'Kids');
    const user = await actor(driver);
    const listed = requestCounter(page, driver, 'listUserGroups', 'GET', /\/user-groups$/);
    const read = requestCounter(page, driver, 'getUserGroup', 'GET', /\/user-groups\/[^/]+$/);
    const rights = requestCounter(page, driver, 'getUserRights', 'GET', /\/users\/[^/]+\/rights$/);
    await open(page, driver, user, '/admin/user-groups', 'user-groups');
    await expect(mainHeading(page)).toHaveText('Page not found');
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Administration' })).toHaveCount(0);
    const [bertPath, annaPath] = driver.kind === 'mock' ? ['0193a5f2-7c1e-7000-8000-000000000003', '0193a5f2-7c1e-7000-8000-000000000001'] : [UNKNOWN_ID, UNKNOWN_ID];
    for (const path of [
      `/admin/user-groups/${driver.kind === 'mock' ? USER_GROUP_IDS.kids : kids.id}`,
      `/admin/users/${bertPath}`,
      `/admin/users/${annaPath}`,
    ]) {
      await open(page, driver, user, path, 'user-groups');
      await expect(mainHeading(page)).toHaveText('Page not found');
    }
    expect(await listed()).toBe(0);
    expect(await read()).toBe(0);
    expect(await rights()).toBe(0);
  });
});

test.describe('Members editor (replace-all)', () => {
  // Verifies: FR-PERM-008 (Replace members)
  // Verifies: FR-PERM-012 (Administrator status cannot be set on a group)
  test('adds members from the picker as "Added, not saved" and saves exactly that set', async ({
    page,
    driver,
  }) => {
    const admin = await actor(driver, { role: 'admin' });
    const world = await permWorld(driver);
    const lena = await personOf(driver, 'lena');
    const { kids, anna, bert } = world;
    const saved = requestCounter(page, driver, 'replaceUserGroupMembers', 'PUT', /\/user-groups\/[^/]+\/members$/);
    await openKids(page, driver, admin, world);
    const members = membersSection(page);
    await expect(members.getByRole('heading', { name: 'Members (2)' })).toBeVisible();
    // FR-PERM-012: no administrator control on a user group.
    await expect(page.locator('main').getByRole('switch')).toHaveCount(0);
    await expect(members.getByRole('link', { name: anna.name, exact: true })).toBeVisible();
    await expect(members.getByRole('button', { name: `Remove ${bert.name} from ${kids.name}` })).toBeVisible();

    await members.getByRole('button', { name: 'Add members' }).click();
    const picker = page.getByRole('dialog', { name: `Add members to ${kids.name}` });
    await expect(picker.getByRole('checkbox', { name: new RegExp(anna.name) })).toHaveCount(0);
    await picker.locator('label').filter({ hasText: lena.name }).first().click();
    await expect(picker.getByText('1 selected.')).toBeVisible();
    await picker.getByRole('button', { name: `Add ${lena.name}` }).click();

    await expect(members.getByText('Added, not saved')).toBeVisible();
    await expect(members.getByRole('status')).toHaveText('Unsaved changes: 1 added.');
    expect(await saved()).toBe(0);
    await members.getByRole('button', { name: 'Save members' }).click();
    await expectToast(page, `Members of ${kids.name} saved.`);
    await expect(members.getByRole('heading', { name: 'Members (3)' })).toBeVisible();
    await expect(members.getByText('Added, not saved')).toHaveCount(0);
    await expect(members.getByRole('button', { name: 'Save members' })).toHaveCount(0);
    expect(await saved()).toBe(1);
  });
});

test.describe('Access editor on a user group', () => {
  // Verifies: FR-APP-014 (Grant Manage)
  // Verifies: FR-PERM-006 (Use without manage)
  test('shows the stored grants per section and raises Use to Manage without a confirmation', async ({
    page,
    driver,
  }) => {
    const admin = await actor(driver, { role: 'admin' });
    const world = await permWorld(driver);
    const { kids, kitchen, patio, party } = world;
    const saved = requestCounter(page, driver, 'replaceUserGroupGrants', 'PUT', /\/user-groups\/[^/]+\/grants\/[^/]+$/);
    await openKids(page, driver, admin, world);
    const rooms = await accessSection(page, 'Rooms');
    await expect(rooms.getByRole('heading', { name: accessHeading(driver, 'Rooms', 1, 5) })).toBeVisible();
    await expect(rooms.getByText(`Can play on a room also lets the members of ${kids.name} play each of its speakers on their own.`)).toBeVisible();
    await expect(rooms.getByRole('checkbox', { name: `Can play ${kitchen.name}`, exact: true })).toBeChecked();
    await expect(rooms.getByRole('checkbox', { name: `Can manage ${kitchen.name}`, exact: true })).not.toBeChecked();
    await expect(rooms.getByRole('checkbox', { name: `Can play ${patio.name}`, exact: true })).not.toBeChecked();
    await expect((await accessSection(page, 'Speaker groups')).getByRole('checkbox', { name: `Can manage ${party.name}`, exact: true })).toBeChecked();

    await accessSection(page, 'Rooms');
    await setAccess(rooms, 'manage', patio.name, true);
    await expect(rooms.getByRole('checkbox', { name: `Can play ${patio.name}`, exact: true })).toBeChecked();
    await expect(rooms.getByText('Unsaved changes: 1 added.')).toBeVisible();
    // Another kind holds no edits and offers no Save; the segment of this one keeps its mark, and its edits stay.
    await expect((await accessSection(page, 'Speakers')).getByRole('button', { name: 'Save speaker access' })).toHaveCount(0);
    await expect(page.getByRole('radio', { name: /^Rooms\s*, unsaved changes$/ })).toBeVisible();
    await accessSection(page, 'Rooms');

    await rooms.getByRole('button', { name: 'Save room access' }).click();
    await expectToast(page, `Access to rooms saved for user group ${kids.name}.`);
    await expect(rooms.getByRole('heading', { name: accessHeading(driver, 'Rooms', 2, 5) })).toBeVisible();
    await expect(rooms.getByRole('checkbox', { name: `Can manage ${patio.name}`, exact: true })).toBeChecked();
    expect(await saved()).toBe(1);
  });
});

test.describe('A rights change while a standard user has a screen open', () => {
  // Verifies: FR-APP-003 (Rights change while the page is open)
  // Verifies: FR-APP-014 (Grant Manage)
  test('granting Manage shows the edit controls, revoking everything shows Page not found in place', async ({
    page,
    driver,
  }) => {
    const kitchen = await roomOf(driver, 'kitchen', 'Kitchen');
    const patio = await roomOf(driver, 'patio', 'Patio');
    const user = await actor(driver, { useRooms: [kitchen], manageRooms: [patio] });
    await openLiveOnStack(page, driver, user, `/rooms/${kitchen.id}`, 'rooms');
    await expect(mainHeading(page)).toHaveText(kitchen.name);
    await expect(page.getByRole('button', { name: 'Edit details' })).toHaveCount(0);
    await callMock(page, 'replaceDirectGrants', '0193a5f2-7c1e-7000-8000-000000000001', 'rooms', [
      { itemId: ROOM_IDS.kitchen, manage: true },
      { itemId: ROOM_IDS.patio, manage: true },
      { itemId: ROOM_IDS.study, manage: true },
      { itemId: ROOM_IDS.attic, manage: true },
    ]);
    await expect(page.getByRole('button', { name: 'Edit details' })).toBeVisible();
    await expect(mainHeading(page)).toHaveText(kitchen.name);

    await callMock(page, 'replaceDirectGrants', '0193a5f2-7c1e-7000-8000-000000000001', 'rooms', [
      { itemId: ROOM_IDS.patio, manage: true },
    ]);
    await expect(mainHeading(page)).toHaveText('Page not found');
  });
});

interface ScreenContext {
  readonly page: Page;
  readonly driver: Driver;
  readonly admin: TestUser;
  readonly world: PermWorld;
}

const SCREENS = [
  {
    name: '/admin/user-groups',
    ready: async ({ page, driver, admin }: ScreenContext) => {
      await open(page, driver, admin, '/admin/user-groups');
      await expect(page.getByRole('list', { name: 'User groups' })).toBeVisible();
    },
  },
  {
    name: '/admin/user-groups/:id (members and access)',
    ready: async ({ page, driver, admin, world }: ScreenContext) => {
      await openKids(page, driver, admin, world);
      await expect(membersSection(page).getByRole('link', { name: world.anna.name, exact: true })).toBeVisible();
      await expect((await accessSection(page, 'Speakers')).getByRole('checkbox', { name: `Can play ${world.deck.name}`, exact: true })).toBeVisible();
      await expect((await accessSection(page, 'Speaker groups')).getByRole('checkbox', { name: `Can play ${world.party.name}`, exact: true })).toBeVisible();
    },
  },
  {
    name: '/admin/users/:id (May use, with rights through a group)',
    ready: async ({ page, driver, admin, world }: ScreenContext) => {
      await openUser(page, driver, admin, world.anna);
      const rooms = await accessSection(page, 'Rooms');
      await expect(rooms.getByRole('link', { name: world.patio.name, exact: true })).toBeVisible();
      await expect(rooms.getByRole('checkbox', { name: `Can play ${world.patio.name}`, exact: true })).toBeVisible();
      await expect((await accessSection(page, 'Speaker groups')).getByRole('checkbox', { name: `Can play ${world.party.name}`, exact: true })).toBeVisible();
      // What the group gives stands under the item, with a link to the group.
      await expect(page.getByRole('link', { name: `Through user group ${world.kids.name}` }).first()).toBeVisible();
    },
  },
] as const;

// One merged pass over the user group and permission screens (ADR 0094).
// Verifies: NFR-APP-002 (Narrow viewport)
test('the permission screens pass axe, overflow and targets', async ({ page, driver }) => {
  test.setTimeout(300_000);
  const admin = await actor(driver, { role: 'admin' });
  const world = await permWorld(driver);
  for (const screen of SCREENS) {
    await page.setViewportSize({ width: 1280, height: 800 });
    await screen.ready({ page, driver, admin, world });
    await expectScreenPasses(page, screen.name);
  }
});
