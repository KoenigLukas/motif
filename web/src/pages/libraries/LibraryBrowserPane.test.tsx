import { useState, type ReactNode } from 'react';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { getResponse, http, type RequestHandler } from 'msw';
import { TestRouter } from '../../test/router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider, useSession } from '../../session/SessionContext';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { createErrorResponse } from '../../mock/routes/common';
import type { MockScenarioName } from '../../mock/scenarios';
import { LibraryBrowserPane, type LibraryBrowserPaneProps, type PaneChoice } from './LibraryBrowserPane';
import { useUsableLibraries } from './useUsableLibraries';
import { mockServerLifecycle, WAIT } from '../../test/mockApp';

// The entries arrays the pane handed to the browser, in render order: a new array rebuilds the
// virtualised list (BL-5 on a loaded stack).
const browserEntries = vi.hoisted(() => [] as unknown[]);
vi.mock('../../components', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../components')>();
  const { createElement } = await import('react');
  return {
    ...actual,
    LibraryBrowser: (props: Parameters<typeof actual.LibraryBrowser>[0]) => {
      browserEntries.push(props.entries);
      return createElement(actual.LibraryBrowser, props);
    },
  };
});

const { server, store, controls } = mockServerLifecycle('libraries', {
  afterEach: () => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  },
});

beforeEach(() => {
  // jsdom has no layout: give the virtualiser a viewport so rows render.
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(2000);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(64);
});
function Gate({ children }: { children: ReactNode }) {
  const { bootPhase } = useSession();
  return bootPhase === 'authenticated' ? <>{children}</> : null;
}

function renderInSession(ui: ReactNode, scenario: MockScenarioName, beforeRender?: () => void) {
  store.reset(scenario);
  beforeRender?.();
  return render(
    <TestRouter>
      <SessionProvider readinessPollMs={30}>
        <Gate>{ui}</Gate>
      </SessionProvider>
    </TestRouter>,
  );
}

type StartProps = Partial<Extract<LibraryBrowserPaneProps, { mode: 'start' }>>;

/** A host as the play sheet is one: it holds the choice. */
function StartHost(props: StartProps) {
  const [choice, setChoice] = useState<PaneChoice | null>(props.choice ?? null);
  return (
    <>
      <LibraryBrowserPane
        mode="start"
        {...props}
        choice={choice}
        onChoose={(next) => {
          setChoice(next);
          props.onChoose?.(next);
        }}
      />
      <output>{`chosen: ${choice?.name ?? 'nothing'}`}</output>
    </>
  );
}

function renderPane(scenario: MockScenarioName, props: StartProps = {}, beforeRender?: () => void) {
  return renderInSession(<StartHost {...props} />, scenario, beforeRender);
}

const folder = (name: string) => screen.findByRole('button', { name: `Open ${name}` }, WAIT);

const grid = (name: string) => screen.findByRole('grid', { name });
const rowOf = (name: string) => screen.getByText(name).closest('[role="row"]') as HTMLElement;

describe('useUsableLibraries (BL-1)', { timeout: 30_000 }, () => {
  function Probe() {
    const libs = useUsableLibraries();
    return (
      <div>
        <p>{`status:${libs.status}`}</p>
        <p>{`usable:${libs.usable.map((l) => l.name).join(',')}`}</p>
        <button type="button" onClick={libs.retry}>
          Retry probe
        </button>
      </div>
    );
  }

  // Verifies: FR-AUDIO-013, FR-AUDIO-015
  it('filters an administrator list by the data: unpublished and disabled libraries are not usable', async () => {
    renderInSession(<Probe />, 'libraries');
    expect(await screen.findByText('status:offered')).toBeTruthy();
    expect(screen.getByText('usable:Family NAS,Music,Old archive')).toBeTruthy();
  });
});

