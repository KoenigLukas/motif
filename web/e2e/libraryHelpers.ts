import { expect, type Locator, type Page } from '@playwright/test';
import { gotoSignedIn } from './appNav';
import type { Driver, TestLibrary } from './driver/types';
import { gotoMocked } from './helpers';
import { callMock, countOperation } from './live';
import { cleanups } from './playbackHelpers';
import { actor, requestCounter, speakerOf, SPEAKER_IDS } from './roomHelpers';

export { callMock, countOperation };

type LibraryKey = 'music' | 'family' | 'podcasts' | 'archive' | 'radio' | 'newShare';

/** The fixed names of the mock's `libraries` scenario. */
const MOCK_NAMES: Record<LibraryKey, string> = {
  music: 'Music',
  family: 'Family NAS',
  podcasts: 'Podcasts',
  archive: 'Old archive',
  radio: 'Radio recordings',
  newShare: 'New share',
};

interface Seeded {
  /** The names the screens show: the mock's fixed names, or run-unique names on the stack. */
  readonly names: Record<LibraryKey, string>;
  /** Stack only: the libraries made for the test. */
  readonly libs: Partial<Record<LibraryKey, TestLibrary>>;
}

/**
 * Mock: the names of the seeded libraries. Stack: makes the libraries `keys` through the driver, in the
 * state their mock namesake has: `music` and `family` published and available, `podcasts`
 * unpublished, `radio` published and disabled, `archive` published and made unavailable (its root
 * hidden). `big` makes `music` the library volume, whose folder `All tracks` has 500 entries.
 * `newShare` (never checked) and a missing mount exist only on the mock.
 */
export async function seedLibraries(
  driver: Driver,
  keys: readonly LibraryKey[],
  options: { big?: boolean } = {},
): Promise<Seeded> {
  const names = { ...MOCK_NAMES };
  const libs: Partial<Record<LibraryKey, TestLibrary>> = {};
  if (driver.kind === 'mock') {
    return { names, libs };
  }
  for (const key of keys) {
    const base = MOCK_NAMES[key];
    let library: TestLibrary;
    switch (key) {
      case 'music':
        library = await driver.createLibrary({ name: base, published: true, source: options.big ? 'big' : 'scratch' });
        break;
      case 'family':
        library = await driver.createLibrary({ name: base, published: true });
        break;
      case 'podcasts':
        library = await driver.createLibrary({ name: base });
        break;
      case 'radio':
        library = await driver.createLibrary({ name: base, published: true, enabled: false });
        break;
      case 'archive':
        library = await driver.createLibrary({ name: base, published: true });
        await driver.libraryControls.hideRoot(library);
        // A browse refreshes the availability, so the state is recorded before the page opens.
        expect((await driver.browseLibrary(library)).status, 'browse of a hidden root').toBe(409);
        break;
      case 'newShare':
        throw new Error('A library that was never checked exists only on the mock.');
    }
    libs[key] = library;
    names[key] = library.name;
  }
  return { names, libs };
}

/** Opens /admin/libraries as an administrator (mock: scenario `libraries`; stack: a new administrator). */
export async function openAdminLibrariesAs(page: Page, driver: Driver, scenario = 'libraries'): Promise<void> {
  if (driver.kind === 'mock') {
    await openAdminLibraries(page, scenario);
    return;
  }
  const admin = await driver.createUser({ role: 'admin' });
  await gotoSignedIn(page, driver, admin, '/admin/libraries');
  await expect(page.getByRole('heading', { level: 1, name: 'Administration' })).toBeVisible();
  await expect(page.getByRole('list', { name: 'Libraries' })).toBeVisible();
}

const LIBRARY_REQUESTS: Record<string, [string, RegExp]> = {
  createLibrary: ['POST', /\/libraries$/],
  updateLibrary: ['PATCH', /\/libraries\/[^/]+$/],
  publishLibrary: ['POST', /\/libraries\/[^/]+\/publish$/],
  deleteLibrary: ['DELETE', /\/libraries\/[^/]+$/],
  listLibraries: ['GET', /\/libraries$/],
  startPlayback: ['POST', /\/playback\/sessions$/],
};

/** Counts the requests of one operation (mock: its request log; stack: the page's requests). Create it before the page opens. */
export function counter(page: Page, driver: Driver, operationId: string): () => Promise<number> {
  const [method, path] = LIBRARY_REQUESTS[operationId] ?? ['GET', /$^/];
  return requestCounter(page, driver, operationId, method, path);
}

/** Deletes a library a test made through the screens, by its name, when the test ends. */
export function deleteWhenDone(driver: Driver, name: string): void {
  if (driver.kind === 'mock') {
    return;
  }
  cleanups.push(async () => {
    const found = (await driver.listLibraries()).find((entry) => entry.name === name);
    if (found) {
      await driver.deleteLibrary({ id: found.id, name, rootPath: '' });
    }
  });
}

