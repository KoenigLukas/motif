import { useLayoutEffect } from 'react';
import type { Light } from '../bounds';

/**
 * Gives the root element the light of a page that fills the screen; null for the gray of every other page.
 * Not `data-lit` and `--motif-ground`: they would tint everything on the page that is not lit.
 */
export function usePageLight(light: Light | null): void {
  const ground = light?.ground ?? null;
  useLayoutEffect(() => {
    if (ground === null) return undefined;
    const root = document.documentElement;
    root.setAttribute('data-page-lit', '');
    root.style.setProperty('--motif-page-ground', ground);
    return () => {
      root.removeAttribute('data-page-lit');
      root.style.removeProperty('--motif-page-ground');
    };
  }, [ground]);
}
