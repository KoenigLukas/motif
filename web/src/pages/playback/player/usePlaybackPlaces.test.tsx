import { act, waitFor } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { useEffect, useState } from 'react';
import { describe, expect, it } from 'vitest';
import type { MemberStopResult, PlaybackSession } from '../../../api';
import { MOCK_IDS } from '../../../mock/scenarios';
import { useSession } from '../../../session/SessionContext';
import { mockServerLifecycle, renderPage, WAIT } from '../../../test/mockApp';
import type { PlaceRow } from './playbackPlaces';
import { usePlaybackPlaces, type PlaybackPlaces } from './usePlaybackPlaces';

/** The bodies of the writes the hook sent, in their order. */
const writes: unknown[] = [];
/** The hook of the mounted component; null until it has rendered, so no test reads the one before it. */
let places: PlaybackPlaces | null = null;
const events: string[] = [];
const { server, store, controls } = mockServerLifecycle('queue', {
  beforeAll: (harness) =>
    harness.server.events.on('request:start', ({ request }) => {
      if (request.method === 'POST' && request.url.includes('/targets')) void request.clone().json().then((body) => writes.push(body));
    }),
  afterEach: () => {
    writes.length = 0;
    events.length = 0;
    places = null;
  },
});

function Places({ first }: { readonly first: PlaybackSession }) {
  const [session, setSession] = useState(first);
  const { api } = useSession();
  const result = usePlaybackPlaces({
    session,
    onChanged: async () => {
      const now = await api!.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId: first.id } } });
      if (now.data) setSession(now.data);
    },
    onHandedOver: () => events.push('handedOver'),
    onSessionGone: () => events.push('gone'),
    onUnreleased: (members: readonly MemberStopResult[]) => events.push(...members.map((member) => member.result)),
  });
  useEffect(() => {
    places = result;
  });
  return null;
}

function Page({ room }: { readonly room: string }) {
  const { sessions } = useSession();
  const first = sessions.find(({ origin }) => origin.id === room);
  return first ? <Places first={first} /> : null;
}

const hook = () => places!;
const row = (id: string) => places?.rows.find((candidate) => candidate.id === id) as PlaceRow;

/** The places of the playback started on `room`: the Kitchen's from a phone, the Patio's from a file. */
async function open(room: string) {
  renderPage('/playing', { '/playing': <Page room={room} /> }, { scenario: 'queue' });
  await waitFor(() => expect(row(MOCK_IDS.patioRoom)).toBeDefined(), WAIT);
}

const press = (id: string) => act(async () => hook().toggle(row(id)));
const patio = () => store.playback.sessionOfOrigin({ kind: 'room', id: MOCK_IDS.patioRoom });
const target = { kind: 'room', id: MOCK_IDS.patioRoom };
const refusal = (code: string, status: number, details?: object) =>
  HttpResponse.json({ error: { code, message: 'Refused.', ...(details ? { details } : {}) } }, { status });

