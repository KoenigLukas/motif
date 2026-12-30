import type { PlaybackSession } from './schemas';

/**
 * When this tab got a playback from the server. Its position belongs to that moment; whoever draws it later adds the
 * time since (BUG-182).
 */
const receivedAt = new WeakMap<PlaybackSession, number>();

const isPlaybackSession = (value: unknown): value is PlaybackSession =>
  typeof value === 'object' && value !== null && 'incarnation' in value && 'sourceStatus' in value;

/** Notes the time of an answer that is a playback or a list of them; any other answer is left alone. */
export function noteReceived(answer: unknown): void {
  const now = Date.now();
  const items: unknown = typeof answer === 'object' && answer !== null && 'items' in answer ? answer.items : [answer];
  if (!Array.isArray(items)) return;
  for (const item of items as readonly unknown[]) {
    if (isPlaybackSession(item)) receivedAt.set(item, now);
  }
}

/** The time in ms at which this tab got the playback; undefined for one that came from no answer. */
export const receivedAtOf = (session: PlaybackSession): number | undefined => receivedAt.get(session);

/** A changed copy of a playback whose position is still the one of the original. */
export function withReceivedAt(copy: PlaybackSession, original: PlaybackSession): PlaybackSession {
  const at = receivedAt.get(original);
  if (at !== undefined) receivedAt.set(copy, at);
  return copy;
}
