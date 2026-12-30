import { useCallback, useEffect, useRef, useState } from 'react';
import type { ApiResult } from '../api';
import type { NormalizedApiError } from '../errors';
import { useHeldAnswer, type HeldRead } from './useHeldAnswer';

export type Load<T> =
  | { readonly status: 'loading' }
  | { readonly status: 'error'; readonly error: NormalizedApiError }
  | { readonly status: 'ready'; readonly data: T };

/** The result of a read; `superseded` is set when a newer read took over, so a failure here is not real. */
export type RefreshResult<T> = ApiResult<T> & { readonly superseded?: true };

export interface Resource<T> {
  readonly state: Load<T>;
  /** Shows the loading state again and reads (Retry). */
  readonly retry: () => void;
  /** Reads without a loading state; a failed read keeps what is shown (FR-APP-006). */
  readonly refresh: () => Promise<RefreshResult<T>>;
  /** Replaces the data with a server-confirmed value (for example the 200 of updateMe). */
  readonly setData: (data: T) => void;
}

/**
 * Loads one resource when the page opens and offers silent re-reads. The newest read wins;
 * answers of reads that were superseded or that finish after the page closed are dropped.
 * With `held` a page that was open before shows what it last read at once, while it reads again
 * (`useHeldAnswer`).
 */
export function useResource<T>(
  load: (signal: AbortSignal) => Promise<ApiResult<T>>,
  held?: HeldRead<T>,
): Resource<T> {
  const [state, setState] = useState<Load<T>>(() => {
    const before = held?.get();
    return before === undefined ? { status: 'loading' } : { status: 'ready', data: before };
  });
  const ask = useHeldAnswer(held);
  const loadRef = useRef(load);
  const epochRef = useRef(0);
  const controllerRef = useRef<AbortController | null>(null);

  useEffect(() => {
    loadRef.current = load;
  });

  const run = useCallback(async (): Promise<RefreshResult<T>> => {
    epochRef.current += 1;
    const epoch = epochRef.current;
    controllerRef.current?.abort();
    const controller = new AbortController();
    controllerRef.current = controller;
    const turn = ask();
    const result = await loadRef.current(controller.signal);
    if (!controller.signal.aborted && epochRef.current === epoch) {
      if (result.ok) {
        const data = turn.accept(result.data);
        setState((previous) => (previous.status === 'ready' && previous.data === data ? previous : { status: 'ready', data }));
      } else {
        const keeps = turn.keepsAfter(result.error);
        setState((previous) =>
          previous.status === 'ready' && keeps ? previous : { status: 'error', error: result.error },
        );
      }
      return result;
    }
    // A newer read or setData took over (or the page closed): this answer is not a failure.
    return { ...result, superseded: true };
  }, [ask]);

  useEffect(() => {
    void run();
    return () => {
      epochRef.current += 1;
      controllerRef.current?.abort();
    };
  }, [run]);

  const retry = useCallback(() => {
    setState({ status: 'loading' });
    void run();
  }, [run]);

  const setData = useCallback((data: T) => {
    epochRef.current += 1;
    setState({ status: 'ready', data: ask().accept(data) });
  }, [ask]);

  return { state, retry, refresh: run, setData };
}
