import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../api';
import { createPlaybackWishes, WISH_HOLD_MS, type Wish, type WishAnswer } from './playbackWishes';

const ID = 'session-1';
const PAUSE: Wish = { field: 'sourceStatus', value: 'paused' };
const RESUME: Wish = { field: 'sourceStatus', value: 'connected' };

function read(change: Partial<PlaybackSession> = {}): PlaybackSession {
  return { id: ID, lifecycle: 'active', sourceStatus: 'connected', incarnation: 4, controls: ['pause', 'next'], ...change } as PlaybackSession;
}

/** A sender that answers when the test says so. */
function heldSender() {
  const sent: Wish[] = [];
  const answers: ((answer: WishAnswer | null) => void)[] = [];
  const send = (wish: Wish) => {
    sent.push(wish);
    return new Promise<WishAnswer | null>((resolve) => answers.push(resolve));
  };
  return { sent, send, answer: async (value: WishAnswer | null) => {
    answers.shift()!(value);
    await vi.advanceTimersByTimeAsync(0);
  } };
}

describe('playback wishes (ADR 0145)', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  // Verifies: FR-APP-006, FR-APP-016 (the state asked for shows at once; the button of a phone stays)
  it('shows a pause before the answer and offers resume', () => {
    const wishes = createPlaybackWishes();
    const session = read();
    void wishes.want(ID, PAUSE, heldSender().send);
    const shown = wishes.show(session);
    expect(shown.sourceStatus).toBe('paused');
    expect(shown.controls).toEqual(['resume', 'next']);
    expect(wishes.show(session)).toBe(shown);
    expect(wishes.confirmed(shown)).toBe(session);
  });

  // Verifies: FR-APP-006 (a refused wish shows what was read)
  it('shows the read state again after a refusal', async () => {
    const wishes = createPlaybackWishes();
    const { send, answer } = heldSender();
    const session = read();
    const outcome = wishes.want(ID, PAUSE, send);
    await answer(null);
    expect(await outcome).toBe(false);
    expect(wishes.show(session)).toBe(session);
  });

  // Verifies: FR-APP-016 (one request at a time, the last press wins)
  it('sends only the last of the wishes made during a request', async () => {
    const wishes = createPlaybackWishes();
    const { sent, send, answer } = heldSender();
    const outcome = wishes.want(ID, PAUSE, send);
    expect(wishes.want(ID, RESUME, send)).toBeNull();
    expect(wishes.want(ID, PAUSE, send)).toBeNull();
    expect(wishes.want(ID, RESUME, send)).toBeNull();
    expect(sent).toEqual([PAUSE]);
    await answer({ session: read({ sourceStatus: 'paused', incarnation: 5 }), accepted: true });
    expect(sent).toEqual([PAUSE, RESUME]);
    await answer({ session: read({ incarnation: 6 }), accepted: true });
    expect(await outcome).toBe(true);
  });

  // Verifies: FR-AUDIO-023 (a phone answers later than the server: the wish covers older reads, then gives way)
  it('covers the reads that do not show an accepted wish yet, and no longer than the hold', async () => {
    const wishes = createPlaybackWishes();
    const { send, answer } = heldSender();
    const session = read();
    void wishes.want(ID, PAUSE, send);
    await answer({ session, accepted: true });
    expect(wishes.show(session).sourceStatus).toBe('paused');
    const newer = read({ incarnation: 5 });
    expect(wishes.show(newer)).toBe(newer);
    await vi.advanceTimersByTimeAsync(WISH_HOLD_MS);
    expect(wishes.show(session)).toBe(session);
  });

  // Verifies: FR-APP-006, CON-APP-002 (a newer read ends a wish; the next one does not bring it back)
  it('does not bring an outdated pause back with the next wish', async () => {
    const wishes = createPlaybackWishes();
    const { send, answer } = heldSender();
    void wishes.want(ID, PAUSE, send);
    await answer({ session: read({ sourceStatus: 'paused', incarnation: 5 }), accepted: true });
    const resumedElsewhere = read({ incarnation: 6, file: { repeatMode: 'off' } as PlaybackSession['file'] });
    void wishes.want(ID, { field: 'repeatMode', value: 'all' }, send);
    expect(wishes.show(resumedElsewhere)).toMatchObject({ sourceStatus: 'connected', file: { repeatMode: 'all' } });
    await answer({ session: { ...resumedElsewhere, incarnation: 7, file: { repeatMode: 'all' } as PlaybackSession['file'] }, accepted: true });
    expect(wishes.show(resumedElsewhere).sourceStatus).toBe('connected');
  });

  // Verifies: FR-APP-016 (a pause asked for again during another request is sent again)
  it('sends an answered pause once more when it is asked for again', async () => {
    const wishes = createPlaybackWishes();
    const { sent, send, answer } = heldSender();
    void wishes.want(ID, PAUSE, send);
    await answer({ session: read({ sourceStatus: 'paused', incarnation: 5 }), accepted: true });
    void wishes.want(ID, { field: 'repeatMode', value: 'all' }, send);
    void wishes.want(ID, RESUME, send);
    void wishes.want(ID, PAUSE, send);
    await answer({ session: read({ incarnation: 7 }), accepted: true });
    expect(sent.map(({ value }) => value)).toEqual(['paused', 'all', 'paused']);
  });

  // Verifies: FR-APP-006 (an ended or failing playback is never shown as paused)
  it('leaves a playback that is not playing or paused as it was read', () => {
    const wishes = createPlaybackWishes();
    void wishes.want(ID, PAUSE, heldSender().send);
    for (const session of [read({ lifecycle: 'stopping' }), read({ sourceStatus: 'source_error' })]) {
      expect(wishes.show(session)).toBe(session);
    }
  });
});
