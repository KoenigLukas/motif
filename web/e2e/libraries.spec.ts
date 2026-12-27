import type { Locator, Page } from '@playwright/test';
import { audioFixtures, noisyPngBytes } from './audioFixtures';
import { expectScreenPasses } from './axe';
import { expect, test } from './driver/fixtures';
import {
  chooseFolderTool,
  counter,
  deleteWhenDone,
  libraryMenuButton,
  libraryRow,
  libraryRowAction,
  openAdminLibrariesAs,
  openPlaySheetFiles,
  pickOption,
  seedLibraries,
} from './libraryHelpers';
import { actor, openAs } from './roomHelpers';

// Browser tests of the library screens (CD6: web/design/flows/libraries.md and browse-library.md,
// "Acceptance hooks") on the contract-checked mock: /admin/libraries, its dialogs and the Files source
// of the play sheet with its covers (the sheet itself: play-sheet.spec.ts). Every test title carries the hook IDs (LB-n of libraries.md,
// BL-n of browse-library.md, E-n edge states) so they can be traced.
// Not run in a browser, by design:
// - FR-AUDIO-013 "Root escape" and FR-AUDIO-015 "Unresponsive share": server side; the screens only
//   show the answer they are given (the mock refuses a root under /nonexistent and /mnt/offline).
// - LB-14 / E12 and BL-15 "Rights lost" (a rights change while a page or pane is open): the mock's
//   `setUser` emits no `rights` event, so the re-read cannot be triggered from a browser test; covered
//   by AdminLibrariesPage and LibraryBrowserPane unit tests.
// - BL-16 (a second library appearing while the pane is open) and the live re-reads: unit tests
//   (LibraryBrowserPane.test.tsx) and the live-update specs.

async function openCreate(page: Page): Promise<Locator> {
  await page.getByRole('button', { name: 'New library' }).click();
  const dialog = page.getByRole('alertdialog', { name: 'New library' });
  await expect(dialog).toBeVisible();
  return dialog;
}

const nameField = (dialog: Locator): Locator => dialog.getByLabel(/^Name/);
const pathField = (dialog: Locator): Locator => dialog.getByLabel(/^Folder path/);

