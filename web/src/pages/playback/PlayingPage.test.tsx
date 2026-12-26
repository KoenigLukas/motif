import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../../api';
import { LENA_ADMIN, MOCK_IDS } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderMotifApp, renderPage, setupUser, WAIT } from '../../test/mockApp';
import { PlaybackPage } from '../PlaybackPage';
import { rememberPlay } from './playMemory';
import { PLAYER_CHOICE_KEY } from './player/PlaybackBarChoice';

const seam = vi.hoisted(() => ({
  url: undefined as string | undefined,
  can: undefined as Record<string, unknown> | undefined,
}));
vi.mock('../../components/sessionCover', async (load) => {
  const real = await load<typeof import('../../components/sessionCover')>();
  return { sessionCoverUrl: (session: PlaybackSession) => seam.url ?? real.sessionCoverUrl(session) };
});
vi.mock('./player/PlaybackBarAbilities', async (load) => {
  const real = await load<typeof import('./player/PlaybackBarAbilities')>();
  return { playbackAbilities: (session: PlaybackSession) => ({ ...real.playbackAbilities(session), ...seam.can }) };
});

const { server, store, controls } = mockServerLifecycle('playback', {
  afterEach: () => {
    seam.url = undefined;
    seam.can = undefined;
    vi.unstubAllGlobals();
  },
});

const PHONE = MOCK_IDS.kitchenSession;
const main = () => screen.getByRole('main');
const heading = (name: string) => screen.findByRole('heading', { level: 1, name }, WAIT);
const switcher = () => within(main()).getByRole('group', { name: 'Everything that plays' });
const place = (name: string) => within(switcher()).getByRole('button', { name: new RegExp(`^${name}: `) });

