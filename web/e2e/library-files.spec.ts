import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import AxeBuilder from '@axe-core/playwright';
import type { Locator, Page } from '@playwright/test';
import { audioFixtures, noisyPngBytes, wavBytes } from './audioFixtures';
import { settle } from './axe';
import { expect, test } from './driver/fixtures';
import type { Driver } from './driver/types';
import { expectNoHorizontalOverflow, gotoMocked } from './helpers';
import { callMock, chooseFolderTool, coversPerRow, openCover } from './libraryHelpers';
import { runCleanups, sessionBar } from './playbackHelpers';
import { queueRows } from './queueHelpers';
import { actor, openAs, roomOf, speakerOf } from './roomHelpers';

// Browser tests of the Library (FEAT-021.14, FEAT-162: web/design/flows/library-files.md, hooks LF-1 to
// LF-16). Tests tagged @integrated run on the mock and on the stack: on the
// stack the library is a new scratch server folder made through the driver (its size limit is the
// stack's 2 MiB, the mock's is the same). Untagged tests are mock-only (they use scenario users and
// controls the stack cannot make).

const INTEGRATED = { tag: '@integrated' };
test.describe.configure({ timeout: 120_000 });
test.afterEach(runCleanups);

const RIGHTS = 'libraries-rights';
/** The IDs of the mock's library-rights scenarios (src/mock/libraryFixtures.ts). */
const LIBRARY_IDS = {
  music: '0193a5f2-7c1e-7000-8000-000000000601',
  uploadsLibrary: '0193a5f2-7c1e-7000-8000-000000000607',
  sharedDriveLibrary: '0193a5f2-7c1e-7000-8000-000000000608',
} as const;

/** Opens the mock's writable library Uploads as an administrator. */
async function openUploads(page: Page, driver: Driver): Promise<{ readonly name: string }> {
  const admin = await actor(driver, { role: 'admin' });
  await openAs(page, driver, admin, `/libraries/${LIBRARY_IDS.uploadsLibrary}`, RIGHTS);
  return { name: 'Uploads' };
}

const folders = (page: Page, name: string): Locator => page.getByRole('grid', { name: `Folders in ${name}` });
const songs = (page: Page, name: string): Locator => page.getByRole('grid', { name: `Songs in ${name}` });
const fileInput = (page: Page): Locator => page.getByTestId('upload-file-input');
const uploadList = (page: Page): Locator => page.getByRole('list', { name: 'Uploads', exact: true });

