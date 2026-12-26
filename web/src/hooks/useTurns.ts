import { useCallback, useRef } from 'react';

/**
 * One request at a time without a disabled control: each task runs when the ones before it are done, so a
 * press during another request is not lost. A task that follows another starts after React has drawn its answer.
 */
export function useTurns(): <T>(task: () => Promise<T>) => Promise<T> {
  const last = useRef<Promise<void> | null>(null);
  return useCallback(<T,>(task: () => Promise<T>): Promise<T> => {
    const mine = last.current ? last.current.then(task) : task();
    const drawn = mine
      .then(
        () => undefined,
        () => undefined,
      )
      .then(() => new Promise<void>((resolve) => window.setTimeout(resolve, 0)))
      .then(() => {
        if (last.current === drawn) last.current = null;
      });
    last.current = drawn;
    return mine;
  }, []);
}
