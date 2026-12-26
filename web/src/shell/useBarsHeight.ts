import { useLayoutEffect, useRef, type RefObject } from 'react';

/** Whether the element reaches below this line of the window. */
const isBelow = (element: Element, end: number): boolean => element.getBoundingClientRect().bottom > end;

/**
 * Keeps `--motif-shell-bars` of the shell at the height of the bars that lie over the end of the page
 * (AppShell.module.css), so its last row can be scrolled clear of them. The returned ref goes on an
 * empty element that fills the bars' place in the grid.
 *
 * A short message makes that place higher while someone reads. It must not come to lie on the control
 * they just used: a page that stood at its end stays there, and the focused control is scrolled clear.
 */
export function useBarsHeight(shell: RefObject<HTMLElement | null>): RefObject<HTMLDivElement | null> {
  const place = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const element = place.current;
    if (!element || typeof ResizeObserver === 'undefined') return undefined;
    let last = 0;
    const measure = () => {
      const app = shell.current;
      if (!app) return;
      const height = Math.ceil(element.getBoundingClientRect().height);
      const main = app.querySelector('main');
      const isMessage = height > last && app.querySelector('[data-messages]:not([data-empty])') !== null;
      const wasAtEnd = main !== null && main.scrollTop + main.clientHeight >= main.scrollHeight - 1;
      last = height;
      app.style.setProperty('--motif-shell-bars', `${height}px`);
      if (!isMessage || !main) return;
      const focused = document.activeElement;
      if (wasAtEnd) main.scrollTop = main.scrollHeight;
      else if (focused && focused !== main && main.contains(focused) && isBelow(focused, main.getBoundingClientRect().bottom - height)) {
        focused.scrollIntoView({ block: 'nearest' });
      }
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [shell]);
  return place;
}