describe('LibraryBrowserPane library list and folders', { timeout: 30_000 }, () => {

  // Verifies: FR-AUDIO-013, FR-APP-003
  it('opens one usable library at once; a second one adds the way to all of them and moves nobody', async () => {
    renderPane('libraries-user', {}, () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary));
    const files = await grid('Songs in Music');
    expect(screen.queryByRole('button', { name: 'All libraries' })).toBeNull();
    // The first focus belongs to the source of the sheet.
    expect(document.body).toHaveFocus();
    act(() => controls.setLibraryPublishedExternally(LIBRARY_IDS.podcastsLibrary, true));
    expect(await screen.findByRole('button', { name: 'All libraries' }, WAIT)).toBeTruthy();
    expect(within(files).getAllByRole('row').length).toBeGreaterThan(0);
  });

  // Verifies: FR-AUDIO-013, NFR-APP-002
  it('BL-4 the libraries come first; the way back gives the focus to the one left and keeps the choice', async () => {
    const user = userEvent.setup();
    const onPlaceChange = vi.fn();
    renderPane('libraries-user', { onPlaceChange });
    const libraries = await screen.findByRole('group', { name: 'Libraries' }, WAIT);
    expect(within(libraries).getAllByRole('button').map((button) => button.textContent)).toEqual(['Family NAS', 'Music']);
    expect(screen.queryByRole('grid')).toBeNull();
    expect(document.body).toHaveFocus();
    await user.click(within(libraries).getByRole('button', { name: 'Family NAS' }));
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Family NAS' })).toHaveFocus(), WAIT);
    await user.click(await folder('Birthday party'));
    await grid('Songs in Birthday party');
    await user.click(screen.getByRole('button', { name: 'Up to Family NAS' }));
    await user.click(await screen.findByRole('button', { name: 'All libraries' }, WAIT));
    const left = await screen.findByRole('button', { name: 'Family NAS' });
    await waitFor(() => expect(left).toHaveFocus());
    expect(left).toHaveAttribute('aria-current', 'true');
    expect(onPlaceChange).toHaveBeenLastCalledWith(null, 'default');
    expect(screen.getByText('chosen: Birthday party')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Music' }));
    await grid('Songs in Music');
  });

  // Verifies: FR-AUDIO-003, FR-AUDIO-014, NFR-APP-002
  it('BL-5, BL-8 opening a folder chooses it; going up returns the focus to it and shows it chosen', async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    renderPane('libraries-user', { onChoose }, () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary));
    await user.click(await folder('Rock'));
    await grid('Songs in Rock');
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Rock' })).toHaveFocus());
    expect(onChoose).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'folder', name: 'Rock', trail: ['Music', 'Rock'], supportedFileCount: 3 }));
    expect(screen.getByRole('button', { name: 'The whole folder' })).toHaveAttribute('aria-pressed', 'true');
    await user.click(screen.getByText('Night Drive.ogg'));
    expect(onChoose).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'file', name: 'Night Drive.ogg', trail: ['Music', 'Rock'] }));
    await user.click(screen.getByRole('button', { name: 'Up to Music' }));
    await grid('Songs in Music');
    await waitFor(() => expect(screen.getByRole('row', { name: 'Rock' })).toHaveFocus());
    expect(screen.getByRole('button', { name: 'Open Rock, chosen' })).toBeTruthy();
    expect(screen.getByText('chosen: Night Drive.ogg')).toBeTruthy();
  });

  // Verifies: FR-AUDIO-011
  it('BL-10, BL-11 a folder without a playable file chooses nothing and says why', async () => {
    const user = userEvent.setup();
    renderPane('libraries-user', {}, () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary));
    await user.click(await folder('Liner notes'));
    expect(await screen.findByText('No supported audio files in this folder.', {}, WAIT)).toBeTruthy();
    expect(screen.getByText('chosen: nothing')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Up to Music' }));
    await user.click(await folder('Empty folder'));
    expect(await screen.findByText('This folder is empty.', {}, WAIT)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'The whole folder' })).toBeNull();
  });
});

