import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession, PlaybackSummary } from '../../api';
import { MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, WAIT } from '../../test/mockApp';
import { rememberPlay } from '../playback/playMemory';

/** Two pictures, by the library their cover comes from: red and blue. */
vi.mock('../../theme/light/readCover', () => ({
  readCoverPixels: (url: string) => Promise.resolve(url.includes('/red/') ? [200, 30, 30, 255] : [30, 60, 200, 255]),
}));

const { server, store, controls } = mockServerLifecycle('rooms');
beforeEach(() => window.localStorage.clear());

const id = (end: string) => `0193a5f2-7c1e-7000-8000-00000000${end}`;
const SPEAKERS = ['Left', 'Right'].map((name, index) => ({ id: id(`e10${index}`), name, online: true }));
const USE = { use: true, manage: false };

interface Item {
  readonly id: string;
  readonly name: string;
  readonly members?: readonly { readonly id: string; readonly name: string; readonly online: boolean }[];
  readonly playback?: PlaybackSummary;
  readonly rights?: { readonly use: boolean; readonly manage: boolean };
}

/** The lists as the server would send them; what is left out is idle, with Use and two speakers. */
function household({ rooms = [], groups = [], sessions = [] }: { rooms?: readonly Item[]; groups?: readonly Item[]; sessions?: readonly unknown[] }) {
  const full = (items: readonly Item[]) =>
    items.map((item) => ({ description: null, hasPlan: false, members: SPEAKERS, playback: { state: 'idle' }, rights: USE, ...item }));
  server.use(
    http.get('*/api/v1/playback/sessions', () => HttpResponse.json({ items: sessions })),
    http.get('*/api/v1/rooms', () => HttpResponse.json({ items: full(rooms) })),
    http.get('*/api/v1/speaker-groups', () => HttpResponse.json({ items: full(groups) })),
    http.get('*/api/v1/speakers', () => HttpResponse.json({ items: [] })),
  );
}

function song(
  sessionId: string,
  origin: PlaybackSession['origin'],
  originName: string,
  { library = null, speakers = [] }: { library?: string | null; speakers?: readonly Item[] } = {},
) {
  const [first] = store.getPlaybackSessions();
  return {
    ...first!,
    id: sessionId,
    origin,
    originName,
    sourceStatus: 'connected',
    members: speakers.map((speaker) => ({ ...first!.members[0]!, speaker })),
    file: library === null ? undefined : {
      currentFileName: 'a.mp3', currentTitle: `Song of ${originName}`, currentPosition: 0, itemCount: 1, repeatMode: 'off' as const,
      mediaPositionMs: 0, queueRevision: 1, cover: { libraryId: library, itemId: 'cover' },
    },
    bluetoothTrack: library === null ? { title: `Song of ${originName}` } : undefined,
  };
}

const card = (name: string) => screen.findByRole('article', { name }, WAIT);
const mark = (inside: HTMLElement) => inside.querySelector('[data-icon="playing"]');
const calls = (operationId: string) => controls.getRequestLog().filter((entry) => entry.operationId === operationId);

