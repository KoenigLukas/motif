import { mainHeading } from './useFocusHelpers';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { ApiResult } from '../api';
import type { NormalizedApiError } from '../errors';
import { useLiveReload, type ResourceEvent, type ResourceType } from '../live';

export interface UseLiveReadOptions {
  readonly resourceTypes: readonly ResourceType[];
  readonly match?: (event: ResourceEvent) => boolean;
  /** The view's silent read (`useResource(...).refresh`): no loading state, keeps old data on failure. */
  readonly read: () => Promise<ApiResult<unknown>>;
  /** The read answered 404 not_found: the viewed item is deleted or hidden (LU-16, E12). */
  readonly onNotFound?: () => void;
}

export interface LiveRead {
  /** Set after a failed background read (E13, or E14 after the T9 retry): show an inline alert over the old data. */
  readonly failure: NormalizedApiError | null;
  /** The Retry of that alert. A forbidden answer has none (E13: "Ask an administrator."). */
  readonly retry: (() => void) | undefined;
  /** The same read after the view's own change: a 404 and a failure are handled as for an event. */
  readonly reread: () => Promise<void>;
}

/** Closest element that stands for one list entry, so a removed entry's siblings can be found. */
function entryOf(element: Element): Element {
  return element.closest('li, tr, [role="row"]') ?? element;
}

/**
 * N6: remembers where focus is before an event-driven read; afterwards, if that element was
 * removed by the read, focus goes to the nearest surviving sibling entry, else the screen's h1.
 * An event never moves focus otherwise.
 */
function guardFocus(): () => void {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement) || active === document.body || !active.closest('main')) {
    return () => undefined;
  }
  const entry = entryOf(active);
  const before = entry.previousElementSibling;
  const after = entry.nextElementSibling;
  return () => {
    window.setTimeout(() => {
      // Only when focus was lost with the removed element; focus the user moved is never taken.
      const now = document.activeElement;
      if (active.isConnected || (now !== null && now !== document.body)) {
        return;
      }
      const focusable =
        'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"]):not(:disabled)';
      for (const sibling of [before, after]) {
        if (sibling?.isConnected) {
          const target =
            sibling instanceof HTMLElement && sibling.matches(focusable)
              ? sibling
              : sibling.querySelector<HTMLElement>(focusable);
          if (target) {
            target.focus();
            return;
          }
        }
      }
      mainHeading()?.focus();
    }, 60);
  };
}

/**
 * Registers one on-screen read with the live re-read scheduler (CON-APP-002, section 6 of
 * flows/live-updates.md). The read is silent (N1); a 404 goes to `onNotFound` and a failed read
 * is reported as `failure` for the screen's inline alert, with the old data kept (E12 to E14).
 */
export function useLiveRead(options: UseLiveReadOptions): LiveRead {
  const [failure, setFailure] = useState<NormalizedApiError | null>(null);
  const latest = useRef(options);
  const lastError = useRef<NormalizedApiError | null>(null);
  useEffect(() => {
    latest.current = options;
  });

  const run = useCallback(async (): Promise<ApiResult<unknown> | boolean> => {
    const restoreFocus = guardFocus();
    const result = await latest.current.read();
    restoreFocus();
    if ('superseded' in result && result.superseded) {
      // A newer read took over; its own answer decides (no spurious retry or alert).
      return true;
    }
    if (result.ok) {
      lastError.current = null;
      setFailure(null);
      return result;
    }
    if (result.error.code === 'not_found' && latest.current.onNotFound) {
      latest.current.onNotFound();
      return true;
    }
    if (result.error.code === 'forbidden') {
      // E13: shown at once, no retry; the shell re-reads getMe and the page follows it.
      setFailure(result.error);
      return true;
    }
    lastError.current = result.error;
    return result;
  }, []);

  useLiveReload({
    resourceTypes: options.resourceTypes,
    match: options.match,
    refresh: run,
    onFailure: () => setFailure(lastError.current),
  });

  const reread = useCallback(async () => {
    const result = await run();
    if (typeof result !== 'boolean' && !result.ok) {
      setFailure(result.error);
    }
  }, [run]);
  const retry = useCallback(() => void reread(), [reread]);

  return { failure, retry: failure?.code === 'forbidden' ? undefined : retry, reread };
}
