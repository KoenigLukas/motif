import { api } from '../appApi';
import { gotoSignedIn } from '../appNav';
import { expect, test } from '../driver/fixtures';
import { cleanups, h1, runCleanups } from '../playbackHelpers';
import { queueRows } from '../queueHelpers';
import { actor, speakerOf } from '../roomHelpers';

// The music by its songs and the System page on the real server (D-290, D-291): the index reads the files of a
// library, which the mock only imitates. The integration stack has no store for charts and logs.

const STACK_ONLY = 'Needs the real stack: the mock has no index and no machine.';

interface Song {
  readonly libraryId: string;
  readonly itemId: string;
  readonly title: string;
}

test.describe.configure({ timeout: 120_000 });

test.describe('Integrated music', () => {
  test.afterEach(runCleanups);

  // Verifies: FR-AUDIO-013, FR-AUDIO-014
  test('the songs of a new library fill a playlist, and Add songs brings one of them and then all to the queue', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const room = await driver.createRoom({ name: 'Playlist room' });
    await speakerOf(driver, 'unused', 'Playlist speaker', { room });
    const viewer = await actor(driver, { useRooms: [room] });
    const library = await driver.createLibrary({ name: 'Playlist music', published: true, source: 'scratch' });
    const session = await driver.startFilePlayback({ kind: 'room', room }, { library, path: ['01-first.wav'] });
    cleanups.push(() => driver.stopPlayback(session));
    await gotoSignedIn(page, driver, viewer, `/playback/${session.id}`);
    await expect(h1(page)).toHaveText(`Playback on ${room.name}`);

    let songs: readonly Song[] = [];
    await expect
      .poll(async () => {
        const { body } = await api(page, 'GET', '/music/songs?view=allSongs&limit=200');
        songs = (body as { items: Song[] }).items.filter(({ libraryId }) => libraryId === library.id);
        return songs.length;
      }, { message: 'the index has the songs of the library', timeout: 60_000 })
      .toBeGreaterThan(1);
    const [first, second] = songs as [Song, Song];
    const selection = { view: 'songs', songs: [first, second].map(({ libraryId, itemId }) => ({ libraryId, itemId })) };
    const name = `Evening ${library.id.slice(-6)}`;
    expect((await api(page, 'POST', '/music/playlists', { name, selection })).status).toBe(201);

    const before = await queueRows(page).count();
    await page.getByRole('main').getByRole('button', { name: 'Add songs to the queue' }).click();
    const dialog = page.getByRole('dialog', { name: `Add songs to the queue in ${room.name}` });
    await dialog.getByRole('group', { name: 'Playlists' }).getByRole('button', { name }).click();
    await dialog.getByRole('grid').getByText(second.title, { exact: true }).click();
    await dialog.getByRole('button', { name: 'Add song', exact: true }).click();
    await expect(dialog.getByText(`Added ${second.title} to the end of the queue.`)).toBeVisible();
    await dialog.getByRole('button', { name: `Add all songs in ${name}` }).click();
    await expect(dialog.getByText('Added 2 songs to the end of the queue.')).toBeVisible();
    await dialog.getByRole('button', { name: 'Done' }).click();
    await expect(queueRows(page)).toHaveCount(before + 3);

    await page.goto('/music/playlists');
    await page.getByRole('main').getByRole('button', { name }).first().click();
    await expect(h1(page)).toHaveText(name);
    await expect(page.getByRole('main').getByText(first.title, { exact: true }).first()).toBeVisible();
  });

  // Verifies: FR-OPS-008, NFR-OPS-002
  test('the System page shows the machine, and says that there are no logs, without a store', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    await gotoSignedIn(page, driver, await actor(driver, { role: 'admin' }), '/admin/monitoring');
    await expect(page.getByRole('main').getByText('Machine', { exact: true })).toBeVisible();
    await page.getByRole('link', { name: 'Logs', exact: true }).click();
    await expect(page.getByText("The logs can't be read here right now.")).toBeVisible();
  });
});
