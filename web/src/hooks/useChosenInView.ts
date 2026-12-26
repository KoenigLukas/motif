import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react';

/** The user wants no motion: chosen in the profile, or by the system. */
export const isCalm = (): boolean =>
  document.documentElement.dataset.motion === 'reduce' ||
  (typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches);

/** Scrolls the row, and nothing around it, until the entry is in its middle. Answers whether there is one. */
function showInRow(box: HTMLElement | null, chosen: string, behavior: 'auto' | 'smooth'): boolean {
  const entry = box?.querySelector<HTMLElement>(chosen);
  if (!box || !entry) return false;
  const [outer, inner] = [box.getBoundingClientRect(), entry.getBoundingClientRect()];
  const left = box.scrollLeft + inner.left + inner.width / 2 - outer.left - outer.width / 2;
  // JSDOM has no scrollTo.
  if (typeof box.scrollTo === 'function') box.scrollTo({ left, behavior });
  return true;
}

/**
 * Keeps the chosen entry of a row that scrolls sideways in view: at once when the row appears or its width
 * changes, gliding when another one is chosen (at once under reduced motion). Only the row scrolls, never
 * the page, and the focus stays. `chosen` finds the entry; `key` changes with the choice and the entries.
 */
export function useChosenInView(row: RefObject<HTMLElement | null>, chosen: string, key: string): void {
  const isPlaced = useRef(false);
  useLayoutEffect(() => {
    if (showInRow(row.current, chosen, isPlaced.current && !isCalm() ? 'smooth' : 'auto')) isPlaced.current = true;
  }, [row, chosen, key]);
  useEffect(() => {
    const box = row.current;
    if (!box || typeof ResizeObserver !== 'function') return undefined;
    let width = box.clientWidth;
    const observer = new ResizeObserver(() => {
      if (box.clientWidth === width) return;
      width = box.clientWidth;
      showInRow(box, chosen, 'auto');
    });
    observer.observe(box);
    return () => observer.disconnect();
  }, [row, chosen, key]);
}
