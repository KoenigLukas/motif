import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession, PlaybackSummary } from '../../api';
import { MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, WAIT } from '../../test/mockApp';
import { rememberPlay } from '../playback/playMemory';

vi.mock('../../theme/light/readCover', () => ({ readCoverPixels: () => Promise.resolve([200, 30, 30, 255]) }));

const { server, store, controls } = mockServerLifecycle('rooms');
beforeEach(() => window.localStorage.clear());

const KITCHEN = { id: MOCK_IDS.kitchenRoom, name: 'Kitchen' };
const GROUP = { kind: 'speakerGroup', id: MOCK_IDS.partySpeakerGroup } as const;
const speaker = (index: number, name: string, online = true) => ({ id: `0193a5f2-7c1e-7000-8000-00000000e10${index}`, name, online });
const LEFT = speaker(0, 'Left');
const RIGHT = speaker(1, 'Right');

/** The kitchen as the server would send it; what is left out is idle, with Use and two speakers. */
function kitchen(room: Record<string, unknown>, sessions: readonly unknown[] = []) {
  server.use(
    http.get('*/api/v1/playback/sessions', () => HttpResponse.json({ items: sessions })),
    http.get('*/api/v1/rooms/:roomId', () =>
      HttpResponse.json({
        ...KITCHEN, description: null, hasPlan: false, members: [LEFT, RIGHT], playback: { state: 'idle' }, rights: { use: true, manage: false }, ...room,
      }),
    ),
  );
  renderMotifApp(`/rooms/${KITCHEN.id}`);
}

function playback(origin: PlaybackSession['origin'], originName: string, speakers: readonly (typeof LEFT)[]) {
  const [first] = store.getPlaybackSessions();
  return {
    ...first!, origin, originName, sourceStatus: 'connected', file: undefined,
    bluetoothTrack: { title: 'A Long Way Home from the Harbour', artist: 'Mock Duo' },
    members: speakers.map((each) => ({ ...first!.members[0]!, speaker: each })),
  };
}
const summary = (origin: PlaybackSession['origin'], sessionId: string): PlaybackSummary => ({ state: 'playing', origin, sessionId });

const hero = (name: string) => screen.findByRole('region', { name }, WAIT);
const inState = async (state: string) => {
  const found = await hero('Kitchen');
  await waitFor(() => expect(found).toHaveAttribute('data-place-hero', state), WAIT);
  return found;
};
const calls = (operationId: string) => controls.getRequestLog().filter((entry) => entry.operationId === operationId);

