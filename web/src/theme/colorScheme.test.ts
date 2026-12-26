import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  COLOR_SCHEME_KEY,
  applyStoredColorScheme,
  currentColorChoice,
  readStoredColorScheme,
  setColorScheme,
} from './colorScheme';

const root = document.documentElement;

afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.clear();
  root.removeAttribute('data-theme');
});

// Verifies: NFR-APP-002
describe('color scheme choice', () => {
  // Verifies: NFR-APP-002 (a choice equal to the system's is kept, not dropped)
  it.each(['light', 'dark'] as const)('keeps %s on the page and in storage', (choice) => {
    setColorScheme(choice);
    expect(root.getAttribute('data-theme')).toBe(choice);
    expect(window.localStorage.getItem(COLOR_SCHEME_KEY)).toBe(choice);
    expect(currentColorChoice()).toBe(choice);
  });

  // Verifies: NFR-APP-002 (System follows the system again)
  it('removes the choice again with system', () => {
    expect(currentColorChoice()).toBe('system');
    setColorScheme('dark');
    setColorScheme('system');
    expect(root.hasAttribute('data-theme')).toBe(false);
    expect(window.localStorage.getItem(COLOR_SCHEME_KEY)).toBeNull();
    expect(currentColorChoice()).toBe('system');
  });

  // Verifies: NFR-APP-002 (values stored by earlier versions stay valid)
  it('applies a stored choice at startup and ignores any other value', () => {
    window.localStorage.setItem(COLOR_SCHEME_KEY, 'purple');
    applyStoredColorScheme();
    expect(root.hasAttribute('data-theme')).toBe(false);
    window.localStorage.setItem(COLOR_SCHEME_KEY, 'dark');
    applyStoredColorScheme();
    expect(root.getAttribute('data-theme')).toBe('dark');
    expect(currentColorChoice()).toBe('dark');
  });

  // Verifies: NFR-APP-002 (blocked storage does not break the page)
  it('tolerates a throwing localStorage and keeps the choice for this page', () => {
    for (const method of ['getItem', 'setItem', 'removeItem'] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => {
        throw new Error('blocked');
      });
    }
    expect(readStoredColorScheme()).toBeNull();
    expect(() => applyStoredColorScheme()).not.toThrow();
    setColorScheme('light');
    expect(currentColorChoice()).toBe('light');
    setColorScheme('system');
    expect(currentColorChoice()).toBe('system');
  });
});
