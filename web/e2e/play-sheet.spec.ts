import AxeBuilder from '@axe-core/playwright';
import type { Locator, Page } from '@playwright/test';
import { settle } from './axe';
import { expect, test } from './driver/fixtures';
import { expectNoHorizontalOverflow, gotoMocked } from './helpers';
import { callMock, coversPerRow, LIBRARY_IDS } from './libraryHelpers';
import { playHereButton, playSheet, ROOM_IDS } from './playbackHelpers';
import { addFilesButton, holdWritesUntilReleased, installWriteHold, upNextNames } from './queueHelpers';

// The play sheet with the covers of the libraries (FEAT-162, web/design/flows/start-playback.md and
// browse-library.md) on the contract-checked mock.

const PATIO = `/rooms/${ROOM_IDS.patio}`;
const chosen = (sheet: Locator): Locator => sheet.getByRole('group', { name: 'Chosen from the library' });

/** Opens the sheet of the Patio from its own Play button. */
async function openSheet(page: Page): Promise<Locator> {
  await playHereButton(page, 'Patio').click();
  const sheet = playSheet(page, 'Play on Patio');
  // The libraries, or the covers of the one that was played last.
  await expect(sheet.getByRole('group', { name: 'Libraries' }).or(sheet.getByRole('grid').first())).toBeVisible();
  return sheet;
}

/** Opens the Music library and one folder of it. */
async function openMusicFolder(sheet: Locator, name: string): Promise<void> {
  await sheet.getByRole('button', { name: 'Music', exact: true }).click();
  await sheet.getByRole('button', { name: `Open ${name}`, exact: true }).click();
  await expect(sheet.getByRole('grid', { name: `Songs in ${name}` })).toBeVisible();
}

// Verifies: FR-PLAY-001, FR-PLAY-009, FR-AUDIO-014, NFR-APP-002
test('SP-5, BL-5, BL-9: a folder opens in the sheet, plays, and is the chosen cover next time; closing returns to Play', async ({ page }) => {
  await gotoMocked(page, `${PATIO}?mockScenario=libraries-user`);
  let sheet = await openSheet(page);
  await expect(sheet.getByRole('radio', { name: /Songs from a library/ })).toBeFocused();
  await openMusicFolder(sheet, 'Classical');
  await expect(chosen(sheet)).toContainText('Classical');
  // The foot stays in sight while the songs scroll.
  await expect(sheet.getByRole('button', { name: 'Play', exact: true })).toBeInViewport();
  await expect(sheet.getByRole('button', { name: 'Shuffle', exact: true })).toBeInViewport();
  await page.keyboard.press('Escape');
  await expect(sheet).toBeHidden();
  await expect(playHereButton(page, 'Patio')).toBeFocused();

  sheet = await openSheet(page);
  await openMusicFolder(sheet, 'Classical');
  await sheet.getByRole('button', { name: 'Play', exact: true }).click();
  await page.waitForURL(/\/playback\/[0-9a-f-]{36}/);

  // A new page load starts the mock afresh; what was played last is kept by the browser.
  await gotoMocked(page, `${PATIO}/play?mockScenario=libraries-user`);
  sheet = playSheet(page, 'Play on Patio');
  await expect(sheet.getByRole('button', { name: 'Open Classical, chosen' })).toBeInViewport();
  await expect(chosen(sheet)).toContainText('Classical');
  await expect(sheet.getByRole('button', { name: 'Play', exact: true })).toBeEnabled();

  // A folder that only holds folders is chosen whole (D-251).
  await sheet.getByRole('button', { name: 'Open Jazz', exact: true }).click();
  await expect(chosen(sheet)).toContainText('with all folders inside');
  await expect(sheet.getByRole('button', { name: 'Play', exact: true })).toBeEnabled();
});

