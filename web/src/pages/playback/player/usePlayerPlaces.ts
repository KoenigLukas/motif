import { useCallback, useState } from 'react';
import { useMediaQuery } from '../../../hooks/useMediaQuery';

/** Below this width Playing is the phone player: one screen, with the speakers and the queue in sheets. */
export function useIsPhonePlayer(): boolean {
  return useMediaQuery('(max-width: 767.98px)');
}

/** Ref of a place that shows a movable region while it is mounted. */
export type AttachPlace = (place: HTMLElement | null) => (() => void) | undefined;

/**
 * An element of its own that a region is portaled into. Whoever has room attaches it (a pane, an open
 * sheet); without a place it waits outside the page, and the region keeps its state and its requests.
 */
export function useMovableHost(className: string | undefined): {
  readonly host: HTMLElement;
  /** Ref of the place that shows the region now. */
  readonly attach: AttachPlace;
} {
  const [host] = useState(() => {
    const element = document.createElement('div');
    if (className !== undefined) element.className = className;
    return element;
  });
  const attach = useCallback(
    (place: HTMLElement | null) => {
      if (place === null) return undefined;
      place.append(host);
      return () => {
        // Another place may have taken it already.
        if (host.parentNode === place) host.remove();
      };
    },
    [host],
  );
  return { host, attach };
}