describe('Playing', { timeout: 30_000 }, () => {
  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
  });

  // Verifies: FR-APP-016, FR-PLAY-010
  it('shows the chosen playback at its own address and one place each once two playbacks run', async () => {
    renderMotifApp('/playback', { scenario: 'playback', track: true });
    await heading('Playback on Kitchen');
    expect(latestLocation().pathname).toBe('/playback');
    expect(within(main()).queryByRole('group', { name: 'Everything that plays' })).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-016, FR-PLAY-010, NFR-APP-002
  it('turns the page, but not the address, to a pressed place and keeps the focus there', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'playback-several', track: true });
    await screen.findByRole('group', { name: 'Everything that plays' }, WAIT);
    await user.click(place('Deck'));
    await heading('Playback on Deck');
    expect(place('Deck')).toHaveAttribute('aria-current', 'true');
    expect(place('Deck')).toHaveFocus();
    expect(latestLocation().pathname).toBe('/playback');
    expect(document.title).toBe('Playback on Deck - motif');
    // The arrow keys choose the same places, and stop at the end of the row.
    const names = within(switcher()).getAllByRole('button').map((button) => button.textContent!.split(':')[0]!);
    const at = names.indexOf('Deck');
    const [key, next] = at === 0 ? ['{ArrowRight}', names[1]!] : ['{ArrowLeft}', names[at - 1]!];
    await user.keyboard(key);
    await heading(`Playback on ${next}`);
    expect(place(next)).toHaveFocus();
  });

  // Verifies: FR-APP-016, NFR-APP-002
  it('follows a switch in an address with an ID by replacing it', async () => {
    const user = setupUser();
    renderMotifApp(`/playback/${MOCK_IDS.kitchenSession}`, { scenario: 'playback-several', track: true });
    await heading('Playback on Kitchen');
    await screen.findByRole('group', { name: 'Everything that plays' }, WAIT);
    await user.click(place('Garden'));
    await heading('Playback on Garden');
    expect(latestLocation()).toMatchObject({ pathname: `/playback/${MOCK_IDS.gardenSession}`, navigationType: 'REPLACE' });
    expect(place('Garden')).toHaveFocus();
  });

  // Verifies: FR-PLAY-010, FR-APP-016
  it('says how the chosen playback ended and turns to no other one until the user chooses', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'playback-several' });
    await screen.findByRole('group', { name: 'Everything that plays' }, WAIT);
    await user.click(place('Kitchen'));
    await heading('Playback on Kitchen');
    act(() => {
      controls.endPlaybackSession(MOCK_IDS.kitchenSession);
    });
    const others = await screen.findByRole('group', { name: 'Choose another playback' }, WAIT);
    await heading('Playback on Kitchen');
    expect(within(main()).getByText(/^(Playback was stopped|This playback has)/)).toBeInTheDocument();
    expect(within(main()).queryByRole('button', { name: /^Stop playback/ })).not.toBeInTheDocument();
    expect(within(others).getAllByRole('button')).toHaveLength(2);
    expect(others.querySelector('[aria-current]')).toBeNull();
    await user.click(within(others).getByRole('button', { name: /^Garden: / }));
    await heading('Playback on Garden');
  });

  // Verifies: FR-PLAY-010
  it('does not turn when a playback that had left the list is back in it', async () => {
    let listed: readonly string[] = ['Kitchen'];
    server.use(http.get('*/playback/sessions', () => HttpResponse.json({ items: store.getPlaybackSessions().filter(({ originName }) => listed.includes(originName ?? '')) })));
    renderMotifApp('/playback', { scenario: 'playback' });
    await heading('Playback on Kitchen');
    await waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
    listed = [];
    act(() => controls.setSessionState(PHONE, { sourceStatus: 'paused' }));
    await waitFor(() => expect(sessionStorage.getItem(PLAYER_CHOICE_KEY)).toBeNull(), WAIT);
    listed = ['Attic'];
    act(() => void controls.startRoomPlayback(MOCK_IDS.atticRoom));
    await screen.findByRole('button', { name: /^Attic: / }, WAIT);
    listed = ['Kitchen', 'Attic'];
    act(() => controls.setSessionState(PHONE, { sourceStatus: 'connected' }));
    await screen.findByRole('group', { name: 'Everything that plays' }, WAIT);
    await waitFor(() => expect(within(switcher()).getAllByRole('button')).toHaveLength(2), WAIT);
    expect(screen.getByRole('heading', { level: 1 })).toHaveAccessibleName('Playback on Kitchen');
  });

  // Verifies: FR-PLAY-010, FR-APP-016
  it('stays with the only playback after its end when somebody else starts one, and offers that one', async () => {
    const user = setupUser();
    renderMotifApp('/playback', { scenario: 'playback' });
    await heading('Playback on Kitchen');
    act(() => controls.endPlaybackSession(MOCK_IDS.kitchenSession));
    await within(main()).findByText(/^(Playback was stopped|This playback has)/, undefined, WAIT);
    // Nothing plays any more: whatever starts next is new to this tab.
    await waitFor(() => expect(sessionStorage.getItem(PLAYER_CHOICE_KEY)).toBeNull(), WAIT);
    act(() => void controls.startRoomPlayback(MOCK_IDS.atticRoom));
    const others = await screen.findByRole('group', { name: 'Choose another playback' }, WAIT);
    expect(screen.getByRole('heading', { level: 1 })).toHaveAccessibleName('Playback on Kitchen');
    expect(within(main()).getByText(/^(Playback was stopped|This playback has)/)).toBeInTheDocument();
    await user.click(within(others).getByRole('button', { name: /^Attic: / }));
    await heading('Playback on Attic');
    // From here on it is an ordinary choice.
    act(() => void controls.startRoomPlayback(MOCK_IDS.patioRoom));
    await screen.findByRole('group', { name: 'Everything that plays' }, WAIT);
    await heading('Playback on Attic');
  });

  // Verifies: FR-APP-016, FR-PLAY-001
  it('asks with large panes in the light of each playback while none is chosen', async () => {
    const user = setupUser();
    // Outside the shell nothing is chosen.
    renderPage('/playback', { '/playback': <PlaybackPage /> }, { scenario: 'playback-several' });
    const panes = await screen.findByRole('group', { name: 'Choose another playback' }, WAIT);
    const pane = (name: string) => within(panes).getByRole('button', { name: new RegExp(`^${name}: `) });
    await waitFor(() => expect(pane('Garden')).toHaveAttribute('data-lit'));
    const colour = (element: HTMLElement) => element.style.getPropertyValue('--motif-ground');
    expect(colour(pane('Kitchen'))).not.toBe(colour(pane('Garden')));
    expect(pane('Garden').querySelector('[data-session-cover] [data-place-hills]')).toHaveAttribute('data-active');
    expect(pane('Deck').querySelector('[data-place-hills]')).not.toHaveAttribute('data-active');
    // Waiting for a phone: the same light, lower.
    expect(pane('Deck')).toHaveAttribute('data-low');
    expect(pane('Garden')).not.toHaveAttribute('data-low');
    await user.click(pane('Garden'));
    // The pressed pane goes with the choice, so the focus waits at the heading.
    expect(screen.getByRole('heading', { level: 1 })).toHaveFocus();
  });

  // Verifies: FR-APP-016, FR-APP-002
  it('leads to Home and the Library while nothing plays', async () => {
    renderMotifApp('/playback', { scenario: 'admin-empty' });
    expect(await screen.findByRole('heading', { name: 'Nothing is playing.' }, WAIT)).toBeInTheDocument();
    expect(within(main()).getByRole('link', { name: 'Go to Home' })).toHaveAttribute('href', '/rooms');
    expect(await within(main()).findByRole('link', { name: 'Go to Library' }, WAIT)).toHaveAttribute('href', '/libraries');
    expect(document.title).toBe('Playing - motif');
    // Nothing was played on this browser yet: no list, no place.
    expect(within(main()).queryByRole('list')).not.toBeInTheDocument();
  });

  // Verifies: FR-PLAY-009, FR-APP-016
  it('offers the three places played last, the newest first, and starts one from the memory of the play sheet', async () => {
    const user = setupUser();
    const played: readonly (readonly [string, string, string])[] = [
      [MOCK_IDS.patioRoom, 'Soul', '2026-12-20T10:00:00Z'],
      [MOCK_IDS.kitchenRoom, 'Evening Jazz', '2026-12-22T10:00:00Z'],
      [MOCK_IDS.atticRoom, 'Rock', '2026-12-19T10:00:00Z'],
      [MOCK_IDS.livingRoom, 'Quiet Hours', '2026-12-21T10:00:00Z'],
    ];
    for (const [id, name, savedAt] of played) {
      rememberPlay(LENA_ADMIN.id, { kind: 'room', id }, { source: 'bluetooth', name, savedAt });
    }
    store.reset('libraries');
    renderMotifApp('/playback', { track: true });
    const list = await screen.findByRole('list', { name: 'Played last' }, WAIT);
    const offers = within(list).getAllByRole('button').map((button) => button.getAttribute('aria-label'));
    expect(offers).toEqual(['Play again on Kitchen: Evening Jazz', 'Play again on Living room: Quiet Hours', 'Play again on Patio: Soul']);
    await user.click(within(list).getByRole('button', { name: 'Play again on Living room: Quiet Hours' }));
    const sheet = await screen.findByRole('dialog', { name: 'Play on Living room' }, WAIT);
    expect(latestLocation().pathname).toBe(`/rooms/${MOCK_IDS.livingRoom}/play`);
    // The remembered source is chosen, so one more press starts it.
    await waitFor(() => expect(within(sheet).getByRole('button', { name: /^(Play|Start)/ })).toHaveFocus(), WAIT);
    expect(within(sheet).getByRole('radio', { name: /Bluetooth/ })).toBeChecked();
  });

  // Verifies: FR-APP-016, FR-AUDIO-021
  it('draws the cover and the keys of a playback without a file as the two seams say', async () => {
    seam.url = '/covers/phone';
    seam.can = { toggle: 'pause', next: true, previous: false };
    renderMotifApp('/playback', { scenario: 'playback' });
    await heading('Playback on Kitchen');
    const cover = main().querySelector('[data-session-cover] img')!;
    expect(cover).toHaveAttribute('src', '/covers/phone');
    const keys = within(main()).getByRole('group', { name: 'Playback controls for Kitchen' });
    expect(within(keys).getAllByRole('button').map((key) => key.getAttribute('aria-label'))).toEqual([
      'Pause playback on Kitchen',
      'Next song on Kitchen',
    ]);
    fireEvent.error(cover);
    expect(main().querySelector('[data-session-cover] img')).toBeNull();
  });

  /** Playing with one phone that plays a song with a cover (FR-AUDIO-023). */
  async function openPhone(options: Parameters<typeof controls.setBluetoothPhone>[1] = {}) {
    store.reset('playback-cover');
    controls.setBluetoothPhone(PHONE, options);
    renderMotifApp('/playback');
    await heading('Playback on Kitchen');
    await within(main()).findByText('Glass Harbour', undefined, WAIT);
  }
  const keys = () =>
    [...main().querySelectorAll('[data-region="transport"] button')].map((key) => key.getAttribute('aria-label'));

  // Verifies: FR-AUDIO-023, FR-APP-016, FR-PLAY-007
  it.each([
    [['pause', 'resume', 'next', 'previous'], ['Previous song on Kitchen', 'Pause playback on Kitchen', 'Next song on Kitchen']],
    [['pause', 'next'], ['Pause playback on Kitchen', 'Next song on Kitchen']],
    [[], []],
  ] as const)('offers for a phone that takes %j exactly these keys and no line of time', async (takes, names) => {
    await openPhone({ controls: takes });
    expect(keys()).toEqual(names);
    expect(within(main()).queryByRole('progressbar')).toBeNull();
    expect(within(main()).queryByRole('slider', { name: /^Position/ })).toBeNull();
    expect(within(main()).getByRole('button', { name: 'Stop playback on Kitchen' })).toBeEnabled();
    // One name for each landmark: the player goes by its place, "Now playing" is the bar alone.
    expect(within(main()).getByRole('region', { name: 'Playback on Kitchen' })).toContainElement(screen.getByText('Glass Harbour'));
    expect(screen.queryByRole('region', { name: 'Now playing' })).toBeNull();
  });

  // Verifies: FR-AUDIO-023, FR-APP-016
  it.each([false, true])('shows the cover of a phone, and the hills of the place for a song without one (deck: %s)', async (isDeck) => {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: isDeck && query === '(max-width: 767.98px)',
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    await openPhone();
    expect(main().querySelector('[data-cover-deck]') !== null).toBe(isDeck);
    const cover = () => main().querySelector('[data-session-cover] img')?.getAttribute('src');
    expect(cover()).toBe(`/api/v1/playback/sessions/${PHONE}/covers/${MOCK_IDS.kitchenCover}`);
    act(() => void controls.setBluetoothTrack(PHONE, { title: 'Paper Moons' }));
    await within(main()).findByText('Paper Moons', undefined, WAIT);
    await waitFor(() => expect(cover()).toBeUndefined(), WAIT);
    expect(main().querySelector('[data-session-cover] [data-place-hills]')).toHaveAttribute('data-active');
    expect(main().querySelector('[data-session-cover] [data-symbol]')).toBeNull();
  });

  // Verifies: FR-AUDIO-023, FR-PLAY-007
  it('reads a phone as paused everywhere once it confirms the pause, also at its speakers', async () => {
    const user = setupUser();
    await openPhone({ controls: ['pause', 'resume'] });
    const speakers = within(main()).getByRole('region', { name: 'Speakers' });
    expect(await within(speakers).findByText('Playing', undefined, WAIT)).toBeInTheDocument();
    await user.click(within(main()).getByRole('button', { name: 'Pause playback on Kitchen' }));
    await within(main()).findByRole('button', { name: 'Resume playback on Kitchen' }, WAIT);
    expect(within(speakers).getByText('Paused')).toBeInTheDocument();
    expect(within(speakers).getByText('1 speaker: 1 paused.')).toBeInTheDocument();
    expect(within(main()).queryByText('Playing')).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-023, FR-APP-006
  it('says that the phone did not react, and nothing about a speaker', async () => {
    const user = setupUser();
    await openPhone({ mode: 'silent', timeoutMs: 100 });
    await user.click(within(main()).getByRole('button', { name: 'Pause playback on Kitchen' }));
    expect(await within(main()).findByText('The phone did not react in time.', undefined, WAIT)).toBeInTheDocument();
    expect(within(main()).queryByText(/didn't confirm/)).not.toBeInTheDocument();
    expect(keys()).toContain('Pause playback on Kitchen');
  });

  // Verifies: FR-PLAY-013
  it('keeps the speaker of the phone in and says why at its row', async () => {
    const user = setupUser();
    renderMotifApp(`/playback/${PHONE}`, { scenario: 'queue' });
    const list = await screen.findByRole('list', { name: 'Speakers' }, WAIT);
    const row = list.querySelector<HTMLElement>(`[data-place="room:${MOCK_IDS.kitchenRoom}"]`)!;
    const button = within(row).getByRole('button', { name: 'Take Kitchen out' });
    expect(button).toHaveAttribute('aria-disabled', 'true');
    await user.click(button);
    expect(row).toHaveTextContent('The phone plays to this speaker, so it stays in. Stop the playback instead.');
    expect(store.playback.find(PHONE)!.members).toHaveLength(1);
  });

  // Verifies: FR-PLAY-013, FR-PLAY-007
  it('keeps the focus on a row that loses its button, and ends the view once the playback is handed over', async () => {
    const user = setupUser();
    renderMotifApp(`/playback/${MOCK_IDS.patioFileSession}`, { scenario: 'queue' });
    const list = await screen.findByRole('list', { name: 'Speakers' }, WAIT);
    const row = (key: string) => list.querySelector<HTMLElement>(`[data-place="${key}"]`)!;
    await user.click(within(list).getByRole('button', { name: 'Attic' }));
    const radio = row(`speaker:${MOCK_IDS.atticRadioSpeaker}`);
    expect(within(radio).queryByRole('button')).toBeNull();
    const lamp = row(`speaker:${MOCK_IDS.atticLampSpeaker}`);
    within(lamp).getByRole('button', { name: 'Add speaker Attic lamp' }).focus();
    act(() => void controls.setSpeakerOnline(MOCK_IDS.atticLampSpeaker, false));
    await waitFor(() => expect(lamp).toHaveFocus(), WAIT);

    act(() => void controls.setSpeakerOnline(MOCK_IDS.atticLampSpeaker, true));
    await user.click(await within(lamp).findByRole('button', { name: 'Add speaker Attic lamp' }, WAIT));
    const takeOut = await within(lamp).findByRole('button', { name: 'Take speaker Attic lamp out' }, WAIT);
    await waitFor(() => expect(takeOut).not.toHaveAttribute('aria-disabled'), WAIT);
    server.use(
      http.post('*/targets/remove', () =>
        HttpResponse.json({ session: null, members: [{ speakerId: MOCK_IDS.atticLampSpeaker, result: 'unconfirmed' }] }),
      ),
    );
    await user.click(takeOut);
    expect(await screen.findByText("Patio: the music plays on in a place you can't control.", undefined, WAIT)).toBeInTheDocument();
    expect(screen.getByText(/Attic lamp.*confirm/)).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Speakers' })).not.toBeInTheDocument();
  });

  // Verifies: FR-PLAY-013, FR-PLAY-007, NFR-APP-002
  it('hides the speakers of a room until it is opened, and tells at the closed room what is wrong with one', async () => {
    const user = setupUser();
    renderMotifApp(`/playback/${MOCK_IDS.patioFileSession}`, { scenario: 'queue' });
    const list = await screen.findByRole('list', { name: 'Speakers' }, WAIT);
    const row = (key: string) => list.querySelector<HTMLElement>(`[data-place="${key}"]`);
    const attic = row(`room:${MOCK_IDS.atticRoom}`)!;
    const lamp = () => row(`speaker:${MOCK_IDS.atticLampSpeaker}`);
    const opener = within(attic).getByRole('button', { name: 'Attic' });
    expect(opener).toHaveAttribute('aria-expanded', 'false');
    expect(lamp()).toBeNull();
    // A room with one speaker is one row.
    expect(within(row(`room:${MOCK_IDS.kitchenRoom}`)!).queryByRole('button', { name: 'Kitchen' })).toBeNull();
    expect(row(`speaker:${MOCK_IDS.kitchenSpeaker}`)).toBeNull();

    await user.click(within(attic).getByRole('button', { name: 'Add Attic' }));
    await within(attic).findByRole('button', { name: 'Take Attic out' }, WAIT);
    act(() => void controls.setSpeakerOnline(MOCK_IDS.atticLampSpeaker, false));
    expect(await within(attic).findByText('Attic lamp: Reconnecting', undefined, WAIT)).toBeInTheDocument();

    await user.click(opener);
    expect(opener).toHaveAttribute('aria-expanded', 'true');
    expect(within(lamp()!).getByText('Reconnecting')).toBeInTheDocument();
    expect(within(attic).queryByText('Attic lamp: Reconnecting')).toBeNull();
    await user.click(opener);
    expect(lamp()).toBeNull();
  });

  /** The Patio playback with the Attic lamp added, and its next take-out held until `answer` is called. */
  async function takeOutHeld(session: (old: PlaybackSession) => PlaybackSession | null) {
    const user = setupUser();
    renderMotifApp(`/playback/${MOCK_IDS.patioFileSession}`, { scenario: 'queue' });
    const list = await screen.findByRole('list', { name: 'Speakers' }, WAIT);
    await user.click(within(list).getByRole('button', { name: 'Attic' }));
    const lamp = list.querySelector<HTMLElement>(`[data-place="speaker:${MOCK_IDS.atticLampSpeaker}"]`)!;
    await user.click(within(lamp).getByRole('button', { name: 'Add speaker Attic lamp' }));
    const takeOut = await within(lamp).findByRole('button', { name: 'Take speaker Attic lamp out' }, WAIT);
    await waitFor(() => expect(takeOut).not.toHaveAttribute('aria-disabled'), WAIT);
    let answer = () => {};
    const held = new Promise<void>((resolve) => (answer = resolve));
    server.use(
      http.post('*/targets/remove', async () => {
        const old = structuredClone(store.playback.find(MOCK_IDS.patioFileSession)!);
        await held;
        return HttpResponse.json({ session: session(old), members: [{ speakerId: MOCK_IDS.atticLampSpeaker, result: 'unconfirmed' }] });
      }),
    );
    await user.click(takeOut);
    return { lamp, list, answer: () => act(async () => answer()) };
  }

  // Verifies: FR-PLAY-013, FR-APP-006
  it('keeps what a live read showed while the answer of a take-out was on its way', async () => {
    const { lamp, list, answer } = await takeOutHeld((old) => old);
    act(() => void controls.setSpeakerOnline(MOCK_IDS.deckSpeaker, false));
    await within(list).findAllByText('Reconnecting', undefined, WAIT);
    await answer();
    await waitFor(() => expect(within(lamp).getByRole('button')).not.toHaveAttribute('aria-busy'), WAIT);
    expect(within(list).getAllByText('Reconnecting').length).toBeGreaterThan(0);
  });

  // Verifies: FR-PLAY-013, FR-PLAY-007
  it('still tells of a handover once when the view had ended before the answer came', async () => {
    const { answer } = await takeOutHeld(() => null);
    server.use(http.get('*/playback/sessions/:sessionId', () => HttpResponse.json({ error: { code: 'not_found', message: 'Gone.' } }, { status: 404 })));
    act(() => void controls.setSpeakerOnline(MOCK_IDS.deckSpeaker, false));
    await waitFor(() => expect(screen.queryByRole('list', { name: 'Speakers' })).not.toBeInTheDocument(), WAIT);
    await answer();
    expect(await screen.findByText("Patio: the music plays on in a place you can't control.", undefined, WAIT)).toBeInTheDocument();
    expect(screen.getAllByText(/the music plays on in a place/)).toHaveLength(1);
    expect(screen.getAllByText(/Attic lamp.*confirm/)).toHaveLength(1);
  });

  // Verifies: FR-PLAY-013, CON-APP-002
  it.each([
    { status: 404, code: 'not_found', listStays: false },
    { status: 503, code: 'service_unavailable', listStays: true },
  ])('answers a $status of the read after a take-out as it does for an event', async ({ status, code, listStays }) => {
    const { answer } = await takeOutHeld((old) => old);
    server.use(http.get('*/playback/sessions/:sessionId', () => HttpResponse.json({ error: { code, message: 'No.' } }, { status })));
    await answer();
    if (listStays) expect(await within(main()).findByRole('button', { name: 'Retry' }, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryAllByRole('list', { name: 'Speakers' })).toHaveLength(listStays ? 1 : 0), WAIT);
  });
});
