import { describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../api';
import { assertContractFetchResponse, prepareContractValidator } from './contractValidator';
import { KITCHEN_PLAYBACK_SESSION, MOCK_IDS } from './scenarios';
import { mockServerLifecycle } from '../test/mockApp';

const { store, controls } = mockServerLifecycle('playback-cover', {
  beforeAll: () => prepareContractValidator(),
});

const KITCHEN = MOCK_IDS.kitchenSession;
const BASE = `http://localhost:3000/api/v1/playback/sessions/${KITCHEN}`;
const ALL = ['pause', 'resume', 'next', 'previous'];
const OPERATIONS = {
  pause: 'pausePlayback',
  resume: 'resumePlayback',
  next: 'nextQueueItem',
  previous: 'previousQueueItem',
} as const;

async function read(): Promise<PlaybackSession> {
  const response = await fetch(BASE);
  return (await assertContractFetchResponse('getPlaybackSession', response)) as PlaybackSession;
}

/** A control with the session's present incarnation unless the body names another. */
async function control(action: keyof typeof OPERATIONS, body: Record<string, unknown> = {}) {
  const incarnation = store.playback.find(KITCHEN)?.incarnation ?? 0;
  const response = await fetch(`${BASE}/${action}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ incarnation, ...body }),
  });
  const answer = (await assertContractFetchResponse(OPERATIONS[action], response)) as PlaybackSession & {
    error?: { code: string; details?: unknown };
  };
  return { status: response.status, code: answer.error?.code, answer };
}

const cover = (coverId: string, headers?: Record<string, string>) => fetch(`${BASE}/covers/${coverId}`, { headers });

const eventually = (check: () => Promise<void>) => vi.waitFor(check, { timeout: 2_000, interval: 10 });

describe('mock phone of a Bluetooth session', () => {
  // Verifies: FR-AUDIO-023 (the controls a session takes)
  it('lists the controls of a file session and of a connected phone only', async () => {
    const controlsOf = async (id: string) => {
      const response = await fetch(`http://localhost:3000/api/v1/playback/sessions/${id}`);
      return ((await assertContractFetchResponse('getPlaybackSession', response)) as PlaybackSession).controls;
    };
    expect(await controlsOf(KITCHEN)).toEqual(ALL);
    controls.setBluetoothPhone(KITCHEN, { controls: ['next', 'pause'] });
    expect(await controlsOf(KITCHEN)).toEqual(['pause', 'next']);
    for (const sourceStatus of ['waiting', 'reconnect_wait', 'source_error'] as const) {
      controls.setSessionState(KITCHEN, { sourceStatus });
      expect(await controlsOf(KITCHEN)).toEqual([]);
    }
    controls.setSessionState(KITCHEN, { sourceStatus: 'connected', lifecycle: 'stopping' });
    expect(await controlsOf(KITCHEN)).toEqual([]);

    store.reset('queue-paused');
    expect(await controlsOf(MOCK_IDS.patioFileSession)).toEqual(ALL);
  });

  // Verifies: FR-AUDIO-023 (the cover of the song a phone plays)
  it('serves the cover after the title and drops it with the next song', async () => {
    controls.setBluetoothTrack(KITCHEN, { title: 'Paper Moons' });
    expect((await read()).bluetoothTrack).toEqual({ title: 'Paper Moons' });
    const { incarnation } = await read();
    expect(controls.setBluetoothCover(KITCHEN)).toBe(true);
    const session = await read();
    const coverId = session.bluetoothTrack!.coverId!;
    expect(session.incarnation).toBe(incarnation);

    const image = await cover(coverId);
    await assertContractFetchResponse('getSessionCover', image.clone());
    expect(image.status).toBe(200);
    expect(image.headers.get('Content-Type')).toBe('image/png');
    expect(image.headers.get('Cache-Control')).toBe('private, max-age=300');
    expect(image.headers.get('X-Content-Type-Options')).toBe('nosniff');
    expect([...new Uint8Array(await image.arrayBuffer()).slice(0, 4)]).toEqual([0x89, 0x50, 0x4e, 0x47]);
    expect((await cover(coverId, { 'If-None-Match': image.headers.get('ETag')! })).status).toBe(304);

    controls.setBluetoothTrack(KITCHEN, { title: 'Glass Harbour' });
    expect((await read()).bluetoothTrack).toEqual({ title: 'Glass Harbour' });
    expect((await cover(coverId)).status).toBe(404);
  });

  // Verifies: FR-AUDIO-023 (a late cover never shows with another song)
  it('refuses the late cover of the song before and takes one for the current song', async () => {
    const before = controls.setBluetoothTrack(KITCHEN, { title: 'Paper Moons' });
    controls.setBluetoothTrack(KITCHEN, { title: 'Glass Harbour' });
    expect(controls.setBluetoothCover(KITCHEN, { trackId: before })).toBe(false);
    expect((await read()).bluetoothTrack).toEqual({ title: 'Glass Harbour' });
    expect(controls.setBluetoothCover(KITCHEN, { picture: 'jpeg' })).toBe(true);
    const image = await cover((await read()).bluetoothTrack!.coverId!);
    expect(image.headers.get('Content-Type')).toBe('image/jpeg');
  });

  // Verifies: FR-AUDIO-023 (pause and resume through the phone), IR-AUDIO-003
  it('answers pause and resume with the session as read, then follows the phone', async () => {
    const { incarnation } = KITCHEN_PLAYBACK_SESSION;
    const paused = await control('pause');
    expect(paused.status).toBe(200);
    expect(paused.answer.sourceStatus).toBe('connected');
    await eventually(async () => expect((await read()).sourceStatus).toBe('paused'));
    const session = await read();
    expect(session.incarnation).toBeGreaterThan(incarnation);
    expect(session.sourceDeadlineAt).toBeNull();
    // The song and cover stay, and a repeated pause changes nothing.
    expect(session.bluetoothTrack?.coverId).toBe(MOCK_IDS.kitchenCover);
    expect((await control('pause')).answer.incarnation).toBe(session.incarnation);

    expect((await control('resume')).answer.sourceStatus).toBe('paused');
    await eventually(async () => expect((await read()).sourceStatus).toBe('connected'));
  });

  // Verifies: FR-AUDIO-023 (next and previous through the phone)
  it.each([
    [true, 'with its cover'],
    [false, 'without a cover'],
  ])('skips to a new song (cover %s): %s', async (covers) => {
    controls.setBluetoothPhone(KITCHEN, { covers, coverDelayMs: 0 });
    const next = await control('next');
    expect(next.status).toBe(200);
    expect(next.answer.bluetoothTrack?.title).toBe('Glass Harbour');
    await eventually(async () => {
      const track = (await read()).bluetoothTrack;
      expect(track?.title).toBe('Mock song 2');
      expect(track?.coverId !== undefined).toBe(covers);
    });
    expect((await cover(MOCK_IDS.kitchenCover)).status).toBe(404);
    const song = (await read()).bluetoothTrack;
    expect((await control('previous')).status).toBe(200);
    expect((await read()).bluetoothTrack).toEqual(song);
  });

  // Verifies: FR-AUDIO-023 (refusals in the server's order), IR-AUDIO-003
  it('refuses in order: queue revision, lifecycle, incarnation, then the phone', async () => {
    controls.setBluetoothPhone(KITCHEN, { controls: ['pause'] });
    expect(await control('next', { queueRevision: 1, incarnation: 99 })).toMatchObject({
      status: 400,
      code: 'validation_failed',
      answer: { error: { details: { fields: [{ field: '/queueRevision', problem: 'not_allowed' }] } } },
    });
    expect(await control('next', { incarnation: 99 })).toMatchObject({ status: 409, code: 'stale_incarnation' });
    expect(await control('next')).toMatchObject({ status: 409, code: 'control_unavailable' });
    controls.setSessionState(KITCHEN, { sourceStatus: 'waiting' });
    expect(await control('pause')).toMatchObject({ status: 409, code: 'control_unavailable' });
    controls.setSessionState(KITCHEN, { lifecycle: 'stopping' });
    expect(await control('pause', { incarnation: 99 })).toMatchObject({ status: 409, code: 'session_not_active' });
  });

  // Verifies: FR-AUDIO-023 (a phone that does not react)
  it('answers 504 for a silent phone without a change, and 200 for previous', async () => {
    controls.setBluetoothPhone(KITCHEN, { mode: 'silent', timeoutMs: 10 });
    const before = await read();
    for (const action of ['pause', 'next'] as const) {
      expect(await control(action)).toMatchObject({ status: 504, code: 'phone_no_response' });
    }
    expect((await control('previous')).status).toBe(200);
    expect(await read()).toEqual(before);
  });

  // Verifies: FR-AUDIO-016, FR-AUDIO-023 (a disconnect while paused starts the grace)
  it('keeps the grace and the reconnect for a phone paused on the phone', async () => {
    controls.setBluetoothPlayback(KITCHEN, 'paused');
    expect((await read()).sourceStatus).toBe('paused');
    controls.setSessionState(KITCHEN, { sourceStatus: 'reconnect_wait' });
    const lost = await read();
    expect(lost).toMatchObject({ sourceStatus: 'reconnect_wait', controls: [] });
    expect(lost.sourceDeadlineAt).not.toBeNull();
    expect(lost).not.toHaveProperty('bluetoothTrack');
    expect((await cover(MOCK_IDS.kitchenCover)).status).toBe(404);
    controls.setSessionState(KITCHEN, { sourceStatus: 'connected' });
    expect(await read()).toMatchObject({ sourceStatus: 'connected', sourceDeadlineAt: null, controls: ALL });
  });

  // Verifies: FR-PLAY-007, FR-APP-016 (cover and controls need Use on the origin)
  it('answers 404 for the cover and a control without Use on the origin', async () => {
    store.reset('queue-origin-only');
    controls.setBluetoothTrack(KITCHEN, { title: 'Paper Moons' });
    controls.setBluetoothCover(KITCHEN);
    const coverId = store.playback.find(KITCHEN)!.bluetoothTrack!.coverId!;
    expect((await cover(coverId)).status).toBe(404);
    expect((await control('pause')).status).toBe(404);
  });

  // Verifies: FR-AUDIO-023 (the cover ends with the playback)
  it('removes the cover when the playback ends', async () => {
    expect((await cover(MOCK_IDS.kitchenCover)).status).toBe(200);
    controls.endPlaybackSession(KITCHEN);
    expect((await cover(MOCK_IDS.kitchenCover)).status).toBe(404);
  });
});

