import { describe, expect, it } from 'vitest';
import type { PlaybackSession, Queue } from '../../api';
import { queueAt } from './queueAt';

const item = (position: number, error?: 'item_corrupt') => ({ position, itemId: `i${position}`, ...(error ? { error } : {}) });
const queue = { sessionId: 's', incarnation: 5, queueRevision: 2, currentPosition: 0, items: [item(0), item(1), item(2)] } as unknown as Queue;
const session = (file: object, rest: object = {}) =>
  ({ id: 's', incarnation: 6, file: { queueRevision: 2, currentPosition: 1, ...file }, ...rest }) as unknown as PlaybackSession;

describe('queueAt', () => {
  // Verifies: FR-AUDIO-014, FR-APP-006
  it('moves the mark to the song that plays and keeps every row', () => {
    const next = queueAt(queue, session({}));
    expect(next).toMatchObject({ currentPosition: 1, incarnation: 6, queueRevision: 2 });
    expect(next.items).toBe(queue.items);
  });

  // Verifies: FR-AUDIO-014, FR-APP-006
  it('leaves the queue to a new read when it cannot tell', () => {
    const unknown = {
      'an older state': session({}, { incarnation: 5 }),
      'the same song': session({ currentPosition: 0 }),
      'another order': session({ queueRevision: 3 }),
      'a song behind the end': session({ currentPosition: 3 }),
      'another playback': session({}, { id: 'other' }),
      'a song skipped on the way': session({ currentPosition: 2, lastItemError: { position: 1, code: 'item_corrupt' } }),
      'music from a phone': { id: 's', incarnation: 6 } as unknown as PlaybackSession,
    };
    for (const [name, state] of Object.entries(unknown)) expect(queueAt(queue, state), name).toBe(queue);
  });

  // Verifies: FR-AUDIO-014 (D-207)
  it('takes the error off a song that plays now', () => {
    const failed = { ...queue, items: [item(0), item(1, 'item_corrupt'), item(2)] } as unknown as Queue;
    const next = queueAt(failed, session({}));
    expect(next.items[1]).not.toHaveProperty('error');
    expect(next.items[2]).toBe(failed.items[2]);
  });
});
