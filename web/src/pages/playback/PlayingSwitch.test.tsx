import { act, screen, waitFor, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { MOCK_IDS } from '../../mock/scenarios';
import { failures, findFailure, mockServerLifecycle, renderMotifApp, setupUser, WAIT } from '../../test/mockApp';

const { server, store, controls } = mockServerLifecycle('queue', { afterEach: () => vi.unstubAllGlobals() });

type User = ReturnType<typeof setupUser>;
const main = () => screen.getByRole('main');
const heading = (name: string) => screen.findByRole('heading', { level: 1, name: `Playback on ${name}` }, WAIT);

async function turnTo(user: User, name: string) {
  const places = await screen.findByRole('group', { name: 'Everything that plays' }, WAIT);
  await user.click(within(places).getByRole('button', { name: new RegExp(`^${name}: `) }));
  await heading(name);
}

/** What the toasts say about a place. */
const toastsOf = (place: string) =>
  [...document.querySelectorAll('[data-empty], [aria-live]')]
    .flatMap((region) => [...region.querySelectorAll('p')])
    .map((line) => line.textContent ?? '')
    .filter((text) => text.startsWith(`${place}: `));

type Refusal = [code?: string, status?: number, details?: object];

/** Holds every request to `path` and answers it with the code once let go. */
function hold(path: string, ...[code = 'internal_error', status = 500, details = {}]: Refusal) {
  let letGo: () => void = () => undefined;
  const held = new Promise<void>((resolve) => {
    letGo = resolve;
  });
  let sent = 0;
  server.use(
    http.all(`*${path}`, async ({ request }) => {
      if (request.method === 'GET') return undefined;
      sent += 1;
      await held;
      return HttpResponse.json({ error: { code, message: 'x', details } }, { status });
    }),
  );
  return { letGo: () => act(async () => letGo()), whenSent: () => waitFor(() => expect(sent).toBe(1), WAIT) };
}

const step = async (user: User, name: RegExp) => {
  const slider = await within(main()).findByRole('slider', { name }, WAIT);
  act(() => slider.focus());
  await user.keyboard('{ArrowRight}');
};
const pressKey = async (user: User, name: string | RegExp) => user.click(await within(main()).findByRole('button', { name }, WAIT));

const KITCHEN = MOCK_IDS.kitchenSession;
const PATIO = MOCK_IDS.patioFileSession;

interface Case {
  readonly what: string;
  readonly place: 'Kitchen' | 'Patio';
  readonly path: string;
  readonly act: (user: User) => Promise<void>;
}
const CASES: readonly Case[] = [
  { what: 'Stop', place: 'Kitchen', path: `/playback/sessions/${KITCHEN}/stop`, act: (user) => pressKey(user, 'Stop playback on Kitchen') },
  { what: 'the Master', place: 'Kitchen', path: `/playback/sessions/${KITCHEN}/master-volume`, act: (user) => step(user, /^All speakers/) },
  { what: 'the level of a speaker', place: 'Kitchen', path: '/session-volume', act: (user) => step(user, /Kitchen/) },
  { what: 'Pause of a phone', place: 'Kitchen', path: `/playback/sessions/${KITCHEN}/pause`, act: (user) => pressKey(user, 'Pause playback on Kitchen') },
  { what: 'Pause of a file', place: 'Patio', path: `/playback/sessions/${PATIO}/pause`, act: (user) => pressKey(user, /^Pause/) },
  { what: 'an edit of the queue', place: 'Patio', path: `/playback/sessions/${PATIO}/queue`, act: (user) => pressKey(user, /^Shuffle is o/) },
];

describe('A request on Playing that fails', { timeout: 30_000 }, () => {
  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
  });

  async function start({ place, path, act: press }: Case, ...refusal: Refusal) {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    controls.setBluetoothPhone(KITCHEN, { controls: ['pause', 'resume'] });
    await turnTo(user, place);
    const request = hold(path, ...refusal);
    await press(user);
    await request.whenSent();
    return { user, request };
  }

  // Verifies: FR-APP-006, FR-PLAY-010, FR-PLAY-007
  it.each(CASES)('tells it once, with the place, after a switch: $what', async (each) => {
    const { user, request } = await start(each);
    await turnTo(user, each.place === 'Kitchen' ? 'Patio' : 'Kitchen');
    await request.letGo();
    await waitFor(() => expect(toastsOf(each.place)).toHaveLength(1), WAIT);
  });

  // Verifies: FR-APP-006
  it.each(CASES)('tells it once, without the place, when the user stays: $what', async (each) => {
    const { request } = await start(each);
    await request.letGo();
    // A stop that a speaker refuses lists the speakers on the page.
    await waitFor(() => expect(failures().length + main().querySelectorAll('[data-stop-notice]:not(:empty)').length).toBe(1), WAIT);
    await act(() => new Promise((resolve) => setTimeout(resolve, 200)));
    expect(failures().length).toBeLessThan(2);
    expect(toastsOf(each.place)).toEqual([]);
  });

  // Verifies: FR-APP-006, FR-AUDIO-014
  it.each([CASES[4]!, CASES[5]!])('tells a refusal that asks to wait after a switch: $what', async (each) => {
    const { user, request } = await start(each, 'rate_limited', 429, { retryAfterSeconds: 7 });
    await turnTo(user, 'Kitchen');
    await request.letGo();
    await waitFor(() => expect(toastsOf('Patio')).toEqual([expect.stringMatching(/7/)]), WAIT);
  });

  // Verifies: FR-APP-006, FR-APP-016
  it('shows no kept queue of the playback one comes back to once the server refuses to give it', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Patio');
    await within(main()).findAllByRole('row', undefined, WAIT);
    await turnTo(user, 'Kitchen');
    server.use(
      http.get(`*/playback/sessions/${PATIO}/queue`, () =>
        HttpResponse.json({ error: { code: 'internal_error', message: 'x' } }, { status: 500 }),
      ),
    );
    await turnTo(user, 'Patio');
    expect(await within(main()).findByRole('button', { name: 'Retry' }, WAIT)).toBeInTheDocument();
    expect(within(main()).queryByRole('row')).toBeNull();
  });

  // Verifies: FR-PLAY-010, FR-APP-006
  it('names a speaker that did not confirm a stop after the user has turned to another playback', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Kitchen');
    controls.setStopFailure('*', 'unconfirmed');
    let letGo: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      letGo = resolve;
    });
    server.use(
      http.post(`*/playback/sessions/${KITCHEN}/stop`, async () => {
        await held;
        return undefined;
      }),
    );
    await pressKey(user, 'Stop playback on Kitchen');
    await turnTo(user, 'Patio');
    await act(async () => letGo());
    await waitFor(() => expect(toastsOf('Kitchen')).toHaveLength(1), WAIT);
  });

  // Verifies: FR-AUDIO-020, FR-APP-017
  it('says in Add songs that only the first 5,000 files were taken', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Patio');
    store.libraries.queueLimit = 2;
    await user.click(await within(main()).findByRole('button', { name: 'Add songs to the queue' }, WAIT));
    const dialog = await screen.findByRole('dialog', { name: 'Add songs to the queue in Patio' }, WAIT);
    await user.click(await within(dialog).findByRole('button', { name: 'Music' }, WAIT));
    await user.click(await within(dialog).findByRole('button', { name: 'Open Rock' }, WAIT));
    await user.click(await within(dialog).findByRole('button', { name: 'Add all songs in Rock' }, WAIT));
    expect(await within(dialog).findByText('Added 2 songs to the end of the queue. Only the first 5,000 songs are in the queue.', {}, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-013, FR-AUDIO-014
  it('shows the playlists before the folders in Add songs, and adds a song of one or all of it', async () => {
    const user = setupUser();
    const made = (name: string, songs: number) => ({ id: name, name, own: true, shared: false, songs, durationMs: 0, covers: [] });
    const [first, second] = ['Highway Song', 'Stadium Lights'].map((title, index) => ({
      libraryId: MOCK_IDS.kitchenSession, itemId: `song-${index}`, title, artist: 'Band', artistId: 'band', album: 'Rock', albumId: 'rock', addedAt: '2026-01-01T00:00:00Z', favourite: false,
    }));
    const edits: unknown[] = [];
    server.use(
      http.get('*/music/playlists', () => HttpResponse.json({ items: [made('Evening', 2), made('Empty', 0)] })),
      http.get('*/music/songs', () => HttpResponse.json({ items: [first, second], total: 2, durationMs: 0 })),
      http.post(`*/playback/sessions/${PATIO}/queue`, async ({ request }) => {
        edits.push(((await request.json()) as { edit: unknown }).edit);
        return HttpResponse.json({ error: { code: 'library_unavailable', message: 'x', details: {} } }, { status: 409 });
      }),
    );
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Patio');
    await user.click(await within(main()).findByRole('button', { name: 'Add songs to the queue' }, WAIT));
    const dialog = await screen.findByRole('dialog', { name: 'Add songs to the queue in Patio' }, WAIT);
    const playlists = await within(dialog).findByRole('group', { name: 'Playlists' }, WAIT);
    expect(within(playlists).getAllByRole('button')).toHaveLength(1);
    expect(playlists.compareDocumentPosition(within(dialog).getByRole('button', { name: 'Music' }))).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    await user.click(within(playlists).getByRole('button', { name: /Evening/ }));
    await user.click(await within(dialog).findByText('Stadium Lights', undefined, WAIT));
    await user.click(within(dialog).getByRole('button', { name: 'Add song' }));
    await waitFor(() => expect(edits).toEqual([expect.objectContaining({ op: 'add', selection: { view: 'songs', songs: [{ libraryId: MOCK_IDS.kitchenSession, itemId: 'song-1' }] } })]), WAIT);
    await user.click(await within(dialog).findByRole('button', { name: 'Add all songs in Evening' }, WAIT));
    await waitFor(() => expect(edits[1]).toMatchObject({ op: 'add', selection: { view: 'playlist', key: 'Evening' } }), WAIT);
    await user.click(within(dialog).getByRole('button', { name: /Playlists and folders/ }));
    expect(await within(dialog).findByRole('button', { name: 'Music' }, WAIT)).toBeInTheDocument();
  });

  /** Opens Add songs of Patio at the folder Rock of Music. */
  async function openAddFilesAtRock(user: User) {
    await user.click(await within(main()).findByRole('button', { name: 'Add songs to the queue' }, WAIT));
    const dialog = await screen.findByRole('dialog', { name: 'Add songs to the queue in Patio' }, WAIT);
    await user.click(await within(dialog).findByRole('button', { name: 'Music' }, WAIT));
    await user.click(await within(dialog).findByRole('button', { name: 'Open Rock' }, WAIT));
    return dialog;
  }

  // Verifies: FR-AUDIO-014, FR-APP-017
  it('says in Add songs that a folder without any song has none', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Patio');
    server.use(
      http.post(`*/playback/sessions/${PATIO}/queue`, () =>
        HttpResponse.json({ error: { code: 'item_unsupported', message: 'x', details: {} } }, { status: 400 }),
      ),
    );
    const dialog = await openAddFilesAtRock(user);
    await user.click(await within(dialog).findByRole('button', { name: 'Add all songs in Rock' }, WAIT));
    expect(await within(dialog).findByText('No songs in Rock.', {}, WAIT)).toBeInTheDocument();
    expect(within(dialog).queryByText(/not a supported audio file/)).toBeNull();
  });

  // Verifies: FR-AUDIO-020, FR-APP-006
  it.each([
    ['the dialog of the addition was closed', false],
    ['the user moved to another room', true],
  ] as const)('still tells the 5,000 file limit when %s before the answer', async (_when, turnsAway) => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Patio');
    store.libraries.queueLimit = 2;
    let letGo: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      letGo = resolve;
    });
    let sent = 0;
    server.use(
      http.post(`*/playback/sessions/${PATIO}/queue`, async () => {
        sent += 1;
        await held;
        return undefined;
      }),
    );
    const dialog = await openAddFilesAtRock(user);
    await user.click(await within(dialog).findByRole('button', { name: 'Add all songs in Rock' }, WAIT));
    await waitFor(() => expect(sent).toBe(1), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    if (turnsAway) await turnTo(user, 'Kitchen');
    await act(async () => letGo());
    await waitFor(() => expect(toastsOf('Patio')).toEqual(['Patio: Only the first 5,000 songs are in the queue.']), WAIT);
  });

  // Verifies: FR-APP-006, FR-AUDIO-014
  it.each([
    ['its dialog was closed', false],
    ['a switch', true],
  ] as const)('tells once what was not added to the queue after %s', async (_when, turnsAway) => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'queue' });
    await turnTo(user, 'Patio');
    await user.click(await within(main()).findByRole('button', { name: 'Add songs to the queue' }, WAIT));
    const dialog = await screen.findByRole('dialog', { name: 'Add songs to the queue in Patio' }, WAIT);
    await user.click(await within(dialog).findByRole('button', { name: 'Music' }, WAIT));
    await user.click(await within(dialog).findByRole('button', { name: 'Open Rock' }, WAIT));
    await user.click(await within(await within(dialog).findByRole('grid', { name: 'Songs in Rock' }, WAIT)).findByText('Night Drive.ogg', undefined, WAIT));
    const request = hold(`/playback/sessions/${PATIO}/queue`, 'library_unavailable', 409);
    await user.click(within(dialog).getByRole('button', { name: 'Add song' }));
    await request.whenSent();
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    if (turnsAway) await turnTo(user, 'Kitchen');
    await request.letGo();
    await waitFor(() => expect(toastsOf('Patio')).toEqual(['Patio: Night Drive.ogg was not added.']), WAIT);
    expect(screen.getByText('The library is not available right now.')).toBeInTheDocument();
  });

  // Verifies: FR-APP-006, FR-AUDIO-002
  it('tells a pairing answer that did not count after the user has turned to another playback', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'playback-several' });
    await turnTo(user, 'Deck');
    const attempt = controls.requestBluetoothPairing(MOCK_IDS.deckSession, '482913');
    const request = hold(`/playback/sessions/${MOCK_IDS.deckSession}/bluetooth-pairing/${attempt}`, 'pairing_attempt_expired', 409);
    await pressKey(user, 'Yes, it matches');
    await request.whenSent();
    await turnTo(user, 'Kitchen');
    await request.letGo();
    await waitFor(() => expect(toastsOf('Deck')).toEqual(['Deck: That pairing request has ended.']), WAIT);
  });

  /** The phone player; `leave` makes the window wide. */
  function onPhone() {
    let isPhone = true;
    const listeners = new Set<() => void>();
    vi.stubGlobal('matchMedia', (query: string) => ({
      get matches() {
        return isPhone && query === '(max-width: 767.98px)';
      },
      media: query,
      addEventListener: (_type: string, listener: () => void) => listeners.add(listener),
      removeEventListener: (_type: string, listener: () => void) => listeners.delete(listener),
    }));
    return (next: boolean) =>
      act(() => {
        isPhone = next;
        listeners.forEach((listener) => listener());
      });
  }
  const openQueue = async (user: User) => {
    await user.click(await within(main()).findByRole('button', { name: /^Queue/ }, WAIT));
    return screen.findByRole('dialog', { name: 'Queue' }, WAIT);
  };

  // Verifies: FR-APP-006, NFR-APP-002
  it('shows a queue edit that fails after its sheet was closed on the page', async () => {
    onPhone();
    const user = setupUser();
    renderMotifApp(`/playback/${PATIO}`, { scenario: 'queue' });
    await heading('Patio');
    const sheet = await openQueue(user);
    const request = hold(`/playback/sessions/${PATIO}/queue`);
    await user.click(await within(sheet).findByRole('button', { name: /^Shuffle is o/ }, WAIT));
    await request.whenSent();
    await user.click(within(sheet).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    await request.letGo();
    await findFailure();
    expect(failures()).toHaveLength(1);
    expect(toastsOf('Patio')).toEqual([]);
  });

  // Verifies: FR-APP-006, FR-AUDIO-009
  it('shows on the page a level of a speaker that fails after its sheet was closed', async () => {
    onPhone();
    const user = setupUser();
    renderMotifApp(`/playback/${KITCHEN}`, { scenario: 'queue' });
    await heading('Kitchen');
    await user.click(await within(main()).findByRole('button', { name: 'Speakers' }, WAIT));
    const sheet = await screen.findByRole('dialog', { name: 'Speakers' }, WAIT);
    const request = hold('/session-volume');
    const slider = await within(sheet).findByRole('slider', undefined, WAIT);
    act(() => slider.focus());
    await user.keyboard('{ArrowRight}');
    await request.whenSent();
    await user.click(within(sheet).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    await request.letGo();
    await findFailure();
    expect(failures()).toHaveLength(1);
    expect(toastsOf('Kitchen')).toEqual([]);
  });

  // Verifies: NFR-APP-002
  it('keeps no sheet for later when the queue goes or the window becomes wide', async () => {
    const setPhone = onPhone();
    const user = setupUser();
    renderMotifApp(`/playback/${PATIO}`, { scenario: 'queue' });
    await heading('Patio');
    await openQueue(user);
    setPhone(false);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    setPhone(true);
    await within(main()).findByRole('button', { name: /^Queue/ }, WAIT);
    expect(screen.queryByRole('dialog')).toBeNull();

    await openQueue(user);
    act(() => controls.setSessionState(PATIO, { lifecycle: 'stopping' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    act(() => controls.setSessionState(PATIO, { lifecycle: 'active' }));
    await within(main()).findByRole('button', { name: /^Queue/ }, WAIT);
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
