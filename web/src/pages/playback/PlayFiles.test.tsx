import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { delay, http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { readPlayMemory, rememberPlay } from './playMemory';
import { latestLocation, mockServerLifecycle, renderPage, testRouter, WAIT } from '../../test/mockApp';
import { RoomDetailPage } from '../rooms/RoomDetailPage';
const { server, store, controls } = mockServerLifecycle('libraries-user', {
  afterEach: () => {
    vi.restoreAllMocks();
  },
});

const SESSION_PATH = /^\/playback\/[0-9a-f-]{36}$/;
beforeEach(() => {
  window.localStorage.clear();
  // jsdom has no layout: give the virtualiser a viewport so rows render.
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(2000);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(64);
});
/** Opens the Patio sheet; with `oneLibrary` Family NAS is deleted so the pane opens a root at once. */
async function openSheet(
  scenario: MockScenarioName = 'libraries-user',
  setup?: () => void,
  oneLibrary = true,
) {
  store.reset(scenario);
  if (oneLibrary) {
    controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
  }
  setup?.();
  const sheet = `/rooms/${MOCK_IDS.patioRoom}/play`;
  renderPage(sheet, { '/rooms/:roomId/play?': <RoomDetailPage /> }, { track: true });
  const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' }, WAIT);
  await within(dialog).findByRole('radiogroup', { name: 'Source' }, WAIT);
  return { user: userEvent.setup(), dialog };
}

const filesRadio = (dialog: HTMLElement) => within(dialog).queryByRole('radio', { name: /Songs from a library/ });

/** Selects Files once it is offered. */
async function selectFiles(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) {
  const radio = await within(dialog).findByRole('radio', { name: /Songs from a library/ }, WAIT);
  await user.click(radio);
  return radio;
}

const grid = (name: string) => screen.findByRole('grid', { name }, WAIT);

/** What the foot of the sheet says is chosen; null without a choice. */
const chosen = (dialog: HTMLElement) => within(dialog).queryByRole('group', { name: 'Chosen from the library' });

/** Opens Rock among the covers, which chooses it. */
async function chooseFolder(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) {
  await user.click(await within(dialog).findByRole('button', { name: 'Open Rock' }, WAIT));
  await grid('Songs in Rock');
  await waitFor(() => expect(chosen(dialog)).toHaveTextContent('3 songs'), WAIT);
}

/** Chooses Rock/Night Drive.ogg (a file). */
async function chooseFile(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) {
  await chooseFolder(user, dialog);
  await user.click(within(dialog).getByText('Night Drive.ogg'));
  await waitFor(() => expect(chosen(dialog)).toHaveTextContent('Night Drive.ogg'), WAIT);
}

async function sortByNewest(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: /Sort by/ }));
  await user.click(await screen.findByRole('option', { name: 'Newest' }));
  await screen.findByText('Sorted by newest first.', undefined, WAIT);
}