describe('LibraryBrowserPane with a library that is not published (BL-4a)', { timeout: 30_000 }, () => {
  /** Opens Podcasts, which nobody published yet, as an administrator. */
  async function openPodcasts(props: StartProps = {}) {
    const user = userEvent.setup();
    renderPane('libraries', props);
    const libraries = await screen.findByRole('group', { name: 'Libraries' }, WAIT);
    await user.click(within(libraries).getByRole('button', { name: 'Podcasts Unpublished' }));
    return { user, publish: await screen.findByRole('button', { name: 'Publish library' }) };
  }

  // Verifies: FR-AUDIO-012, FR-AUDIO-014, NFR-APP-002
  it('says who will see it instead of its songs, and shows the songs once it is published', async () => {
    const onPublished = vi.fn(async () => undefined);
    const { user, publish } = await openPodcasts({ onPublished });
    expect(screen.getByText('Podcasts is not published yet, so nothing can be played from it.')).toBeTruthy();
    expect(screen.getByText(/everyone who is signed in and can play somewhere/)).toBeTruthy();
    expect(screen.queryByRole('grid')).toBeNull();
    await user.click(publish);
    await waitFor(() => expect(screen.getAllByRole('grid').length).toBeGreaterThan(0), WAIT);
    expect(store.libraries.find(LIBRARY_IDS.podcastsLibrary)?.published).toBe(true);
    expect(onPublished).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Podcasts' })).toHaveFocus());
  });

  // Verifies: FR-AUDIO-012, FR-APP-006
  it('keeps the button and says so when publishing fails', async () => {
    server.use(http.post('*/libraries/:libraryId/publish', () => createErrorResponse('internal_error'), { once: true }));
    const { user, publish } = await openPodcasts();
    await user.click(publish);
    expect(await screen.findByRole('alert', {}, WAIT)).toBeTruthy();
    expect(store.libraries.find(LIBRARY_IDS.podcastsLibrary)?.published).toBe(false);
    await user.click(await screen.findByRole('button', { name: 'Publish library' }));
    await waitFor(() => expect(screen.getAllByRole('grid').length).toBeGreaterThan(0), WAIT);
  });

  // Verifies: FR-AUDIO-012, NFR-APP-002
  it('leaves the focus where the user went while it was being published', async () => {
    let letGo: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      letGo = resolve;
    });
    server.use(
      http.post('*/libraries/:libraryId/publish', async () => {
        await held;
      }),
    );
    const { user, publish } = await openPodcasts();
    await user.click(publish);
    act(() => screen.getByRole('button', { name: 'All libraries' }).focus());
    letGo();
    await waitFor(() => expect(screen.getAllByRole('grid').length).toBeGreaterThan(0), WAIT);
    expect(screen.getByRole('button', { name: 'All libraries' })).toHaveFocus();
  });

  // Verifies: FR-AUDIO-014, FR-AUDIO-012
  it('Add songs publishes it too, and then its song can be added', async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    renderInSession(<LibraryBrowserPane mode="append" onChoose={onChoose} onDone={() => undefined} />, 'libraries');
    await user.click(await screen.findByRole('button', { name: 'Podcasts Unpublished' }, WAIT));
    const add = screen.getByRole('button', { name: 'Add song' });
    expect(add).toBeDisabled();
    await user.click(await screen.findByRole('button', { name: 'Publish library' }));
    await user.click(await screen.findByText('Episode 01.mp3', undefined, WAIT));
    await user.click(add);
    expect(onChoose).toHaveBeenCalledWith(expect.objectContaining({ libraryId: LIBRARY_IDS.podcastsLibrary, name: 'Episode 01.mp3' }));
  });

  // Verifies: FR-AUDIO-013
  it('is not there for a reader', async () => {
    renderPane('libraries-user');
    const libraries = await screen.findByRole('group', { name: 'Libraries' }, WAIT);
    expect(within(libraries).queryByRole('button', { name: /Podcasts/ })).toBeNull();
  });
});

describe('LibraryBrowserPane failures', { timeout: 30_000 }, () => {

  // Verifies: NFR-APP-001, NFR-APP-002
  it.each([
    ['an unknown 409', 'speaker_busy' as const],
    ['invalid_request', 'invalid_request' as const],
  ])('%s offers Retry, which opens the folder', async (_name, code) => {
    const user = userEvent.setup();
    renderPane('libraries-user', {}, () => {
      controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
      server.use(http.get('*/libraries/*/items', () => createErrorResponse(code), { once: true }));
    });
    const alert = await screen.findByRole('alert', {}, WAIT);
    await user.click(within(alert).getByRole('button', { name: 'Retry' }));
    expect(await grid('Songs in Music')).toBeTruthy();
  });

  // Verifies: FR-AUDIO-013, FR-APP-003
  it('a library that disappears while open: entries removed at once, choice cleared, the other one a press away', async () => {
    const user = userEvent.setup();
    const onLibraryLost = vi.fn();
    renderPane('libraries-user', { onLibraryLost });
    await user.click(await screen.findByRole('button', { name: 'Music' }));
    await grid('Songs in Music');
    act(() => controls.deleteLibraryExternally(LIBRARY_IDS.musicLibrary));
    const alert = await screen.findByRole('alert', {}, WAIT);
    expect(alert.textContent).toContain('Music is no longer available.');
    expect(screen.queryByRole('grid')).toBeNull();
    expect(onLibraryLost).toHaveBeenCalledWith(LIBRARY_IDS.musicLibrary, 'Music');
    await user.click(screen.getByRole('button', { name: 'All libraries' }));
    await user.click(await screen.findByRole('button', { name: 'Family NAS' }));
    expect(await grid('Songs in Family NAS')).toBeTruthy();
  });

  // Verifies: FR-AUDIO-013
  it.each([
    ['unpublished', (): void => controls.setLibraryPublishedExternally(LIBRARY_IDS.musicLibrary, false)],
    ['disabled', (): void => controls.setLibraryEnabledExternally(LIBRARY_IDS.musicLibrary, false)],
  ])('a library %s while open reads as gone', async (_name, change) => {
    renderPane('libraries-user', {}, () =>
      controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary),
    );
    await grid('Songs in Music');
    act(change);
    const alert = await screen.findByRole('alert', {}, WAIT);
    expect(alert.textContent).toContain('Music is no longer available.');
    expect(screen.queryByRole('grid')).toBeNull();
  });

  // Verifies: FR-AUDIO-013
  it('a folder deleted while open goes up with a message', async () => {
    const user = userEvent.setup();
    renderPane('libraries-user', {}, () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary));
    await grid('Songs in Music');
    const jazzId = rowOf('Jazz').getAttribute('data-key')!;
    await user.click(await folder('Jazz'));
    await grid('Songs in Jazz');
    act(() => controls.removeLibraryEntry(LIBRARY_IDS.musicLibrary, jazzId));
    expect(await screen.findByText('That folder no longer exists.', {}, WAIT)).toBeTruthy();
    expect(await grid('Songs in Music')).toBeTruthy();
  });
});

