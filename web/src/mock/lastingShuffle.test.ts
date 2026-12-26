import { describe, expect, it, vi } from 'vitest';
import type { components } from '../api';
import { assertContractFetchResponse, prepareContractValidator } from './contractValidator';
import { MOCK_IDS } from './scenarios';
import { mockServerLifecycle } from '../test/mockApp';

type PlaybackSession = components['schemas']['PlaybackSession'];
type Queue = components['schemas']['Queue'];

// The queue-covers scenario: Track 1 (current), Track 2, Episode 1, Episode 2, Welcome home.
const { controls } = mockServerLifecycle('queue-covers', {
  beforeAll: () => {
    prepareContractValidator();
  },
  afterEach: () => {
    vi.restoreAllMocks();
  },
});

interface Call {
  readonly status: number;
  readonly body: unknown;
}

async function call(operationId: string, method: string, path: string, json?: unknown): Promise<Call> {
  const response = await globalThis.fetch(`http://localhost:3000/api/v1${path}`, {
    method,
    headers: json === undefined ? {} : { 'Content-Type': 'application/json' },
    body: json === undefined ? undefined : JSON.stringify(json),
  });
  const body = await assertContractFetchResponse(operationId, response);
  return { status: response.status, body };
}
const queueOf = (result: Call) => result.body as Queue;

const PATIO = MOCK_IDS.patioFileSession;

const getQueue = (id: string = PATIO) => call('getQueue', 'GET', `/playback/sessions/${id}/queue`);
const edit = async (body: unknown, id: string = PATIO) => {
  const queue = queueOf(await getQueue(id));
  return call('editQueue', 'POST', `/playback/sessions/${id}/queue`, {
    incarnation: queue.incarnation,
    queueRevision: queue.queueRevision,
    edit: body,
  });
};
const names = (queue: Queue) => queue.items.map((entry) => entry.fileName);
const session = async () => (await call('getPlaybackSession', 'GET', `/playback/sessions/${PATIO}`)).body as PlaybackSession;
const next = async () =>
  call('nextQueueItem', 'POST', `/playback/sessions/${PATIO}/next`, { incarnation: (await session()).incarnation });
const repeatAll = async () =>
  call('setRepeatMode', 'PUT', `/playback/sessions/${PATIO}/repeat`, { incarnation: (await session()).incarnation, mode: 'all' });

describe('lasting shuffle (FEAT-028, D-179)', () => {
  // Verifies: FR-AUDIO-014
  it('shuffle on is part of the queue and the session; off restores the original order of Up next and bumps once', async () => {
    controls.setShuffleSeed(4);
    const original = queueOf(await getQueue());
    expect(original.shuffle).toBe(false);
    const on = queueOf(await edit({ op: 'shuffle', enabled: true }));
    expect(on.shuffle).toBe(true);
    expect(on.queueRevision).toBe(original.queueRevision + 1);
    expect((await session()).file?.shuffle).toBe(true);
    expect(names(on).slice(1)).not.toEqual(names(original).slice(1));
    const off = queueOf(await edit({ op: 'shuffle', enabled: false }));
    expect(off.shuffle).toBe(false);
    expect(off.queueRevision).toBe(on.queueRevision + 1);
    expect(names(off)).toEqual(names(original));
    expect((await session()).file?.shuffle).toBe(false);
  });

  // Verifies: FR-AUDIO-014 (a move while off moves the original; while on it leaves it)
  it('a move while off is kept through shuffle on and off; a move while on is not', async () => {
    controls.setShuffleSeed(2);
    const moved = queueOf(await edit({ op: 'move', fromPosition: 4, toPosition: 1 }));
    expect(names(moved)[1]).toBe('Welcome home.mp3');
    await edit({ op: 'shuffle' });
    const off = queueOf(await edit({ op: 'shuffle', enabled: false }));
    expect(names(off)).toEqual(names(moved));
    await edit({ op: 'shuffle' });
    const now = queueOf(await getQueue());
    await edit({ op: 'move', fromPosition: now.items.length - 1, toPosition: 1 });
    const restored = queueOf(await edit({ op: 'shuffle', enabled: false }));
    expect(names(restored)).toEqual(names(moved));
  });

  // Verifies: FR-AUDIO-017 (wrap with shuffle on: a new order, first not the last played, still on)
  it('with repeat all and shuffle on, Next at the last file wraps into a new order, the first not the last played', async () => {
    controls.setShuffleSeed(9);
    await repeatAll();
    await edit({ op: 'shuffle' });
    for (let i = 0; i < 4; i += 1) {
      expect((await next()).status).toBe(200);
    }
    const before = queueOf(await getQueue());
    expect(before.currentPosition).toBe(4);
    const last = names(before)[4];
    const incarnation = (await session()).incarnation;
    expect((await next()).status).toBe(200);
    const after = queueOf(await getQueue());
    expect([...names(after)].sort()).toEqual([...names(before)].sort());
    expect(names(after)[after.currentPosition]).not.toBe(last);
    expect(after.shuffle).toBe(true);
    expect(after.queueRevision).toBe(before.queueRevision + 1);
    expect((await session()).incarnation).toBe(incarnation + 1);
  });

  // Verifies: FR-AUDIO-017 (wrap with shuffle off takes the original order)
  it('with repeat all and shuffle switched off, the wrap restores the whole original order', async () => {
    controls.setShuffleSeed(9);
    await repeatAll();
    const original = names(queueOf(await getQueue()));
    await edit({ op: 'shuffle' });
    for (let i = 0; i < 4; i += 1) {
      await next();
    }
    // Off with nothing pending: the played part keeps its shuffled order until the wrap.
    await edit({ op: 'shuffle', enabled: false });
    await next();
    const after = queueOf(await getQueue());
    expect(names(after)).toEqual(original);
    expect(after.currentPosition).toBe(0);
  });
});
