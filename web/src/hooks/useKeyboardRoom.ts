import { useEffect, type RefObject } from 'react';

/** A keyboard takes at least this much height; a browser bar that folds away takes less. */
export const KEYBOARD_MIN_PX = 120;

const TEXT_FIELD = 'textarea, input:not([type="checkbox"], [type="radio"], [type="range"], [type="file"])';

/**
 * On a phone the keyboard lies over the page and leaves the page's size as it is, so what is fixed to the bottom
 * edge is under it. While one is open, the overlay gets the part of the screen that is left: `data-keyboard` and
 * the custom properties `--motif-room-top`, `--motif-room-bottom` and `--motif-room-height`. The field in use then
 * comes into view; its scroll area says with `scroll-padding` how far the keyboard lies over it.
 */
export function useKeyboardRoom(overlay: RefObject<HTMLElement | null>, isOpen: boolean): void {
  useEffect(() => {
    const view = window.visualViewport;
    if (!isOpen || !view) {
      return;
    }
    const setRoom = (room: { top: number; bottom: number; height: number } | null) => {
      const element = overlay.current;
      if (!element) return;
      element.toggleAttribute('data-keyboard', room !== null);
      for (const side of ['top', 'bottom', 'height'] as const) {
        if (room) element.style.setProperty(`--motif-room-${side}`, `${room[side]}px`);
        else element.style.removeProperty(`--motif-room-${side}`);
      }
    };
    const update = () => {
      // Zooming in also makes the visible part smaller: that is the person's own choice of place.
      const full = overlay.current?.clientHeight ?? 0;
      if (view.scale !== 1 || full - view.height < KEYBOARD_MIN_PX) {
        setRoom(null);
        return;
      }
      const top = Math.max(0, view.offsetTop);
      setRoom({ top, bottom: Math.max(0, full - top - view.height), height: view.height });
    };
    const onResize = () => {
      update();
      const field = document.activeElement;
      if (overlay.current?.hasAttribute('data-keyboard') && overlay.current.contains(field) && field?.matches(TEXT_FIELD)) {
        field.scrollIntoView?.({ block: 'nearest' });
      }
    };
    update();
    view.addEventListener('resize', onResize);
    // The browser moves the visible part over the page to show a field.
    view.addEventListener('scroll', update);
    return () => {
      view.removeEventListener('resize', onResize);
      view.removeEventListener('scroll', update);
      setRoom(null);
    };
  }, [overlay, isOpen]);
}
