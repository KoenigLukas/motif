import { act, screen, waitFor, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { useEffect, useState } from 'react';
import { describe, expect, it } from 'vitest';
import type { Library, LibraryEntry } from '../../../api';
import { LIBRARY_IDS } from '../../../mock/libraryFixtures';
import { MOCK_IDS, type MockScenarioName } from '../../../mock/scenarios';
import { useSession } from '../../../session/SessionContext';
import { ELSEWHERE_TEST_ID, mockServerLifecycle, renderPage, setupUser, testRouter, WAIT } from '../../../test/mockApp';
import { readPlayMemory } from '../../playback/playMemory';
import { forgetLibraryPlace, PlaceChips, useLibraryPlay, usePlaces, type LibraryItem } from '.';
import { LIBRARY_PLACE_KEY } from './placeMemory';

/** The writes the page sent, in their order. */
const writes: string[] = [];
const { server, store, controls } = mockServerLifecycle('queue', {
  beforeAll: (harness) =>
    harness.server.events.on('request:start', ({ request }) => {
      if (request.method === 'POST' && request.url.includes('/playback/')) writes.push(new URL(request.url).pathname.replace('/api/v1', ''));
    }),
  afterEach: () => {
    writes.length = 0;
    forgetLibraryPlace();
    localStorage.clear();
  },
});

const STOP_PATIO = `/playback/sessions/${MOCK_IDS.patioFileSession}/stop`;
const APPEND_PATIO = `/playback/sessions/${MOCK_IDS.patioFileSession}/queue`;
const START = '/playback/sessions';

const refusal = (code: string, status: number, details?: object) =>
  HttpResponse.json({ error: { code, message: 'Refused.', ...(details ? { details } : {}) } }, { status });

function Page() {
  const { api, signOut } = useSession();
  const [library, setLibrary] = useState<Library | null>(null);
  const [entries, setEntries] = useState<readonly LibraryEntry[]>([]);
  const [outcome, setOutcome] = useState('');
  useEffect(() => {
    void (async () => {
      const list = await api!.client.GET('/libraries');
      // Refused once the user has signed out.
      if (!list.data) return;
      setLibrary(list.data.items.find(({ id }) => id === LIBRARY_IDS.musicLibrary)!);
      const root = await api!.client.GET('/libraries/{libraryId}/items', { params: { path: { libraryId: LIBRARY_IDS.musicLibrary } } });
      if (root.data) setEntries(root.data.entries);
    })();
  }, [api]);
  const places = usePlaces(null);
  const music = useLibraryPlay({ places, library, onStarted: (id) => setOutcome(`started ${id}`) });
  const itemOf = ({ itemId, name, type }: LibraryEntry): LibraryItem => ({
    kind: type,
    libraryId: LIBRARY_IDS.musicLibrary,
    itemId,
    name,
    path: [{ folderId: null, name: 'Music' }],
    sort: 'default',
  });
  const wanted = entries.filter(({ name }) => ['Rock', 'Jazz', 'Empty folder', 'Welcome.mp3'].includes(name));
  return (
    <>
      <h1>Library</h1>
      <PlaceChips places={places} reason={music.reason} reasonId={music.reasonId} />
      {[...wanted.map(itemOf), { ...itemOf({ itemId: '', name: 'Music', type: 'folder' }), kind: 'library' as const, itemId: undefined }].map((item) =>
        [music.playAction(item), music.appendAction(item)].map(
          (action) =>
            action && (
              <button key={action.label} type="button" aria-busy={action.isPending} aria-disabled={action.isDisabled} aria-describedby={action.describedBy} onClick={action.onPress}>
                {action.label}
              </button>
            ),
        ),
      )}
      <button type="button" onClick={() => void signOut()}>Sign out</button>
      <output>{outcome}</output>
      {music.dialog}
    </>
  );
}

async function open(place: string, scenario: MockScenarioName = 'queue', before?: () => void) {
  store.reset(scenario);
  before?.();
  renderPage('/library', { '/library': <Page /> });
  const user = setupUser();
  await user.click(await screen.findByRole('radio', { name: new RegExp(`^${place}(,|$)`) }, WAIT));
  await screen.findByRole('button', { name: `Play Rock in ${place}` }, WAIT);
  return user;
}

const press = (user: ReturnType<typeof setupUser>, name: string) => user.click(screen.getByRole('button', { name }));
const dialog = () => screen.findByRole('alertdialog', {}, WAIT);
/** The playbacks of the server now, by the place they were started on. */
const playing = () => [MOCK_IDS.kitchenRoom, MOCK_IDS.patioRoom]
  .map((id) => store.playback.sessionOfOrigin({ kind: 'room', id })?.originName)
  .filter(Boolean);

describe('useLibraryPlay', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-017, FR-PLAY-001, FR-PLAY-009
  it('starts at once in a quiet place, stays on the page and names song and place', async () => {
    const user = await open('Attic');
    await press(user, 'Play Rock in Attic');
    expect(await screen.findByText('Playing Rock in Attic.', {}, WAIT)).toBeInTheDocument();
    expect(screen.getByText(`started ${store.playback.sessionOfOrigin({ kind: 'room', id: MOCK_IDS.atticRoom })?.id}`)).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(writes).toEqual([START]);
    expect(readPlayMemory(MOCK_IDS.annaUser, { kind: 'room', id: MOCK_IDS.atticRoom })).toMatchObject({
      name: 'Rock',
      choice: { kind: 'folder', supportedFileCount: 3, trail: ['Music', 'Rock'] },
    });
  });

  // Verifies: FR-AUDIO-014 (a pressed song continues with its folder, D-264)
  it('sends continueFolder for a song, so the songs after it follow', async () => {
    const bodies: { source: object }[] = [];
    const user = await open('Attic', 'queue', () => {
      server.use(
        http.post('*/playback/sessions', async ({ request }) => {
          bodies.push((await request.clone().json()) as { source: object });
        }),
      );
    });
    await press(user, 'Play Welcome.mp3 in Attic');
    await waitFor(() => expect(bodies).toHaveLength(1), WAIT);
    expect(bodies[0]!.source).toEqual({ kind: 'file', libraryId: LIBRARY_IDS.musicLibrary, itemId: expect.any(String), continueFolder: true });
  });

  // Verifies: FR-APP-017, FR-PLAY-002
  it('asks in a place that plays; the music plays on until "Play now", which stops it first', async () => {
    const user = await open('Patio');
    await press(user, 'Play Rock in Patio');
    const question = await dialog();
    expect(within(question).getByText('"Play now" ends the music in Patio.')).toBeInTheDocument();
    expect(within(question).getByText('Stadium Lights.m4a')).toBeInTheDocument();
    expect(writes).toEqual([]);
    await user.click(within(question).getByRole('button', { name: 'Cancel' }));
    expect(writes).toEqual([]);
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByText('Playing Rock in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO, START]);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
  });

  // Verifies: FR-AUDIO-014, FR-APP-017
  it('adds to the queue from the question and sends a stale append once more', async () => {
    const user = await open('Patio');
    let first = true;
    server.use(
      http.post(`*${APPEND_PATIO}`, () => {
        // Another user edits the queue between the read and the append.
        if (first) controls.editQueueElsewhere(MOCK_IDS.patioFileSession, { op: 'remove', position: 4 });
        first = false;
        return undefined;
      }),
    );
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Add to queue' }));
    expect(await screen.findByText('Rock is in the queue in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([APPEND_PATIO, APPEND_PATIO]);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  // Verifies: FR-AUDIO-014, FR-APP-006
  it('gives up an append after the second conflict and says that nothing was added', async () => {
    const user = await open('Patio');
    let position = 5;
    server.use(
      http.post(`*${APPEND_PATIO}`, () => {
        controls.editQueueElsewhere(MOCK_IDS.patioFileSession, { op: 'remove', position: (position -= 1) });
        return undefined;
      }),
    );
    await press(user, 'Add Rock to the queue in Patio');
    const message = await screen.findByRole('alertdialog', { name: 'Rock was not added.' }, WAIT);
    expect(within(message).getByRole('button', { name: 'Try again' })).toBeInTheDocument();
    expect(writes).toEqual([APPEND_PATIO, APPEND_PATIO]);
  });

  // Verifies: FR-APP-017, FR-PLAY-005
  it('asks again when another playback has taken the place since the question', async () => {
    const user = await open('Patio');
    await press(user, 'Play Rock in Patio');
    const question = await dialog();
    controls.endPlaybackSession(MOCK_IDS.patioFileSession);
    controls.startSpeakerGroupPlayback(MOCK_IDS.partySpeakerGroup);
    await user.click(within(question).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByText(/ends the music in .*Attic/, {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([]);
  });

  // Verifies: FR-APP-017, FR-APP-003
  it('offers no queue for Bluetooth or for a whole library', async () => {
    const user = await open('Kitchen');
    expect(screen.queryByRole('button', { name: /to the queue in/ })).toBeNull();
    await press(user, 'Play Rock in Kitchen');
    expect(within(await dialog()).queryByRole('button', { name: 'Add to queue' })).toBeNull();
    await user.click(within(await dialog()).getByRole('button', { name: 'Cancel' }));
    await user.click(screen.getByRole('radio', { name: /^Patio/ }));
    expect(await screen.findByRole('button', { name: 'Add Rock to the queue in Patio' })).toBeInTheDocument();
    await press(user, 'Play Music in Patio');
    const question = await dialog();
    expect(within(question).getByRole('button', { name: 'Play now' })).toBeInTheDocument();
    expect(within(question).queryByRole('button', { name: 'Add to queue' })).toBeNull();
  });

  // Verifies: FR-APP-017, FR-PLAY-005
  it('names the larger playback and every place it ends in', async () => {
    const user = await open('Patio', 'libraries-user', () => controls.startSpeakerGroupPlayback(MOCK_IDS.partySpeakerGroup));
    await press(user, 'Play Rock in Patio');
    const question = await dialog();
    expect(within(question).getByText('Party')).toBeInTheDocument();
    expect(within(question).getByText(/^"Play now" ends the music in (Attic and Patio|Patio and Attic)\.$/)).toBeInTheDocument();
    await user.click(within(question).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByText('Playing Rock in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(playing()).toEqual(['Patio']);
  });

  // Verifies: FR-APP-006, FR-PLAY-002
  it('starts nothing after a refused stop, and tries the stop again', async () => {
    const user = await open('Patio');
    controls.setStopFailure(MOCK_IDS.deckSpeaker, 'refused');
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByRole('alertdialog', { name: 'Deck did not stop, so Rock did not start.' }, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO]);
    controls.setStopFailure(MOCK_IDS.deckSpeaker, null);
    await press(user, 'Try again');
    expect(await screen.findByText('Playing Rock in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO, STOP_PATIO, START]);
  });

  // Verifies: FR-APP-006, FR-PLAY-001
  it('says that the music has ended when the start fails, and tries only the start again', async () => {
    const user = await open('Patio');
    controls.setStartFault('node_refused', { once: true });
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    const message = await screen.findByRole('alertdialog', { name: 'The music in Patio has ended, but Rock did not start.' }, WAIT);
    expect(message).toHaveTextContent("Deck couldn't get ready");
    expect(writes).toEqual([STOP_PATIO, START]);
    await press(user, 'Try again');
    expect(await screen.findByText('Playing Rock in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO, START, START]);
  });

  // Verifies: FR-APP-006
  it.each([
    ['went through', true],
    ['did not', false],
  ])('looks at the playbacks before a second start when the unanswered one %s', async (_name, wentThrough) => {
    const user = await open('Attic');
    let release: () => void = () => undefined;
    const answer = new Promise<void>((resolve) => (release = resolve));
    let isLooking = false;
    server.use(
      http.post('*/playback/sessions', () => {
        if (wentThrough) controls.startRoomPlayback(MOCK_IDS.atticRoom, 'file');
        isLooking = true;
        return HttpResponse.error();
      }),
      http.get('*/playback/sessions', async () => {
        if (isLooking) await answer;
        return undefined;
      }),
    );
    await press(user, 'Play Rock in Attic');
    const waiting = await screen.findByRole('alertdialog', { name: 'No answer. It is not clear whether Rock plays in Attic.' }, WAIT);
    expect(within(waiting).queryByRole('button', { name: 'Try again' })).toBeNull();
    release();
    if (wentThrough) {
      expect(await screen.findByText('Playing Rock in Attic.', {}, WAIT)).toBeInTheDocument();
      expect(screen.queryByRole('alertdialog')).toBeNull();
    } else {
      const message = await screen.findByRole('alertdialog', { name: 'Rock did not start.' }, WAIT);
      expect(within(message).getByRole('button', { name: 'Try again' })).toBeInTheDocument();
    }
    expect(writes).toEqual([START]);
  });

  // Verifies: FR-APP-006, FR-PLAY-002
  it('starts nothing while it is not known whether the stop went through', async () => {
    const user = await open('Patio');
    server.use(http.post(`*${STOP_PATIO}`, () => HttpResponse.error()));
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByRole('alertdialog', { name: 'The music in Patio did not stop, so Rock did not start.' }, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO]);
    expect(playing()).toContain('Patio');
  });

  // Verifies: FR-APP-017, FR-AUDIO-014
  it('stops nothing for a folder without songs, and starts one that only has folders', async () => {
    const user = await open('Patio');
    await press(user, 'Play Empty folder in Patio');
    expect(await screen.findByRole('alertdialog', { name: 'No songs in Empty folder.' }, WAIT)).toBeInTheDocument();
    await press(user, 'Close');
    expect(writes).toEqual([]);
    await press(user, 'Play Jazz in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByText('Playing Jazz in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO, START]);
  });

  // Verifies: FR-AUDIO-014, FR-APP-017
  it('words the refusal of a folder with no song anywhere below it as no songs', async () => {
    const user = await open('Attic');
    server.use(http.post(`*${START}`, () => refusal('item_unsupported', 400)));
    await press(user, 'Play Jazz in Attic');
    const message = await screen.findByRole('alertdialog', { name: 'No songs in Jazz.' }, WAIT);
    expect(within(message).queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  // Verifies: FR-AUDIO-020, FR-APP-017
  it.each([
    ['Attic', 'Play Rock in Attic', 'Playing Rock in Attic.'],
    ['Patio', 'Add Rock to the queue in Patio', 'Rock is in the queue in Patio.'],
  ])('says in %s that only the first 5,000 files were taken', async (place, button, message) => {
    const user = await open(place);
    store.libraries.queueLimit = 2;
    await press(user, button);
    expect(await screen.findByText(message, {}, WAIT)).toBeInTheDocument();
    expect(screen.getByText('Only the first 5,000 songs are in the queue.')).toBeInTheDocument();
  });

  // Verifies: FR-APP-003, FR-APP-017
  it('offers only places with Use, and says why an offline one cannot play', async () => {
    const user = await open('Attic', 'queue', () => controls.setSpeakerOnline(MOCK_IDS.atticLampSpeaker, false));
    // Anna has no Use on the living room, so its speakers stand alone; those of her rooms do not.
    expect(screen.queryByRole('radio', { name: /^(Living room$|Living room,|Deck)/ })).toBeNull();
    const play = screen.getByRole('button', { name: 'Play Rock in Attic' });
    expect(play).toHaveAttribute('aria-disabled', 'true');
    expect(play).toHaveAccessibleDescription('None of the speakers in Attic is online.');
    await user.click(screen.getByRole('radio', { name: /^Patio/ }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Play Rock in Patio' })).not.toHaveAttribute('aria-disabled', 'true'));
    expect(JSON.parse(sessionStorage.getItem(LIBRARY_PLACE_KEY)!)).toEqual({ user: MOCK_IDS.annaUser, kind: 'room', id: MOCK_IDS.patioRoom });
  });

  // Verifies: FR-AUDIO-015, FR-APP-003
  it('offers no Play from a library that is not available', async () => {
    server.use(
      http.get('*/libraries', async () => {
        const { items } = { items: [{ id: LIBRARY_IDS.musicLibrary, name: 'Music', published: true, availability: 'unavailable', canUpload: false, rights: { use: true, manage: false } }] };
        return HttpResponse.json({ items });
      }),
    );
    renderPage('/library', { '/library': <Page /> });
    expect(await screen.findByRole('radio', { name: /^Patio/ }, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(store.getState().ready).toBe(true));
    expect(screen.queryByRole('button', { name: /^Play / })).toBeNull();
  });

  // Verifies: FR-APP-003, FR-APP-006
  it('says so when the right to stop was taken away, reads the rights again and offers no other try', async () => {
    const user = await open('Patio');
    let rightsReads = 0;
    server.use(
      http.post(`*${STOP_PATIO}`, () => refusal('forbidden', 403)),
      http.get('*/me', () => void (rightsReads += 1)),
    );
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    const message = await screen.findByRole('alertdialog', { name: 'Rock did not start.' }, WAIT);
    expect(within(message).queryByRole('button', { name: 'Try again' })).toBeNull();
    await waitFor(() => expect(rightsReads).toBeGreaterThan(0), WAIT);
    expect(writes).toEqual([STOP_PATIO]);
  });

  // Verifies: FR-PLAY-002, FR-APP-006
  it.each([
    [404, 'not_found'],
    [409, 'session_not_active'],
  ])('goes on after a stop answered with %i when the music has ended, and asks for another try when it has not', async (status, code) => {
    const user = await open('Patio');
    let hasEnded = false;
    server.use(
      http.post(`*${STOP_PATIO}`, () => {
        if (hasEnded) controls.endPlaybackSession(MOCK_IDS.patioFileSession);
        return refusal(code, status);
      }),
    );
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByRole('alertdialog', { name: 'The music in Patio did not stop, so Rock did not start.' }, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO]);
    hasEnded = true;
    await press(user, 'Try again');
    expect(await screen.findByText('Playing Rock in Patio.', {}, WAIT)).toBeInTheDocument();
    expect(writes).toEqual([STOP_PATIO, STOP_PATIO, START]);
  });

  // Verifies: FR-PLAY-002, FR-APP-006
  it('starts after a stop that a speaker did not confirm, and names that speaker', async () => {
    const user = await open('Patio');
    controls.setStopFailure(MOCK_IDS.deckSpeaker, 'unconfirmed');
    await press(user, 'Play Rock in Patio');
    await user.click(within(await dialog()).getByRole('button', { name: 'Play now' }));
    expect(await screen.findByText(/^Deck didn't confirm that it stopped\./, {}, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(writes).toEqual([STOP_PATIO, START]), WAIT);
  });

  // Verifies: FR-APP-006, FR-PLAY-001
  it('holds back another try for as long as the server asked to wait', async () => {
    const user = await open('Attic');
    server.use(http.post('*/playback/sessions', () => refusal('audio_engine_unavailable', 503, { retryAfterSeconds: 2 }), { once: true }));
    await press(user, 'Play Rock in Attic');
    const message = await screen.findByRole('alertdialog', { name: 'Rock did not start.' }, WAIT);
    const again = within(message).getByRole('button', { name: 'Try again' });
    expect(again).toBeDisabled();
    await waitFor(() => expect(again).toBeEnabled(), WAIT);
    expect(writes).toEqual([START]);
    await user.click(again);
    expect(await screen.findByText('Playing Rock in Attic.', {}, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-APP-006
  it('goes on looking for an unanswered start after its message was closed, and tells the end of it', async () => {
    const user = await open('Attic');
    let isSilent = false;
    server.use(
      http.post('*/playback/sessions', () => {
        controls.startRoomPlayback(MOCK_IDS.atticRoom, 'file');
        isSilent = true;
        return HttpResponse.error();
      }),
      http.get('*/playback/sessions', () => (isSilent ? HttpResponse.error() : undefined)),
    );
    const unclear = { name: 'No answer. It is not clear whether Rock plays in Attic.' };
    await press(user, 'Play Rock in Attic');
    await user.click(within(await screen.findByRole('alertdialog', unclear, WAIT)).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    // Another press sends no second start: it brings the message back.
    await press(user, 'Play Rock in Attic');
    await user.click(within(await screen.findByRole('alertdialog', unclear, WAIT)).getByRole('button', { name: 'Close' }));
    isSilent = false;
    expect(await screen.findByText('Playing Rock in Attic.', {}, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(writes).toEqual([START]);
  });

  /** A start in the Attic whose answer waits for `letGo`. */
  async function startHeld() {
    const user = await open('Attic');
    let letGo: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      letGo = resolve;
    });
    let answer: () => Response | undefined = () => undefined;
    server.use(
      http.post('*/playback/sessions', async () => {
        await held;
        return answer();
      }),
    );
    await press(user, 'Play Rock in Attic');
    await waitFor(() => expect(writes).toEqual([START]), WAIT);
    return {
      user,
      letGo: (next: () => Response | undefined) =>
        act(async () => {
          answer = next;
          letGo();
        }),
    };
  }

  // Verifies: FR-PLAY-007
  it('does not take a Spotify session, which nobody started, for the unanswered start', async () => {
    const user = await open('Attic');
    server.use(
      http.post('*/playback/sessions', () => {
        const id = controls.startRoomPlayback(MOCK_IDS.atticRoom, 'file');
        store.playback.find(id)!.source = { kind: 'spotify', displayName: 'Attic' };
        return HttpResponse.error();
      }),
    );
    await press(user, 'Play Rock in Attic');
    expect(await screen.findByRole('alertdialog', { name: 'Rock did not start.' }, WAIT)).toBeInTheDocument();
    expect(screen.queryByText('Playing Rock in Attic.')).toBeNull();
  });

  // Verifies: FR-APP-006, FR-APP-017
  it('looks for an unanswered start also after the user has left the page, and tells only its end', async () => {
    const { letGo } = await startHeld();
    await act(() => testRouter().navigate('/elsewhere'));
    await screen.findByTestId(ELSEWHERE_TEST_ID);
    await letGo(() => {
      controls.startRoomPlayback(MOCK_IDS.atticRoom, 'file');
      return HttpResponse.error();
    });
    expect(await screen.findByText('Playing Rock in Attic.', {}, WAIT)).toBeInTheDocument();
    expect(screen.queryByText(/It is not clear/)).toBeNull();
    expect(writes).toEqual([START]);
  });

  // Verifies: FR-APP-006
  it('tells nobody how a start went once its user has signed out', async () => {
    const { user, letGo } = await startHeld();
    await press(user, 'Sign out');
    await screen.findByTestId(ELSEWHERE_TEST_ID);
    await letGo(() => refusal('internal_error', 500));
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)));
    expect(screen.queryByText(/Rock/)).toBeNull();
  });

  // Verifies: FR-APP-017, FR-APP-006
  it('marks the running start and lets no other one be pressed meanwhile', async () => {
    const { user, letGo } = await startHeld();
    const rock = screen.getByRole('button', { name: 'Play Rock in Attic' });
    expect(rock).toHaveAttribute('aria-busy', 'true');
    expect(rock).not.toHaveAttribute('aria-disabled', 'true');
    for (const name of ['Play Jazz in Attic', 'Play Music in Attic', 'Play Welcome.mp3 in Attic']) {
      const other = screen.getByRole('button', { name });
      expect(other).toHaveAttribute('aria-disabled', 'true');
      expect(other).not.toHaveAttribute('aria-busy', 'true');
      expect(other).not.toHaveAttribute('aria-describedby');
    }
    await letGo(() => undefined);
    await screen.findByText('Playing Rock in Attic.', {}, WAIT);
    // The Attic has a queue now.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Play Jazz in Attic' })).not.toHaveAttribute('aria-disabled', 'true'), WAIT);
    expect(await screen.findByRole('button', { name: 'Add Jazz to the queue in Attic' }, WAIT)).not.toHaveAttribute('aria-disabled', 'true');
    await user.click(screen.getByRole('button', { name: 'Play Jazz in Attic' }));
    await dialog();
  });

  // Verifies: FR-APP-017, FR-PLAY-005
  it('marks a place as playing only when its music is there, not when one of its speakers plays elsewhere', async () => {
    await open('Patio', 'libraries-user', () => controls.startRoomPlayback(MOCK_IDS.patioRoom));
    // The Patio has a speaker in the group Party, whose others are quiet.
    expect(screen.getByRole('radio', { name: 'Patio, playing' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Party' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Attic' })).toBeInTheDocument();
  });
});
