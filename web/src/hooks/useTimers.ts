import { useEffect, useRef, useState } from 'react';
import { serverNow } from '../api';

/** The latest value, for answers that arrive after newer renders. */
export function useLatest<T>(value: T): { readonly current: T } {
  const ref = useRef(value);
  useEffect(() => {
    ref.current = value;
  });
  return ref;
}

/** True once `active` has held for `ms` (M9); false again when it ends. */
export function useSlow(active: boolean, ms: number): boolean {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!active) {
      return;
    }
    const timer = window.setTimeout(() => setSlow(true), ms);
    return () => {
      window.clearTimeout(timer);
      setSlow(false);
    };
  }, [active, ms]);
  return slow;
}

/**
 * The server's clock, read again every `intervalMs` while active, for its deadlines; never a live region.
 * `active` may be a function of the latest reading, to stop at a deadline.
 */
export function useServerNow(intervalMs = 1000, active: boolean | ((now: number) => boolean) = true): number {
  const [now, setNow] = useState(serverNow);
  const isActive = typeof active === 'function' ? active(now) : active;
  useEffect(() => {
    if (!isActive) {
      return;
    }
    const timer = window.setInterval(() => setNow(serverNow()), intervalMs);
    return () => window.clearInterval(timer);
  }, [isActive, intervalMs]);
  return now;
}

/** A rate limit: when it ends, and when it was set. */
export interface RateLimit {
  readonly until: number;
  readonly setAt: number;
}

/**
 * Whole seconds left of a rate limit, ticking once a second while one runs (README C5).
 * `onDone` runs on the tick that reaches the end of the limit.
 */
export function useRateLimitCountdown(limit: RateLimit | null, onDone: () => void): number {
  const [now, setNow] = useState(() => Date.now());
  const done = useLatest(onDone);
  const until = limit?.until ?? null;
  useEffect(() => {
    if (until === null) {
      return;
    }
    // The interval stops at the end, so `onDone` runs once even when several ticks fall due before the
    // caller's re-render clears the limit.
    const tick = () => {
      const at = Date.now();
      setNow(at);
      if (at >= until) {
        window.clearInterval(timer);
        done.current();
      }
    };
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [until, done]);
  // `now` may be older than the limit (no tick yet): count from when it was set at the latest.
  return limit === null ? 0 : Math.max(1, Math.ceil((limit.until - Math.max(now, limit.setAt)) / 1000));
}