describe('mock remembered phones', () => {
  async function startOnDeck(): Promise<string> {
    const response = await fetch('http://localhost:3000/api/v1/playback/sessions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target: { kind: 'speaker', id: MOCK_IDS.deckSpeaker }, source: { kind: 'bluetooth' } }),
    });
    return ((await assertContractFetchResponse('startPlayback', response)) as PlaybackSession).id;
  }
  const phones = () => store.getWorld().phonesOf(MOCK_IDS.annaUser);

  // Verifies: FR-AUDIO-024
  it('remembers a paired phone for the starter and connects it by itself at their next start', async () => {
    const first = await startOnDeck();
    expect(phones()).toEqual([]);
    controls.requestBluetoothPairing(first);
    store.playback.answerPairing(store.playback.find(first)!, true);
    controls.setSessionState(first, { sourceStatus: 'connected' });
    expect(phones().map((phone) => [phone.speakerId, phone.name])).toEqual([[MOCK_IDS.deckSpeaker, 'Mock phone']]);
    controls.endPlaybackSession(first);

    const next = await startOnDeck();
    expect(store.playback.find(next)!.sourceStatus).toBe('waiting');
    await vi.waitFor(() => expect(store.playback.find(next)!.sourceStatus).toBe('connected'), { timeout: 4_000 });
    expect(phones()).toHaveLength(1);
  });
});
