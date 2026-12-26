import { useSyncExternalStore } from 'react';

// Theme (FEAT-027, FEAT-163): the theme follows the system until System, Light or Dark is chosen in Profile. The choice is
// stored per browser and set as data-theme on <html>, which glass.css reads.

export type ColorScheme = 'light' | 'dark';

export const COLOR_SCHEME_KEY = 'motif.appearance.theme';

/** The stored choice; null (follow the system) without one, or when storage is blocked. */
export function readStoredColorScheme(): ColorScheme | null {
  try {
    const value = window.localStorage.getItem(COLOR_SCHEME_KEY);
    return value === 'light' || value === 'dark' ? value : null;
  } catch {
    return null;
  }
}

/** Applies a stored choice; runs once at startup, before React renders. */
export function applyStoredColorScheme(): void {
  const stored = readStoredColorScheme();
  if (stored) {
    document.documentElement.setAttribute('data-theme', stored);
  }
}

/** The choice made in Profile: follow the system, or one theme whatever the system says. */
export type ColorChoice = 'system' | ColorScheme;

/** The choice in effect on this page: the attribute on <html>, so it also holds with blocked storage. */
export function currentColorChoice(): ColorChoice {
  const theme = document.documentElement.getAttribute('data-theme');
  return theme === 'light' || theme === 'dark' ? theme : 'system';
}

/**
 * Sets the choice. `system` removes it, so the theme follows the system again; `light` and `dark`
 * are kept even when they equal what the system shows now, so a later system change does not move them.
 */
export function setColorScheme(choice: ColorChoice): void {
  if (choice === 'system') {
    document.documentElement.removeAttribute('data-theme');
  } else {
    document.documentElement.setAttribute('data-theme', choice);
  }
  try {
    if (choice === 'system') {
      window.localStorage.removeItem(COLOR_SCHEME_KEY);
    } else {
      window.localStorage.setItem(COLOR_SCHEME_KEY, choice);
    }
  } catch {
    /* storage blocked: the choice lasts for this page only */
  }
}

/** Calls `onChange` when the choice changes. */
function watchScheme(onChange: () => void): () => void {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
  return () => observer.disconnect();
}

/** The choice in effect; updates when it changes. */
export function useColorChoice(): ColorChoice {
  return useSyncExternalStore(watchScheme, currentColorChoice);
}