describe('LibraryBrowserPane live changes', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-003
  it('re-reads on a library event, says the folder changed, and keeps the selection when the file is still there', async () => {
    const user = userEvent.setup();
    renderPane('libraries-user', {}, () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary));
    const root = await grid('Songs in Music');
    await user.click(within(root).getByText('Welcome.mp3'));
    expect(screen.getByText('chosen: Welcome.mp3')).toBeTruthy();
    act(() => {
      controls.addLibraryEntries(LIBRARY_IDS.musicLibrary, null, [{ type: 'file', name: 'Zed.mp3' }]);
    });
    expect(await screen.findByText('The folder changed.', {}, WAIT)).toBeTruthy();
    expect(within(root).getByText('Zed.mp3')).toBeTruthy();
    expect(screen.getByText('chosen: Welcome.mp3')).toBeTruthy();
  });

  // Verifies: FR-AUDIO-021, FR-APP-003
  it('keeps the newer listing when a cover read answers after an event read', async () => {
    const handlers = server.listHandlers() as RequestHandler[];
    let reads = 0;
    let release = () => {};
    const gate = new Promise<void>((resolve) => (release = resolve));
    let lateAnswered = false;
    server.use(
      http.get('*/libraries/:libraryId/items', async ({ request }) => {
        reads += 1;
        if (reads !== 2) return undefined;
        // The cover read: answered with the listing of now, delivered late.
        const early = await getResponse(handlers, request);
        await gate;
        lateAnswered = true;
        return early;
      }),
    );
    renderPane('libraries-user', {}, () => {
      controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
      store.libraries.cutFirstCovers(0);
    });
    const root = await grid('Songs in Music');
    await waitFor(() => expect(reads).toBe(2), WAIT);
    act(() => void controls.addLibraryEntries(LIBRARY_IDS.musicLibrary, null, [{ type: 'file', name: 'Zed.mp3' }]));
    expect(await within(root).findByText('Zed.mp3', {}, WAIT)).toBeTruthy();
    release();
    await waitFor(() => expect(lateAnswered).toBe(true), WAIT);
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    expect(within(root).getByText('Zed.mp3')).toBeTruthy();
  });

  // Verifies: FR-APP-003
  it('clears the selection when the selected file is gone', async () => {
    const user = userEvent.setup();
    renderPane('libraries-user', {}, () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary));
    const root = await grid('Songs in Music');
    const row = rowOf('Welcome.mp3');
    await user.click(within(root).getByText('Welcome.mp3'));
    act(() => controls.removeLibraryEntry(LIBRARY_IDS.musicLibrary, row.getAttribute('data-key')!));
    expect(await screen.findByText('The file you selected is no longer there.', {}, WAIT)).toBeTruthy();
    expect(screen.getByText('chosen: nothing')).toBeTruthy();
  });
});

