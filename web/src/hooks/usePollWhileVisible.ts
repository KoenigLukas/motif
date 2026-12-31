import { useEffect } from 'react';

/** A read without an answer for this long is given up for a new one. */
const LOST_MS = 30_000;

/**
 * Reads again and again while the page can be seen, and at once when it comes back into view. A slow answer is
 * waited for: a new read would drop it, and with every one dropped nothing would ever arrive.
 */
export function usePollWhileVisible(read: () => Promise<unknown>, everyMs: number, isOn = true): void {
  useEffect(() => {
    if (!isOn) return undefined;
    let running: { readonly since: number } | null = null;
    const readIfVisible = () => {
      if (document.visibilityState === 'hidden' || (running && Date.now() - running.since < LOST_MS)) return;
      const mine = { since: Date.now() };
      running = mine;
      void read().finally(() => {
        if (running === mine) running = null;
      });
    };
    const timer = window.setInterval(readIfVisible, everyMs);
    document.addEventListener('visibilitychange', readIfVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', readIfVisible);
    };
  }, [read, everyMs, isOn]);
}
