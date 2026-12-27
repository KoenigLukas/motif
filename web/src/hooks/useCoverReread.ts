import { useCallback, useEffect, useRef } from 'react';
import type { LibraryFolder } from '../api';
import { useLatest } from './useTimers';

const FIRST_DELAY_MS = 1000;
const MAX_DELAY_MS = 10_000;
/**
 * Readings in a row without a new cover after which the reading stops. High, because the server also gets
 * further when it finds that albums have no cover, which its answer does not show.
 */
const QUIET_LIMIT = 30;

/**
 * What one reading did: `covers` brought a new cover, `none` did not, `failed` had no answer, `busy`
 * did not count because another read of the folder is on its way, `done` ends it (the flag is gone or
 * the folder is no longer shown).
 */
export type CoverReading = 'covers' | 'none' | 'failed' | 'busy' | 'done';

/** Whether `after` has a cover on an entry that `before` did not have. */
export function bringsCovers(before: LibraryFolder | undefined, after: LibraryFolder): boolean {
  const known = new Set(before?.entries.map((entry) => `${entry.itemId}|${entry.coverItemId}`));
  return after.entries.some((entry) => entry.coverItemId !== undefined && !known.has(`${entry.itemId}|${entry.coverItemId}`));
}

/**
 * Reads the open folder again while its answer says `coversIncomplete` (FR-AUDIO-021, ADR 0158): 1 s
 * after the answer, then 2, 4, 8 and at most 10 s, only while the page is visible. A new cover starts
 * the delays again; after a failed reading the next one waits the longest. 30 readings in a row
 * without a new cover end it.
 *
 * `key` names the folder and sort on screen (null: none is open). `read` reads them again without a
 * loading state. The returned function starts an ended reading again: call it after any other read
 * of the folder that still says `coversIncomplete`.
 */
export function useCoverReread(key: string | null, incomplete: boolean, read: () => Promise<CoverReading>): () => void {
  const latest = useLatest(read);
  const restart = useRef<(() => void) | null>(null);
  useEffect(() => {
    if (key === null || !incomplete) return undefined;
    let timer: number | undefined;
    let delay = FIRST_DELAY_MS;
    let quiet = 0;
    let isReading = false;
    let isOver = false;
    let isGone = false;
    const stopWaiting = () => {
      window.clearTimeout(timer);
      timer = undefined;
    };
    const wait = () => {
      if (isGone || isOver || isReading || timer !== undefined || document.visibilityState === 'hidden') return;
      timer = window.setTimeout(() => void again(), delay);
    };
    const again = async () => {
      timer = undefined;
      isReading = true;
      const reading = await latest.current();
      isReading = false;
      if (reading === 'covers') {
        delay = FIRST_DELAY_MS;
        quiet = 0;
      } else if (reading === 'none' || reading === 'failed') {
        delay = reading === 'failed' ? MAX_DELAY_MS : Math.min(delay * 2, MAX_DELAY_MS);
        quiet += 1;
      }
      isOver = reading === 'done' || quiet >= QUIET_LIMIT;
      wait();
    };
    const onVisibility = () => (document.visibilityState === 'hidden' ? stopWaiting() : wait());
    document.addEventListener('visibilitychange', onVisibility);
    restart.current = () => {
      if (!isOver) return;
      isOver = false;
      delay = FIRST_DELAY_MS;
      quiet = 0;
      wait();
    };
    wait();
    return () => {
      isGone = true;
      restart.current = null;
      stopWaiting();
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [key, incomplete, latest]);
  return useCallback(() => restart.current?.(), []);
}