describe('C6.8 Files source of the play sheet', { timeout: 40_000 }, () => {

  // Verifies: FR-AUDIO-003 (Published file playback), FR-AUDIO-013, FR-PLAY-001
  it('BL-1 Files is preselected once the libraries have loaded (D-219)', async () => {
    const { dialog } = await openSheet();
    await waitFor(() => expect(within(dialog).getAllByRole('radio')).toHaveLength(2), WAIT);
    const [files, bluetooth] = within(dialog).getAllByRole('radio');
    expect(files).toBeChecked();
    expect(bluetooth).not.toBeChecked();
    // Initial focus waited for the libraries: it sits on the checked radio.
    await waitFor(() => expect(files).toHaveFocus(), WAIT);
    expect(files).toHaveAccessibleDescription('Play songs that an administrator has published.');
    // The covers are there at once, without a step in between.
    expect(await within(dialog).findByRole('grid', { name: 'Folders in Music' }, WAIT)).toBeTruthy();
    expect(chosen(dialog)).toBeNull();
    expect(files).toHaveFocus();
    expect(within(dialog).getByRole('button', { name: 'Play' })).toHaveAccessibleDescription('Choose a song or a folder to play.');
  });

  // Verifies: NFR-APP-002, FR-AUDIO-013 (SP-5: the focus stays on the selected source)
  it('a library published while the sheet is open takes the focus along with the preselection', async () => {
    const { dialog } = await openSheet('libraries-user', () => {
      controls.setLibraryPublishedExternally(LIBRARY_IDS.musicLibrary, false);
    });
    const bluetooth = within(dialog).getByRole('radio', { name: /Bluetooth/ });
    await waitFor(() => expect(bluetooth).toHaveFocus(), WAIT);
    act(() => controls.setLibraryPublishedExternally(LIBRARY_IDS.musicLibrary, true));
    await waitFor(() => expect(filesRadio(dialog)).toBeChecked(), WAIT);
    expect(filesRadio(dialog)).toHaveFocus();
  });

  // Verifies: FR-APP-006 (Failed save), NFR-APP-001
  it('BL-1 a failed listLibraries shows Files disabled with Retry, and Retry offers it', async () => {
    // The shell reads listLibraries too (FEAT-021.14), and would use up a single failure before the
    // sheet reads: every read fails until Retry.
    let failing = true;
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(http.get('*/libraries', () => (failing ? HttpResponse.error() : undefined)));
    });
    const files = await within(dialog).findByRole('radio', { name: /Songs from a library/ }, WAIT);
    expect(files).toBeDisabled();
    expect(within(dialog).getByText('Libraries could not be loaded.')).toBeTruthy();
    expect(within(dialog).getByRole('radio', { name: /Bluetooth/ })).toBeChecked();
    failing = false;
    await user.click(within(dialog).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(filesRadio(dialog)).toBeEnabled(), WAIT);
  });

  // Verifies: FR-AUDIO-014 (Stable folder order with subfolders)
  it('SP-11 a folder start sends the library and the folder item', async () => {
    const bodies: unknown[] = [];
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push(await request.clone().json());
          return undefined;
        }),
      );
    });
    await selectFiles(user, dialog);
    await chooseFolder(user, dialog);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(latestLocation().pathname).toMatch(SESSION_PATH), WAIT);
    expect(bodies).toEqual([
      {
        target: { kind: 'room', id: MOCK_IDS.patioRoom },
        source: { kind: 'file', libraryId: LIBRARY_IDS.musicLibrary, itemId: expect.any(String) },
      },
    ]);
  });

  // Verifies: FR-AUDIO-014 (a library root plays all its folders, D-207, D-224), FR-AUDIO-020
  it('BL-8 the whole library: the foot names the library and its order; Shuffle sends no itemId, with the root sort', async () => {
    const bodies: { source: object }[] = [];
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push((await request.clone().json()) as { source: object });
        }),
      );
    });
    await selectFiles(user, dialog);
    await grid('Songs in Music');
    await user.click(screen.getByRole('button', { name: 'The whole library' }));
    await sortByNewest(user);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Music.*The whole library.*newest first/), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Shuffle' }));
    await waitFor(() => expect(bodies).toHaveLength(1), WAIT);
    expect(bodies[0]!.source).toEqual({ kind: 'file', libraryId: LIBRARY_IDS.musicLibrary, sort: 'newest', shuffle: true });
  });

  // Verifies: FR-AUDIO-011 (Extension is not evidence), FR-APP-006 (No premature navigation)
  it('BL-12 item_unsupported: the alert, the choice cleared, nothing started', async () => {
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(http.post('*/playback/sessions', () => createErrorResponse('item_unsupported')));
    });
    await selectFiles(user, dialog);
    await chooseFile(user, dialog);
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    const alert = await within(dialog).findByRole('alert', {}, WAIT);
    expect(alert.textContent).toContain('That item is not a supported audio file or folder.');
    expect(alert.textContent).toContain('Choose another item.');
    expect(chosen(dialog)).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Play' })).toHaveAccessibleDescription(
      'Choose a song or a folder to play.',
    );
    expect(latestLocation().pathname).toBe(`/rooms/${MOCK_IDS.patioRoom}/play`);
    expect(within(dialog).getByRole('radio', { name: /Songs from a library/ })).toBeChecked();
  });

  // Verifies: FR-AUDIO-014, FR-APP-017
  it('a folder refused for having no song anywhere in it is named in the alert (D-251)', async () => {
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(http.post('*/playback/sessions', () => createErrorResponse('item_unsupported')));
    });
    await selectFiles(user, dialog);
    await chooseFolder(user, dialog);
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    const alert = await within(dialog).findByRole('alert', {}, WAIT);
    expect(alert).toHaveTextContent('No songs in Rock.');
    expect(alert).not.toHaveTextContent('not a supported audio file');
    expect(chosen(dialog)).toBeNull();
  });

  // Verifies: FR-AUDIO-015 (Missing mount)
  it('BL-12 library_unavailable: the alert, the choice cleared and the library list read again', async () => {
    let listReads = 0;
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.get('*/libraries', () => {
          listReads += 1;
          return undefined;
        }),
        http.post('*/playback/sessions', () => createErrorResponse('library_unavailable')),
      );
    });
    await selectFiles(user, dialog);
    await chooseFile(user, dialog);
    const before = listReads;
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    const alert = await within(dialog).findByRole('alert', {}, WAIT);
    expect(alert.textContent).toContain('The library is not available right now.');
    expect(alert.textContent).toContain('Ask an administrator to check it.');
    expect(chosen(dialog)).toBeNull();
    await waitFor(() => expect(listReads).toBeGreaterThan(before), WAIT);
  });

  // Verifies: FR-APP-003 (Rights change while the page is open)
  it('BL-12 forbidden on Start: Files removed, Bluetooth selected, the alert stays', async () => {
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(http.post('*/playback/sessions', () => createErrorResponse('forbidden')));
    });
    await selectFiles(user, dialog);
    await chooseFile(user, dialog);
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    const alert = await within(dialog).findByRole('alert', {}, WAIT);
    expect(alert.textContent).toContain("You don't have permission to play songs from libraries.");
    expect(alert.textContent).toContain('Bluetooth is still available.');
    expect(filesRadio(dialog)).toBeNull();
    expect(within(dialog).getByRole('radio', { name: /Bluetooth/ })).toBeChecked();
  });

  // Verifies: FR-APP-006
  it('E10 a 404 with a readable target says the library or file is gone and clears the choice', async () => {
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(http.post('*/playback/sessions', () => createErrorResponse('not_found')));
    });
    await selectFiles(user, dialog);
    await chooseFile(user, dialog);
    // The target re-read is held: once it has started, the POST has answered, so Start pending now
    // is pending through the re-read, not during the POST (C6.8 D-1).
    let rereadStarted = false;
    let release = () => undefined as void;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get('*/rooms/*', async () => {
        rereadStarted = true;
        await held;
        return undefined;
      }),
    );
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(rereadStarted).toBe(true), WAIT);
    await delay(50);
    expect(within(dialog).getByRole('button', { name: 'Starting...' })).toBeTruthy();
    expect(within(dialog).queryByText('That library or song no longer exists. Choose again.')).toBeNull();
    release();
    expect(await within(dialog).findByText('That library or song no longer exists. Choose again.', {}, WAIT)).toBeTruthy();
    expect(chosen(dialog)).toBeNull();
  });

  // Verifies: FR-AUDIO-020, FR-AUDIO-014
  it('BL-6a a folder chosen sorted by Newest: the summary follows it and the start carries sort', async () => {
    const bodies: unknown[] = [];
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push(await request.clone().json());
        }),
      );
    });
    await selectFiles(user, dialog);
    await chooseFolder(user, dialog);
    await sortByNewest(user);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent('newest first'), WAIT);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(bodies).toHaveLength(1), WAIT);
    expect(bodies[0]).toMatchObject({ source: { kind: 'file', sort: 'newest' } });
    // The mock's startPlayback does not know `sort` yet and refuses it: only the request is checked.
  });

  // Verifies: FR-AUDIO-014, FR-AUDIO-020 (a song continues in the order on screen, also when played again)
  it('a chosen song takes a new sort and continues its folder, also from the remembered choice', async () => {
    const bodies: { source: object }[] = [];
    const capture = () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push((await request.clone().json()) as { source: object });
        }),
      );
    };
    const first = await openSheet('libraries-user', capture);
    await chooseFile(first.user, first.dialog);
    await sortByNewest(first.user);
    await waitFor(() => expect(chosen(first.dialog)).toHaveTextContent(/Night Drive.*newest first/), WAIT);
    await first.user.click(within(first.dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(latestLocation().pathname).toMatch(SESSION_PATH), WAIT);
    cleanup();

    // The request listener of the first sheet is still in place.
    const second = await openSheet();
    await waitFor(() => expect(chosen(second.dialog)).toHaveTextContent(/Night Drive.*newest first/), WAIT);
    await second.user.click(within(second.dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(bodies).toHaveLength(2), WAIT);
    const source = { kind: 'file', libraryId: LIBRARY_IDS.musicLibrary, itemId: expect.any(String), sort: 'newest', continueFolder: true };
    expect(bodies.map((body) => body.source)).toEqual([source, source]);
  });

  // Verifies: FR-AUDIO-020, FR-AUDIO-014, FR-APP-016
  it('FEAT-028 Shuffle on a folder sorted by Newest sends both: sort is the order Shuffle off returns to', async () => {
    const bodies: { source: object }[] = [];
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push((await request.clone().json()) as { source: object });
        }),
      );
    });
    await selectFiles(user, dialog);
    await chooseFolder(user, dialog);
    await sortByNewest(user);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent('newest first'), WAIT);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Shuffle' }));
    await waitFor(() => expect(bodies).toHaveLength(1), WAIT);
    expect(bodies[0]!.source).toMatchObject({ kind: 'file', sort: 'newest', shuffle: true });
  });

  // Verifies: FR-APP-016, FR-AUDIO-014
  it('BL-9a a folder offers Play and Shuffle; the lines claim no shuffle, Shuffle sends shuffle without sort', async () => {
    const bodies: { source: object }[] = [];
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push((await request.clone().json()) as { source: object });
        }),
      );
    });
    await selectFiles(user, dialog);
    await chooseFolder(user, dialog);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    expect(within(dialog).queryByRole('switch')).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Play' })).toBeTruthy();
    expect(within(dialog).queryByText(/random order/)).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Shuffle' }));
    await waitFor(() => expect(bodies).toHaveLength(1), WAIT);
    expect(bodies[0]!.source).toMatchObject({ kind: 'file', shuffle: true });
    expect(bodies[0]!.source).not.toHaveProperty('sort');
  });

  // Verifies: FR-APP-016
  it('BL-9a one Retry on the pressed button sends the same shuffled request; choosing again resets it', async () => {
    const bodies: { source: object }[] = [];
    const { user, dialog } = await openSheet('libraries-user', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push((await request.clone().json()) as { source: object });
          return createErrorResponse('node_refused');
        }),
      );
    });
    await selectFiles(user, dialog);
    await chooseFolder(user, dialog);
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Shuffle' }));
    await within(dialog).findByRole('button', { name: 'Retry' }, WAIT);
    expect(within(dialog).getAllByRole('button', { name: 'Retry' })).toHaveLength(1);
    expect(within(dialog).getByRole('button', { name: 'Play' })).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: 'Shuffle' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(bodies).toHaveLength(2), WAIT);
    expect(bodies[1]).toEqual(bodies[0]);
    expect(bodies[1]!.source).toMatchObject({ shuffle: true });
    // A different choice resets Retry.
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Retry' })).not.toHaveAttribute('aria-disabled'), WAIT);
    await user.click(within(dialog).getByText('Night Drive.ogg'));
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent('Night Drive.ogg'), WAIT);
    expect(within(dialog).queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Play' })).toBeTruthy();
    // Decision: Retry does not come back when the same folder is chosen again; the buttons read Play and Shuffle.
    await user.click(within(dialog).getByText('Night Drive.ogg', { selector: '[role="row"] *' }));
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    expect(within(dialog).queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Play' })).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: 'Shuffle' })).toBeTruthy();
  });
});

