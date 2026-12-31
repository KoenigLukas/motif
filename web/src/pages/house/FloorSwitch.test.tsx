import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DWELL_MS, useDwell } from './FloorSwitch';

const ROW = 44;

/** A switch 100 px wide with three entries, of which `shown` fit; its place follows its scrolling. */
function fakeSwitch(shown = 3): HTMLElement {
  const box = document.createElement('div');
  const rows = ['up', 'middle', 'down'].map((key) => {
    const row = document.createElement('label');
    row.dataset.level = key;
    return row;
  });
  box.append(...rows);
  box.getBoundingClientRect = () => new DOMRect(0, 0, 100, shown * ROW);
  let top = 0;
  Object.defineProperty(box, 'scrollTop', { get: () => top, set: (next: number) => (top = Math.min((3 - shown) * ROW, Math.max(0, next))) });
  document.elementFromPoint = (_x, y) => rows[Math.floor((y + top) / ROW)] ?? null;
  return box;
}

function dwellOn(box: HTMLElement) {
  const arrived: string[] = [];
  const { result, rerender } = renderHook(({ value }) => useDwell({ current: box }, value, (key) => arrived.push(key)), { initialProps: { value: 'middle' } });
  return { result, arrived, at: (value: string) => rerender({ value }) };
}

describe('a cover held over the switch between the floors', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  // Verifies: FR-APP-018 (it fills, then the house goes there, once; leaving early goes nowhere)
  it('goes to the floor after a while, and no further while it is held on', () => {
    const { result, arrived, at } = dwellOn(fakeSwitch());
    act(() => void result.current.carry(50, 20));
    expect(result.current.filling).toBe('up');
    act(() => void vi.advanceTimersByTime(DWELL_MS - 50));
    act(() => void expect(result.current.carry(200, 20)).toBe(false));
    expect(result.current.filling).toBeNull();
    act(() => void vi.advanceTimersByTime(DWELL_MS));
    expect(arrived).toEqual([]);

    act(() => void expect(result.current.carry(50, 20)).toBe(true));
    act(() => void vi.advanceTimersByTime(DWELL_MS));
    expect(arrived).toEqual(['up']);
    at('up');
    act(() => void result.current.carry(52, 22));
    act(() => void vi.advanceTimersByTime(4 * DWELL_MS));
    expect(result.current.filling).toBeNull();
    expect(arrived).toEqual(['up']);
  });

  // Verifies: FR-APP-018 (every floor is in reach on a small screen)
  it('scrolls a long switch at its end before it fills an entry', () => {
    const box = fakeSwitch(2);
    const { result, arrived } = dwellOn(box);
    act(() => void result.current.carry(50, 2 * ROW - 4));
    expect(result.current.filling).toBeNull();
    act(() => void vi.advanceTimersByTime(300));
    expect(box.scrollTop).toBe(ROW);
    expect(result.current.filling).toBe('down');
    act(() => result.current.end());
    act(() => void vi.advanceTimersByTime(DWELL_MS));
    expect(arrived).toEqual([]);
  });
});
