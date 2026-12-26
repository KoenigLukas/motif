import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useLayoutEffect, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../../../api';
import {
  DECK_WAITING_SESSION,
  GARDEN_PLAYBACK_SESSION,
  KITCHEN_PLAYBACK_SESSION,
  MOCK_IDS,
} from '../../../mock/scenarios';
import { useSession } from '../../../session/SessionContext';
import { PlaybackBar } from '../../../shell';
import { latestLocation, mockServerLifecycle, renderMotifApp, renderPage, testRouter, WAIT } from '../../../test/mockApp';
import { PlaybackChoiceProvider, useChosenPlayback, useSwitchPlayback } from './ChosenPlayback';

// JSDOM draws no images: one flat colour per cover, told by its URL.
vi.mock('../../../theme/light/readCover', () => ({
  readCoverPixels: (url: string) =>
    Promise.resolve(Uint8ClampedArray.from({ length: 32 * 32 * 4 }, (_, i) => (url.includes('red') ? [200, 30, 30, 255] : url.includes('green') ? [30, 170, 60, 255] : [30, 60, 200, 255])[i % 4]!)),
}));

mockServerLifecycle('playback');

const playing = (session: PlaybackSession, minute: number, itemId: string): PlaybackSession => ({
  ...session,
  startedAt: `2026-12-23T10:0${minute}:00Z`,
  startedBy: { id: MOCK_IDS.lenaUser, username: 'Lena' },
  file: {
    queueRevision: 1,
    currentPosition: 0,
    itemCount: 3,
    currentFileName: `${itemId}.mp3`,
    repeatMode: 'off',
    cover: { libraryId: MOCK_IDS.patioRoom, itemId },
  } as NonNullable<PlaybackSession['file']>,
});
const KITCHEN = playing(KITCHEN_PLAYBACK_SESSION, 1, 'red');
const GARDEN = playing(GARDEN_PLAYBACK_SESSION, 2, 'green');
const DECK = playing(DECK_WAITING_SESSION, 3, 'blue');
const PATIO: PlaybackSession = { ...playing(GARDEN_PLAYBACK_SESSION, 4, 'red'), id: MOCK_IDS.patioRoom, originName: 'Patio' };

let list: (sessions: readonly PlaybackSession[]) => void = () => undefined;
let showPage: (shown: boolean) => void = () => undefined;

/** A page as the ones to come: it names the chosen playback and switches between all. */
function Page({ sessions }: { readonly sessions: readonly PlaybackSession[] }) {
  const { chosen } = useChosenPlayback();
  const switchTo = useSwitchPlayback();
  return (
    <div data-testid="page">
      <h1>{chosen?.originName ?? 'nothing'}</h1>
      {sessions.map((session) => (
        <button key={session.id} type="button" onClick={() => switchTo(session.id)}>{`To ${session.originName}`}</button>
      ))}
      {/* A start in this tab: its answer comes before the list has the playback. */}
      <button type="button" onClick={() => switchTo(PATIO.id)}>Start Patio</button>
    </div>
  );
}

function House() {
  const { me } = useSession();
  const [sessions, setSessions] = useState<readonly PlaybackSession[]>([KITCHEN, GARDEN, DECK]);
  const [page, setPage] = useState(true);
  useLayoutEffect(() => {
    list = (next) => act(() => setSessions(next));
    showPage = (next) => act(() => setPage(next));
  }, []);
  return (
    <PlaybackChoiceProvider sessions={sessions} userId={me?.id}>
      {page ? <Page sessions={sessions} /> : null}
      <PlaybackBar sessions={sessions} />
    </PlaybackChoiceProvider>
  );
}

async function showHouse(path = '/x') {
  renderPage(path, { '*': <House /> }, { track: true });
  await screen.findByTestId('page', undefined, WAIT);
}

const shown = () => screen.getByRole('heading', { level: 1 }).textContent;
const region = () => screen.getByRole('region', { name: 'Now playing' });
const controlled = () => within(region()).queryByRole('group', { name: /^Playback on / })?.getAttribute('aria-label') ?? null;
const entry = (name: string) => within(region()).getByRole('button', { name: new RegExp(`^${name}: `) });
const barLight = () => region().style.getPropertyValue('--motif-ground');
const press = (name: string) => userEvent.click(screen.getByRole('button', { name }));

afterEach(() => sessionStorage.clear());