describe('PlaceCard', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-016, FR-AUDIO-021
  it('lights every playing place by its own cover and leaves a quiet one clear', async () => {
    const [A, B, C] = [id('e001'), id('e002'), id('e003')];
    const playing = (sessionId: string, room: string): PlaybackSummary => ({ state: 'playing', sessionId, origin: { kind: 'room', id: room } });
    household({
      rooms: [
        { id: MOCK_IDS.kitchenRoom, name: 'Kitchen', playback: playing(A, MOCK_IDS.kitchenRoom) },
        { id: MOCK_IDS.patioRoom, name: 'Patio', playback: playing(B, MOCK_IDS.patioRoom) },
        { id: MOCK_IDS.studyRoom, name: 'Study', playback: playing(C, MOCK_IDS.studyRoom) },
        { id: MOCK_IDS.atticRoom, name: 'Attic' },
      ],
      sessions: [
        song(A, { kind: 'room', id: MOCK_IDS.kitchenRoom }, 'Kitchen', { library: 'red' }),
        song(B, { kind: 'room', id: MOCK_IDS.patioRoom }, 'Patio', { library: 'blue' }),
        song(C, { kind: 'room', id: MOCK_IDS.studyRoom }, 'Study'),
      ],
    });
    renderMotifApp('/rooms');
    const [kitchen, patio, study, attic] = [await card('Kitchen'), await card('Patio'), await card('Study'), await card('Attic')];
    const ground = (item: HTMLElement) => item.style.getPropertyValue('--motif-ground');
    const lit = async (name: string) => ground(await card(name));
    await waitFor(async () => expect([await lit('Kitchen'), await lit('Patio'), await lit('Study')]).not.toContain(''), WAIT);
    expect(new Set([kitchen, patio, study].map(ground)).size).toBe(3);
    expect(ground(attic)).toBe('');

    expect(within(kitchen).getByText('Song of Kitchen')).toBeVisible();
    expect(kitchen.querySelector('[data-session-cover] img')).toHaveAttribute('src', '/api/v1/libraries/red/covers/cover?size=small');
    expect(within(kitchen).getByRole('link', { name: 'Open playback on Kitchen' })).toHaveAttribute('href', `/playback/${A}`);
    // Without a cover: the hills of the place, moving while it sounds, and no mark beside them.
    expect(study.querySelector('[data-session-cover] img')).toBeNull();
    await waitFor(() => expect(study.querySelector('[data-session-cover] [data-place-hills]')).toHaveAttribute('data-active'), WAIT);
    expect(mark(study)).toBeNull();
    // The place of the player bar is highlighted already; every other one that sounds moves.
    expect(mark(kitchen)).toBeNull();
    expect(mark(patio)).toHaveAttribute('data-active');
    // The symbol stands beside the name, of a playing place and of a quiet one.
    for (const item of [kitchen, study, attic]) expect(item.querySelector('h2 a [data-symbol]')).not.toBeNull();
    expect(attic.querySelector('[data-session-cover] [data-symbol]')).toBeNull();
    expect(attic.querySelector('[data-place-hills]')).not.toHaveAttribute('data-active');
    expect(within(attic).queryByRole('link', { name: /Open playback/ })).toBeNull();
    expect(mark(attic)).toBeNull();
  });

  // Verifies: FR-PLAY-007, FR-APP-016
  it('names place, song and artist of the current file', async () => {
    store.reset('queue-covers');
    renderMotifApp('/rooms');
    const patio = await card('Patio');
    expect(await within(patio).findByText('Morning Light', undefined, WAIT)).toBeInTheDocument();
    expect(within(patio).getByText('The Mock Quartet')).toBeInTheDocument();
    expect(within(patio).getByRole('link', { name: 'Patio' })).toHaveAttribute('href', `/rooms/${MOCK_IDS.patioRoom}`);
  });

  // Verifies: FR-PLAY-007 (Song of a phone)
  it('follows the phone from song to song and says when it is gone', async () => {
    store.reset('playback');
    renderMotifApp('/rooms');
    await card('Kitchen');
    act(() => controls.setBluetoothTrack(MOCK_IDS.kitchenSession, { title: 'Glass Harbour', artist: 'Mock Duo' }));
    expect(await within(await card('Kitchen')).findByText('Glass Harbour', undefined, WAIT)).toBeInTheDocument();
    act(() => controls.setBluetoothTrack(MOCK_IDS.kitchenSession, { title: 'Paper Moons' }));
    expect(await within(await card('Kitchen')).findByText('Paper Moons', undefined, WAIT)).toBeInTheDocument();
    act(() => controls.setSessionState(MOCK_IDS.kitchenSession, { sourceStatus: 'reconnect_wait' }));
    expect(await within(await card('Kitchen')).findByText('Phone disconnected', undefined, WAIT)).toBeInTheDocument();
    expect(within(await card('Kitchen')).queryByText('Paper Moons')).toBeNull();
  });

  // Verifies: FR-APP-016 (a waiting or paused source is never shown as playing)
  it('moves its level mark only while the music sounds', async () => {
    store.reset('admin');
    for (const session of store.getPlaybackSessions()) {
      session.sourceStatus = session.id === MOCK_IDS.livingRoomSession ? 'waiting' : 'paused';
    }
    renderMotifApp('/rooms');
    const living = await card('Living room');
    expect(await within(living).findByText('Waiting for a phone', undefined, WAIT)).toBeInTheDocument();
    expect(mark(living)).toBeNull();
    const kitchen = await card('Kitchen');
    expect(within(kitchen).getByText('Paused')).toBeInTheDocument();
    // Paused without a cover: hills at rest stand for the playback, so no bars.
    expect(kitchen.querySelector('[data-place-hills]')).not.toHaveAttribute('data-active');
    expect(mark(kitchen)).toBeNull();
    expect(within(kitchen).queryByText('Playing')).toBeNull();
  });

  // Verifies: FR-PLAY-010, FR-AUDIO-017, NFR-APP-002
  it('pauses and stops only its own playback and keeps the focus on the card', async () => {
    const user = userEvent.setup();
    store.reset('queue');
    renderMotifApp('/rooms');
    await user.click(await within(await card('Patio')).findByRole('button', { name: 'Pause playback on Patio' }, WAIT));
    expect(await within(await card('Patio')).findByRole('button', { name: 'Resume playback on Patio' }, WAIT)).toBeInTheDocument();
    expect(calls('pausePlayback').length).toBe(1);
    expect(store.getPlaybackSessions().find((each) => each.id === MOCK_IDS.kitchenSession)?.sourceStatus).toBe('connected');

    await user.click(within(await card('Kitchen')).getByRole('button', { name: 'Stop playback on Kitchen' }));
    await waitFor(async () => expect(within(await card('Kitchen')).getByRole('button', { name: 'Play here: Kitchen' })).toBeInTheDocument(), WAIT);
    expect(calls('stopPlayback')).toHaveLength(1);
    expect(within(await card('Patio')).getByRole('button', { name: 'Resume playback on Patio' })).toBeInTheDocument();
    await waitFor(async () => expect(within(await card('Kitchen')).getByRole('link', { name: 'Kitchen' })).toHaveFocus());
  });

  // Verifies: FR-PLAY-002, FR-APP-016 (one busy speaker is not the whole place)
  it('says where its music comes from, and stays quiet when only one of its speakers plays', async () => {
    const [A, group] = [id('e001'), id('e200')];
    const origin = { kind: 'speakerGroup' as const, id: group };
    const playback: PlaybackSummary = { state: 'playing', sessionId: A, origin };
    const [left] = SPEAKERS;
    household({
      rooms: [
        { id: MOCK_IDS.kitchenRoom, name: 'Kitchen', members: [left!], playback },
        { id: MOCK_IDS.patioRoom, name: 'Patio', playback },
      ],
      groups: [{ id: group, name: 'Downstairs', members: [left!], playback }],
      sessions: [song(A, origin, 'Downstairs', { library: 'red', speakers: [left!] })],
    });
    renderMotifApp('/rooms');
    const kitchen = await card('Kitchen');
    expect(within(kitchen).getByRole('link', { name: 'Music from Downstairs' })).toHaveAttribute('href', `/playback/${A}`);
    expect(mark(kitchen)).toHaveAttribute('data-active');
    expect(within(kitchen).getByText('Song of Downstairs')).toBeInTheDocument();

    const patio = await card('Patio');
    expect(within(patio).getByRole('link', { name: '1 of 2 speakers plays with Downstairs' })).toBeInTheDocument();
    expect(mark(patio)).toBeNull();
    expect(patio).not.toHaveAttribute('data-lit');
    expect(within(patio).queryByText('Song of Downstairs')).toBeNull();
    // The buttons of the playback are on its own card; a place that plays only in part can still start one.
    expect(within(kitchen).queryByRole('button')).toBeNull();
    expect(within(patio).getAllByRole('button')).toEqual([within(patio).getByRole('button', { name: 'Play here: Patio' })]);
    expect(within(await card('Downstairs')).getByRole('button', { name: 'Stop playback on Downstairs' })).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-002, FR-APP-016, FR-PLAY-007
  it('names every playback that holds one of its speakers, each with its place and its song', async () => {
    const [A, B] = [id('e001'), id('e002')];
    const [left, right] = SPEAKERS;
    const room = (roomId: string) => ({ kind: 'room' as const, id: roomId });
    const playback = (sessionId: string, roomId: string): PlaybackSummary => ({ state: 'playing', sessionId, origin: room(roomId) });
    household({
      rooms: [
        { id: MOCK_IDS.kitchenRoom, name: 'Kitchen', members: [left!], playback: playback(A, MOCK_IDS.kitchenRoom) },
        { id: MOCK_IDS.patioRoom, name: 'Patio', members: [right!], playback: playback(B, MOCK_IDS.patioRoom) },
      ],
      groups: [{ id: id('e200'), name: 'Downstairs', playback: playback(A, MOCK_IDS.kitchenRoom) }],
      sessions: [
        song(A, room(MOCK_IDS.kitchenRoom), 'Kitchen', { library: 'red', speakers: [left!] }),
        song(B, room(MOCK_IDS.patioRoom), 'Patio', { library: 'blue', speakers: [right!] }),
      ],
    });
    renderMotifApp('/rooms');
    const group = await card('Downstairs');
    expect(within(group).getByRole('link', { name: 'Kitchen: Song of Kitchen' })).toHaveAttribute('href', `/playback/${A}`);
    expect(within(group).getByRole('link', { name: 'Patio: Song of Patio' })).toHaveAttribute('href', `/playback/${B}`);
    expect(group).not.toHaveAttribute('data-lit');
    expect(within(group).getAllByRole('button')).toEqual([within(group).getByRole('button', { name: 'Play here: Downstairs' })]);
  });

  // Verifies: FR-PLAY-002, FR-APP-003, FR-APP-016
  it('names the one reason why a quiet place cannot play, and only what is out of the ordinary', async () => {
    const off = SPEAKERS.map((speaker) => ({ ...speaker, online: false }));
    household({
      rooms: [
        { id: id('e301'), name: 'Off', members: off },
        { id: id('e302'), name: 'Half', members: [SPEAKERS[0]!, off[1]!] },
        { id: id('e303'), name: 'Busy', playback: { state: 'busy' } },
        { id: id('e304'), name: 'Bare', members: [] },
        { id: id('e305'), name: 'Mine', members: [], rights: { use: true, manage: true } },
        { id: id('e306'), name: 'Manage only', rights: { use: false, manage: true } },
      ],
    });
    renderMotifApp('/rooms');
    expect(within(await card('Off')).getByText('Speakers are off')).toBeInTheDocument();
    expect(await card('Off')).toHaveAttribute('data-dim');
    expect(within(await card('Half')).getByText('1 of 2 offline')).toBeInTheDocument();
    expect(within(await card('Half')).getByRole('button', { name: 'Play here: Half' })).toBeInTheDocument();
    expect(within(await card('Busy')).getByText('In use')).toBeInTheDocument();
    expect(within(await card('Bare')).getByText('No speakers yet')).toBeInTheDocument();
    expect(within(await card('Mine')).getByRole('button', { name: 'Add speakers' })).toBeInTheDocument();
    for (const name of ['Off', 'Busy', 'Bare', 'Manage only']) expect(within(await card(name)).queryByRole('button')).toBeNull();
  });

  // Verifies: FR-APP-003 (no control without Use, also while it plays)
  it('gives a playing place without the right to use it no control', async () => {
    const A = id('e001');
    const origin = { kind: 'room' as const, id: MOCK_IDS.kitchenRoom };
    household({
      rooms: [{ id: MOCK_IDS.kitchenRoom, name: 'Kitchen', playback: { state: 'playing', sessionId: A, origin }, rights: { use: false, manage: true } }],
      sessions: [song(A, origin, 'Kitchen', { library: 'red', speakers: SPEAKERS })],
    });
    renderMotifApp('/rooms');
    const kitchen = await card('Kitchen');
    expect(within(kitchen).getByText('Song of Kitchen')).toBeInTheDocument();
    expect(within(kitchen).queryByRole('button')).toBeNull();
    expect(within(kitchen).queryByRole('slider')).toBeNull();
  });

  // Verifies: FR-PLAY-001, FR-PLAY-009
  it('shows what was played last and plays it again with one press', async () => {
    const user = userEvent.setup();
    rememberPlay(MOCK_IDS.annaUser, { kind: 'room', id: MOCK_IDS.atticRoom }, {
      source: 'bluetooth', name: 'Phone', savedAt: '2026-01-01T00:00:00.000Z',
    });
    store.reset('rooms');
    store.endPlaybackSession(MOCK_IDS.kitchenSession);
    renderMotifApp('/rooms');
    const attic = await card('Attic');
    expect(within(attic).getByText('Phone')).toBeInTheDocument();
    // Nothing plays: the place played last comes first.
    expect(screen.getAllByRole('article')[0]).toHaveAccessibleName('Attic');
    await user.click(within(attic).getByRole('button', { name: 'Play again on Attic: Phone' }));
    const dialog = await screen.findByRole('dialog', undefined, WAIT);
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Start playback' })).toHaveFocus(), WAIT);
  });

  // Verifies: FR-ROOM-008, FR-GRP-003, FR-APP-002
  it.each([
    ['room', 'Study', 'rooms', 'Attic lamp'],
    ['speaker group', 'Party', 'speaker-groups', 'Deck'],
  ] as const)('adds speakers to an empty %s from its card', async (_kind, name, scenario, speaker) => {
    const user = userEvent.setup();
    store.reset(scenario);
    if (scenario === 'speaker-groups') store.speakerGroups.find((group) => group.name === name)!.memberIds = [];
    renderMotifApp('/rooms');
    await user.click(await within(await card(name)).findByRole('button', { name: 'Add speakers' }, WAIT));
    const dialog = await screen.findByRole('dialog', undefined, WAIT);
    await user.click(await within(dialog).findByRole('checkbox', { name: new RegExp(speaker) }, WAIT));
    await user.click(within(dialog).getByRole('button', { name: `Add ${speaker}` }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    await waitFor(async () => expect(within(await card(name)).queryByRole('button', { name: 'Add speakers' })).toBeNull(), WAIT);
    await waitFor(async () => expect(within(await card(name)).getByRole('link', { name })).toHaveFocus(), WAIT);
  });
});
