import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { normalizeNetworkError } from '../errors';
import { createTestLiveUpdates } from '../live/testing';
import { useLiveRead } from './useLiveRead';
import type { RefreshResult } from './useResource';

describe('useLiveRead', () => {
  // Verifies: CON-APP-002 (T9: a failed read that a newer read superseded is not a failure)
  it('sets no failure and schedules no retry for a superseded failed read', async () => {
    const delays: number[] = [];
    const live = createTestLiveUpdates({
      timers: {
        setTimeout: (callback, ms) => {
          delays.push(ms);
          return globalThis.setTimeout(callback, ms);
        },
        clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
        setInterval: (callback, ms) => globalThis.setInterval(callback, ms),
        clearInterval: (handle) =>
          globalThis.clearInterval(handle as ReturnType<typeof setInterval>),
      },
    });
    const read = vi.fn(
      async (): Promise<RefreshResult<string>> => ({
        ok: false,
        error: normalizeNetworkError(),
        superseded: true,
      }),
    );
    const { result } = renderHook(() => useLiveRead({ resourceTypes: ['user'], read }), {
      wrapper: live.Provider,
    });
    act(() => live.changed('user', 'u1'));
    await waitFor(() => expect(read).toHaveBeenCalledTimes(1));
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 100));
    });
    expect(result.current.failure).toBeNull();
    expect(read).toHaveBeenCalledTimes(1);
    // No T9 retry delay (2 to 4 s) was scheduled.
    expect(delays.filter((ms) => ms >= 2000)).toEqual([]);
    live.dispose();
  });
});