describe('PlaceHero', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-016, FR-AUDIO-023 (own playback)
  it('is lit by its own music and controls it, and keeps the focus when it stops', async () => {
    store.reset('queue-covers');
    renderMotifApp(`/rooms/${MOCK_IDS.patioRoom}`);
    const patio = await hero('Patio');
    const user = userEvent.setup();
    expect(await within(patio).findByRole('link', { name: 'Morning Light' }, WAIT)).toHaveAttribute('href', expect.stringMatching(/^\/playback\//));
    expect(within(patio).getByText('The Mock Quartet')).toBeVisible();
    expect(patio.querySelector('[data-session-cover] img')).not.toBeNull();
    await waitFor(() => expect(patio).toHaveAttribute('data-lit'), WAIT);
    expect(within(patio).getByRole('link', { name: 'Open playback on Patio' })).toBeInTheDocument();
    expect(within(patio).getByRole('slider', { name: /^Position in/ })).toBeInTheDocument();

    await user.click(within(patio).getByRole('button', { name: 'Play next file on Patio' }));
    await waitFor(() => expect(calls('nextQueueItem')).toHaveLength(1));
    await user.click(within(patio).getByRole('button', { name: 'Stop playback on Patio' }));
    await waitFor(() => expect(patio).toHaveAttribute('data-place-hero', 'quiet'), WAIT);
    expect(within(patio).getByRole('heading', { level: 1, name: 'Patio' })).toHaveFocus();
    expect(patio).not.toHaveAttribute('data-lit');
  });

  // Verifies: FR-PLAY-007 (a guest names where its music comes from)
  it('wears the music of the playback it takes part in and leaves its controls to it', async () => {
    const session = playback(GROUP, 'Party', [LEFT, RIGHT]);
    kitchen({ playback: summary(GROUP, session.id) }, [session]);
    const found = await inState('guest');
    expect(within(found).getByRole('link', { name: 'A Long Way Home from the Harbour' })).toHaveAttribute('href', `/playback/${session.id}`);
    expect(within(found).getByRole('link', { name: 'Music from Party' })).toHaveAttribute('href', `/playback/${session.id}`);
    expect(within(found).queryByRole('button')).toBeNull();
    expect(within(found).queryByRole('slider')).toBeNull();
  });

  // Verifies: FR-PLAY-007, NFR-APP-002 (the focus stays with the place when the playback it stood on ends)
  it('keeps the focus on the name when the focused one of two playbacks elsewhere ends', async () => {
    const garden = { kind: 'speakerGroup', id: MOCK_IDS.gardenSpeakerGroup } as const;
    const party = playback(GROUP, 'Party', [LEFT]);
    const other = { ...playback(garden, 'Garden', [RIGHT]), id: MOCK_IDS.gardenSession };
    kitchen({ playback: summary(GROUP, party.id) }, [party, other]);
    const found = await inState('guest');
    const link = await within(found).findByRole('link', { name: /Garden/ });
    act(() => link.focus());
    server.use(http.get('*/api/v1/playback/sessions', () => HttpResponse.json({ items: [party] })));
    act(() => controls.emitEvent({ type: 'resource_changed', resourceType: 'playbackSession' }));
    await waitFor(() => expect(link).not.toBeInTheDocument(), WAIT);
    expect(within(found).getByRole('heading', { level: 1, name: 'Kitchen' })).toHaveFocus();
  });

  // Verifies: FR-PLAY-007, NFR-APP-002 (a second playback elsewhere takes no focus)
  it('leaves the focus on the link to a playback elsewhere when another one is added', async () => {
    const garden = { kind: 'speakerGroup', id: MOCK_IDS.gardenSpeakerGroup } as const;
    const party = playback(GROUP, 'Party', [LEFT]);
    const other = { ...playback(garden, 'Garden', [RIGHT]), id: MOCK_IDS.gardenSession };
    kitchen({ playback: summary(GROUP, party.id) }, [party]);
    const found = await inState('guest');
    const link = await within(found).findByRole('link', { name: /Party/ });
    act(() => link.focus());
    server.use(http.get('*/api/v1/playback/sessions', () => HttpResponse.json({ items: [party, other] })));
    act(() => controls.emitEvent({ type: 'resource_changed', resourceType: 'playbackSession' }));
    await within(found).findByRole('link', { name: /Garden/ }, WAIT);
    expect(within(found).getByRole('link', { name: /Party/ })).toHaveFocus();
  });

  // Verifies: FR-PLAY-007 (only some of its speakers play elsewhere)
  it('stays clear when only one of its speakers plays elsewhere', async () => {
    const session = playback(GROUP, 'Party', [LEFT]);
    kitchen({ playback: summary(GROUP, session.id) }, [session]);
    const found = await inState('guest');
    expect(within(found).queryByText('A Long Way Home from the Harbour')).toBeNull();
    expect(within(found).getByRole('link', { name: /Party/ })).toHaveAttribute('href', `/playback/${session.id}`);
    expect(found).not.toHaveAttribute('data-lit');
  });

  // Verifies: FR-PLAY-001, FR-PLAY-009 (quiet: Play, or once more what was played)
  it('offers Play while it is quiet, and what was played last once there is something', async () => {
    kitchen({});
    const found = await inState('quiet');
    expect(within(found).getByText('Quiet')).toBeVisible();
    await userEvent.setup().click(within(found).getByRole('button', { name: 'Play here: Kitchen' }));
    expect(await screen.findByRole('dialog', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-009
  it('names what this user played last and starts it again', async () => {
    rememberPlay(MOCK_IDS.annaUser, { kind: 'room', id: KITCHEN.id }, { source: 'bluetooth', name: 'Phone', savedAt: '2026-01-01T00:00:00.000Z' });
    kitchen({});
    const found = await inState('quiet');
    expect(within(found).getByText('Phone')).toBeVisible();
    expect(within(found).getByRole('button', { name: 'Play again on Kitchen: Phone' })).toBeInTheDocument();
  });

  // Verifies: FR-DISC-007, FR-PLAY-006 (offline speakers are said, not guessed)
  it('is an outline while all its speakers are off', async () => {
    kitchen({ members: [speaker(0, 'Left', false), speaker(1, 'Right', false)] });
    const found = await inState('offline');
    expect(within(found).getByText('Speakers are off')).toBeVisible();
    expect(found).toHaveAttribute('data-dim');
    expect(within(found).queryByRole('button')).toBeNull();
  });

  // Verifies: FR-PLAY-007 (Hidden origin)
  it('says only that it is in use when the music of someone else holds it', async () => {
    kitchen({ playback: { state: 'busy' } });
    const found = await inState('busy');
    expect(within(found).getByText('In use')).toBeVisible();
    expect(within(found).queryByRole('link')).toBeNull();
    expect(within(found).queryByRole('button')).toBeNull();
  });

  // Verifies: FR-ROOM-008 (an empty room offers its first speakers, once)
  it('leaves the first step of an empty room to its speakers', async () => {
    kitchen({ members: [], rights: { use: true, manage: true } });
    const found = await inState('empty');
    expect(within(found).getByText('No speakers yet')).toBeVisible();
    expect(within(found).queryByRole('button', { name: /^Play/ })).toBeNull();
    expect(screen.getAllByRole('button', { name: 'Add speakers' })).toHaveLength(1);
  });

  // Verifies: FR-PLAY-003, FR-APP-016 (a room and a group each control only their own music)
  it('controls its own playback while a group plays another song', async () => {
    store.reset('speaker-groups');
    const running = () => store.getPlaybackSessions().map(({ id }) => id);
    expect(running()).toEqual(expect.arrayContaining([MOCK_IDS.kitchenSession, MOCK_IDS.gardenSession]));
    const user = userEvent.setup();
    const { unmount } = renderMotifApp(`/rooms/${MOCK_IDS.kitchenRoom}`);
    await user.click(await within(await hero('Kitchen')).findByRole('button', { name: 'Stop playback on Kitchen' }, WAIT));
    await waitFor(() => expect(running()).not.toContain(MOCK_IDS.kitchenSession), WAIT);
    expect(running()).toContain(MOCK_IDS.gardenSession);
    unmount();
    renderMotifApp(`/speaker-groups/${MOCK_IDS.gardenSpeakerGroup}`);
    await user.click(await within(await hero('Garden')).findByRole('button', { name: 'Stop playback on Garden' }, WAIT));
    await waitFor(() => expect(running()).not.toContain(MOCK_IDS.gardenSession), WAIT);
  });

  // Verifies: FR-AUDIO-009 (one speaker's level from its row)
  it("sets one speaker's level from its row and tells a failure there", async () => {
    store.reset('playback');
    renderMotifApp(`/rooms/${KITCHEN.id}`);
    const slider = await screen.findByRole('slider', { name: /^Session volume of Kitchen/ }, WAIT);
    const before = calls('setSpeakerSessionVolume').length;
    const user = userEvent.setup();
    act(() => slider.focus());
    await user.keyboard('{ArrowUp}');
    await waitFor(() => expect(calls('setSpeakerSessionVolume').length).toBe(before + 1), WAIT);
    server.use(http.put('*/api/v1/speakers/:speakerId/session-volume', () => HttpResponse.json({ error: { code: 'node_timeout', message: 'x', details: {} } }, { status: 504 })));
    await user.keyboard('{ArrowUp}');
    expect(await within(slider.closest('li')!).findByRole('alert', undefined, WAIT)).toHaveTextContent('Kitchen');
  });
});
