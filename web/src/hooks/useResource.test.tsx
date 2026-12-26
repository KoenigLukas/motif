import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { ApiResult } from '../api';
import { useResource } from './useResource';

function deferred<T>() {
  let resolve!: (value: ApiResult<T>) => void;
  const promise = new Promise<ApiResult<T>>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

describe('useResource (shared by the profile and administration pages)', () => {
  // Verifies: FR-APP-006, NFR-APP-002
  it('lets a server-confirmed value supersede a read that is still in flight', async () => {
    const slow = deferred<string>();
    const { result } = renderHook(() => useResource(() => slow.promise));
    expect(result.current.state.status).toBe('loading');

    act(() => result.current.setData('confirmed'));
    expect(result.current.state).toEqual({ status: 'ready', data: 'confirmed' });

    await act(async () => {
      slow.resolve({ ok: true, data: 'stale' } as ApiResult<string>);
      await slow.promise;
    });
    expect(result.current.state).toEqual({ status: 'ready', data: 'confirmed' });
  });

  // Verifies: FR-APP-006, NFR-APP-002
  it('lets the newest read win over an older one that finishes later', async () => {
    const first = deferred<string>();
    const second = deferred<string>();
    const answers = [first, second];
    let call = 0;
    const { result } = renderHook(() => useResource(() => answers[call++]!.promise));

    let refreshed: Promise<unknown> = Promise.resolve();
    act(() => {
      refreshed = result.current.refresh();
    });
    await act(async () => {
      second.resolve({ ok: true, data: 'fresh' } as ApiResult<string>);
      await refreshed;
    });
    await waitFor(() => expect(result.current.state).toEqual({ status: 'ready', data: 'fresh' }));
    await act(async () => {
      first.resolve({ ok: true, data: 'old' } as ApiResult<string>);
      await first.promise;
    });
    expect(result.current.state).toEqual({ status: 'ready', data: 'fresh' });
  });

  // Verifies: CON-APP-002 (a superseded read is flagged, so live re-reads do not treat its aborted failure as real)
  it('flags the answer of a read that a newer read superseded', async () => {
    const mount = deferred<string>();
    const first = deferred<string>();
    const second = deferred<string>();
    const answers = [mount, first, second];
    let call = 0;
    const { result } = renderHook(() => useResource(() => answers[call++]!.promise));
    let older: Promise<{ superseded?: true }> = Promise.resolve({});
    let newer: Promise<{ superseded?: true }> = Promise.resolve({});
    act(() => {
      older = result.current.refresh();
    });
    act(() => {
      newer = result.current.refresh();
    });
    first.resolve({ ok: false, error: { code: 'network' } } as unknown as ApiResult<string>);
    second.resolve({ ok: true, data: 'fresh' } as ApiResult<string>);
    expect((await older).superseded).toBe(true);
    expect((await newer).superseded).toBeUndefined();
  });
});
