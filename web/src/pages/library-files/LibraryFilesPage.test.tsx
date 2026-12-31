import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderMotifApp, renderPage, setupUser, testRouter, WAIT } from '../../test/mockApp';
import { forgetLibraryPlace } from '../libraries/play';
import { LibrariesListPage } from './LibrariesListPage';
import { LibraryFilesPage } from './LibraryFilesPage';

/** The writes the page sent, in their order. */
const writes: string[] = [];
const { server, store, controls } = mockServerLifecycle('libraries-rights', {
  beforeAll: ({ server }) =>
    server.events.on('request:start', ({ request }) => {
      if (request.method === 'POST' && request.url.includes('/playback/')) writes.push(new URL(request.url).pathname.replace('/api/v1', ''));
    }),
  afterEach: () => {
    writes.length = 0;
    forgetLibraryPlace();
    localStorage.clear();
    vi.restoreAllMocks();
  },
});

const UPLOADS = `/libraries/${LIBRARY_IDS.uploadsLibrary}`;
const MUSIC = `/libraries/${LIBRARY_IDS.musicLibrary}`;
const ROUTES = { '/libraries': <LibrariesListPage />, '/libraries/:libraryId': <LibraryFilesPage /> };

function renderAt(path: string, scenario: MockScenarioName = 'libraries-rights') {
  store.reset(scenario);
  renderPage(path, ROUTES, { locale: 'en', track: true });
  return setupUser();
}

const title = (name: string | RegExp) => screen.findByRole('heading', { level: 1, name }, WAIT);
const button = (name: string | RegExp) => screen.findByRole('button', { name }, WAIT);
/** Opens the Library of Anna with the Patio, where files play, or the quiet Attic as the chosen place. */
async function openMusicIn(place: 'Patio' | 'Attic') {
  const user = renderAt(MUSIC, 'queue');
  await user.click(await screen.findByRole('radio', { name: new RegExp(`^${place}(,|$)`) }, WAIT));
  await button(`Play Rock in ${place}`);
  return user;
}

