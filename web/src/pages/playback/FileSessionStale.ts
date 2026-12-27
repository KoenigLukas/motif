import { useCallback, useEffect, useRef } from 'react';
import type { PlaybackSession } from '../../api';

/** A fresh position this far below the expected one means the file started again (ms). */
const RESTART_MARGIN_MS = 2_000;
/**
 * Up to this position a restart may be too recent to tell apart: the 3 seconds in which Previous
 * goes to the earlier file (QU-4), plus the margin.
 */
const DOUBT_UNTIL_MS = 3_000 + RESTART_MARGIN_MS;

/** A session read and the time this tab got it. */
export interface ReceivedSession {
  readonly session: PlaybackSession;
  readonly at: number;
}

/** The last session read with its receipt time, for an answer that must be compared with it later. */
export function useReceivedSession(session: PlaybackSession): { readonly current: ReceivedSession | null } {
  const ref = useRef<ReceivedSession | null>(null);
  useEffect(() => {
    ref.current = { session, at: Date.now() };
  }, [session]);
  return ref;
}

/** Whether `a` is an earlier state of the same playback than `b`. */
function isEarlier(a: PlaybackSession, b: PlaybackSession): boolean {
  return (
    a.id === b.id &&
    (a.incarnation < b.incarnation ||
      (a.incarnation === b.incarnation && (a.file?.queueRevision ?? 0) < (b.file?.queueRevision ?? 0)))
  );
}

export interface NewestSession {
  readonly newest: { readonly current: PlaybackSession };
  /** Takes the state of an answer or a read; an earlier state than the known one is ignored. */
  readonly note: (session: PlaybackSession) => void;
}

/**
 * The newest state of a playback the server returned to this tab, for the next request: an answer is
 * known before it is drawn (BUG-118). `read` is the drawn one as it was read, without wishes.
 */
export function useNewestSession(read: PlaybackSession): NewestSession {
  const newest = useRef(read);
  const note = useCallback((session: PlaybackSession) => {
    if (!isEarlier(session, newest.current)) newest.current = session;
  }, []);
  useEffect(() => note(read), [note, read]);
  return { newest, note };
}

/**
 * Whether every incarnation since `before` is accounted for by a change that is not a restart: none
 * at all, or exactly one and a pause, resume, repeat mode or master volume that shows. A server
 * change raises the incarnation by one, so a restart beside it would have raised it twice.
 */
function bumpExplained(before: PlaybackSession, fresh: PlaybackSession): boolean {
  const bumps = fresh.incarnation - before.incarnation;
  return (
    bumps === 0 ||
    (bumps === 1 &&
      (fresh.sourceStatus !== before.sourceStatus ||
        fresh.file?.repeatMode !== before.file?.repeatMode ||
        fresh.masterVolume !== before.masterVolume))
  );
}

/**
 * QU-4, E2: whether the current file can have started again between the read the user saw and the
 * fresh one, at `now` (a lap of one file keeps `currentPosition` and `itemCount`). While connected the
 * position is expected to have advanced since the read was received. In doubt the answer is yes: a
 * stale Next or Previous is then not repeated.
 */
export function mayHaveRestarted(before: ReceivedSession, fresh: PlaybackSession, now: number): boolean {
  const was = before.session.file?.mediaPositionMs ?? null;
  const is = fresh.file?.mediaPositionMs ?? null;
  if (was !== null && is !== null) {
    const elapsed = before.session.sourceStatus === 'connected' ? Math.max(0, now - before.at) : 0;
    const expected = Math.min(was + elapsed, before.session.file?.mediaDurationMs ?? Number.POSITIVE_INFINITY);
    if (is < expected - RESTART_MARGIN_MS) {
      return true;
    }
    if (is > DOUBT_UNTIL_MS) {
      return false;
    }
  }
  return !bumpExplained(before.session, fresh);
}