test.describe('administration: /admin/libraries', () => {
  // Verifies: FR-AUDIO-012 (Explicit publication), FR-AUDIO-012 (Naming), FR-APP-006 (No premature navigation)
  test('LB-6, LB-7, LB-8, E1, E2: create checks each field, then the new library is Unpublished', async ({
    page,
    driver,
  }) => {
    const { names } = await seedLibraries(driver, ['music']);
    const created = counter(page, driver, 'createLibrary');
    await openAdminLibrariesAs(page, driver);
    const dialog = await openCreate(page);
    await expect(dialog.getByText('Users see this name.')).toBeVisible();
    await expect(dialog.getByLabel('Folder on the server')).toBeChecked();
    await expect(dialog.getByLabel(/^Expected mount source/)).toHaveCount(0);
    await expect(dialog.getByText(/never asks for or stores NAS passwords/)).toBeVisible();

    // Client checks, field by field, nothing sent.
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog.getByText('Enter a name.')).toBeVisible();
    // FEAT-021: the path of a folder on the server is optional.
    await expect(dialog.getByText('Leave empty and motif creates the folder.')).toBeVisible();
    await expect(dialog.getByText('Enter the folder path.')).toHaveCount(0);
    const duplicate = names.music.toLowerCase();
    await nameField(dialog).fill(` ${duplicate} `);
    await pathField(dialog).fill('srv/other');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog.getByText(`A library called '${duplicate}' already exists. Choose a different name.`)).toBeVisible();
    await expect(dialog.getByText('Enter a full path starting with /.')).toBeVisible();
    await pathField(dialog).fill('/srv/user:secret@host/x');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog.getByText("Don't enter a password here. Mount the share on the server first.")).toBeVisible();

    // The type switch shows the mount source and keeps the typed values.
    await pickOption(dialog, 'NAS share mounted on the server');
    await expect(dialog.getByLabel(/^Expected mount source/)).toBeVisible();
    await expect(pathField(dialog)).toHaveValue('/srv/user:secret@host/x');
    await pickOption(dialog, 'Folder on the server');
    await expect(dialog.getByLabel(/^Expected mount source/)).toHaveCount(0);
    expect(await created()).toBe(0);

    const newName = 'Audiobooks';
    await nameField(dialog).fill(newName);
    await pathField(dialog).fill('/srv/audiobooks');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    deleteWhenDone(driver, newName);
    expect(await created()).toBe(1);
    const row = libraryRow(page, newName);
    await expect(row).toBeVisible();
    await expect(row).toContainText('Unpublished');
    await expect(page.getByText(`Library ${newName} created. It is not published yet.`)).toBeVisible();
    await expect(row.locator('[data-focus-target]')).toBeFocused();
    await expect(libraryMenuButton(page, newName)).toBeVisible();
  });

  // Verifies: FR-AUDIO-012 (Explicit publication), D-075 (Audience stated before publication), FR-APP-007 (Cancel), NFR-APP-002 (focus returns to the row menu)
  test('LB-11: Publish states the audience first; Cancel sends nothing; Publish library publishes', async ({
    page,
    driver,
  }) => {
    const { names } = await seedLibraries(driver, ['podcasts']);
    const published = counter(page, driver, 'publishLibrary');
    await openAdminLibrariesAs(page, driver);
    const name = names.podcasts;
    // The row opens the library's files; its menu holds the rest, with Delete last after a separator.
    await expect(libraryRow(page, name).getByRole('link', { name: new RegExp(`^${name}`) })).toHaveAttribute('href', /^\/libraries\//);
    await expect(libraryRow(page, name).getByRole('button')).toHaveCount(1);
    await libraryMenuButton(page, name).click();
    const menu = page.getByRole('menu', { name: `More actions for ${name}` });
    await expect(menu.getByRole('menuitem')).toHaveText(['Edit', 'Browse files', 'Publish', 'Delete']);
    await expect(menu.locator('[role="separator"] + [role="menuitem"]')).toHaveText('Delete');
    await menu.getByRole('menuitem', { name: 'Publish', exact: true }).click();
    const dialog = page.getByRole('alertdialog', { name: `Publish library ${name}?` });
    await expect(dialog).toContainText(
      `Everyone who is signed in and can play on at least one speaker, room or speaker group will be able to browse all files in ${name}`,
    );
    await expect(dialog).toContainText('Other users will not see its path on the server.');
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(libraryMenuButton(page, name)).toBeFocused();
    expect(await published()).toBe(0);
    await expect(libraryRow(page, name)).toContainText('Unpublished');

    await libraryRowAction(page, name, 'Publish');
    await page.getByRole('alertdialog', { name: `Publish library ${name}?` }).getByRole('button', { name: 'Publish library' }).click();
    await expect(page.getByText(`Library ${name} published.`)).toBeVisible();
    expect(await published()).toBe(1);
    const row = libraryRow(page, name);
    await expect(row).not.toContainText('Unpublished');
    await expect(libraryMenuButton(page, name)).toBeFocused();
  });
});

/** The mock's writable library Uploads (scenario `libraries-rights`): two albums with a cover. */
const MOCK_UPLOADS = { id: '0193a5f2-7c1e-7000-8000-000000000607', name: 'Uploads' };

/** The covers a row's tile shows, front first: each one a loaded small picture, by its source. */
const tileCovers = (row: Locator): Promise<string[]> =>
  row.locator('img[data-place]').evaluateAll((images) =>
    (images as HTMLImageElement[])
      .filter((image) => image.naturalWidth > 0 && /\/covers\/[^/?]+\?size=small$/.test(image.src))
      .sort((a, b) => Number(a.dataset.place) - Number(b.dataset.place))
      .map((image) => image.getAttribute('src') ?? ''),
  );

