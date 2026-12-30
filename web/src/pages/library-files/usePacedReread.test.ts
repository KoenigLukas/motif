import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { usePacedReread } from './usePacedReread';

describe('usePacedReread', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // Verifies: FR-AUDIO-018
  it('reads at once for the first stored file and once more for all that came meanwhile', async () => {
    const read = vi.fn(() => Promise.resolve());
    const { result } = renderHook(() => usePacedReread(read));
    for (let file = 0; file < 40; file++) result.current();
    expect(read).toHaveBeenCalledTimes(1);
    await act(() => vi.advanceTimersByTimeAsync(1_000));
    expect(read).toHaveBeenCalledTimes(2);
    await act(() => vi.advanceTimersByTimeAsync(5_000));
    expect(read).toHaveBeenCalledTimes(2);
    result.current();
    expect(read).toHaveBeenCalledTimes(3);
  });

  // Verifies: FR-AUDIO-018
  it('waits for a slow read and stops with the page', async () => {
    let finish = (): void => undefined;
    const read = vi.fn(() => new Promise<void>((resolve) => (finish = resolve)));
    const { result, unmount } = renderHook(() => usePacedReread(read));
    result.current();
    result.current();
    await act(() => vi.advanceTimersByTimeAsync(3_000));
    expect(read).toHaveBeenCalledTimes(1);
    unmount();
    finish();
    await act(() => vi.advanceTimersByTimeAsync(3_000));
    expect(read).toHaveBeenCalledTimes(1);
  });
});