describe('The chosen playback', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-016, FR-PLAY-010
  it('is the same on the page, in the bar and in the light of the bar, whichever of them switched', async () => {
    await showHouse();
    expect(shown()).toBe('Deck');
    await waitFor(() => expect(barLight()).not.toBe(''), WAIT);
    const deckLight = barLight();

    await press('To Kitchen');
    expect(shown()).toBe('Kitchen');
    expect(controlled()).toBe('Playback on Kitchen');
    await waitFor(() => expect(barLight()).not.toBe(deckLight), WAIT);
    const kitchenLight = barLight();

    await userEvent.click(entry('Garden'));
    expect(shown()).toBe('Garden');
    expect(controlled()).toBe('Playback on Garden');
    await waitFor(() => expect([deckLight, kitchenLight]).not.toContain(barLight()), WAIT);
  });

  // Verifies: FR-PLAY-010
  it('outlives the page and never jumps when the chosen one ends', async () => {
    await showHouse();
    await press('To Garden');
    showPage(false);
    showPage(true);
    expect(shown()).toBe('Garden');
    list([KITCHEN, DECK]);
    expect(shown()).toBe('nothing');
    expect(barLight()).toBe('');
    // A playback of somebody else is no choice either.
    list([KITCHEN, DECK, { ...GARDEN, id: MOCK_IDS.patioRoom, startedBy: null }]);
    expect(shown()).toBe('nothing');
    await press('To Kitchen');
    expect(shown()).toBe('Kitchen');
  });

  // Verifies: FR-PLAY-010, FR-PLAY-001
  it('turns to what this tab started once it is listed, and waits for nothing that never is', async () => {
    await showHouse();
    await press('To Kitchen');
    await press('Start Patio');
    expect(shown()).toBe('Kitchen');
    list([KITCHEN, GARDEN]);
    expect(shown()).toBe('Kitchen');
    list([KITCHEN, GARDEN, PATIO]);
    expect(shown()).toBe('Patio');
    expect(controlled()).toBe('Playback on Patio');
    // It ends, and is no choice when it comes back; a start that is never listed leaves the bar to the user.
    list([KITCHEN, GARDEN]);
    expect(shown()).toBe('nothing');
    await press('Start Patio');
    list([KITCHEN, DECK]);
    expect(shown()).toBe('nothing');
    await press('To Kitchen');
    expect(shown()).toBe('Kitchen');
    list([]);
    list([DECK]);
    expect(shown()).toBe('Deck');
  });

  // Verifies: FR-PLAY-010, NFR-APP-002
  it('follows the address of a playback, which a switch replaces, and leaves /playback as it is', async () => {
    await showHouse(`/playback/${KITCHEN.id}`);
    expect(shown()).toBe('Kitchen');
    expect(screen.queryByRole('region', { name: 'Now playing' })).toBeNull();
    await press('To Garden');
    await waitFor(() => expect(latestLocation()).toMatchObject({ pathname: `/playback/${GARDEN.id}`, navigationType: 'REPLACE' }));
    expect(shown()).toBe('Garden');

    await act(() => testRouter().navigate('/playback'));
    expect(shown()).toBe('Garden');
    await press('To Deck');
    expect(shown()).toBe('Deck');
    expect(latestLocation()).toMatchObject({ pathname: '/playback', navigationType: 'PUSH' });
  });
});

describe('The addresses of Playing in the app', { timeout: 20_000 }, () => {
  // Verifies: NFR-APP-002, FR-APP-013
  it('keeps the focus on what switched between two playbacks, while the title follows', async () => {
    renderMotifApp(`/playback/${MOCK_IDS.kitchenSession}`, { scenario: 'playback-several' });
    await waitFor(() => expect(document.title).toBe('Playback on Kitchen - motif'), WAIT);
    // The control of the page that switches stays where it is; here an entry of the navigation stands for it.
    const control = within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: /^Playing/ });
    control.focus();
    await act(() => testRouter().navigate(`/playback/${MOCK_IDS.deckSession}`, { replace: true }));
    await waitFor(() => expect(document.title).toBe('Playback on Deck - motif'), WAIT);
    expect(control).toHaveFocus();
    // Without a control left to hold it, the focus goes to the heading.
    control.blur();
    await act(() => testRouter().navigate(`/playback/${MOCK_IDS.kitchenSession}`, { replace: true }));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: /Kitchen/ })).toHaveFocus(), WAIT);
    await act(() => testRouter().navigate('/playback'));
    // The page without an ID shows the same playback, so it has the same title.
    await waitFor(() => expect(testRouter().state.location.pathname).toBe('/playback'), WAIT);
    await waitFor(() => expect(document.title).toBe('Playback on Kitchen - motif'), WAIT);
  });

  // Verifies: FR-APP-002
  it('leads from the list address of speaker groups to Home and keeps the address of one group', async () => {
    renderMotifApp('/speaker-groups', { scenario: 'speaker-groups', track: true });
    await screen.findByRole('heading', { level: 1, name: 'Home' }, WAIT);
    expect(latestLocation()).toMatchObject({ pathname: '/rooms', navigationType: 'REPLACE' });
    await act(() => testRouter().navigate(`/speaker-groups/${MOCK_IDS.partySpeakerGroup}`));
    await screen.findByRole('heading', { level: 1, name: 'Party' }, WAIT);
    expect(latestLocation().pathname).toBe(`/speaker-groups/${MOCK_IDS.partySpeakerGroup}`);
  });
});
