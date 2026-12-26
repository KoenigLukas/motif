import { useCallback, useState } from 'react';

// Appearance settings (CD-V restyle-map V7, V8, V11): stored per browser, no contract change.
// They add to the system preferences (prefers-reduced-*) and never turn one off.

export type AppearanceName = 'transparency' | 'motion';

/** localStorage keys, the same as the CD-V prototype (hue.js). A set key holds '1'. */
export const APPEARANCE_KEYS: Readonly<Record<AppearanceName, string>> = {
  transparency: 'motif.appearance.reduceTransparency',
  motion: 'motif.appearance.reduceMotion',
};

export const APPEARANCE_NAMES: readonly AppearanceName[] = ['transparency', 'motion'];

export type AppearanceSettings = Readonly<Record<AppearanceName, boolean>>;

/** Reads one stored setting; a blocked or throwing storage reads as off. */
export function readStoredAppearance(name: AppearanceName): boolean {
  try {
    return window.localStorage.getItem(APPEARANCE_KEYS[name]) === '1';
  } catch {
    return false;
  }
}

/** Stores one setting; a blocked storage means the setting lasts for this page only. */
export function storeAppearance(name: AppearanceName, on: boolean): void {
  try {
    if (on) {
      window.localStorage.setItem(APPEARANCE_KEYS[name], '1');
    } else {
      window.localStorage.removeItem(APPEARANCE_KEYS[name]);
    }
  } catch {
    /* storage blocked */
  }
}

/** Sets or removes `data-transparency` / `data-motion` on `<html>`. */
export function applyAppearance(name: AppearanceName, on: boolean): void {
  const root = document.documentElement;
  if (on) {
    root.setAttribute(`data-${name}`, 'reduce');
  } else {
    root.removeAttribute(`data-${name}`);
  }
}

/** Applies every stored setting; runs once at startup, before React renders. */
export function applyStoredAppearance(): void {
  for (const name of APPEARANCE_NAMES) {
    if (readStoredAppearance(name)) {
      applyAppearance(name, true);
    }
  }
}

/** The current setting is what `<html>` shows, so it also holds when storage is blocked. */
export function currentAppearance(name: AppearanceName): boolean {
  return document.documentElement.getAttribute(`data-${name}`) === 'reduce';
}

export function useAppearance(): {
  readonly settings: AppearanceSettings;
  readonly set: (name: AppearanceName, on: boolean) => void;
} {
  const [settings, setSettings] = useState<AppearanceSettings>(() => ({
    transparency: currentAppearance('transparency'),
    motion: currentAppearance('motion'),
  }));
  const set = useCallback((name: AppearanceName, on: boolean) => {
    applyAppearance(name, on);
    storeAppearance(name, on);
    setSettings((previous) => ({ ...previous, [name]: on }));
  }, []);
  return { settings, set };
}
