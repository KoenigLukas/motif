import { afterEach, describe, expect, it, vi } from 'vitest';
import { callApi, receivedAtOf, withReceivedAt, type PlaybackSession } from '.';
import { createPlaybackWishes } from '../session/playbackWishes';

afterEach(() => vi.useRealTimers());

const session = (id: string) =>
  ({ id, incarnation: 1, lifecycle: 'active', sourceStatus: 'connected', file: { repeatMode: 'off', mediaPositionMs: 0 } }) as PlaybackSession;
const answer = <T>(data: T) => callApi(() => Promise.resolve({ data, response: new Response(null, { status: 200 }) }));

describe('receivedAt', () => {
  // Verifies: FR-APP-016 (BUG-182: the time of an answer stays with its playbacks, also with a changed copy)
  it('keeps the time at which each playback of an answer came', async () => {
    vi.useFakeTimers({ now: 1_000 });
    const [alone, listed] = [session('a'), session('b')];
    await answer(alone);
    vi.setSystemTime(5_000);
    await answer({ items: [listed] });
    await answer(undefined);
    expect([receivedAtOf(alone), receivedAtOf(listed), receivedAtOf(session('a'))]).toEqual([1_000, 5_000, undefined]);

    expect(receivedAtOf(withReceivedAt({ ...alone }, alone))).toBe(1_000);
    const wishes = createPlaybackWishes();
    void wishes.want('a', { field: 'repeatMode', value: 'all' }, () => new Promise(() => undefined));
    const shown = wishes.show(alone);
    expect(shown).not.toBe(alone);
    expect(receivedAtOf(shown)).toBe(1_000);
  });
});