describe('The Library (LF, D-244)', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-017, FR-APP-003, FR-APP-002
  it('LF-1 opens from the navigation for a listener with Use, without any manage control or a word about it', async () => {
    store.reset('libraries-grant-use');
    renderMotifApp('/libraries', { locale: 'en', track: true });
    expect(await title(/^Library/)).toBeInTheDocument();
    await waitFor(
      () => expect(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'Library' })).toHaveAttribute('aria-current', 'page'),
      WAIT,
    );
    await waitFor(() => expect(latestLocation().pathname).toBe(`/libraries/${LIBRARY_IDS.podcastsLibrary}`));
    expect((await screen.findAllByRole('grid', {}, WAIT)).length).toBeGreaterThan(0);
    // Bert may play nowhere: no place and no Play, and nothing says why.
    expect(screen.queryByTitle('Read-only')).toBeNull();
    expect(screen.queryByRole('button', { name: /^(Play|Add|Actions for|Upload|New folder|Arrange|Reset|Remove)/ })).toBeNull();
    expect(screen.queryByRole('radiogroup', { name: 'Play in' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Manage this folder' })).toBeNull();
    expect(within(screen.getByRole('main')).queryByText(/read-only|can't|administrator/i)).toBeNull();
    expect(within(screen.getByRole('main')).queryByRole('alert')).toBeNull();
  });

  // Verifies: FR-APP-017
  it('leads back to the library opened last, and names the libraries from two up', async () => {
    const user = renderAt('/libraries', 'queue');
    expect(await title(/Library: Family NAS/)).toBeInTheDocument();
    const libraries = screen.getByRole('navigation', { name: 'Libraries' });
    expect(within(libraries).getByRole('link', { name: 'Family NAS' })).toHaveAttribute('aria-current', 'page');
    await user.click(within(libraries).getByRole('link', { name: 'Music' }));
    expect(await title(/Library: Music/)).toBeInTheDocument();
    await act(() => testRouter().navigate('/libraries'));
    await waitFor(() => expect(latestLocation().pathname).toBe(MUSIC));
    // The redirect leaves no entry of its own to come back to.
    expect(latestLocation().navigationType).toBe('REPLACE');
  });

  describe('with more libraries than one row holds', () => {
    beforeEach(() => {
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockReturnValue(900);
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(360);
    });

    // Verifies: FR-APP-017, FR-AUDIO-021
    it('LF-1a shows them all as tiles, keeps the sort, and the open one leads back to them', async () => {
      const user = renderAt('/libraries');
      const tiles = await screen.findByRole('navigation', { name: 'Libraries' }, WAIT);
      expect(latestLocation()).toMatchObject({ pathname: '/libraries', search: '?view=all', navigationType: 'REPLACE' });
      expect(within(tiles).getAllByRole('link').length).toBeGreaterThan(4);
      expect(within(tiles).getByRole('link', { name: 'Uploads Unpublished' })).toHaveAttribute('href', UPLOADS);
      await user.click(within(tiles).getByRole('link', { name: 'Music' }));
      expect(await title(/^Music/)).toBeInTheDocument();
      expect(screen.queryByRole('navigation', { name: 'Libraries' })).toBeNull();
      await user.click(await screen.findByRole('radio', { name: 'Name' }, WAIT));
      await user.click(screen.getByRole('link', { name: 'All libraries' }));
      expect(await screen.findByRole('link', { name: 'Music' }, WAIT)).toHaveAttribute('href', `${MUSIC}?sort=name`);
    });

    // Verifies: FR-APP-017
    it('LF-1a a folder leads up to its library, not past it', async () => {
      const user = renderAt(MUSIC, 'queue');
      await user.click(await button('Open Rock'));
      await title('Rock');
      expect(screen.queryByRole('link', { name: 'All libraries' })).toBeNull();
      await user.click(screen.getByRole('link', { name: 'Up to Music' }));
      expect(await screen.findByRole('link', { name: 'All libraries' }, WAIT)).toHaveAttribute('href', '/libraries?view=all');
    });
  });

  // Verifies: FR-APP-017
  it('shows an administrator without a library where to set one up', async () => {
    renderAt('/libraries', 'libraries-empty');
    expect(await screen.findByRole('link', { name: 'Set up libraries' }, WAIT)).toHaveAttribute('href', '/admin/libraries');
    expect(await title('Library')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-012, FR-AUDIO-014
  it('LF-2a offers an administrator to publish the library, then the places to play in', async () => {
    const user = renderAt(UPLOADS);
    await user.click(await button('Publish library'));
    expect(await screen.findByText('Library Uploads published.', {}, WAIT)).toBeInTheDocument();
    expect(await screen.findByRole('radiogroup', { name: 'Play in' }, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Publish library' })).toBeNull();
    expect(await title(/Library: Uploads/)).toHaveFocus();
  });

  // Verifies: FR-PERM-004
  it('LF-3 reads Page not found for a library the user has no Use on', async () => {
    renderAt(UPLOADS, 'libraries-grant-use');
    expect(await title('Page not found')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to the Library' })).toHaveAttribute('href', '/libraries');
  });

  // Verifies: FR-APP-017, NFR-APP-002
  it('LF-2 goes down and up one folder at a time; the address, the title and the focus follow', async () => {
    const user = renderAt(`${MUSIC}?sort=name`, 'queue');
    await user.click(await button('Open Jazz'));
    const jazz = await title('Jazz');
    expect(jazz).toHaveFocus();
    await waitFor(() => expect(document.title).toBe('Jazz - motif'));
    expect(new URLSearchParams(latestLocation().search).get('sort')).toBe('name');
    const inner = (await screen.findAllByRole('button', { name: /^Open / }, WAIT))[0]!;
    const name = inner.getAttribute('aria-label')!.replace('Open ', '');
    await user.click(inner);
    expect(await title(name)).toHaveFocus();
    // Two levels down the way is named, each level a link.
    expect(within(screen.getByRole('navigation', { name: 'Path' })).getAllByRole('link').map((link) => link.textContent)).toEqual(['Music', 'Jazz']);
    await act(() => testRouter().navigate(-1));
    await title('Jazz');
    await waitFor(() => expect(screen.getByRole('row', { name: new RegExp(name) })).toHaveFocus(), WAIT);
    await user.click(screen.getByRole('link', { name: 'Up to Music' }));
    await title(/^Library/);
    await waitFor(() => expect(screen.getByRole('row', { name: /Jazz/ })).toHaveFocus(), WAIT);
    expect(document.title).toBe('Music - motif');
  });

  // Verifies: FR-APP-017, FR-APP-006
  it('shows a folder that was open before at once, reads it again, and lets go of one that is gone', async () => {
    const user = renderAt(MUSIC, 'queue');
    await user.click(await button('Open Rock'));
    await title('Rock');
    await screen.findByRole('grid', { name: 'Songs in Rock' }, WAIT);

    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => (answer = resolve));
    server.use(
      http.get('*/libraries/:libraryId/items', async () => {
        await answered;
        return HttpResponse.json({ error: { code: 'not_found', message: 'Gone.' } }, { status: 404 });
      }),
    );
    await user.click(screen.getByRole('link', { name: 'Up to Music' }));
    expect(screen.getByRole('button', { name: 'Open Rock' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Open Rock' }));
    expect(screen.getByRole('grid', { name: 'Songs in Rock' })).toBeInTheDocument();
    answer();
    await waitFor(() => expect(latestLocation().search).toBe(''), WAIT);
    expect(screen.queryByRole('grid', { name: 'Songs in Rock' })).toBeNull();
  });

  // Verifies: FR-AUDIO-020, FR-APP-017
  it('LF-5a a typed address opens its folder in its order; another order stays in the address', async () => {
    const user = renderAt(MUSIC, 'queue');
    await user.click(await button('Open Rock'));
    await title('Rock');
    const { search } = latestLocation();
    act(() => void testRouter().navigate('/elsewhere'));
    act(() => void testRouter().navigate(`${MUSIC}${search}&sort=newest`));
    expect(await title('Rock')).toBeInTheDocument();
    expect(await screen.findByRole('radio', { name: 'Newest' }, WAIT)).toBeChecked();
    await user.click(screen.getByRole('radio', { name: 'Name' }));
    await waitFor(() => expect(latestLocation().search).toBe(`${search}&sort=name`));
    expect(await screen.findByText('Sorted by name.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Up to Music' })).toHaveAttribute('href', `${MUSIC}?sort=name`);
  });

  // Verifies: FR-APP-017, FR-PLAY-001
  it('starts a folder in the chosen place at once where it is quiet, and stays', async () => {
    const user = await openMusicIn('Attic');
    await user.click(screen.getByRole('button', { name: 'Play Rock in Attic' }));
    expect(await screen.findByText('Playing Rock in Attic.', {}, WAIT)).toBeInTheDocument();
    expect(latestLocation().pathname).toBe(MUSIC);
    expect(writes).toEqual(['/playback/sessions']);
    // The folder that plays there is marked, and no other.
    expect(await button('Open Rock, playing')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /, playing$/ })).toHaveLength(1);
  });

  // Verifies: FR-APP-017, FR-PLAY-002, FR-AUDIO-014
  it('asks where music plays, which plays on until the answer; the open folder can join the queue', async () => {
    const user = await openMusicIn('Patio');
    await user.click(screen.getByRole('button', { name: /^Open Rock/ }));
    await title('Rock');
    const play = await waitFor(() => {
      const found = screen.getAllByRole('button', { name: 'Play Rock in Patio' });
      expect(found).toHaveLength(1);
      return found[0]!;
    }, WAIT);
    await user.click(play);
    const question = await screen.findByRole('alertdialog', {}, WAIT);
    expect(within(question).getByText('"Play now" ends the music in Patio.')).toBeInTheDocument();
    expect(writes).toEqual([]);
    expect(store.playback.sessionOfOrigin({ kind: 'room', id: MOCK_IDS.patioRoom })?.lifecycle).toBe('active');
    await user.click(within(question).getByRole('button', { name: 'Cancel' }));
    await user.click(screen.getByRole('button', { name: 'Add to queue: Rock, Patio' }));
    expect(await screen.findByText('Rock is in the queue in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([`/playback/sessions/${MOCK_IDS.patioFileSession}/queue`]);
  });

  // Verifies: FR-APP-017, NFR-APP-002
  it('D-271 on a phone has no sort for a short album and puts the queue in the folder menu', async () => {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query === '(max-width: 700px)',
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    try {
      const user = await openMusicIn('Patio');
      expect(screen.getByRole('radiogroup', { name: 'Sort by' })).toBeInTheDocument();
      await user.click(await screen.findByRole('button', { name: /^Open Rock/ }, WAIT));
      await title('Rock');
      await button('Play Rock in Patio');
      expect(screen.queryByRole('radiogroup', { name: 'Sort by' })).toBeNull();
      await user.click(await button('Manage this folder'));
      await user.click(await screen.findByRole('menuitem', { name: 'Add to queue' }, WAIT));
      expect(await screen.findByText('Rock is in the queue in Patio.', {}, WAIT)).toBeInTheDocument();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // Verifies: FR-APP-017, FR-APP-003, FR-PERM-006
  it('gives a listener a menu with the queue only, and none where no queue takes a song', async () => {
    const user = await openMusicIn('Patio');
    await user.click(await button('Actions for Rock'));
    expect((await screen.findAllByRole('menuitem')).map((item) => item.textContent)).toEqual(['Add to queue']);
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('radio', { name: /^Attic/ }));
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Actions for / })).toBeNull());
    expect(screen.queryByRole('button', { name: 'Manage this folder' })).toBeNull();
  });

  // Verifies: FR-AUDIO-021, FR-APP-017
  it('keeps 300 folders and 300 songs in a window, and finds one of them by name', async () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(864);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
    vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(200);
    store.reset('libraries-rights');
    controls.addLibraryEntries(LIBRARY_IDS.uploadsLibrary, null, [
      ...Array.from({ length: 300 }, (_, index) => ({ type: 'folder' as const, name: `Shelf ${index + 1}`, children: [] })),
      ...Array.from({ length: 300 }, (_, index) => ({ type: 'file' as const, name: `Song ${index + 1}.mp3` })),
    ]);
    renderPage(UPLOADS, ROUTES, { locale: 'en' });
    const user = setupUser();
    await screen.findByRole('grid', { name: 'Songs in Uploads' }, WAIT);
    const inPage = () => screen.getAllByRole('row').length;
    expect(inPage()).toBeGreaterThan(0);
    expect(inPage()).toBeLessThan(120);
    await user.type(screen.getByRole('searchbox', { name: 'Filter this folder' }), 'song 299');
    await waitFor(() => expect(screen.getAllByRole('row').map((row) => row.textContent)).toEqual([expect.stringContaining('Song 299')]), WAIT);
  });

  // Verifies: FR-AUDIO-019
  it('LF-11 refuses to delete a folder that is not empty', async () => {
    const user = renderAt(UPLOADS);
    await user.click(await button('Actions for Album'));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete Album' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete Album?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete folder' }));
    expect(await within(dialog).findByText("Album isn't empty. Delete or move its files first.")).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: /Cancel|Close/ }));
    expect(await button('Open Album')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-019, NFR-APP-002
  it('LF-11 deletes an empty folder and gives the focus to its neighbour', async () => {
    store.reset('libraries-rights');
    controls.addLibraryEntries(LIBRARY_IDS.uploadsLibrary, null, [{ type: 'folder', name: 'Bare', children: [] }]);
    renderPage(UPLOADS, ROUTES, { locale: 'en' });
    const user = setupUser();
    await user.click(await button('Actions for Bare'));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete Bare' }));
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Delete Bare?' })).getByRole('button', { name: 'Delete folder' }));
    expect(await screen.findByText('Bare deleted.')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Open Bare' })).toBeNull());
    await waitFor(() => expect(document.activeElement).toHaveAttribute('data-entry-actions'));
  });

  // Verifies: FR-AUDIO-019
  it('LF-11 refuses to delete a file that a queue holds, with the way to the playback', async () => {
    const user = renderAt(UPLOADS);
    controls.setLibraryInUse(LIBRARY_IDS.uploadsLibrary, true);
    await user.click(await button('Actions for Doorbell.wav'));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete Doorbell.wav' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete Doorbell.wav?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete file' }));
    expect(await within(dialog).findByText("Doorbell.wav is in a playback queue, so it can't be deleted now.")).toBeInTheDocument();
    expect(within(dialog).getByRole('link', { name: 'Open playback' })).toHaveAttribute('href', '/playback');
  });

  // Verifies: FR-AUDIO-018, FR-AUDIO-020, NFR-APP-002
  it('LF-6 offers Upload beside one menu with the other tools, which takes the focus back', async () => {
    const user = renderAt(UPLOADS);
    expect(await button('Upload files')).toBeInTheDocument();
    for (const name of ['New folder', 'Arrange', 'Reset order', 'Remove cover image']) {
      expect(screen.queryByRole('button', { name })).toBeNull();
    }
    await user.click(await button('Manage this folder'));
    const menu = await screen.findByRole('menu', { name: 'Manage this folder' });
    expect(within(menu).getAllByRole('menuitem').map((tool) => tool.textContent)).toEqual(['New folder', 'Arrange']);
    await user.click(within(menu).getByRole('menuitem', { name: 'New folder' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'New folder' });
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(async () => expect(await button('Manage this folder')).toHaveFocus());
    expect(screen.queryByTitle('Read-only')).toBeNull();
  });

  // Verifies: FR-AUDIO-015, FR-AUDIO-020
  it('LF-15 a read-only library keeps its order in the hands of its manager, and takes no files', async () => {
    const user = renderAt(MUSIC);
    await user.click(await button('Manage this folder'));
    expect((await screen.findAllByRole('menuitem')).map((tool) => tool.textContent)).toEqual(['Arrange']);
    await user.keyboard('{Escape}');
    await waitFor(async () => expect(await button('Manage this folder')).toHaveFocus());
    expect(screen.queryByRole('button', { name: 'Upload files' })).toBeNull();
    // The open library says so at its name, and only that one.
    const libraries = screen.getByRole('navigation', { name: 'Libraries' });
    expect(within(libraries).getByRole('link', { name: 'Music Read-only' })).toHaveAttribute('aria-current', 'page');
    expect(within(libraries).getByTitle('Read-only')).toBeInTheDocument();
    await user.click(await button('Actions for Rock'));
    expect(await screen.findByRole('menuitem', { name: /^Move down/ })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: /^Delete/ })).toBeNull();
  });

  // Verifies: FR-AUDIO-015, FR-APP-017
  it('LF-15 puts the lock at the page title when there is one library only', async () => {
    store.reset('libraries-rights');
    for (const id of Object.values(LIBRARY_IDS)) if (id !== LIBRARY_IDS.musicLibrary) controls.deleteLibraryExternally(id);
    renderPage(MUSIC, ROUTES, { locale: 'en' });
    expect(await screen.findByRole('heading', { level: 1, name: 'Library: Music Read-only' }, WAIT)).toBeInTheDocument();
    expect(screen.getAllByTitle('Read-only')).toHaveLength(1);
    expect(screen.queryByRole('navigation', { name: 'Libraries' })).toBeNull();
  });

  // Verifies: FR-APP-006, FR-APP-017
  it('LF-16 shows a file that arrives while the folder is open, and leaves a folder that is gone', async () => {
    const user = renderAt(UPLOADS);
    await user.click(await button('Open Inbox'));
    await title('Inbox');
    const inbox = new URLSearchParams(latestLocation().search).get('folder')!;
    await waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
    act(() => void controls.addLibraryEntries(LIBRARY_IDS.uploadsLibrary, inbox, [{ type: 'file', name: 'New.mp3' }]));
    expect(await screen.findByText('New.mp3', {}, WAIT)).toBeInTheDocument();
    act(() => controls.removeLibraryEntry(LIBRARY_IDS.uploadsLibrary, inbox));
    await title(/^Library/);
    expect(await screen.findByText('That folder or file no longer exists.')).toBeInTheDocument();
    expect(latestLocation().search).toBe('');
  });

  // Verifies: FR-AUDIO-018, FR-AUDIO-019, NFR-APP-002
  it('LF-6 "Upload folder" in the menu takes a folder with its songs, where the browser can choose one', async () => {
    const choose = async () => {
      const user = renderAt(UPLOADS);
      await user.click(await button('Manage this folder'));
      return { user, item: screen.queryByRole('menuitem', { name: 'Upload folder' }) };
    };
    // jsdom, like an old iPhone, has no folder chooser.
    const without = await choose();
    expect(without.item).toBeNull();
    cleanup();

    Object.defineProperty(HTMLInputElement.prototype, 'webkitdirectory', { configurable: true, value: false, writable: true });
    try {
      const { user, item } = await choose();
      const input = screen.getByTestId('upload-folder-input');
      const opened = vi.spyOn(input as HTMLInputElement, 'click').mockImplementation(() => undefined);
      await user.click(item!);
      expect(opened).toHaveBeenCalledTimes(1);
      const at = (path: string) =>
        Object.defineProperty(new File(['x'], path.split('/').at(-1)!), 'webkitRelativePath', { value: path });

      fireEvent.change(input, { target: { files: [at('Papers/notes.txt')] } });
      expect(await screen.findByText('No songs in Papers.')).toBeInTheDocument();
      expect(screen.queryByRole('list', { name: 'Uploads' })).toBeNull();

      fireEvent.change(input, { target: { files: [at('Harbour/1.mp3'), at('Harbour/notes.txt')] } });
      expect(await screen.findByText('1 file is neither a song nor a cover and was left out.')).toBeInTheDocument();
      const uploads = await screen.findByRole('list', { name: 'Uploads' }, WAIT);
      expect(within(uploads).getByText('1.mp3')).toBeInTheDocument();
      expect(await screen.findByRole('row', { name: /^Harbour/ }, WAIT)).toBeInTheDocument();
    } finally {
      delete (HTMLInputElement.prototype as Partial<HTMLInputElement>).webkitdirectory;
    }
  });
});
