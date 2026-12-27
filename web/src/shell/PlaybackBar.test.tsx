import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { useLayoutEffect, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../api';
import { sessionCoverUrl } from '../components';
import { useSession } from '../session/SessionContext';
import {
  DECK_WAITING_SESSION,
  GARDEN_PLAYBACK_SESSION,
  KITCHEN_PLAYBACK_SESSION,
  MOCK_IDS,
  PATIO_FILE_SESSION,
  type MockScenarioName,
} from '../mock/scenarios';
import { clearUnconfirmedMarks } from '../pages/playback/SessionVolumeWarnings';
import { failures, findFailure, mockServerLifecycle, renderMotifApp, renderPage, testRouter, WAIT } from '../test/mockApp';
import { dragSlider } from '../test/dragSlider';
import { PlaybackChoiceProvider } from '../pages/playback/player/ChosenPlayback';
import { PlaybackBar } from './PlaybackBar';

// JSDOM draws no images: each cover is one flat colour, told by its URL.
vi.mock('../theme/light/readCover', () => ({
  readCoverPixels: (url: string) =>
    Promise.resolve(Uint8ClampedArray.from({ length: 32 * 32 * 4 }, (_, i) => (url.includes('red') ? [200, 30, 30, 255] : [30, 60, 200, 255])[i % 4]!)),
}));

const { server, store, controls } = mockServerLifecycle('playback');

const PBAR = { name: 'Now playing' } as const;
const ASK = 'Choose another playback';

/** The mock's sessions with start times that order them: Kitchen, Garden, Patio, Deck. */
const at = (session: PlaybackSession, minute: number, more: Partial<PlaybackSession> = {}): PlaybackSession => ({
  ...session,
  startedAt: `2026-12-23T10:0${minute}:00Z`,
  startedBy: { id: MOCK_IDS.lenaUser, username: 'Lena' },
  ...more,
});
const withCover = (itemId: string): Partial<PlaybackSession> => ({
  file: {
    queueRevision: 1,
    currentPosition: 0,
    itemCount: 3,
    currentFileName: `${itemId}.mp3`,
    repeatMode: 'off',
    mediaPositionMs: 1000,
    mediaDurationMs: 60_000,
    cover: { libraryId: MOCK_IDS.patioRoom, itemId },
  } as NonNullable<PlaybackSession['file']>,
});
const KITCHEN = at(KITCHEN_PLAYBACK_SESSION, 1);
const GARDEN = at(GARDEN_PLAYBACK_SESSION, 2);
const PATIO = at(PATIO_FILE_SESSION, 3, withCover('red'));
const DECK = at(DECK_WAITING_SESSION, 4);

let list: (sessions: readonly PlaybackSession[]) => void = () => undefined;

function Bar({ initial }: { readonly initial: readonly PlaybackSession[] }) {
  const { me } = useSession();
  const [sessions, setSessions] = useState(initial);
  useLayoutEffect(() => {
    list = (next) => act(() => setSessions(next));
  }, []);
  return (
    <PlaybackChoiceProvider sessions={sessions} userId={me?.id}>
      <PlaybackBar sessions={sessions} />
    </PlaybackChoiceProvider>
  );
}

/** The bar alone with the playbacks given; `list` replaces them, as a read of the shell does. */
async function showBar(initial: readonly PlaybackSession[]) {
  const { unmount } = renderPage('/x', { '/x': <Bar initial={initial} /> });
  await screen.findByRole('region', PBAR, WAIT);
  return unmount;
}

const region = () => screen.getByRole('region', PBAR);
const entry = (name: string) => within(region()).getByRole('button', { name: new RegExp(`^${name}: `) });
const entries = () => within(region()).queryAllByRole('button', { name: /^(Kitchen|Garden|Patio|Deck): / });
/** The playback the controls belong to, null while there are none. */
const controlled = () => within(region()).queryByRole('group', { name: /^Playback on / })?.getAttribute('aria-label') ?? null;

function renderApp(scenario: MockScenarioName, path = '/rooms') {
  store.reset(scenario);
  renderMotifApp(path);
}

/** The bar once the first list is read. */
async function bar(): Promise<HTMLElement> {
  return screen.findByRole('region', PBAR, WAIT);
}

afterEach(() => {
  clearUnconfirmedMarks();
  sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('The chosen playback (ADR 0124)', { timeout: 20_000 }, () => {
  // Verifies: FR-PLAY-007, FR-PLAY-010
  it('starts with the newest, lists all by start time and moves the controls with a tap', async () => {
    await showBar([DECK, KITCHEN, GARDEN]);
    expect(controlled()).toBe('Playback on Deck');
    expect(entries().map((each) => each.querySelector('b')!.textContent)).toEqual(['Kitchen', 'Garden', 'Deck']);
    expect(entry('Deck')).toHaveAttribute('aria-current', 'true');

    await userEvent.click(entry('Kitchen'));
    expect(controlled()).toBe('Playback on Kitchen');
    expect(entry('Kitchen')).toHaveAttribute('aria-current', 'true');
    expect(entry('Deck')).not.toHaveAttribute('aria-current');
    // Another user's start joins the row and moves nothing.
    list([KITCHEN, GARDEN, DECK, { ...PATIO, startedAt: '2026-12-23T10:09:00Z' }]);
    expect(entries()).toHaveLength(4);
    expect(controlled()).toBe('Playback on Kitchen');
    // One playback has no row.
    list([KITCHEN]);
    expect(entries()).toHaveLength(0);
    expect(controlled()).toBe('Playback on Kitchen');
  });

  // Verifies: FR-APP-016, FR-PLAY-007
  it('writes what keeps another playback quiet in place of its song, and marks its picture', async () => {
    const quiet = { ...PATIO, sourceStatus: 'paused' } as PlaybackSession;
    await showBar([quiet, DECK]);
    const drawn = () => entry('Patio').querySelector(':scope > [aria-hidden]:last-child')!;
    const sign = () => entry('Patio').querySelector('[data-player-sign]');
    expect(drawn()).toHaveTextContent(/^PatioPaused$/);
    expect(sign()).not.toBeNull();
    list([{ ...quiet, sourceStatus: 'source_error' }, DECK]);
    expect(drawn()).toHaveTextContent(/^PatioSource failed$/);
    list([{ ...quiet, lifecycle: 'stopping' }, DECK]);
    expect(drawn()).toHaveTextContent(/^PatioStopping$/);
    list([PATIO, DECK]);
    expect(drawn()).toHaveTextContent('Patiored');
    expect(sign()).toBeNull();
  });

  // Verifies: FR-PLAY-010
  it('waits for a tap when the chosen playback ends, even with one left', async () => {
    await showBar([KITCHEN, GARDEN, DECK]);
    list([KITCHEN, GARDEN]);
    expect(controlled()).toBeNull();
    expect(within(region()).queryByRole('button', { name: /^Stop/ })).toBeNull();
    expect(within(region()).getByRole('group', { name: ASK })).toContainElement(entry('Kitchen'));
    list([KITCHEN]);
    expect(controlled()).toBeNull();
    await userEvent.click(entry('Kitchen'));
    expect(controlled()).toBe('Playback on Kitchen');
  });

  // Verifies: FR-PLAY-010
  it('keeps its playback when this user starts another one on another device', async () => {
    await showBar([KITCHEN, GARDEN]);
    expect(controlled()).toBe('Playback on Garden');
    list([KITCHEN, GARDEN, { ...PATIO, startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' } }]);
    expect(controlled()).toBe('Playback on Garden');
    expect(entry('Patio')).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-010, FR-APP-003
  it('keeps the choice of the tab over a reload and waits when that playback is gone', async () => {
    let leave = await showBar([KITCHEN, GARDEN, DECK]);
    await userEvent.click(entry('Garden'));
    leave();
    leave = await showBar([KITCHEN, GARDEN, DECK]);
    expect(controlled()).toBe('Playback on Garden');
    leave();
    leave = await showBar([KITCHEN, DECK]);
    expect(controlled()).toBeNull();
    leave();
    // Still waiting after another reload; with everything ended the next playback is chosen again.
    await showBar([KITCHEN, DECK]);
    expect(controlled()).toBeNull();
    list([]);
    list([KITCHEN]);
    expect(controlled()).toBe('Playback on Kitchen');
  });

  // Verifies: FR-APP-016, FR-AUDIO-021
  it('lights the bar and each entry with the cover of its own playback, and never the page', async () => {
    const second = at(KITCHEN_PLAYBACK_SESSION, 1, withCover('blue'));
    await showBar([second, PATIO]);
    const light = (element: HTMLElement) => element.style.getPropertyValue('--motif-ground');
    await waitFor(() => expect(light(region())).not.toBe(''), WAIT);
    const patio = light(region());
    await waitFor(() => expect(light(entry('Kitchen'))).not.toBe(''), WAIT);
    expect(light(entry('Patio'))).toBe(patio);
    expect(light(entry('Kitchen'))).not.toBe(patio);
    expect(entry('Patio').querySelector('img')).toHaveAttribute('src', sessionCoverUrl(PATIO)!);

    await userEvent.click(entry('Kitchen'));
    await waitFor(() => expect(light(region())).toBe(light(entry('Kitchen'))), WAIT);
    // The page keeps its own gray whatever plays (ADR 0139), and so does the bar while nothing is chosen.
    expect(light(document.documentElement)).toBe('');
    list([PATIO]);
    expect(light(region())).toBe('');
    await userEvent.click(entry('Patio'));
    await waitFor(() => expect(light(region())).toBe(patio), WAIT);
    expect(light(document.documentElement)).toBe('');
  });
});

describe('What a playback offers', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-016, FR-APP-013, FR-AUDIO-023
  it('draws exactly the controls offered: all, those of a phone without the time, or Stop and volume', async () => {
    const shown = () => {
      const group = within(region()).getByRole('group', { name: /^Playback on / });
      return [
        ...within(group).getAllByRole('button').map((each) => each.getAttribute('aria-label')!.replace(/^Play next/, 'Next').split(/ (?:file|song|playback|is) /)[0]),
        ...within(group).queryAllByRole('slider').map((each) => (each.tagName === 'INPUT' ? 'volume' : 'time')),
      ];
    };
    const leave = await showBar([PATIO]);
    expect(shown()).toEqual(['Shuffle', 'Previous', 'Pause', 'Next', 'Repeat', 'Stop', 'time', 'volume']);
    leave();
    // A phone: what its player takes, without a position, Shuffle or Repeat.
    await showBar([{ ...KITCHEN, controls: ['pause', 'resume', 'next', 'previous'] }]);
    expect(shown()).toEqual(['Previous', 'Pause', 'Next', 'Stop', 'volume']);
    list([{ ...KITCHEN, controls: ['pause', 'resume', 'next', 'previous'], sourceStatus: 'paused' }]);
    expect(shown()).toEqual(['Previous', 'Resume', 'Next', 'Stop', 'volume']);
    list([{ ...KITCHEN, controls: ['resume', 'next'] }]);
    expect(shown()).toEqual(['Next', 'Stop', 'volume']);
    list([{ ...KITCHEN, controls: [] }]);
    expect(shown()).toEqual(['Stop', 'volume']);
  });

  // Verifies: FR-APP-016, FR-APP-013
  it('changes the Master of the chosen playback, and the level of a single speaker', async () => {
    renderApp('playback-several');
    const player = await bar();
    const sent = () => controls.getRequestLog().filter((each) => /Volume$/.test(each.operationId)).map((each) => each.operationId);
    (await within(player).findByRole('slider', { name: 'Volume on Deck' }, WAIT)).focus();
    await userEvent.keyboard('{ArrowLeft}');
    await waitFor(() => expect(sent()).toEqual(['setSpeakerSessionVolume']), WAIT);
    await userEvent.click(entry('Kitchen'));
    const master = within(player).getByRole('slider', { name: 'Volume on Kitchen' });
    const before = Number((master as HTMLInputElement).value);
    master.focus();
    await userEvent.keyboard('{ArrowLeft}');
    await waitFor(() => expect(sent()).toEqual(['setSpeakerSessionVolume', 'setMasterVolume']), WAIT);
    await waitFor(() => expect(store.getPlaybackSessions().find((each) => each.id === MOCK_IDS.kitchenSession)?.masterVolume).toBe(before - 1), WAIT);
    expect(master).toHaveValue(String(before - 1));
  });

  // Verifies: FR-APP-006, FR-APP-003
  it('takes the volume away with the right to change it, and brings it back with the right', async () => {
    renderApp('playback');
    const player = await bar();
    store.setFault(`/playback/sessions/${MOCK_IDS.kitchenSession}/master-volume`, { kind: 'error', code: 'forbidden', once: true });
    (await within(player).findByRole('slider', { name: 'Volume on Kitchen' }, WAIT)).focus();
    let isBack = false;
    server.use(
      http.get('*/playback/sessions', () => HttpResponse.json({ items: store.getPlaybackSessions().map((each) => ({ ...each, canControl: isBack })) })),
    );
    await userEvent.keyboard('{ArrowLeft}');
    await findFailure();
    await waitFor(() => expect(within(player).queryByRole('slider')).toBeNull(), WAIT);
    isBack = true;
    controls.bumpIncarnation(MOCK_IDS.kitchenSession);
    expect(await within(player).findByRole('slider', { name: 'Volume on Kitchen' }, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-007 (Song of a phone), FR-APP-016
  it('puts the song of a phone in place of "Bluetooth" and says a state that is not playing', async () => {
    const song = { ...KITCHEN, bluetoothTrack: { title: 'Glass Harbour', artist: 'Mock Duo' } };
    await showBar([KITCHEN, DECK]);
    expect(controlled()).toBe('Playback on Deck');
    expect(within(region()).getByRole('link')).toHaveTextContent('Waiting for a phone');
    expect(entry('Kitchen')).toHaveAccessibleName('Kitchen: Bluetooth, Playing');
    list([song, DECK]);
    expect(entry('Kitchen')).toHaveAccessibleName('Kitchen: Glass Harbour · Mock Duo, Playing');
    list([{ ...song, sourceStatus: 'paused' }, DECK]);
    await userEvent.click(entry('Kitchen'));
    expect(within(region()).getByRole('link')).toHaveTextContent('KitchenGlass HarbourPaused');
  });
});

describe('Stop in the player bar', { timeout: 20_000 }, () => {
  // Verifies: FR-PLAY-002, NFR-APP-002
  it('gives the focus to the others when the chosen playback was stopped here', async () => {
    renderApp('multi-session');
    const player = await bar();
    await userEvent.click(await within(player).findByRole('button', { name: /^Kitchen: / }, WAIT));
    await userEvent.click(within(player).getByRole('button', { name: 'Stop playback on Kitchen' }));
    const row = await within(player).findByRole('group', { name: ASK }, WAIT);
    await waitFor(() => expect(row).toHaveFocus(), WAIT);
    expect(within(player).getByRole('button', { name: /^Living room: / })).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-002 (Explicit refusal is terminal)
  it('tells a refused stop with Try stop again', async () => {
    const user = userEvent.setup();
    renderApp('playback');
    const region = await bar();
    controls.setStopFailure(MOCK_IDS.kitchenSpeaker, 'refused');
    await user.click(within(region).getByRole('button', { name: 'Stop playback on Kitchen' }));

    const alert = await findFailure();
    expect(alert).toHaveTextContent('Stop failed: Kitchen refused to stop.');
    expect(alert).toHaveTextContent('The session is kept so nothing starts playing again by itself.');
    // No toast says it stopped.
    expect(screen.queryByText('Playback on Kitchen stopped.')).not.toBeInTheDocument();

    controls.setStopFailure(MOCK_IDS.kitchenSpeaker, null);
    await user.click(within(alert).getByRole('button', { name: 'Try stop again' }));
    expect(await screen.findByText('Playback on Kitchen stopped.', undefined, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('region', PBAR)).not.toBeInTheDocument(), WAIT);
  });

  // stop-playback E7 (no scenario of FR-PLAY-002 names the lost answer).
  it('shows the no-answer alert on a lost stop answer, keeps Stop on the button and offers Stop again (E7)', async () => {
    const user = userEvent.setup();
    renderApp('playback');
    const region = await bar();
    store.setFault(`/playback/sessions/${MOCK_IDS.kitchenSession}/stop`, { kind: 'network', once: true });
    await user.click(within(region).getByRole('button', { name: 'Stop playback on Kitchen' }));
    const alert = await findFailure();
    expect(alert).toHaveTextContent("We couldn't confirm that playback stopped.");
    expect(screen.queryByText('Playback on Kitchen stopped.')).not.toBeInTheDocument();
    // The button keeps reading Stop; only the message offers Stop again.
    expect(within(screen.getByRole('region', PBAR)).getByRole('button', { name: 'Stop playback on Kitchen' })).toBeEnabled();
    await user.click(within(alert).getByRole('button', { name: 'Stop again' }));
    expect(await screen.findByText('Playback on Kitchen stopped.', undefined, WAIT)).toBeInTheDocument();
  });

  // stop-playback E2 (no scenario of FR-PLAY-002 names the bar's 404).
  it('drops the bar, re-reads getMe and says the playback ended when the stop answers 404 (E2)', async () => {
    renderApp('playback');
    const region = await bar();
    const meReads = controls.getRequestLog().filter((entry) => entry.operationId === 'getMe').length;
    store.setFault(`/playback/sessions/${MOCK_IDS.kitchenSession}/stop`, {
      kind: 'error',
      code: 'not_found',
      once: true,
    });
    // The session is gone before the re-read that follows the answer: no await in between.
    fireEvent.click(within(region).getByRole('button', { name: 'Stop playback on Kitchen' }));
    controls.endPlaybackSession(MOCK_IDS.kitchenSession);
    await waitFor(() => expect(screen.queryByRole('region', PBAR)).not.toBeInTheDocument(), WAIT);
    await waitFor(
      () =>
        expect(controls.getRequestLog().filter((entry) => entry.operationId === 'getMe').length).toBeGreaterThan(
          meReads,
        ),
      WAIT,
    );
    expect(
      await screen.findByText('This playback has ended or is no longer available to you.', undefined, WAIT),
    ).toBeInTheDocument();
    expect(screen.queryByText("We couldn't confirm that playback stopped.")).not.toBeInTheDocument();
    expect(screen.queryByText('Playback on Kitchen stopped.')).not.toBeInTheDocument();
  });
});

/** Holds every request to `path` until `answer` is called; `calls` counts them. */
function held(method: 'post' | 'put', path: string) {
  let release: (response: Response) => void = () => undefined;
  const answered = new Promise<Response>((resolve) => {
    release = resolve;
  });
  const request = { calls: 0, answer: (body: Record<string, unknown>, status = 200) => release(HttpResponse.json(body, { status })), drop: () => release(HttpResponse.error()) };
  server.use(
    http[method](`*${path}`, async () => {
      request.calls += 1;
      return (await answered).clone();
    }),
  );
  return request;
}

const refusal = (session: PlaybackSession) => ({
  sessionId: session.id,
  members: session.members.map((member) => ({ speakerId: member.speaker.id, result: 'refused' })),
});
const notConfirmed = (speakerId: string) => ({ error: { code: 'node_timeout', message: 'x', details: { speakerIds: [speakerId] } } });
const volumeOf = (name: string) => within(region()).getByRole('slider', { name: `Volume on ${name}` });

/** Presses the volume line at `percent` and holds it; the function returned lets go. */
const dragVolume = (name: string, percent: number) => dragSlider(volumeOf(name), percent);
const status = () => within(region()).getAllByRole('status').map((each) => each.textContent).join('');

describe('The answer to what was done on a playback', { timeout: 20_000 }, () => {
  // Verifies: FR-PLAY-002, FR-PLAY-010
  it('names the place of a refused Stop after another playback was chosen, until dismissed', async () => {
    store.reset('playback-several');
    await showBar([KITCHEN, DECK]);
    await userEvent.click(entry('Kitchen'));
    const request = held('post', `/playback/sessions/${KITCHEN.id}/stop`);
    await userEvent.click(within(region()).getByRole('button', { name: 'Stop playback on Kitchen' }));
    await userEvent.click(entry('Deck'));
    request.answer(refusal(KITCHEN));
    const notice = await findFailure();
    expect(notice).toHaveTextContent('Kitchen: Stop failed: Kitchen refused to stop.');
    expect(controlled()).toBe('Playback on Deck');
    // Putting the message away keeps the answer with its playback.
    await userEvent.click(within(notice).getByRole('button', { name: 'Dismiss alert' }));
    expect(failures()).toHaveLength(0);
    // Closed is closed, also for the playback itself.
    await userEvent.click(entry('Kitchen'));
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-PLAY-010, FR-APP-016
  it('sends a volume step made just before the choice changed and says that it was not confirmed', async () => {
    store.reset('playback-several');
    await showBar([KITCHEN, DECK]);
    await userEvent.click(entry('Kitchen'));
    const request = held('put', `/playback/sessions/${KITCHEN.id}/master-volume`);
    vi.useFakeTimers({ shouldAdvanceTime: true });
    within(region()).getByRole('slider', { name: 'Volume on Kitchen' }).focus();
    const slider = within(region()).getByRole('slider', { name: 'Volume on Kitchen' });
    fireEvent.keyDown(slider, { key: 'ArrowLeft' });
    fireEvent.change(slider, { target: { value: '54' } });
    fireEvent.click(entry('Deck'));
    expect(request.calls).toBe(0);
    act(() => void vi.advanceTimersByTime(300));
    await waitFor(() => expect(request.calls).toBe(1), WAIT);
    request.answer(notConfirmed(MOCK_IDS.kitchenSpeaker), 504);
    expect(await findFailure()).toHaveTextContent("Kitchen: Kitchen didn't confirm the new volume.");
  });

  // Verifies: FR-PLAY-010, FR-APP-006
  it('forgets a dragged volume that was never sent when the choice changes before the release', async () => {
    store.reset('playback-several');
    await showBar([KITCHEN, DECK]);
    await userEvent.click(entry('Kitchen'));
    const request = held('put', `/playback/sessions/${KITCHEN.id}/master-volume`);
    const release = dragVolume('Kitchen', 90);
    fireEvent.click(entry('Deck'));
    release();
    fireEvent.click(entry('Kitchen'));
    expect(volumeOf('Kitchen')).toHaveValue(String(KITCHEN.masterVolume));
    list([{ ...KITCHEN }, DECK]);
    expect(volumeOf('Kitchen')).toHaveValue(String(KITCHEN.masterVolume));
    expect(request.calls).toBe(0);
  });

  // Verifies: FR-APP-006
  it('keeps the answered volume when a list read before the change comes after it', async () => {
    store.reset('playback-several');
    await showBar([KITCHEN]);
    const request = held('put', `/playback/sessions/${KITCHEN.id}/master-volume`);
    dragVolume('Kitchen', 90)();
    await waitFor(() => expect(request.calls).toBe(1), WAIT);
    request.answer({ ...KITCHEN, incarnation: KITCHEN.incarnation + 1, masterVolume: 90 });
    await waitFor(() => expect(volumeOf('Kitchen')).toHaveValue('90'), WAIT);
    list([{ ...KITCHEN }]);
    expect(volumeOf('Kitchen')).toHaveValue('90');
    list([{ ...KITCHEN, incarnation: KITCHEN.incarnation + 2, masterVolume: 40 }]);
    expect(volumeOf('Kitchen')).toHaveValue('40');
  });

  // Verifies: FR-APP-006, FR-AUDIO-009
  it('keeps the answered level of a single speaker, whose answer carries no incarnation', async () => {
    store.reset('playback-several');
    await showBar([DECK]);
    const { speaker } = DECK.members[0]!;
    const request = held('put', `/speakers/${speaker.id}/session-volume`);
    dragVolume('Deck', 90)();
    await waitFor(() => expect(request.calls).toBe(1), WAIT);
    const playback = { state: 'playing', sessionId: DECK.id, sessionVolume: { individualVolume: 90, outputVolume: 90 } };
    request.answer({ ...store.getSpeakers().find(({ id }) => id === speaker.id), playback });
    await waitFor(() => expect(volumeOf('Deck')).toHaveValue('90'), WAIT);
    list([{ ...DECK }]);
    expect(volumeOf('Deck')).toHaveValue('90');
    const later = DECK.members.map((each) => ({ ...each, individualVolume: 40, outputVolume: 40 }));
    list([{ ...DECK, incarnation: DECK.incarnation + 1, members: later }]);
    expect(volumeOf('Deck')).toHaveValue('40');
  });

  // Verifies: FR-PLAY-010, FR-APP-006
  it.each(['offline', 'recovering'] as const)('shows the level of the server when the speaker turns %s during a drag', async (memberStatus) => {
    const level = String(DECK.members[0]!.individualVolume);
    store.reset('playback-several');
    await showBar([DECK]);
    const request = held('put', `/speakers/${DECK.members[0]!.speaker.id}/session-volume`);
    const release = dragVolume('Deck', 90);
    list([{ ...DECK, members: DECK.members.map((each) => ({ ...each, status: memberStatus })) }]);
    release();
    expect(volumeOf('Deck')).toHaveAttribute('aria-disabled', 'true');
    expect(volumeOf('Deck')).toHaveValue(level);
    list([DECK]);
    expect(volumeOf('Deck')).not.toHaveAttribute('aria-disabled');
    expect(volumeOf('Deck')).toHaveValue(level);
    expect(request.calls).toBe(0);
  });

  // Verifies: FR-PLAY-010, FR-APP-016
  it('names the place of a failed Pause after another playback was chosen', async () => {
    renderApp('queue');
    await bar();
    await waitFor(() => expect(entries()).toHaveLength(2), WAIT);
    await userEvent.click(entry('Patio'));
    const request = held('post', `/playback/sessions/${PATIO.id}/pause`);
    await userEvent.click(within(region()).getByRole('button', { name: 'Pause playback on Patio' }));
    await userEvent.click(entry('Kitchen'));
    request.answer({ error: { code: 'internal_error', message: 'x' } }, 500);
    const notice = await findFailure();
    expect(notice).toHaveTextContent(/^Patio: \S/);
    expect(controlled()).toBe('Playback on Kitchen');
    await userEvent.click(within(notice).getByRole('button', { name: 'Dismiss notification' }));
    expect(failures()).toHaveLength(0);
    await userEvent.click(entry('Patio'));
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-APP-006, FR-APP-016, FR-PLAY-010
  it('is not drawn on Playing, where the failure of another playback still shows with its place', async () => {
    renderApp('playback-several');
    await bar();
    await waitFor(() => expect(entries().length).toBeGreaterThan(1), WAIT);
    await userEvent.click(entry('Kitchen'));
    const request = held('post', `/playback/sessions/${KITCHEN.id}/stop`);
    await userEvent.click(within(region()).getByRole('button', { name: 'Stop playback on Kitchen' }));
    await userEvent.click(entry('Deck'));
    await act(() => testRouter().navigate('/playback'));
    await waitFor(() => expect(screen.queryByRole('region', PBAR)).toBeNull(), WAIT);
    request.answer(refusal(KITCHEN));
    expect(await findFailure()).toHaveTextContent('Kitchen: Stop failed: Kitchen refused to stop.');
    expect(screen.queryByRole('region', PBAR)).toBeNull();
    // Elsewhere the bar is back with the same choice.
    await act(() => testRouter().navigate('/rooms'));
    await bar();
    expect(controlled()).toBe('Playback on Deck');
  });

  // Verifies: FR-PLAY-002, FR-PLAY-010
  it('claims no stop when the page of the only playback was opened and the network dropped', async () => {
    renderApp('playback');
    await bar();
    const request = held('post', `/playback/sessions/${KITCHEN.id}/stop`);
    await userEvent.click(within(region()).getByRole('button', { name: 'Stop playback on Kitchen' }));
    await act(() => testRouter().navigate(`/playback/${KITCHEN.id}`));
    await waitFor(() => expect(screen.queryByRole('region', PBAR)).toBeNull(), WAIT);
    store.setFault('/playback/sessions', { kind: 'network' });
    request.drop();
    expect(await findFailure()).toHaveTextContent("Kitchen: We couldn't confirm that playback stopped.");
    expect(screen.getByRole('button', { name: 'Stop again' })).toBeInTheDocument();
    expect(screen.queryByText('Playback on Kitchen stopped.')).toBeNull();
  });

  // Verifies: FR-PLAY-007, FR-APP-016
  it('says why the volume is off, keeps the mark "not confirmed" and names speakers that follow later', async () => {
    const deck = (memberStatus: string) => at({ ...DECK, members: DECK.members.map((each) => ({ ...each, status: memberStatus as typeof each.status })) }, 4);
    store.reset('playback-several');
    await showBar([deck('recovering')]);
    const volume = (name: string) => within(region()).getByRole('slider', { name: `Volume on ${name}` });
    expect(volume('Deck')).toHaveAttribute('aria-disabled', 'true');
    expect(volume('Deck')).toHaveAccessibleDescription('Deck is reconnecting. Its level can be changed when it rejoins.');
    list([deck('offline')]);
    expect(volume('Deck')).toHaveAccessibleDescription("Deck is offline. Its level can't be changed right now.");

    list([KITCHEN]);
    await userEvent.click(entry('Kitchen'));
    const path = `/playback/sessions/${KITCHEN.id}/master-volume`;
    server.use(http.put(`*${path}`, () => HttpResponse.json(notConfirmed(MOCK_IDS.kitchenSpeaker), { status: 504 }), { once: true }));
    volume('Kitchen').focus();
    await userEvent.keyboard('{ArrowLeft}');
    const alert = await findFailure();
    await userEvent.click(within(alert).getByRole('button', { name: 'Dismiss alert' }));
    await waitFor(() => expect(volume('Kitchen')).toHaveAccessibleDescription('Volume 55, not confirmed'), WAIT);

    const member = { ...KITCHEN.members[0]!, status: 'offline' as const };
    server.use(http.put(`*${path}`, () => HttpResponse.json({ ...KITCHEN, incarnation: 2, masterVolume: 54, members: [member] })));
    volume('Kitchen').focus();
    await userEvent.keyboard('{ArrowLeft}');
    await waitFor(() => expect(status()).toContain('Kitchen is offline. It will use the new volume when it returns.'), WAIT);
    expect(volume('Kitchen')).not.toHaveAccessibleDescription();
  });
});

describe('The keyboard focus of the player bar', { timeout: 20_000 }, () => {
  const announced = () => within(region()).getAllByRole('status').filter((each) => each.textContent === ASK).length;
  const song = () => within(region()).getByRole('link', { name: /^(Kitchen|Garden|Deck)/ });

  // Verifies: NFR-APP-002
  it('stays in the bar when the row goes or the bar turns to another playback', async () => {
    await showBar([KITCHEN, GARDEN, DECK]);
    // Enter on the last entry left takes the row away.
    list([KITCHEN]);
    entry('Kitchen').focus();
    await userEvent.keyboard('{Enter}');
    expect(song()).toHaveFocus();
    // The other one of two ends while the focus is on an entry.
    list([KITCHEN, DECK]);
    entry('Kitchen').focus();
    list([KITCHEN]);
    expect(song()).toHaveFocus();
    // This user starts a playback on another device: the bar and the focus stay.
    const stop = within(region()).getByRole('button', { name: 'Stop playback on Kitchen' });
    stop.focus();
    list([KITCHEN, { ...GARDEN, startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' } }]);
    expect(controlled()).toBe('Playback on Kitchen');
    expect(stop).toHaveFocus();
  });

  // Verifies: NFR-APP-002, FR-PLAY-010
  it('is left alone elsewhere on the page, where the wait for a choice is announced once', async () => {
    await showBar([KITCHEN, GARDEN, DECK]);
    const elsewhere = document.body.appendChild(document.createElement('button'));
    entry('Deck').focus();
    elsewhere.focus();
    expect(announced()).toBe(0);
    list([KITCHEN, GARDEN]);
    expect(elsewhere).toHaveFocus();
    expect(announced()).toBe(1);
    await userEvent.click(entry('Garden'));
    expect(announced()).toBe(0);
    // With the focus in the bar the row takes it, and its name says the same.
    list([KITCHEN]);
    expect(within(region()).getByRole('group', { name: ASK })).toHaveFocus();
    expect(announced()).toBe(0);
    elsewhere.remove();
  });
});
