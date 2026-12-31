import { useCallback, useEffect, useRef, useState } from 'react';

/** What a page can focus: an HTML element or an SVG one. */
type Focusable = HTMLElement | SVGElement | null | undefined;

const MAIN_HEADING = 'main h1';

/** Focuses the page's h1 (the focus target after a page turns into another state). */
export const mainHeading = (): HTMLElement | null => document.querySelector<HTMLElement>(MAIN_HEADING);

/**
 * Focuses `getEl()` after the next tick (0 ms: the DOM has committed; it also suits jsdom) and
 * returns a function that cancels it. For a caller that is gone by then, for example a panel that
 * unmounts itself on Dismiss; a component that stays uses `useFocusHelpers`.
 */
export function scheduleFocus(getEl: () => Focusable): () => void {
  const timer = window.setTimeout(() => getEl()?.focus(), 0);
  return () => window.clearTimeout(timer);
}

/**
 * Like `scheduleFocus`, but runs after the animation frame in which a closing React Aria dialog
 * restores focus to its trigger (queued on unmount), so the restore cannot take focus back.
 */
export function scheduleFocusAfterRestore(getEl: () => Focusable): () => void {
  let timer = 0;
  const frame = window.requestAnimationFrame(() => {
    timer = window.setTimeout(() => getEl()?.focus(), 0);
  });
  return () => {
    window.cancelAnimationFrame(frame);
    window.clearTimeout(timer);
  };
}

export interface FocusHelpers {
  /** Focuses `getEl()` after the next tick, once the element that takes focus is rendered. */
  readonly focusSoon: (getEl: () => Focusable) => void;
  /** Focuses `getEl()` once a dialog closed in the same step is gone and its focus restore has run (BUG-042). */
  readonly focusAfterDialog: (getEl: () => Focusable) => void;
  /** Focuses the page's single h1 after the next tick. */
  readonly focusMainHeading: () => void;
  /**
   * Focus after a dialog closed: the trigger `ref`, or the page h1 when the page turned into
   * "not found" (`toHeading`) and the trigger is gone.
   */
  readonly focusAfterClose: (ref: { readonly current: Focusable }, toHeading?: boolean) => void;
}

/**
 * Deferred focus helpers. Each timeout is cleared when the component unmounts, so nothing fires
 * on a page that has gone.
 */
export function useFocusHelpers(): FocusHelpers {
  const cancels = useRef(new Set<() => void>());
  useEffect(() => {
    const pending = cancels.current;
    return () => {
      pending.forEach((cancel) => cancel());
      pending.clear();
    };
  }, []);

  const focusSoon = useCallback((getEl: () => Focusable) => {
    const cancel = scheduleFocus(() => {
      cancels.current.delete(cancel);
      return getEl();
    });
    cancels.current.add(cancel);
  }, []);
  // From an effect: on a slow page the next frame can come before React has taken the dialog away, and an open dialog
  // takes the focus back and has it with it when it goes.
  const [afterDialog, setAfterDialog] = useState<{ readonly getEl: () => Focusable } | null>(null);
  useEffect(() => (afterDialog ? scheduleFocusAfterRestore(afterDialog.getEl) : undefined), [afterDialog]);
  const focusAfterDialog = useCallback((getEl: () => Focusable) => setAfterDialog({ getEl }), []);
  const focusMainHeading = useCallback(() => focusSoon(mainHeading), [focusSoon]);
  const focusAfterClose = useCallback(
    (ref: { readonly current: Focusable }, toHeading = false) =>
      focusSoon(() => (toHeading ? mainHeading() : ref.current)),
    [focusSoon],
  );
  return { focusSoon, focusAfterDialog, focusMainHeading, focusAfterClose };
}
