import { act, cleanup, renderHook } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { scheduleFocus, useFocusHelpers } from './useFocusHelpers';

function page() {
  document.body.innerHTML =
    '<main><h1 tabindex="-1">Title</h1><button id="trigger">Open</button></main>';
  return {
    h1: document.querySelector<HTMLElement>('main h1')!,
    trigger: document.getElementById('trigger')!,
  };
}

describe('focus helpers', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    cleanup();
    document.body.innerHTML = '';
  });

  it('focusSoon focuses the element after the next tick, not before', () => {
    const { trigger } = page();
    const { result } = renderHook(() => useFocusHelpers());
    result.current.focusSoon(() => trigger);
    expect(document.activeElement).not.toBe(trigger);
    act(() => vi.advanceTimersByTime(0));
    expect(document.activeElement).toBe(trigger);
  });

  it('focusMainHeading focuses the page h1', () => {
    const { h1 } = page();
    const { result } = renderHook(() => useFocusHelpers());
    result.current.focusMainHeading();
    act(() => vi.advanceTimersByTime(0));
    expect(document.activeElement).toBe(h1);
  });

  it('focusAfterClose focuses the trigger, or the h1 when the page turned into "not found"', () => {
    const { h1, trigger } = page();
    const { result } = renderHook(() => useFocusHelpers());
    result.current.focusAfterClose({ current: trigger });
    act(() => vi.advanceTimersByTime(0));
    expect(document.activeElement).toBe(trigger);

    result.current.focusAfterClose({ current: trigger }, true);
    act(() => vi.advanceTimersByTime(0));
    expect(document.activeElement).toBe(h1);
  });

  // Verifies: NFR-APP-002 (a frame that comes before React took the dialog away does not lose the focus)
  it('focusAfterDialog waits until the dialog of the same step is gone', () => {
    const { trigger } = page();
    const seen: boolean[] = [];
    const { result } = renderHook(() => {
      const [isOpen, setIsOpen] = useState(true);
      return { isOpen, setIsOpen, ...useFocusHelpers() };
    });
    act(() => {
      result.current.setIsOpen(false);
      result.current.focusAfterDialog(() => {
        seen.push(result.current.isOpen);
        return trigger;
      });
      // Nothing is rendered before the end of this block.
      vi.advanceTimersByTime(100);
    });
    act(() => vi.advanceTimersByTime(100));
    expect(seen).toEqual([false]);
    expect(document.activeElement).toBe(trigger);
  });

  it('clears a pending focus when the component unmounts', () => {
    const { trigger } = page();
    const { result, unmount } = renderHook(() => useFocusHelpers());
    result.current.focusSoon(() => trigger);
    unmount();
    act(() => vi.advanceTimersByTime(10));
    expect(document.activeElement).not.toBe(trigger);
  });

  it('scheduleFocus returns a cancel for a caller that is gone by then', () => {
    const { trigger } = page();
    const cancel = scheduleFocus(() => trigger);
    cancel();
    act(() => vi.advanceTimersByTime(10));
    expect(document.activeElement).not.toBe(trigger);
  });
});
