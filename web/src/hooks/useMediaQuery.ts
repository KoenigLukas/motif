import { useCallback, useSyncExternalStore } from 'react';

/** Whether the media query matches now, for code that runs once; a component that follows it uses `useMediaQuery`. */
export function matchesMedia(query: string): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia(query).matches;
}

/**
 * True while the CSS media query matches; follows changes of the window. False where the browser
 * offers no `matchMedia` (JSDOM without a stub) and on the server render.
 */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback(
    (onChange: () => void) => {
      if (typeof window.matchMedia !== 'function') {
        return () => undefined;
      }
      const list = window.matchMedia(query);
      list.addEventListener('change', onChange);
      return () => list.removeEventListener('change', onChange);
    },
    [query],
  );
  return useSyncExternalStore(subscribe, () => matchesMedia(query), () => false);
}