/** The IDs of the C6 library mock (src/mock/libraryFixtures.ts: LIBRARY_IDS). */
export const LIBRARY_IDS = {
  music: '0193a5f2-7c1e-7000-8000-000000000601',
  family: '0193a5f2-7c1e-7000-8000-000000000602',
  podcasts: '0193a5f2-7c1e-7000-8000-000000000603',
  archive: '0193a5f2-7c1e-7000-8000-000000000604',
  radio: '0193a5f2-7c1e-7000-8000-000000000605',
  newShare: '0193a5f2-7c1e-7000-8000-000000000606',
} as const;

/** Opens /admin/libraries as the administrator (scenario `libraries`). */
async function openAdminLibraries(page: Page, scenario = 'libraries'): Promise<void> {
  await gotoMocked(page, `/admin/libraries?mockScenario=${scenario}`);
  await expect(page.getByRole('heading', { level: 1, name: 'Administration' })).toBeVisible();
  await expect(page.getByRole('list', { name: 'Libraries' })).toBeVisible();
}

/** One library row of /admin/libraries. */
export const libraryRow = (page: Page, name: string): Locator =>
  page.getByRole('list', { name: 'Libraries' }).getByRole('listitem').filter({
    has: page.getByText(name, { exact: true }),
  });

/** The "More actions" button of a library row (the row menu's trigger). */
export const libraryMenuButton = (page: Page, name: string): Locator =>
  libraryRow(page, name).getByRole('button', { name: `More actions for ${name}`, exact: true });

/** Chooses an item ("Edit", "Browse files", "Publish", "Unpublish", "Delete") of a library row's menu. */
export async function libraryRowAction(page: Page, name: string, item: string): Promise<void> {
  await libraryMenuButton(page, name).click();
  await page.getByRole('menu', { name: `More actions for ${name}` }).getByRole('menuitem', { name: item, exact: true }).click();
}

/** Opens the play sheet of the speaker `Kitchen` and chooses the Files source. */
export async function openPlaySheetFiles(page: Page, driver: Driver, scenario: 'libraries' | 'libraries-user' = 'libraries-user'): Promise<Locator> {
  let name = 'Kitchen';
  if (driver.kind === 'mock') {
    await gotoMocked(page, `/speakers?mockScenario=${scenario}`);
  } else {
    // A node-sim speaker the user may use; the libraries are the ones the test made before. As in the mock,
    // the scenario `libraries` is an administrator's.
    const speaker = await speakerOf(driver, SPEAKER_IDS.kitchen, 'Kitchen');
    name = speaker.name;
    const user = await actor(driver, { useSpeakers: [speaker], role: scenario === 'libraries' ? 'admin' : undefined });
    await gotoSignedIn(page, driver, user, '/speakers');
  }
  await page.getByRole('button', { name: `Play on ${name}`, exact: true }).click();
  const sheet = page.getByRole('dialog', { name: `Play on ${name}` });
  await expect(sheet).toBeVisible();
  return sheet;
}

/**
 * Presses a radio option or switch by its visible text. The input sits under a styled dot and a
 * label, so a click on the input itself is intercepted; the label is what a pointer user presses.
 */
export async function pickOption(scope: Page | Locator, text: string): Promise<void> {
  await scope.locator('label').filter({ hasText: text }).first().click();
}

/** How many covers of a folder grid stand in its first row. */
export async function coversPerRow(grid: Locator): Promise<number> {
  await expect(grid.getByRole('row').first()).toBeVisible();
  const tops = await grid.getByRole('row').evaluateAll((tiles) => tiles.map((tile) => Math.round(tile.getBoundingClientRect().top)));
  return tops.filter((top) => top === tops[0]).length;
}

/**
 * Opens a folder by the middle of its picture, where a finger lands (D-244: a tap on a cover opens it). The
 * Play button of the tile lies on the lower corner of the picture, close to the middle of a small one.
 */
export async function openCover(grid: Locator, name: string, by: 'click' | 'tap' = 'click'): Promise<void> {
  const open = grid.getByRole('button', { name: new RegExp(`^Open ${name}(,|$)`) });
  // The picture is square and as wide as the button; the name stands below it.
  const { width } = (await open.boundingBox())!;
  await open[by]({ position: { x: width / 2, y: width / 2 } });
}

/** Chooses a tool of an open folder from the menu "Manage this folder". While it is arranged, "Done" stands in place of the menu. */
export async function chooseFolderTool(page: Page, item: 'Upload folder' | 'New folder' | 'Arrange' | 'Reset order' | 'Remove cover image'): Promise<void> {
  await page.getByRole('button', { name: 'Manage this folder', exact: true }).click();
  await page.getByRole('menu', { name: 'Manage this folder' }).getByRole('menuitem', { name: item, exact: true }).click();
}