// Verifies: FR-AUDIO-013, FR-AUDIO-021, NFR-APP-002
test('BL-4: a dozen libraries stand in the sheet of a phone with their whole names, and the keyboard goes in and back', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await gotoMocked(page, `${PATIO}?mockScenario=libraries`);
  const long = 'Vinyl recordings from the living room';
  await page.evaluate(async (names) => {
    for (const name of names) {
      const body = JSON.stringify({ name, kind: 'server_folder' });
      await fetch('/api/v1/libraries', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body });
    }
  }, [long, ...Array.from({ length: 8 }, (_, i) => `Shelf ${i + 1}`)]);
  const sheet = await openSheet(page);
  const libraries = sheet.getByRole('group', { name: 'Libraries' }).getByRole('button');
  expect(await libraries.count()).toBeGreaterThanOrEqual(12);
  await expectNoHorizontalOverflow(page, 'the libraries at 360 px');
  const cut = await libraries.evaluateAll((tiles) => tiles.filter((tile) => tile.scrollWidth > tile.clientWidth + 1).length);
  expect(cut, 'names wider than their tile').toBe(0);
  const vinyl = sheet.getByRole('button', { name: `${long} Unpublished` });
  await vinyl.focus();
  await expect(vinyl).toBeInViewport();
  await page.keyboard.press('Enter');
  await expect(sheet.getByRole('heading', { name: long })).toBeFocused();
  await page.keyboard.press('Shift+Tab');
  await expect(sheet.getByRole('button', { name: 'All libraries' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(vinyl).toBeFocused();
});

// Verifies: FR-AUDIO-013, NFR-APP-001
test('BL-6: of 300 folders the sheet renders a window, and scrolling it reaches the last one', async ({ page }) => {
  await gotoMocked(page, `${PATIO}?mockScenario=libraries-user`);
  const names = Array.from({ length: 300 }, (_, i) => `Record ${String(i + 1).padStart(3, '0')}`);
  await callMock(
    page,
    'addLibraryEntries',
    LIBRARY_IDS.music,
    null,
    names.map((name) => ({ type: 'folder', name, children: [{ type: 'file', name: 'One.mp3' }] })),
  );
  const sheet = await openSheet(page);
  await sheet.getByRole('button', { name: 'Music', exact: true }).click();
  const folders = sheet.getByRole('grid', { name: 'Folders in Music' });
  await expect(sheet.getByRole('button', { name: 'Open Record 001' })).toBeAttached();
  expect(await folders.getByRole('row').count()).toBeLessThan(60);
  const last = sheet.getByRole('button', { name: 'Open Record 300' });
  await expect(last).toHaveCount(0);
  await folders.hover();
  await expect(async () => {
    await page.mouse.wheel(0, 4000);
    await expect(last).toBeInViewport({ timeout: 100 });
  }).toPass({ timeout: 20_000 });
  expect(await folders.getByRole('row').count()).toBeLessThan(60);
  await expect(sheet.getByRole('button', { name: 'Play', exact: true })).toBeInViewport();
  await last.click();
  await expect(chosen(sheet)).toContainText('Record 300');
  // Back up, the folder that was left is in sight again and holds the focus.
  await sheet.getByRole('link', { name: 'Music' }).click();
  await expect(sheet.getByRole('row', { name: 'Record 300' })).toBeFocused();
  await expect(sheet.getByRole('button', { name: 'Open Record 300, chosen' })).toBeInViewport();
});

// Verifies: FR-AUDIO-014, FR-APP-006, NFR-APP-002
test('QU-11: a song from the covers joins the queue, the dialog stays at its folder, Done returns the focus', async ({ page }) => {
  await installWriteHold(page);
  await gotoMocked(page, '/playback/0193a5f2-7c1e-7000-8000-000000000505?mockScenario=queue');
  const add = addFilesButton(page);
  const before = ['A Night in Tunisia.flac', 'Blue in Green (live).flac', 'So What (live).flac'];
  await add.click();
  const dialog = page.getByRole('dialog', { name: 'Add songs to the queue in Patio' });
  await openMusicFolder(dialog, 'Rock');
  const addFile = dialog.getByRole('button', { name: 'Add song', exact: true });
  await expect(addFile).toBeDisabled();
  await dialog.getByRole('grid', { name: 'Songs in Rock' }).getByText('Night Drive.ogg').click();
  const release = await holdWritesUntilReleased(page);
  await addFile.click();
  await expect(dialog.getByText('Adding...')).toBeVisible();
  // The queue behind the dialog is unchanged until the answer.
  expect(await upNextNames(page)).toEqual(before);
  await release();
  await expect(dialog.getByText('Added Night Drive.ogg to the end of the queue.')).toBeVisible();
  await expect(dialog.getByRole('grid', { name: 'Songs in Rock' })).toBeVisible();
  await expect(addFile).toBeDisabled();
  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(add).toBeFocused();
  await expect.poll(() => upNextNames(page)).toEqual([...before, 'Night Drive.ogg']);
  const edits = await page.evaluate(() => (window.__writes ?? []).filter(({ url }) => url.endsWith('/queue')).map(({ status }) => status));
  expect(edits, 'one edit was sent').toEqual([200]);
});

// Verifies: FR-APP-002, FR-APP-016, FR-AUDIO-020, NFR-APP-002
test('on a phone three covers stand in a row, and the order has the words of the Library', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 700 });
  await gotoMocked(page, `${PATIO}?mockScenario=libraries-user`);
  const sheet = await openSheet(page);
  await sheet.getByRole('button', { name: 'Music', exact: true }).click();
  const folders = sheet.getByRole('grid', { name: 'Folders in Music' });
  expect(await coversPerRow(folders)).toBe(3);
  await expectNoHorizontalOverflow(page, 'play sheet at 390 px');
  await sheet.getByRole('button', { name: /Sort by/ }).click();
  await expect(page.getByRole('option')).toHaveText(['My order', 'Name', 'Newest']);
});

// Verifies: NFR-APP-002, NFR-PLAY-001
test('axe and overflow: the sheet with covers, with Bluetooth and with a refusal', async ({ page }) => {
  test.setTimeout(300_000);
  await gotoMocked(page, `${PATIO}?mockScenario=libraries-user`);
  const sheet = await openSheet(page);
  const passes = async (label: string) => {
    for (const colorScheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme });
      for (const [width, height] of [[360, 640], [390, 844], [900, 800], [1440, 900]] as const) {
        await page.setViewportSize({ width, height });
        await settle(page, colorScheme);
        const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
        const found = violations.map(({ id, nodes }) => ({ id, nodes: nodes.map(({ target, failureSummary }) => ({ target, failureSummary })) }));
        expect(found, `axe on ${label}, ${colorScheme}, ${width}px`).toEqual([]);
        await expectNoHorizontalOverflow(page, `${label}, ${width}x${height}`);
      }
    }
  };
  await openMusicFolder(sheet, 'Classical');
  await passes('covers');
  await sheet.locator('label').filter({ hasText: 'Bluetooth' }).click();
  await passes('Bluetooth');
  await callMock(page, 'setStartFault', 'node_refused');
  await sheet.getByRole('button', { name: 'Start playback', exact: true }).click();
  await expect(sheet.getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
  await passes('refusal');
});
