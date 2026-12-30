import { useLayoutEffect, type RefObject } from 'react';
import { useKeptPlace } from '../components';

/** The new page moves its focus, and tiles outside the window stand at estimated heights: held this many frames. */
const HOLD_FRAMES = 12;
/** A list that has become shorter never reaches its place. */
const GIVE_UP_MS = 10_000;
/** The reader moves the page. */
const OWN_MOVES = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;

/** Holds the page at `top` while its list is read, until it stands there or the reader moves it. Returns the end of it. */
function holdAt(main: HTMLElement, top: number, onEnd: () => void): () => void {
  let frame = 0;
  let left = HOLD_FRAMES;
  const isThere = () => Math.abs(main.scrollTop - top) <= 1;
  const end = () => {
    cancelAnimationFrame(frame);
    clearTimeout(timer);
    for (const type of OWN_MOVES) window.removeEventListener(type, end, { capture: true });
    onEnd();
  };
  const timer = setTimeout(end, GIVE_UP_MS);
  const step = () => {
    if (!isThere()) main.scrollTop = top;
    if (isThere()) left -= 1;
    if (left > 0) frame = requestAnimationFrame(step);
    else end();
  };
  for (const type of OWN_MOVES) window.addEventListener(type, end, { capture: true, passive: true });
  step();
  return end;
}

/**
 * Finds a page where the reader left it: with Back and Forward, and with a link up to it (ADR 0172). The browser
 * would do so for the window, but the page scrolls inside `<main>` (ADR 0050).
 */
export function useKeptScroll(shell: RefObject<HTMLElement | null>): void {
  const place = useKeptPlace();
  useLayoutEffect(() => {
    const main = shell.current?.querySelector('main');
    if (!main) return undefined;
    const { top } = place.read();
    let isHeld = top > 0;
    const note = () => {
      if (!isHeld) place.keep({ top: main.scrollTop });
    };
    // A page that only changes its address stays where it is.
    note();
    main.addEventListener('scroll', note, { passive: true });
    const end = isHeld ? holdAt(main, top, () => { isHeld = false; }) : undefined;
    return () => {
      main.removeEventListener('scroll', note);
      end?.();
    };
  }, [shell, place]);
}