describe('FEAT-084.4 sheet defaults and memory', { timeout: 40_000 }, () => {
  const patio = { kind: 'room' as const, id: MOCK_IDS.patioRoom };

  // Verifies: FR-PLAY-009, FR-PLAY-001
  it('a Bluetooth start is remembered and the next sheet preselects Bluetooth; an explicit pick wins', async () => {
    const first = await openSheet();
    await first.user.click(within(first.dialog).getByRole('radio', { name: /Bluetooth/ }));
    await first.user.click(within(first.dialog).getByRole('button', { name: 'Start playback' }));
    await waitFor(() => expect(latestLocation().pathname).toMatch(SESSION_PATH), WAIT);
    expect(readPlayMemory(MOCK_IDS.annaUser, patio)).toMatchObject({ source: 'bluetooth' });
    cleanup();

    const second = await openSheet();
    await waitFor(() => expect(within(second.dialog).getAllByRole('radio')).toHaveLength(2), WAIT);
    expect(within(second.dialog).getByRole('radio', { name: /Bluetooth/ })).toBeChecked();
    // An explicit pick always wins over the default.
    await second.user.click(within(second.dialog).getByRole('radio', { name: /Songs from a library/ }));
    expect(within(second.dialog).getByRole('radio', { name: /Songs from a library/ })).toBeChecked();
  });

  // Verifies: FR-PLAY-009, FR-AUDIO-013, FR-AUDIO-014
  it('a file start is remembered: the next sheet shows it chosen among the covers around it', async () => {
    const first = await openSheet();
    await chooseFolder(first.user, first.dialog);
    await waitFor(() => expect(chosen(first.dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    await first.user.click(within(first.dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(latestLocation().pathname).toMatch(SESSION_PATH), WAIT);
    expect(readPlayMemory(MOCK_IDS.annaUser, patio)).toMatchObject({
      source: 'file',
      name: 'Rock',
      choice: { kind: 'folder' },
    });
    cleanup();

    const second = await openSheet();
    await waitFor(() => expect(within(second.dialog).getAllByRole('radio')).toHaveLength(2), WAIT);
    expect(within(second.dialog).getByRole('radio', { name: /Songs from a library/ })).toBeChecked();
    // Seen from outside, chosen among the other covers; one press opens it.
    const rock = await within(second.dialog).findByRole('button', { name: 'Open Rock, chosen' }, WAIT);
    expect(chosen(second.dialog)).toHaveTextContent(/Rock.*3 songs/);
    expect(within(second.dialog).getByRole('radio', { name: /Songs from a library/ })).toHaveFocus();
    await second.user.click(rock);
    expect(await grid('Songs in Rock')).toBeTruthy();
  });

  // Verifies: FR-PLAY-009, FR-AUDIO-013 (Eligibility changes)
  it('a refused remembered choice is forgotten', async () => {
    const first = await openSheet();
    await chooseFolder(first.user, first.dialog);
    await first.user.click(within(first.dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(latestLocation().pathname).toMatch(SESSION_PATH), WAIT);
    expect(readPlayMemory(MOCK_IDS.annaUser, patio)).not.toBeNull();
    cleanup();

    const second = await openSheet('libraries-user', () => {
      server.use(http.post('*/playback/sessions', () => createErrorResponse('library_unavailable')));
    });
    await waitFor(() => expect(chosen(second.dialog)).toHaveTextContent(/Rock.*3 songs/), WAIT);
    await second.user.click(within(second.dialog).getByRole('button', { name: 'Play' }));
    await within(second.dialog).findByRole('alert', {}, WAIT);
    expect(readPlayMemory(MOCK_IDS.annaUser, patio)).toBeNull();
    expect(chosen(second.dialog)).toBeNull();
  });

  // Verifies: FR-PLAY-009, FR-AUDIO-014
  it('a folder remembered without word on subfolders shows neither a file count nor "with all folders inside"', async () => {
    // The choice goes as soon as the listing shows that the folder is not there: that takes until the end here.
    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => (answer = resolve));
    server.use(
      http.get('*/libraries/:libraryId/items', async () => {
        await answered;
        return undefined;
      }),
    );
    const { dialog } = await openSheet('libraries-user', () => {
      // As stored before D-251: counts of the folder's own files and no `hasFolders`.
      rememberPlay(MOCK_IDS.annaUser, patio, {
        source: 'file',
        choice: {
          kind: 'folder',
          libraryId: LIBRARY_IDS.musicLibrary,
          itemId: 'old-folder',
          name: 'Old mix',
          trail: ['Music', 'Old mix'],
          folderPath: [{ folderId: null, name: 'Music' }, { folderId: 'old-folder', name: 'Old mix' }],
          sort: 'default',
          supportedFileCount: 3,
          firstFileName: 'Intro.mp3',
          unsupportedFileCount: 1,
        },
        folder: null,
        sort: 'default',
        name: 'Old mix',
        savedAt: '2026-12-01T00:00:00.000Z',
      });
    });
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent('Old mix'), WAIT);
    expect(chosen(dialog)).not.toHaveTextContent(/\d+ files?|skipped|not supported|with all folders inside/);
    answer();
  });

  // Verifies: FR-PLAY-001, FR-APP-005
  it('without a usable library the default is Bluetooth, even with a remembered file', async () => {
    window.localStorage.setItem(
      'motif.play.last.v1',
      JSON.stringify({
        version: 1,
        entries: {
          [`${MOCK_IDS.annaUser}|room:${MOCK_IDS.patioRoom}`]: {
            source: 'file',
            choice: { libraryId: LIBRARY_IDS.musicLibrary, itemId: 'x', kind: 'folder', name: 'Rock', trail: [], supportedFileCount: 1, firstFileName: null, unsupportedFileCount: 0, folderPath: [], sort: 'default' },
            folder: null,
            sort: 'default',
            name: 'Rock',
            savedAt: '2026-01-01T00:00:00.000Z',
          },
        },
      }),
    );
    const { dialog } = await openSheet('libraries-empty', undefined, false);
    await waitFor(() => expect(within(dialog).getByRole('radio', { name: /Bluetooth/ })).toHaveFocus(), WAIT);
    expect(within(dialog).getByRole('radio', { name: /Bluetooth/ })).toBeChecked();
    expect(filesRadio(dialog)).toBeNull();
  });

  // Verifies: FR-AUDIO-012, FR-AUDIO-014, FR-PLAY-001
  it('BL-4a with only an unpublished library Bluetooth is the default; published in the sheet, its song can be chosen', async () => {
    const { user, dialog } = await openSheet(
      'libraries',
      () => {
        for (const id of [LIBRARY_IDS.musicLibrary, LIBRARY_IDS.archiveLibrary, LIBRARY_IDS.radioLibrary, LIBRARY_IDS.newShareLibrary]) {
          controls.deleteLibraryExternally(id);
        }
      },
    );
    await waitFor(() => expect(filesRadio(dialog)).not.toBeNull(), WAIT);
    expect(within(dialog).getByRole('radio', { name: /Bluetooth/ })).toBeChecked();
    await selectFiles(user, dialog);
    await user.click(await within(dialog).findByRole('button', { name: 'Publish library' }, WAIT));
    await user.click(await within(dialog).findByRole('button', { name: 'The whole library' }, WAIT));
    await waitFor(() => expect(chosen(dialog)).toHaveTextContent('Podcasts'), WAIT);
    expect(filesRadio(dialog)).toBeChecked();
  });

  // Verifies: FR-APP-006, FR-PLAY-001 (D-232: every start lands on the playback page)
  it('SP-12 a file start from the details page lands on its session, without the toast; Back returns to the details', async () => {
    store.reset('libraries-user');
    controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
    const details = `/rooms/${MOCK_IDS.patioRoom}`;
    renderPage(details, { '/rooms/:roomId/play?': <RoomDetailPage /> }, { track: true });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Play here: Patio' }, WAIT));
    const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' }, WAIT);
    await selectFiles(user, dialog);
    await chooseFile(user, dialog);
    await user.click(within(dialog).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(latestLocation().pathname).toMatch(SESSION_PATH), WAIT);
    expect(screen.queryByText(/^Playing .* in Patio\.$/)).toBeNull();
    act(() => {
      void testRouter().navigate(-1);
    });
    await waitFor(() => expect(latestLocation().pathname).toBe(details), WAIT);
  });

  // Verifies: NFR-APP-002, FR-APP-006
  it('BL-3 Escape closes the sheet from inside a folder and the focus returns to the Play button', async () => {
    store.reset('libraries-user');
    controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
    renderPage(`/rooms/${MOCK_IDS.patioRoom}`, { '/rooms/:roomId/play?': <RoomDetailPage /> }, { track: true });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Play here: Patio' }, WAIT));
    const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' }, WAIT);
    await chooseFolder(user, dialog);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Play here: Patio' })).toHaveFocus(), WAIT);
  });
});