describe('LibraryBrowserPane modes', { timeout: 30_000 }, () => {

  // Verifies: FR-AUDIO-011 (Extension is not evidence), FR-AUDIO-013
  it('a folder choice counts the unsupported files of the listing (BL-9 skipped line)', async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    renderPane('libraries-user', { onChoose }, () =>
      controls.deleteLibraryExternally(LIBRARY_IDS.musicLibrary),
    );
    await user.click(await folder('Birthday party'));
    await grid('Songs in Birthday party');
    expect(onChoose).toHaveBeenLastCalledWith(
      expect.objectContaining({ supportedFileCount: 1, unsupportedFileCount: 1 }),
    );
  });

  // Verifies: FR-AUDIO-013, FR-AUDIO-014
  it('append: the picked file or the open folder is added from the foot; nothing at a root, one at a time', async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    const onDone = vi.fn();
    const pane = (isChoosePending: boolean) => (
      <TestRouter>
        <SessionProvider readinessPollMs={30}>
          <Gate>
            <LibraryBrowserPane mode="append" onChoose={onChoose} onDone={onDone} isChoosePending={isChoosePending} folderOption={<p>Shuffle here</p>} />
          </Gate>
        </SessionProvider>
      </TestRouter>
    );
    store.reset('libraries-user');
    controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
    const { rerender } = render(pane(false));
    await grid('Songs in Music');
    const addFile = screen.getByRole('button', { name: 'Add song' });
    expect(addFile).toBeDisabled();
    expect(addFile).toHaveAccessibleDescription('Pick a song or open a folder.');
    expect(screen.queryByRole('button', { name: /^Add all/ })).toBeNull();
    expect(screen.queryByText('Shuffle here')).toBeNull();
    await user.click(await folder('Rock'));
    await grid('Songs in Rock');
    expect(onChoose).not.toHaveBeenCalled();
    expect(await screen.findByText('Shuffle here')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Add all songs in Rock' }));
    expect(onChoose).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'folder', name: 'Rock' }));
    await user.click(screen.getByText('Night Drive.ogg'));
    expect(screen.queryByText('Shuffle here')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Add song' }));
    expect(onChoose).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'file', name: 'Night Drive.ogg' }));
    rerender(pane(true));
    expect(screen.getByRole('button', { name: 'Add all songs in Rock' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(onDone).toHaveBeenCalled();
  });

  // Verifies: FR-AUDIO-014, FR-APP-017
  it.each(['start', 'append'] as const)('%s mode: a folder that only holds folders can be chosen whole', async (mode) => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    const without = () => controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
    if (mode === 'start') renderPane('libraries-user', { onChoose }, without);
    else renderInSession(<LibraryBrowserPane mode="append" onChoose={onChoose} onDone={() => undefined} />, 'libraries-user', without);
    await user.click(await folder('Jazz'));
    await grid('Folders in Jazz');
    if (mode === 'append') await user.click(await screen.findByRole('button', { name: 'Add all songs in Jazz' }, WAIT));
    await waitFor(() => expect(onChoose).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'folder', name: 'Jazz', hasFolders: true })), WAIT);
  });

  // Verifies: FR-AUDIO-013, NFR-APP-002
  it('append: a filter does not change what the whole folder is, and the button says so', async () => {
    vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(60);
    const user = userEvent.setup();
    renderInSession(<LibraryBrowserPane mode="append" onChoose={() => undefined} onDone={() => undefined} />, 'libraries-user', () =>
      controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary),
    );
    await user.click(await folder('All tracks (500 entries)'));
    await user.type(await screen.findByLabelText('Filter this folder', {}, WAIT), 'disc 1');
    expect(await screen.findByRole('button', { name: 'Add all songs in All tracks (500 entries), not only the 10 shown' })).toBeTruthy();
  });

  // Verifies: FR-APP-017, FR-AUDIO-021
  it('append: a search is there again on the way back up, and not in the folder it led to', async () => {
    vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(60);
    const user = userEvent.setup();
    const many = (word: string) => Array.from({ length: 31 }, (_, index) => ({ type: 'folder' as const, name: `${word} ${index + 1}`, children: [] }));
    renderInSession(<LibraryBrowserPane mode="append" onChoose={() => undefined} onDone={() => undefined} />, 'libraries-user', () => {
      controls.deleteLibraryExternally(LIBRARY_IDS.familyLibrary);
      controls.addLibraryEntries(LIBRARY_IDS.musicLibrary, null, [{ type: 'folder', name: 'Boxes', children: many('Box') }, ...many('Shelf')]);
    });
    const search = () => screen.findByLabelText('Filter this folder', {}, WAIT);
    await user.type(await search(), 'boxes');
    await user.click(await folder('Boxes'));
    await folder('Box 1');
    expect(await search()).toHaveValue('');
    await user.click(screen.getByRole('button', { name: /^Up to/ }));
    await folder('Boxes');
    expect(await search()).toHaveValue('boxes');
    expect(screen.queryByRole('button', { name: 'Open Shelf 1' })).toBeNull();
  });
});
