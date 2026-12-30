import { useCallback, useEffect, useRef } from 'react';
import type { NormalizedApiError } from '../errors';
import { useLatest } from './useTimers';

/** The last answer of one read in this tab (`HeldAnswer` of `session/heldAnswers.ts`). */
export interface HeldRead<T> {
  readonly get: () => T | undefined;
  readonly put: (answer: T) => T;
  readonly drop: () => void;
}

/** One read that is on its way. */
export interface HeldTurn<T> {
  /** Keeps the answer and returns what to show: every part of the one before that did not change is the same object. */
  readonly accept: (answer: T) => T;
  /** The read failed. Whether what is shown stays; otherwise the error takes its place. */
  readonly keepsAfter: (error: NormalizedApiError) => boolean;
}

/**
 * The rule of ADR 0170 for everything that shows the last answer at once and reads it anew, in one place. A
 * refusal of the server wins over what was held; it leaves alone what the open page has read itself, and so
 * does a server that cannot be reached.
 *
 * Call the result when a read is sent, and tell the turn how it ended, unless a newer read took over. The turn
 * belongs to the answers of that moment: after another sign-in its answer is none of the new user's business.
 * `subject` names what is read when one component reads several things after another: each begins without an
 * answer of its own. An answer of a write that belongs to another place is given that place.
 */
export function useHeldAnswer<T>(
  held: HeldRead<T> | undefined,
  subject = '',
): (place?: HeldRead<T>) => HeldTurn<T> {
  const latest = useLatest(held);
  /** The open page has an answer of its own; until then it shows at most what was held. */
  const hasRead = useRef(false);
  useEffect(() => {
    hasRead.current = false;
  }, [subject]);
  return useCallback((place) => {
    const asked = place ?? latest.current;
    return {
      accept: (answer) => {
        hasRead.current = true;
        return asked ? asked.put(answer) : answer;
      },
      keepsAfter: (error) => {
        if (error.kind === 'network') return true;
        asked?.drop();
        return hasRead.current;
      },
    };
  }, [latest]);
}
