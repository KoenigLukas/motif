import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { ApiResult } from '../api';
import { normalizeNetworkError } from '../errors';
import { createHeldAnswers } from '../session/heldAnswers';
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

  // Verifies: FR-APP-006 (what a page showed before is there at once and is read again)
  it('starts with what was last read, which only the server can take away', async () => {
    const list = createHeldAnswers().list<string>('rooms');
    list.put('of before');
    const open = async (result: ApiResult<string>) => {
      const read = deferred<string>();
      const { result: hook } = renderHook(() => useResource(() => read.promise, list));
      expect(hook.current.state).toEqual({ status: 'ready', data: 'of before' });
      await act(async () => {
        read.resolve(result);
        await read.promise;
      });
      return hook.current.state;
    };
    const lost = normalizeNetworkError();
    expect(await open({ ok: false, error: lost, status: null } as ApiResult<string>)).toEqual({ status: 'ready', data: 'of before' });
    const refused = { ...lost, kind: 'api', code: 'forbidden' } as unknown as typeof lost;
    expect(await open({ ok: false, error: refused, status: 403 } as ApiResult<string>)).toEqual({ status: 'error', error: refused });
    expect(list.get()).toBeUndefined();
    list.put('of before');
    expect(await open({ ok: true, data: 'of now', status: 200 } as ApiResult<string>)).toEqual({ status: 'ready', data: 'of now' });
    expect(list.get()).toBe('of now');
  });
});
