import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  APPEARANCE_KEYS,
  applyAppearance,
  applyStoredAppearance,
  readStoredAppearance,
  storeAppearance,
} from './appearance';

afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.clear();
  document.documentElement.removeAttribute('data-transparency');
  document.documentElement.removeAttribute('data-motion');
});

// Verifies: NFR-APP-002
describe('appearance settings', () => {
  it('stores a setting as 1 and removes the key when turned off', () => {
    storeAppearance('motion', true);
    expect(window.localStorage.getItem(APPEARANCE_KEYS.motion)).toBe('1');
    expect(readStoredAppearance('motion')).toBe(true);
    storeAppearance('motion', false);
    expect(window.localStorage.getItem(APPEARANCE_KEYS.motion)).toBeNull();
    expect(readStoredAppearance('motion')).toBe(false);
  });

  it('applies and removes the html attributes', () => {
    applyAppearance('transparency', true);
    expect(document.documentElement.getAttribute('data-transparency')).toBe('reduce');
    applyAppearance('transparency', false);
    expect(document.documentElement.hasAttribute('data-transparency')).toBe(false);
  });

  it('applies only the stored settings at startup', () => {
    window.localStorage.setItem(APPEARANCE_KEYS.transparency, '1');
    applyStoredAppearance();
    expect(document.documentElement.getAttribute('data-transparency')).toBe('reduce');
    expect(document.documentElement.hasAttribute('data-motion')).toBe(false);
  });

  it('tolerates a throwing localStorage', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    expect(readStoredAppearance('motion')).toBe(false);
    expect(() => storeAppearance('motion', true)).not.toThrow();
    expect(() => storeAppearance('motion', false)).not.toThrow();
    expect(() => applyStoredAppearance()).not.toThrow();
    expect(document.documentElement.hasAttribute('data-motion')).toBe(false);
  });
});
