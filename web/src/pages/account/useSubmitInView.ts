import { useEffect } from 'react';

/** A keyboard takes at least this much height; a browser bar that folds away takes less. */
const KEYBOARD_MIN_PX = 120;

/** Brings the submit button of the field in use into view, then the field, which wins when both do not fit. */
function showFieldAndSubmit(): void {
  const field = document.activeElement;
  if (!(field instanceof HTMLInputElement) || field.type === 'checkbox') {
    return;
  }
  field.form?.querySelector('button[type="submit"]')?.scrollIntoView?.({ block: 'nearest' });
  field.scrollIntoView?.({ block: 'nearest' });
}

/**
 * On a phone the keyboard covers the lower half of the screen. The browser keeps the field visible, not
 * the button under it; this keeps both, when the keyboard opens and when the next field takes the focus.
 */
export function useSubmitInView(): void {
  useEffect(() => {
    const view = window.visualViewport;
    let height = view?.height ?? 0;
    const onResize = () => {
      const next = view?.height ?? 0;
      // Zooming in also makes the visible part smaller: that is the person's own choice of place.
      if (height - next > KEYBOARD_MIN_PX && view?.scale === 1) {
        showFieldAndSubmit();
      }
      height = next;
    };
    view?.addEventListener('resize', onResize);
    document.addEventListener('focusin', showFieldAndSubmit);
    return () => {
      view?.removeEventListener('resize', onResize);
      document.removeEventListener('focusin', showFieldAndSubmit);
    };
  }, []);
}
