import { useState } from 'react';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { noteServerTime } from '../api';
import { useLatest, useServerNow, useRateLimitCountdown, useSlow, type RateLimit } from './useTimers';

describe('timer hooks', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));
  });
  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('useLatest holds the value of the latest render', () => {
    const { result, rerender } = renderHook(({ value }) => useLatest(value), { initialProps: { value: 1 } });
    expect(result.current.current).toBe(1);
    rerender({ value: 2 });
    expect(result.current.current).toBe(2);
  });

  it('useSlow turns true once active has held for the time, and false when it ends', () => {
    const { result, rerender } = renderHook(({ active }) => useSlow(active, 3000), { initialProps: { active: true } });
    act(() => vi.advanceTimersByTime(2999));
    expect(result.current).toBe(false);
    act(() => vi.advanceTimersByTime(1));
    expect(result.current).toBe(true);
    rerender({ active: false });
    expect(result.current).toBe(false);
  });

  it('useSlow never fires for a pending state that ended in time', () => {
    const { result, rerender } = renderHook(({ active }) => useSlow(active, 3000), { initialProps: { active: true } });
    act(() => vi.advanceTimersByTime(1000));
    rerender({ active: false });
    act(() => vi.advanceTimersByTime(5000));
    expect(result.current).toBe(false);
  });

  // Verifies: FR-AUDIO-002
  it('useServerNow ticks at its interval while active and stops when inactive', () => {
    const { result, rerender } = renderHook(({ active }) => useServerNow(1000, active), { initialProps: { active: true } });
    const first = result.current;
    act(() => vi.advanceTimersByTime(2000));
    expect(result.current).toBe(first + 2000);
    rerender({ active: false });
    act(() => vi.advanceTimersByTime(5000));
    expect(result.current).toBe(first + 2000);
  });

  // Verifies: FR-AUDIO-002 (the deadlines are times of the server's clock)
  it('useServerNow follows the server on a device whose clock is an hour ahead', () => {
    const answerNow = (ago: number) => new Response(null, { headers: { Date: new Date(Date.now() - ago).toUTCString() } });
    noteServerTime(answerNow(3_600_000), Date.now());
    const { result } = renderHook(() => useServerNow(1000));
    act(() => vi.advanceTimersByTime(2000));
    expect(Math.abs(result.current - (Date.now() - 3_600_000))).toBeLessThan(1000);
    noteServerTime(answerNow(0), Date.now());
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBe(Date.now());
  });

  // Verifies: FR-AUDIO-002
  it('useServerNow stops at a deadline when active is a function of the reading', () => {
    const end = Date.now() + 2500;
    const { result } = renderHook(() => useServerNow(1000, (now) => end > now));
    for (let second = 0; second < 10; second += 1) {
      act(() => vi.advanceTimersByTime(1000));
    }
    // Ticks at 1 s and 2 s are before the end, the one at 3 s reaches it and the clock stops there.
    expect(result.current).toBe(end + 500);
  });

  it('useRateLimitCountdown counts whole seconds down and calls onDone once at the end', () => {
    const onDone = vi.fn();
    const setAt = Date.now();
    const limit = { until: setAt + 3000, setAt };
    const { result } = renderHook(() => useRateLimitCountdown(limit, onDone));
    expect(result.current).toBe(3);
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBe(2);
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBe(1);
    expect(onDone).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1000));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('useRateLimitCountdown is 0 and idle without a limit', () => {
    const onDone = vi.fn();
    const { result } = renderHook(() => useRateLimitCountdown(null, onDone));
    act(() => vi.advanceTimersByTime(5000));
    expect(result.current).toBe(0);
    expect(onDone).not.toHaveBeenCalled();
  });

  it('useRateLimitCountdown calls onDone once at the end and is idle after the limit is cleared', () => {
    const onDone = vi.fn();
    const start = Date.now();
    const { result } = renderHook(() => {
      const [limit, setLimit] = useState<RateLimit | null>({ until: start + 2500, setAt: start });
      const seconds = useRateLimitCountdown(limit, () => {
        onDone();
        setLimit(null);
      });
      return seconds;
    });
    expect(result.current).toBe(3);
    act(() => vi.advanceTimersByTime(10_000));
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(result.current).toBe(0);
  });
});