test.describe('Libraries list and file page', () => {
  // Verifies: LF-7, LF-8, LF-6, FR-AUDIO-018
  test('LF-7 an upload shows progress and the file appears in the folder', async ({ page, driver }) => {
    const opened = await openUploads(page, driver);
    const wav = audioFixtures.wav();
    await callMock(page, 'setLibraryUploadBehavior', { delayMs: 1500 });
    await fileInput(page).setInputFiles({ name: 'Chime.wav', mimeType: wav.mimeType, buffer: wav.buffer });
    await expect(page.getByRole('progressbar', { name: 'Uploading Chime.wav' })).toBeVisible();
    await expect(uploadList(page).getByText('Uploaded')).toBeVisible();
    await expect(songs(page, opened.name).getByText('Chime.wav')).toBeVisible();
  });

  // Verifies: LF-6, LF-7, FR-AUDIO-018, FR-AUDIO-019
  test('LF-6 a chosen folder is uploaded with its subfolder, without the files that are no music', async ({ page, driver }) => {
    const opened = await openUploads(page, driver);
    const album = path.join(await mkdtemp(path.join(tmpdir(), 'motif-')), 'Harbour');
    await mkdir(path.join(album, 'Disc 2'), { recursive: true });
    const wav = audioFixtures.wav().buffer;
    await Promise.all([
      writeFile(path.join(album, 'One.wav'), wav),
      writeFile(path.join(album, 'Disc 2', 'Two.wav'), wav),
      writeFile(path.join(album, 'notes.txt'), 'x'),
    ]);
    const chooser = page.waitForEvent('filechooser');
    await chooseFolderTool(page, 'Upload folder');
    await (await chooser).setFiles(album);
    await expect(page.getByText('1 file is neither a song nor a cover and was left out.')).toBeVisible();
    await expect(uploadList(page).getByText('Uploaded')).toHaveCount(2);
    await folders(page, opened.name).getByRole('row', { name: 'Harbour' }).click();
    await expect(songs(page, 'Harbour').getByText('One.wav')).toBeVisible();
    await folders(page, 'Harbour').getByRole('row', { name: 'Disc 2' }).click();
    await expect(songs(page, 'Disc 2').getByText('Two.wav')).toBeVisible();
    await rm(path.dirname(album), { recursive: true });
  });

  // Verifies: LF-13, FR-AUDIO-020, NFR-APP-002 (BUG-032: focus is back on the handle after a real keyboard drop)
  test('LF-13 a keyboard drop moves the entry and gives focus back to its handle', async ({ page, driver }) => {
    const opened = await openUploads(page, driver);
    await chooseFolderTool(page, 'Arrange');
    const grid = page.getByRole('grid', { name: `Files in ${opened.name}` });
    const actions = grid.locator('[data-entry-actions]');
    await expect(actions.first()).toBeVisible();
    const names = async () =>
      (await actions.evaluateAll((buttons) => buttons.map((button) => button.getAttribute('aria-label') ?? ''))).map((label) =>
        label.replace(/^Actions for /, ''),
      );
    const before = await names();
    // The first rows are folders, one group: the first goes down one place.
    const [moved = '', next = '', third = ''] = before;
    const handle = grid.getByRole('button', { name: `Drag ${moved} to reorder` });
    // Tab from the row, as a keyboard user does, so React Aria takes the keyboard drag path.
    await grid.getByRole('row', { name: moved }).focus();
    await page.keyboard.press('Tab');
    await expect(handle).toBeFocused();
    await page.keyboard.press('Enter');
    // React Aria focuses each gap asynchronously: wait for it before the next key.
    await expect(page.getByLabel(`Insert between ${moved} and ${next}`)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(page.getByLabel(`Insert between ${next} and ${third}`)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(names).toEqual([next, moved, ...before.slice(2)]);
    await expect(handle).toBeFocused();
  });

  // Verifies: LF-10, LF-11, FR-AUDIO-019
  test('LF-10 a new folder is listed, and an empty folder can be deleted', async ({ page, driver }) => {
    const opened = await openUploads(page, driver);
    await chooseFolderTool(page, 'New folder');
    const dialog = page.getByRole('alertdialog', { name: 'New folder' });
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog.getByText('Enter a name.')).toBeVisible();
    await dialog.getByLabel(/Name/).fill('Live');
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(page.getByText('Folder Live created.')).toBeVisible();
    const row = folders(page, opened.name).getByRole('row', { name: 'Live' });
    await expect(row).toBeVisible();

    await chooseFolderTool(page, 'New folder');
    await page.getByRole('alertdialog', { name: 'New folder' }).getByLabel(/Name/).fill('Live');
    await page.getByRole('alertdialog', { name: 'New folder' }).getByRole('button', { name: 'Create' }).click();
    await expect(page.getByText("A folder called 'Live' already exists. Choose a different name.")).toBeVisible();
    await page.getByRole('alertdialog', { name: 'New folder' }).getByRole('button', { name: 'Cancel' }).click();

    await row.getByRole('button', { name: 'Actions for Live' }).click();
    await page.getByRole('menuitem', { name: 'Delete Live' }).click();
    await page.getByRole('alertdialog', { name: 'Delete Live?' }).getByRole('button', { name: 'Delete folder' }).click();
    await expect(page.getByText('Live deleted.')).toBeVisible();
    await expect(row).toHaveCount(0);
  });
});

test.describe('Libraries file page on the stack', () => {
  // Verifies: FR-AUDIO-018, FR-AUDIO-019, FR-APP-016, FR-AUDIO-021 (driver: a WAV and a tagged FLAC, a folder, delete, 413; the page shows the title and a small cover)
  test('the stack stores an uploaded WAV and FLAC, a folder, and refuses an oversize file', INTEGRATED, async ({ page, driver }) => {
    test.skip(driver.kind !== 'stack', 'uses the stack driver');
    const library = await driver.createLibrary({ name: 'Uploads', source: 'server' });
    const wav = audioFixtures.wav();
    const flac = audioFixtures.flacWithTags();
    expect((await driver.uploadLibraryFile(library, undefined, wav.name, wav.buffer)).status).toBe(201);
    expect((await driver.uploadLibraryFile(library, undefined, flac.name, flac.buffer)).status).toBe(201);
    const made = await driver.createLibraryFolder(library, undefined, 'Live');
    expect(made.status).toBe(201);
    const album = await driver.createLibraryFolder(library, undefined, 'Album');
    expect(album.status).toBe(201);
    expect((await driver.uploadLibraryFile(library, album.itemId, 'cover.png', noisyPngBytes())).status).toBe(201);
    const listed = await driver.browseLibrary(library);
    expect(listed.entries.map((entry) => entry.name)).toEqual(expect.arrayContaining(['Live', wav.name, flac.name]));
    // D-228: the server reads the FLAC's tags; the Library shows the title and the artist.
    expect(listed.entries.find((entry) => entry.name === flac.name)).toMatchObject({ title: 'Morning Light', artist: 'The Test Quartet' });
    expect(listed.entries.find((entry) => entry.name === wav.name)?.title).toBeUndefined();
    const admin = await actor(driver, { role: 'admin' });
    await openAs(page, driver, admin, `/libraries/${library.id}`, RIGHTS);
    await expect(songs(page, library.name).getByRole('row').filter({ hasText: 'Morning Light' })).toContainText('The Test Quartet');
    await expect(songs(page, library.name).getByRole('row').filter({ hasText: wav.name })).toBeVisible();
    // FR-AUDIO-021: the tile asks for the small picture, which the server has scaled; without `size` it is the stored one.
    const tile = folders(page, library.name).getByRole('row', { name: /^Album/ }).locator('img');
    await expect(tile).toHaveAttribute('src', /\/covers\/[^/?]+\?size=small$/);
    await expect.poll(() => tile.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(512);
    const storedWidth = await tile.evaluate(async (img: HTMLImageElement) => {
      const stored = new Image();
      stored.src = img.getAttribute('src')!.replace('?size=small', '');
      await stored.decode();
      return stored.naturalWidth;
    });
    expect(storedWidth).toBe(1200);
    expect((await driver.deleteLibraryItem(library, made.itemId ?? '')).status).toBe(204);
    const big = audioFixtures.oversize();
    expect((await driver.uploadLibraryFile(library, undefined, big.name, big.buffer)).status).toBe(413);
  });
});

test.describe('The Library of a listener', () => {
  // Verifies: FR-APP-017, FR-PLAY-001, FR-AUDIO-014
  test('a folder starts in a room; a second start asks, "Add to queue" adds it and "Play now" starts anew', INTEGRATED, async ({ page, driver }) => {
    const room = await roomOf(driver, 'attic', 'Attic');
    let libraryId: string = LIBRARY_IDS.music;
    // An artist folder: two album folders and no song of its own (D-251).
    let folder = 'Jazz';
    let songNames = [/A Night in Tunisia/, /Blue in Green/, /So What \(live\)/, /Take Five/, /Kind of Blue - 01/, /Freddie Freeloader/];
    if (driver.kind === 'stack') {
      await speakerOf(driver, '', 'Loft', { room });
      const library = await driver.createLibrary({ name: 'Evenings', source: 'server', published: true });
      libraryId = library.id;
      folder = 'Slow songs';
      const made = await driver.createLibraryFolder(library, undefined, folder);
      // Songs of 18 s, so the music still plays when it is started again.
      const song = wavBytes(44_100 * 18, 0, { channels: 1 });
      for (const [album, names] of [['First album', ['01.wav', '02.wav']], ['Second album', ['03.wav', '04.wav']]] as const) {
        const inside = await driver.createLibraryFolder(library, made.itemId, album);
        for (const name of names) {
          expect((await driver.uploadLibraryFile(library, inside.itemId, name, song)).status).toBe(201);
        }
      }
      songNames = [/01\.wav/, /02\.wav/, /03\.wav/, /04\.wav/];
    }
    const listener = await actor(driver, { useRooms: [room] });
    await openAs(page, driver, listener, `/libraries/${libraryId}`, 'queue');
    await page.getByRole('radiogroup', { name: 'Play in' }).locator('label').filter({ hasText: room.name }).click();
    await page.getByRole('button', { name: `Open ${folder}` }).click();
    await expect(page.getByRole('heading', { level: 1, name: folder })).toBeFocused();
    const play = page.getByRole('button', { name: `Play ${folder} in ${room.name}`, exact: true });
    await play.click();
    await expect(page.getByText(`Playing ${folder} in ${room.name}.`)).toBeVisible();
    // The user stays in the folder.
    await expect(page.getByRole('heading', { level: 1, name: folder })).toBeVisible();
    // The offer changes once the new playback is listed; before that the room is "just starting".
    await expect(page.getByRole('button', { name: `Add to queue: ${folder}, ${room.name}`, exact: true })).toBeVisible();
    await play.click();
    const question = page.getByRole('alertdialog', { name: `Play ${folder} in ${room.name}` });
    await expect(question.getByText(`"Play now" ends the music in ${room.name}.`)).toBeVisible();
    await question.getByRole('button', { name: 'Add to queue' }).click();
    await expect(page.getByText(new RegExp(`${folder} is in the queue in ${room.name}`))).toBeVisible();
    await expect(question).toHaveCount(0);

    // The queue holds the albums one after the other, and the addition the same files again.
    await sessionBar(page, room.name).getByRole('link').first().click();
    await expect(queueRows(page)).toHaveText([...songNames, ...songNames]);
    await page.goBack();
    await expect(page.getByRole('heading', { level: 1, name: folder })).toBeVisible();

    // "Play now" ends that playback and starts another one; the bar turns to it and the user stays.
    const inBar = sessionBar(page, room.name).getByRole('link').first();
    const before = await inBar.getAttribute('href');
    await play.click();
    await question.getByRole('button', { name: 'Play now' }).click();
    await expect(question).toHaveCount(0);
    await expect(inBar).toHaveAttribute('href', /^\/playback\//);
    await expect(inBar).not.toHaveAttribute('href', before!);
    await expect(page.getByRole('heading', { level: 1, name: folder })).toBeVisible();
  });

  // Verifies: FR-AUDIO-014, FR-AUDIO-020, FR-APP-017
  test('a pressed song continues with the songs after it, in the order on screen', INTEGRATED, async ({ page, driver }) => {
    const room = await roomOf(driver, 'attic', 'Attic');
    let libraryId: string = LIBRARY_IDS.music;
    const folder = 'Mix';
    const names = ['01.wav', '02.wav', '03.wav'];
    if (driver.kind === 'stack') {
      await speakerOf(driver, '', 'Loft', { room });
      const library = await driver.createLibrary({ name: 'Mixes', source: 'server', published: true });
      libraryId = library.id;
      const made = await driver.createLibraryFolder(library, undefined, folder);
      const song = wavBytes(44_100 * 18, 0, { channels: 1 });
      // One after the other, so that "Newest" is another order than the names.
      for (const name of names) {
        expect((await driver.uploadLibraryFile(library, made.itemId, name, song)).status).toBe(201);
      }
    }
    const listener = await actor(driver, { useRooms: [room] });
    await openAs(page, driver, listener, `/libraries/${libraryId}`, 'queue');
    if (driver.kind === 'mock') {
      await callMock(page, 'addLibraryEntries', libraryId, null, [
        { type: 'folder', name: folder, children: names.map((name) => ({ type: 'file', name })) },
      ]);
    }
    await page.getByRole('radiogroup', { name: 'Play in' }).locator('label').filter({ hasText: room.name }).click();
    await page.getByRole('button', { name: `Open ${folder}` }).click();
    const rows = songs(page, folder).getByRole('row');
    await expect(rows).toHaveCount(names.length);
    await page.getByRole('radiogroup', { name: 'Sort by' }).locator('label').filter({ hasText: 'Newest' }).click();
    await expect(page).toHaveURL(/sort=newest/);
    await expect(rows.first()).toContainText('03.wav');
    const onScreen = (await rows.allInnerTexts()).map((text) => names.find((name) => text.includes(name))!);
    await page.getByRole('button', { name: `Play ${onScreen[1]} in ${room.name}`, exact: true }).click();
    await expect(page.getByText(`Playing ${onScreen[1]} in ${room.name}.`)).toBeVisible();

    await sessionBar(page, room.name).getByRole('link').first().click();
    await expect(queueRows(page)).toHaveText(onScreen.slice(1).map((name) => new RegExp(name.replace('.', '\\.'))));
  });

  // Verifies: FR-AUDIO-021
  test('every one of 60 albums shows its cover', INTEGRATED, async ({ page, driver }) => {
    // Tall enough that every row is in the page.
    await page.setViewportSize({ width: 1280, height: 5000 });
    let libraryId: string = LIBRARY_IDS.music;
    const albums = Array.from({ length: 60 }, (_, index) => `Album ${String(index + 1).padStart(2, '0')}`);
    if (driver.kind === 'stack') {
      const library = await driver.createLibrary({ name: 'Shelf', source: 'server', published: true });
      libraryId = library.id;
      const made = await driver.createLibraryFolder(library, undefined, 'Albums');
      const picture = noisyPngBytes(120);
      for (let at = 0; at < albums.length; at += 4) {
        await Promise.all(
          albums.slice(at, at + 4).map(async (album) => {
            const inside = await driver.createLibraryFolder(library, made.itemId, album);
            expect((await driver.uploadLibraryFile(library, inside.itemId, 'cover.png', picture)).status).toBe(201);
          }),
        );
      }
    }
    const admin = await actor(driver, { role: 'admin' });
    await openAs(page, driver, admin, `/libraries/${libraryId}`, RIGHTS);
    if (driver.kind === 'mock') {
      await callMock(page, 'addLibraryEntries', libraryId, null, [
        {
          type: 'folder',
          name: 'Albums',
          children: albums.map((name) => ({ type: 'folder', name, children: [{ type: 'file', name: 'cover.png', folderImage: true }] })),
        },
      ]);
      // The first answer of each folder carries ten covers and says that some are missing.
      await callMock(page, 'cutLibraryCovers', 10);
    }
    await page.getByRole('button', { name: 'Open Albums' }).click();
    const pictures = folders(page, 'Albums').getByRole('row').locator('img');
    await expect(pictures).toHaveCount(albums.length, { timeout: 60_000 });
    await expect.poll(() => pictures.evaluateAll((images) => (images as HTMLImageElement[]).filter((image) => image.naturalWidth > 0).length)).toBe(albums.length);
  });

  // Verifies: FR-AUDIO-021, NFR-APP-002
  test('300 folders and 300 songs keep only a window in the page, down to the last one', async ({ page }) => {
    await openMusic(page);
    await callMock(page, 'addLibraryEntries', LIBRARY_IDS.music, null, [
      ...Array.from({ length: 300 }, (_, index) => ({ type: 'folder', name: `Shelf ${index + 1}`, children: [] })),
      ...Array.from({ length: 300 }, (_, index) => ({ type: 'file', name: `Song ${index + 1}.mp3` })),
    ]);
    const rows = page.getByRole('main').getByRole('row');
    await expect(page.getByRole('searchbox')).toBeVisible();
    expect(await rows.count()).toBeLessThan(150);
    await expect
      .poll(async () => {
        await page.mouse.move(600, 400);
        await page.mouse.wheel(0, 20_000);
        return page.getByRole('main').getByText('Song 300.mp3', { exact: true }).isVisible();
      })
      .toBe(true);
    expect(await rows.count()).toBeLessThan(150);
  });

  // Verifies: FR-APP-002, FR-APP-017
  test('a folder opened far down leads back to the same covers, and a search is still there', async ({ page }) => {
    await openMusic(page);
    await callMock(page, 'addLibraryEntries', LIBRARY_IDS.music, null,
      Array.from({ length: 300 }, (_, index) => ({ type: 'folder', name: `Shelf ${index + 1}${' with a long name'.repeat(index % 4)}`, children: [] })));
    await expect(page.getByRole('searchbox', { name: 'Filter this folder' })).toBeVisible();
    await page.mouse.move(600, 400);
    for (let turn = 0; turn < 12; turn += 1) {
      await page.mouse.wheel(0, 500);
      await page.waitForTimeout(30);
    }
    const inSight = () => page.getByRole('main').getByRole('row').evaluateAll((rows) =>
      rows.filter((row) => row.getBoundingClientRect().top > 150 && row.getBoundingClientRect().bottom < 650).map((row) => row.textContent));
    // The wheel's last way is still under way when the page is busy: the tiles are taken once they stand.
    let before: Awaited<ReturnType<typeof inSight>> = [];
    await expect.poll(async () => {
      const last = before;
      before = await inSight();
      return before.length > 1 && before.join() === last.join();
    }, { intervals: [200] }).toBe(true);
    const tile = page.getByRole('main').getByRole('button', { name: `Open ${before[0]}`, exact: true });
    // Playwright scrolls the tile clear of the bars before it presses it: the place is the one after that.
    await tile.hover();
    const top = (await tile.boundingBox())!.y;
    await tile.click();
    // The folder is shown, so the grid is gone and is built anew on the way back.
    await expect(page.getByRole('heading', { level: 1, name: before[0]!, exact: true })).toBeVisible();
    await page.goBack();
    // The tiles above stand at an estimated height until they are drawn, which FolderGrid takes from the last
    // grid. The place is then right within about a row (260 px), and without it four or five rows off (FEAT-237).
    await expect.poll(async () => ((await tile.count()) === 1 ? Math.abs((await tile.boundingBox())!.y - top) : null)).toBeLessThan(500);

    await page.getByRole('searchbox', { name: 'Filter this folder' }).fill('shelf 299');
    await page.getByRole('main').getByRole('button', { name: /^Open Shelf 299/ }).click();
    await expect(page).toHaveURL(/folder=/);
    await page.goBack();
    await expect(page.getByRole('searchbox', { name: 'Filter this folder' })).toHaveValue('shelf 299');
  });

  // Verifies: FR-APP-017
  test('a cover stays lifted while the pointer rests on its lower edge, and a click there opens it', async ({ page }) => {
    await openMusic(page);
    const cover = page.getByRole('main').getByRole('button', { name: /^Open Rock/ });
    await cover.scrollIntoViewIfNeeded();
    const box = (await cover.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height - 1);
    await expect.poll(async () => (await cover.boundingBox())!.y).toBe(box.y - 4);
    // Half a second, frame by frame: it dropped and rose again without end when it was lifted off the pointer.
    const places = await cover.evaluate(async (element) => {
      const seen = new Set<number>();
      for (let frame = 0; frame < 30; frame += 1) {
        await new Promise(requestAnimationFrame);
        seen.add(element.getBoundingClientRect().y);
      }
      return [...seen];
    });
    expect(places).toEqual([box.y - 4]);
    await page.mouse.click(box.x + box.width / 2, box.y + box.height - 1);
    await expect(page.getByRole('heading', { level: 1, name: 'Rock' })).toBeVisible();
  });

  // Each screen is eight axe scans, so each has a test and its time to itself (BUG-170).
  // Verifies: NFR-APP-002, FR-APP-017
  test('the open Library of a listener passes axe and fits', async ({ page }) => {
    await openMusic(page);
    await expectPasses(page, 'Library');
  });

  // Verifies: NFR-APP-002, FR-APP-017
  test('a folder with songs passes axe and fits', async ({ page }) => {
    await openMusic(page);
    await page.getByRole('button', { name: /^Open Rock/ }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Rock' })).toBeVisible();
    await expect(songs(page, 'Rock')).toBeVisible();
    await expectPasses(page, 'Folder');
  });

  // Verifies: NFR-APP-002, FR-APP-017
  test('the Library of a manager passes axe and fits, and a song is named by its visible words', async ({ page }) => {
    await gotoMocked(page, `/libraries/${LIBRARY_IDS.uploadsLibrary}?mockScenario=${RIGHTS}`);
    await expect(folders(page, 'Uploads')).toBeVisible();
    await expectPasses(page, 'Library of a manager');
    // The words of a song row, its artist too, are in its name (WCAG 2.5.3; axe has this rule off by default).
    await callMock(page, 'setLibraryPublishedExternally', LIBRARY_IDS.uploadsLibrary, true);
    await page.getByRole('button', { name: 'Open Album', exact: true }).click();
    await expect(songs(page, 'Album').getByRole('button', { name: /^Play Morning Light, The Mock Quartet, in / })).toBeVisible();
    const named = await new AxeBuilder({ page }).withRules(['label-content-name-mismatch']).analyze();
    expect(named.violations.flatMap(({ nodes }) => nodes.map(({ html }) => html))).toEqual([]);
  });

  // Verifies: NFR-APP-002, FR-APP-017
  test('the Library passes axe and fits while a manager arranges it', async ({ page }) => {
    await gotoMocked(page, `/libraries/${LIBRARY_IDS.uploadsLibrary}?mockScenario=${RIGHTS}`);
    await expect(folders(page, 'Uploads')).toBeVisible();
    await chooseFolderTool(page, 'Arrange');
    await expect(page.getByRole('grid', { name: 'Files in Uploads' })).toBeVisible();
    await expectPasses(page, 'Arrange');
  });
});

test.describe('The Library on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  // Verifies: FR-APP-002, FR-APP-017
  test('the middle of a small cover opens the folder, its button plays it, and the way leads back up', async ({ page }) => {
    await gotoMocked(page, '/rooms?mockScenario=queue');
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Library', exact: true }).click();
    await page.getByRole('navigation', { name: 'Views of the library' }).getByRole('link', { name: 'Folders' }).click();
    await expect(page.getByRole('heading', { level: 1, name: /^Library/ })).toBeVisible();
    // Several libraries: the switch names them, the open one is marked.
    const libraries = page.getByRole('main').getByRole('navigation', { name: 'Libraries' });
    await libraries.getByRole('link', { name: 'Music', exact: true }).click();
    await expect(libraries.getByRole('link', { name: 'Music', exact: true })).toHaveAttribute('aria-current', 'page');
    // A listener has no tool of those who manage the library.
    await expect(page.getByRole('button', { name: 'Manage this folder' })).toHaveCount(0);
    const covers = await coversPerRow(folders(page, 'Music'));
    // The middle opens although the Play button lies close to it, and opening starts nothing.
    await openCover(folders(page, 'Music'), 'Rock', 'tap');
    await expect(page.getByRole('heading', { level: 1, name: 'Rock' })).toBeFocused();
    await expect(songs(page, 'Rock').getByRole('row').first()).toBeVisible();
    await page.getByRole('link', { name: 'Up to Music' }).click();
    await expect(folders(page, 'Music').getByRole('row', { name: /^Rock/ })).toBeFocused();
    expect(covers).toBe(3);
    await expect(page.getByText(/^Playing Rock in /)).toHaveCount(0);
    await page.getByRole('radiogroup', { name: 'Play in' }).locator('label').filter({ hasText: 'Attic' }).tap();
    await page.getByRole('button', { name: 'Play Rock in Attic', exact: true }).tap();
    await expect(page.getByText('Playing Rock in Attic.')).toBeVisible();
    await expect(page.getByRole('heading', { level: 1, name: /^Library/ })).toBeVisible();
  });

  // Verifies: FR-APP-002, FR-APP-017, NFR-APP-002
  test('LF-1a: libraries that do not fit in one row are tiles, by the keyboard too, and a wide window has the row', async ({ page }) => {
    await gotoMocked(page, `/rooms?mockScenario=${RIGHTS}`);
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Library', exact: true }).click();
    await page.getByRole('navigation', { name: 'Views of the library' }).getByRole('link', { name: 'Folders' }).click();
    const libraries = page.getByRole('main').getByRole('navigation', { name: 'Libraries' });
    await expect(libraries.getByRole('link')).toHaveCount(8);
    await expectPasses(page, 'All libraries');
    await page.setViewportSize({ width: 390, height: 844 });
    const cut = await libraries.getByRole('link').evaluateAll((tiles) => tiles.filter((tile) => tile.scrollWidth > tile.clientWidth + 1).length);
    expect(cut, 'names wider than their tile').toBe(0);
    await libraries.getByRole('link', { name: 'Uploads Unpublished' }).focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { level: 1, name: 'Uploads' })).toBeFocused();
    await expect(libraries).toHaveCount(0);
    await page.keyboard.press('Shift+Tab');
    await expect(page.getByRole('link', { name: 'All libraries' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(libraries.getByRole('link')).toHaveCount(8);
    // The tiles stay while the window grows; an open library then has the row again.
    await page.setViewportSize({ width: 1600, height: 900 });
    await libraries.getByRole('link', { name: 'Music', exact: true }).click();
    await expect(libraries.getByRole('link', { name: 'Music' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('link', { name: 'All libraries' })).toHaveCount(0);
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.getByRole('link', { name: 'All libraries' })).toBeVisible();
    await expect(libraries).toHaveCount(0);
  });

  // Verifies: FR-APP-002, FR-APP-017, NFR-APP-002
  test('the chosen place is in view, and neither the page nor the focus moves for it', async ({ page }) => {
    await gotoMocked(page, `/libraries/${LIBRARY_IDS.music}?mockScenario=${RIGHTS}`);
    const places = page.getByRole('radiogroup', { name: 'Play in' });
    await places.locator('label').last().scrollIntoViewIfNeeded();
    await places.locator('label').last().tap();
    const chosen = places.locator('label[data-selected]');
    const name = await chosen.innerText();
    await expectWithin(chosen, places);
    // Another visit in this tab: the place is still chosen, and seen.
    await gotoMocked(page, `/libraries/${LIBRARY_IDS.music}?mockScenario=${RIGHTS}`);
    await expect(chosen).toHaveText(name, { useInnerText: true });
    await expectWithin(chosen, places);
    await expect(places.getByRole('radio', { checked: true })).not.toBeFocused();
  });
});

/** All of the entry lies in the visible part of its row, once the row has come to rest. */
async function expectWithin(entry: Locator, row: Locator): Promise<void> {
  await expect
    .poll(async () => {
      const [inner, outer] = [await entry.boundingBox(), await row.boundingBox()];
      return inner !== null && outer !== null && inner.x >= outer.x - 1 && inner.x + inner.width <= outer.x + outer.width + 1;
    })
    .toBe(true);
}

/** The music of Anna, with the Patio, where files play, as the chosen place. */
async function openMusic(page: Page): Promise<void> {
  await gotoMocked(page, `/libraries/${LIBRARY_IDS.music}?mockScenario=queue`);
  await page.getByRole('radiogroup', { name: 'Play in' }).locator('label').filter({ hasText: 'Patio' }).click();
  await expect(folders(page, 'Music')).toBeVisible();
}

/** Axe and no sideways scrolling at the widths where the page changes, in both colour schemes. */
async function expectPasses(page: Page, label: string): Promise<void> {
  for (const width of [360, 390, 900, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    await expectNoHorizontalOverflow(page, `${label}, ${width}px`);
    for (const colorScheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme });
      await settle(page, colorScheme);
      const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
      const found = violations.map(({ id, nodes }) => `${id}: ${nodes.map(({ target }) => target.join(' ')).join(', ')}`);
      expect.soft(found, `${label}, ${colorScheme}, ${width}px`).toEqual([]);
    }
  }
}
