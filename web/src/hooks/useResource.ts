import { useCallback, useEffect, useRef, useState } from 'react';
import type { ApiResult } from '../api';
import type { NormalizedApiError } from '../errors';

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
 */
export function useResource<T>(
  load: (signal: AbortSignal) => Promise<ApiResult<T>>,
): Resource<T> {
  const [state, setState] = useState<Load<T>>({ status: 'loading' });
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
    const result = await loadRef.current(controller.signal);
    if (!controller.signal.aborted && epochRef.current === epoch) {
      if (result.ok) {
        setState({ status: 'ready', data: result.data });
      } else {
        setState((previous) =>
          previous.status === 'ready' ? previous : { status: 'error', error: result.error },
        );
      }
      return result;
    }
    // A newer read or setData took over (or the page closed): this answer is not a failure.
    return { ...result, superseded: true };
  }, []);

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
    setState({ status: 'ready', data });
  }, []);

  return { state, retry, refresh: run, setData };
}
