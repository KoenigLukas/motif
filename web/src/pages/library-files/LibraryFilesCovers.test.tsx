import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { LibraryFilesPage } from './LibraryFilesPage';

const { server, store, controls } = mockServerLifecycle('libraries-rights');

const UPLOADS = `/libraries/${LIBRARY_IDS.uploadsLibrary}`;

function renderAt(path: string) {
  store.reset('libraries-rights');
  return renderPage(path, { '/libraries/:libraryId': <LibraryFilesPage /> }, { locale: 'en' });
}

const songs = () => screen.findByRole('grid', { name: /^Songs in / });
const song = (list: HTMLElement, name: string): HTMLElement => within(list).getByText(name).closest('[role="row"]') as HTMLElement;

/** Opens a folder of Uploads from its cover and returns once its songs show. */
async function openFolder(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole('button', { name: `Open ${name}` }, WAIT));
  await screen.findByRole('heading', { level: 1, name });
  return songs();
}

const header = (): HTMLElement => screen.getByRole('heading', { level: 1 }).closest('header') as HTMLElement;

/** Opens the menu of the folder's tools and reads it. */
async function toolNames(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: 'Manage this folder' }));
  return (await screen.findAllByRole('menuitem')).map((tool) => tool.textContent);
}

describe('FEAT-021.21b covers on the file page', { timeout: 20_000 }, () => {

  // Verifies: FR-APP-017, NFR-APP-002
  it('names a song that plays by its title and its artist, as the row shows them', async () => {
    renderAt(UPLOADS);
    await screen.findByRole('grid', { name: 'Folders in Uploads' });
    act(() => void controls.setLibraryPublishedExternally(LIBRARY_IDS.uploadsLibrary, true));
    const list = await openFolder(userEvent.setup(), 'Album');
    expect(await within(list).findByRole('button', { name: /^Play Morning Light, The Mock Quartet, in / })).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-021, FR-AUDIO-019, FR-APP-016
  it('removes the folder image after the confirmation and leaves the head without one', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await openFolder(user, 'Album');
    // D-228: a tagged file shows its title.
    expect(song(list, 'Morning Light')).toBeInTheDocument();
    expect(header().querySelector('img[data-cover="image"]')).not.toBeNull();
    await user.click(screen.getByRole('button', { name: 'Manage this folder' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Remove cover image' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove the cover image of Album?' });
    expect(within(dialog).getByText('The audio files stay.')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Remove cover image' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(header().querySelector('img')).toBeNull());
    expect(await screen.findByText('Cover image of Album removed.')).toBeInTheDocument();
    expect(await toolNames(user)).toEqual(['New folder', 'Arrange']);
  });

  // Verifies: FR-AUDIO-021
  it('offers no removal for an embedded cover and shows it in header and row', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await openFolder(user, 'Podcast');
    expect(header().querySelector('img[data-cover="image"]')).not.toBeNull();
    expect(await toolNames(user)).not.toContain('Remove cover image');
    await user.keyboard('{Escape}');
    expect(song(list, 'Episode 1.mp3').querySelector('img[data-cover="image"]')).not.toBeNull();
    expect(song(list, 'Episode 2.mp3').querySelector('[data-cover="placeholder"]')).not.toBeNull();
  });

  // Verifies: FR-AUDIO-021, FR-APP-006
  it('reads for covers only when no other read is on its way, and goes on after a failed one', async () => {
    let reads = 0;
    let release = () => {};
    const gate = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.get('*/libraries/:libraryId/items', async () => {
        reads += 1;
        // The second read is the event's, held for longer than the first delay; the third fails.
        if (reads === 2) await gate;
        return reads === 3 ? HttpResponse.error() : undefined;
      }),
    );
    store.reset('libraries-rights');
    store.libraries.cutFirstCovers(0);
    renderPage(UPLOADS, { '/libraries/:libraryId': <LibraryFilesPage /> }, { locale: 'en' });
    const folders = await screen.findByRole('grid', { name: 'Folders in Uploads' }, WAIT);
    expect(folders.querySelector('img')).toBeNull();
    act(() => void controls.addLibraryEntries(LIBRARY_IDS.uploadsLibrary, null, [{ type: 'folder', name: 'Zed', children: [] }]));
    await waitFor(() => expect(reads).toBe(2), WAIT);
    await act(() => new Promise((resolve) => setTimeout(resolve, 1500)));
    expect(reads).toBe(2);
    release();
    await within(folders).findByText('Zed', {}, WAIT);
    await waitFor(() => expect(folders.querySelector('img')).not.toBeNull(), { timeout: 15_000 });
  });

  // Verifies: FR-AUDIO-021, FR-AUDIO-015
  it('offers no removal on a read-only library', async () => {
    renderAt(`/libraries/${LIBRARY_IDS.musicLibrary}`);
    await screen.findByText('Read-only', {}, WAIT);
    expect(await toolNames(userEvent.setup())).toEqual(['Arrange']);
  });
});