test.describe('the covers on a library tile', () => {
  // Verifies: FR-AUDIO-021 (the tile takes no more room than the drawn records did)
  test('a row is as high with covers as with drawn records', async ({ page, driver }) => {
    await openAdminLibrariesAs(page, driver, 'libraries-rights');
    // Without the line between two rows, which the first one lacks.
    const height = (name: string) => libraryRow(page, name).evaluate((element) => element.clientHeight);
    await expect.poll(async () => (await tileCovers(libraryRow(page, 'Family NAS'))).length).toBe(3);
    await expect(libraryRow(page, 'Radio recordings').locator('img')).toHaveCount(0);
    expect(await height('Family NAS')).toBe(await height('Radio recordings'));
  });

  // Verifies: FR-AUDIO-021 (newest album in front, and a new one gets there without a reload)
  test('the tile shows the newest albums first and follows an upload', { tag: '@integrated' }, async ({ page, driver }) => {
    const admin = await actor(driver, { role: 'admin' });
    const wav = audioFixtures.wav();
    let library: { id: string; name: string } = MOCK_UPLOADS;
    if (driver.kind === 'stack') {
      const created = await driver.createLibrary({ name: 'Covers', source: 'server' });
      library = created;
      for (const album of ['Older', 'Newer']) {
        // The newest album is the folder that changed last: leave a gap that every file system resolves.
        if (album === 'Newer') {
          await page.waitForTimeout(2_000);
        }
        const folder = await driver.createLibraryFolder(created, undefined, album);
        expect((await driver.uploadLibraryFile(created, folder.itemId, 'cover.png', noisyPngBytes())).status).toBe(201);
        expect((await driver.uploadLibraryFile(created, folder.itemId, wav.name, wav.buffer)).status).toBe(201);
      }
    }
    await openAs(page, driver, admin, '/admin/libraries', 'libraries-rights');
    const row = libraryRow(page, library.name);
    await expect.poll(async () => (await tileCovers(row)).length, { timeout: 45_000 }).toBe(2);
    const before = await tileCovers(row);
    if (driver.kind === 'stack') {
      // The driver's listing leaves the cover out, so the page asks for it as the signed-in administrator.
      const covers = await page.evaluate(async (id) => {
        const folder = (await (await fetch(`/api/v1/libraries/${id}/items`)).json()) as { entries: { name: string; coverItemId?: string }[] };
        return ['Newer', 'Older'].map((name) => folder.entries.find((entry) => entry.name === name)!.coverItemId!);
      }, library.id);
      expect(before).toEqual(covers.map((cover) => expect.stringContaining(`/covers/${cover}?`)));
    }

    await row.getByRole('link', { name: new RegExp(`^${library.name}`) }).click();
    await chooseFolderTool(page, 'New folder');
    const dialog = page.getByRole('alertdialog', { name: 'New folder' });
    await dialog.getByLabel(/Name/).fill('Just arrived');
    await dialog.getByRole('button', { name: 'Create' }).click();
    await page.getByRole('button', { name: 'Open Just arrived' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Just arrived' })).toBeVisible();
    await page.getByTestId('upload-file-input').setInputFiles([
      { name: 'cover.png', mimeType: 'image/png', buffer: noisyPngBytes() },
      { name: wav.name, mimeType: wav.mimeType, buffer: wav.buffer },
    ]);
    await expect(page.getByRole('list', { name: 'Uploads', exact: true }).getByText('Uploaded')).toHaveCount(2);
    // In the app, not by address: the page is not loaded anew.
    await page.getByRole('link', { name: 'Administration', exact: true }).first().click();
    await page.getByRole('link', { name: 'Libraries', exact: true }).click();
    await expect.poll(async () => (await tileCovers(row)).slice(1), { timeout: 45_000 }).toEqual(before);
    expect((await tileCovers(row))[0]).not.toBe(before[0]);
  });
});

test.describe('Files source of the play sheet (browse-library)', () => {
  // Verifies: FR-AUDIO-003 (Configuration is not publication), FR-AUDIO-013 (Hidden root path), FR-PLAY-009 (Unsupported source)
  test('BL-1, BL-2, BL-4: Files lists only published, usable libraries by name', async ({ page, driver }) => {
    const seeded = await seedLibraries(driver, ['music', 'family', 'podcasts', 'archive', 'radio']);
    const { names } = seeded;
    const sheet = await openPlaySheetFiles(page, driver);
    const files = sheet.getByRole('radio', { name: /Songs from a library/ });
    // Files is the default source when a library is offered (D-219).
    await expect(files).toBeChecked();
    await expect(sheet.getByText('Choose a song or a folder to play.')).toBeVisible();
    await expect(sheet.getByRole('button', { name: 'Play', exact: true })).toBeDisabled();
    const list = sheet.getByRole('group', { name: 'Libraries' });
    await expect(list.getByRole('button')).toHaveText(['Family NAS', 'Music']);
    for (const hidden of [names.podcasts, names.archive, names.radio]) {
      await expect(sheet).not.toContainText(hidden);
    }
    await expect(sheet).not.toContainText('/srv/music');
    await expect(sheet).not.toContainText('NAS share');
  });

  // Verifies: FR-AUDIO-012 (Audience stated), FR-AUDIO-014 (no unpublished item enters playback), FR-PLAY-001
  test('BL-4a: an administrator publishes a library in the play sheet and plays it', { tag: '@integrated' }, async ({ page, driver }) => {
    const { names } = await seedLibraries(driver, ['podcasts']);
    const sheet = await openPlaySheetFiles(page, driver, 'libraries');
    await pickOption(sheet, 'Songs from a library');
    const library = sheet.getByRole('group', { name: 'Libraries' }).getByRole('button', { name: names.podcasts });
    const notice = sheet.getByText(`${names.podcasts} is not published yet, so nothing can be played from it.`);
    // A single library is open already.
    await expect(library.or(notice).first()).toBeVisible();
    if ((await library.count()) > 0) {
      await expect(library).toContainText('Unpublished');
      await library.click();
    }
    await expect(notice).toBeVisible();
    await expect(sheet.getByText(/everyone who is signed in and can play somewhere/)).toBeVisible();
    await sheet.getByRole('button', { name: 'Publish library' }).click();
    await sheet.getByRole('button', { name: 'The whole library' }).click();
    await sheet.getByRole('button', { name: 'Play', exact: true }).click();
    await expect(page).toHaveURL(/\/playback\//);
  });
});

// One merged pass over the administration list and the covers of the play sheet (ADR 0094).
// Verifies: NFR-APP-002 (Keyboard and screen reader use; no colour-only status; 360 px)
test('axe, overflow and targets: /admin/libraries and the covers of the play sheet', async ({ page, driver }) => {
  test.setTimeout(300_000);
  const { names } = await seedLibraries(driver, ['music', 'family', 'podcasts', 'archive', 'radio'], { big: true });
  await openAdminLibrariesAs(page, driver);
  await expectScreenPasses(page, '/admin/libraries');

  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openPlaySheetFiles(page, driver);
  await pickOption(sheet, 'Songs from a library');
  await expectScreenPasses(page, 'play sheet, the libraries to choose from');
  await page.setViewportSize({ width: 1280, height: 800 });
  await sheet.getByRole('button', { name: names.music, exact: true }).click();
  // Holds a file that cannot be played beside those that can.
  await sheet.getByRole('button', { name: 'Open Jazz', exact: true }).click();
  await expect(sheet.getByRole('grid', { name: 'Songs in Jazz' })).toBeVisible();
  await expectScreenPasses(page, 'play sheet, an open folder');
});