describe('usePlaybackPlaces', { timeout: 30_000 }, () => {
  // Verifies: FR-PLAY-013, FR-PLAY-005
  it('asks before a takeover and repeats the request with takeOver for the playbacks it named', async () => {
    await open(MOCK_IDS.kitchenRoom);
    expect(row(MOCK_IDS.patioRoom).state.kind).toBe('elsewhere');
    await press(MOCK_IDS.patioRoom);
    await waitFor(() => expect(hook().question?.playbacks.map(({ outcome }) => outcome)).toEqual(['ends']), WAIT);
    await act(async () => hook().cancel());
    expect(hook().question).toBeNull();
    expect(patio()).toBeDefined();
    await press(MOCK_IDS.patioRoom);
    await waitFor(() => expect(hook().question).not.toBeNull(), WAIT);
    const named = patio()!.id;
    await act(async () => hook().confirm());
    await waitFor(() => expect(row(MOCK_IDS.patioRoom).action).toBe('remove'), WAIT);
    const asked = { target, takeOver: false };
    expect(writes).toEqual([asked, asked, { target, takeOver: true, takeOverSessionIds: [named] }]);
    expect(patio()).toBeUndefined();
    expect(hook().errors.size).toBe(0);
  });

  // Verifies: FR-PLAY-013
  it('asks again when a confirmed takeover is refused, instead of taking more than was named', async () => {
    await open(MOCK_IDS.kitchenRoom);
    await press(MOCK_IDS.patioRoom);
    await waitFor(() => expect(hook().question).not.toBeNull(), WAIT);
    const other = patio()!.id;
    writes.length = 0;
    server.use(
      http.post('*/targets', () => refusal('speaker_busy', 409, { speakerIds: [MOCK_IDS.deckSpeaker], sessionIds: [other] }), { once: true }),
    );
    await act(async () => hook().confirm());
    await waitFor(() => expect(hook().question?.playbacks.map(({ outcome }) => outcome)).toEqual(['ends']), WAIT);
    expect(writes).toEqual([{ target, takeOver: true, takeOverSessionIds: [other] }]);
    expect(patio()).toBeDefined();
  });

  // Verifies: FR-PLAY-013, FR-PLAY-007
  it('does not ask when the refusal names no playback, and says the place is in use', async () => {
    await open(MOCK_IDS.kitchenRoom);
    server.use(http.post('*/targets', () => refusal('speaker_busy', 409, { speakerIds: [MOCK_IDS.deckSpeaker] })));
    await press(MOCK_IDS.patioRoom);
    await waitFor(() => expect(hook().errors.get(row(MOCK_IDS.patioRoom).key)).toEqual({ kind: 'inUse' }), WAIT);
    expect(hook().question).toBeNull();
    expect(hook().pending).toBeNull();
  });

  // Verifies: FR-PLAY-013
  it('reports once that the playback went to a place without Use, and the speaker that did not confirm', async () => {
    await open(MOCK_IDS.patioRoom);
    server.use(http.post('*/targets', () => refusal('not_found', 404)));
    // A place that has gone: the playback is read again and is still there.
    await press(MOCK_IDS.atticRoom);
    await waitFor(() => expect(hook().errors.get(row(MOCK_IDS.atticRoom).key)).toMatchObject({ kind: 'failed' }), WAIT);
    expect(events).toEqual([]);
    // No such playback either: its owner is told, and the row says nothing.
    server.use(http.get('*/playback/sessions/:sessionId', () => refusal('not_found', 404)));
    await press(MOCK_IDS.atticRoom);
    await waitFor(() => expect(events.splice(0)).toEqual(['gone']), WAIT);
    expect(hook().errors.size).toBe(0);
    // The one speaker is the last place: a second one has to be there before the first can be taken out.
    server.resetHandlers();
    await press(MOCK_IDS.atticRoom);
    await waitFor(() => expect(row(MOCK_IDS.patioRoom).blocked).toBeNull(), WAIT);
    server.use(
      http.post('*/targets/remove', () =>
        HttpResponse.json({ session: null, members: [{ speakerId: MOCK_IDS.deckSpeaker, result: 'unconfirmed' }] }),
      ),
    );
    await press(MOCK_IDS.patioRoom);
    await waitFor(() => expect(events).toEqual(['unconfirmed', 'handedOver']), WAIT);
    await waitFor(() => expect(hook().rows.every((candidate) => candidate.action === null)).toBe(true), WAIT);
  });

  // Verifies: FR-PLAY-013, FR-APP-006
  it('drops the question and the error of a row once the row shows something else', async () => {
    await open(MOCK_IDS.kitchenRoom);
    server.use(http.post('*/targets', () => refusal('internal', 500)));
    await press(MOCK_IDS.atticRoom);
    await waitFor(() => expect(hook().errors.size).toBe(1), WAIT);
    server.resetHandlers();
    await press(MOCK_IDS.patioRoom);
    await waitFor(() => expect(hook().question).not.toBeNull(), WAIT);
    expect(hook().errors.size).toBe(1);
    act(() => controls.setSpeakerOnline(MOCK_IDS.atticLampSpeaker, false));
    await waitFor(() => expect(hook().errors.size).toBe(0), WAIT);
    act(() => controls.setSpeakerOnline(MOCK_IDS.deckSpeaker, false));
    await waitFor(() => expect(hook().question).toBeNull(), WAIT);
    act(() => controls.setSpeakerOnline(MOCK_IDS.deckSpeaker, true));
    await waitFor(() => expect(row(MOCK_IDS.patioRoom).action).toBe('add'), WAIT);
    expect(hook().question).toBeNull();
  });
});
